// Copyright 2025 The GoGPU Authors
// SPDX-License-Identifier: MIT

// Package thread provides thread abstraction for GPU operations.
// Based on Ebiten's thread architecture for professional responsiveness.
//
// Architecture:
//   - Main thread: Window events, user input (must be OS main thread on Windows/macOS)
//   - Render thread: All GPU operations (device, swapchain, commands)
//
// This separation ensures window responsiveness during heavy GPU operations
// like swapchain recreation, which requires vkDeviceWaitIdle.
package thread

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
)

// ErrStopped is returned by Call and CallVoid when the thread was stopped
// before f could run. f did not run.
var ErrStopped = errors.New("thread: stopped")

// Thread represents a dedicated OS thread for specific operations.
// All function calls are serialized and executed on the same thread.
type Thread struct {
	funcs   chan *call
	done    chan struct{} // closed by Stop
	exited  chan struct{} // closed by the worker after draining funcs
	running atomic.Bool
	busy    atomic.Bool // set by the worker while it runs a call
	goid    uint64      // ID of the goroutine that runs funcs, set before New returns
}

// call is one queued function. Synchronous calls wait on reply, which
// holds at most the one send the worker makes, so a call is recycled
// through callPool once its caller has read the result.
type call struct {
	void  func()
	val   func() any
	async bool
	reply chan struct{}
	res   threadResult
}

var callPool = sync.Pool{New: func() any {
	return &call{reply: make(chan struct{}, 1)}
}}

func getCall() *call { return callPool.Get().(*call) }

// putCall clears c and returns it to the pool. Only call it once nothing
// else can touch c: after its reply was read, or after an async call was
// taken off the queue.
func putCall(c *call) {
	*c = call{reply: c.reply}
	callPool.Put(c)
}

// currentGoroutineID returns the ID of the calling goroutine, read from the
// header line of its stack trace ("goroutine N [...").
func currentGoroutineID() uint64 {
	var buf [64]byte
	b := buf[:runtime.Stack(buf[:], false)]
	b = bytes.TrimPrefix(b, []byte("goroutine "))
	var id uint64
	for _, d := range b {
		if d < '0' || d > '9' {
			break
		}
		id = id*10 + uint64(d-'0')
	}
	return id
}

// onThread reports whether the caller is the thread's own goroutine. A
// synchronous call from there must run inline: queuing it would wait on
// the very loop that is executing the caller.
//
// The worker can only be the caller while it runs a call, so busy rules
// out the common case (an idle worker) without reading the goroutine ID,
// which costs a stack walk. Only a caller that races a running call pays
// for the exact check.
func (t *Thread) onThread() bool {
	return t.goid != 0 && t.busy.Load() && currentGoroutineID() == t.goid
}

// New creates a new thread and starts it.
// The thread is locked to an OS thread (runtime.LockOSThread).
func New() *Thread {
	t := &Thread{
		funcs:  make(chan *call, 16), // Buffered for async calls
		done:   make(chan struct{}),
		exited: make(chan struct{}),
	}
	t.running.Store(true)

	ready := make(chan struct{})

	go func() {
		// Lock this goroutine to an OS thread.
		// Critical for Vulkan/OpenGL context operations.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		t.goid = currentGoroutineID()
		close(ready) // Signal that thread is ready

		for {
			select {
			case c := <-t.funcs:
				t.run(c)
			case <-t.done:
				t.drain()
				return
			}
		}
	}()

	<-ready // Wait for thread to be ready
	return t
}

// run executes c on the worker. An async call is recycled before it runs
// and, as before, a panic in it is not recovered. A synchronous call
// records its result or panic and signals its caller.
func (t *Thread) run(c *call) {
	t.busy.Store(true)
	defer t.busy.Store(false)
	if c.async {
		f := c.void
		putCall(c)
		f()
		return
	}
	c.exec()
	c.reply <- struct{}{}
}

// exec runs the call's function, capturing its value or panic in c.res.
func (c *call) exec() {
	defer recoverResult(&c.res)
	if c.val != nil {
		c.res.val = c.val()
		return
	}
	c.void()
}

// threadResult carries a value or a panic across a goroutine boundary.
// stack holds the original panic stack captured at recover time so re-panic
// on the caller does not lose the true failure site (#481).
type threadResult struct {
	val   any
	panic any
	stack []byte
}

// recoverResult captures panic value and stack from the worker goroutine.
func recoverResult(r *threadResult) {
	if p := recover(); p != nil {
		buf := make([]byte, 64<<10)
		buf = buf[:runtime.Stack(buf, false)]
		r.panic = p
		r.stack = buf
	}
}

// rethrowPanic prints the original stack (from the worker) then re-panics
// with the original value so callers still see both traces.
func rethrowPanic(r threadResult) {
	if r.panic == nil {
		return
	}
	fmt.Fprintf(os.Stderr, "panic on thread: %v\n%s\n", r.panic, r.stack)
	panic(r.panic)
}

// drain runs every func already queued when Stop fired, then marks the
// worker as exited. Callers still waiting on a func that never got queued
// see exited and return ErrStopped.
func (t *Thread) drain() {
	defer close(t.exited)
	for {
		select {
		case c := <-t.funcs:
			t.run(c)
		default:
			return
		}
	}
}

// submit queues the synchronous call c and waits for its result. It
// returns ErrStopped if the thread stops before c runs. It takes c over:
// c goes back to the pool unless it may still sit in the queue.
//
// Called from the thread's own goroutine, c runs inline: queuing it
// would wait on the very loop that is executing the caller. That holds
// during the drain after Stop as well.
func (t *Thread) submit(c *call) (threadResult, error) {
	if t.onThread() {
		c.exec()
		return t.finish(c), nil
	}
	if !t.running.Load() {
		putCall(c)
		return threadResult{}, ErrStopped
	}

	select {
	case t.funcs <- c:
	case <-t.done:
		putCall(c)
		return threadResult{}, ErrStopped
	}

	select {
	case <-c.reply:
		return t.finish(c), nil
	case <-t.exited:
		// The worker drains funcs before closing exited, so a result
		// produced during the drain is already in reply.
		select {
		case <-c.reply:
			return t.finish(c), nil
		default:
			// c may still be in the queue (sent after the drain
			// emptied it); leave it to the garbage collector.
			return threadResult{}, ErrStopped
		}
	}
}

// finish takes the result out of a completed call and recycles it.
func (t *Thread) finish(c *call) threadResult {
	r := c.res
	putCall(c)
	return r
}

// Call executes f on the thread and waits for completion.
// Returns the result from f. Any panic from f is re-panicked on the caller.
// Returns ErrStopped, without running f, if the thread is stopped.
func (t *Thread) Call(f func() any) (any, error) {
	c := getCall()
	c.val = f
	r, err := t.submit(c)
	if err != nil {
		return nil, err
	}
	rethrowPanic(r)
	return r.val, nil
}

// CallVoid executes f on the thread and waits for completion.
// Any panic from f is re-panicked on the caller.
// Returns ErrStopped, without running f, if the thread is stopped.
func (t *Thread) CallVoid(f func()) error {
	c := getCall()
	c.void = f
	r, err := t.submit(c)
	if err != nil {
		return err
	}
	rethrowPanic(r)
	return nil
}

// CallAsync executes f on the thread without waiting.
// Use for fire-and-forget operations. After Stop, f is dropped.
func (t *Thread) CallAsync(f func()) {
	if !t.running.Load() {
		return
	}

	c := getCall()
	c.void = f
	c.async = true
	select {
	case t.funcs <- c:
	case <-t.done:
		putCall(c)
	default:
		// Channel full - execute synchronously to avoid deadlock
		putCall(c)
		_ = t.CallVoid(f)
	}
}

// Stop stops the thread. Funcs already queued still run before the worker
// exits; Stop does not wait for them.
func (t *Thread) Stop() {
	if t.running.Swap(false) {
		close(t.done)
	}
}

// IsRunning returns true if the thread is running.
func (t *Thread) IsRunning() bool {
	return t.running.Load()
}
