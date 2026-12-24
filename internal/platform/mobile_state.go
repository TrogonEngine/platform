package platform

import (
	"sync"
	"time"

	"github.com/trogonengine/platform/internal/platform/eventqueue"
)

// The plumbing the mobile backends (Android, iOS) share. Their native
// callbacks run on the OS's main thread and the app's loop on its own, so
// both queue events from one side and poll them from the other, and both
// make a callback wait while the app releases its GPU surface. No build
// tag: the rules run in the host's tests.

// mobileQueue is a mobile backend's event queue: the native callbacks push,
// the app's loop polls and waits.
type mobileQueue struct {
	events *eventqueue.Queue[Event]
	wake   chan struct{}
}

func newMobileQueue() mobileQueue {
	return mobileQueue{events: eventqueue.New[Event](0), wake: make(chan struct{}, 1)}
}

// push queues an event for the app and wakes its loop.
func (q *mobileQueue) push(ev Event) {
	q.events.Push(ev)
	q.wakeUp()
}

// wakeUp unblocks waitEvents; wake-ups do not pile up.
func (q *mobileQueue) wakeUp() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// pollEvent returns the next queued event, EventNone when there is none.
func (q *mobileQueue) pollEvent() Event {
	ev, ok := q.events.Pop()
	if !ok {
		return Event{Type: EventNone}
	}
	return ev
}

// waitEvents blocks until an event is queued or wakeUp is called.
func (q *mobileQueue) waitEvents() {
	if q.events.Len() > 0 {
		return
	}
	<-q.wake
}

// surfaceHandoff makes a native callback wait until the app has released
// the GPU surface of a native surface that goes away: an Android window
// being destroyed, an iOS app entering the background. ackPending is
// guarded by the owning state's mutex, which the methods take as mu.
type surfaceHandoff struct {
	// ackPending is set while a callback waits for the release; ack
	// receives that release.
	ackPending bool
	ack        chan struct{}
	ackTimeout time.Duration
}

func newSurfaceHandoff(timeout time.Duration) surfaceHandoff {
	return surfaceHandoff{ack: make(chan struct{}, 1), ackTimeout: timeout}
}

// begin marks a release as awaited. Caller holds mu.
func (h *surfaceHandoff) begin() {
	// Drop an acknowledgement left over from a timed-out wait.
	select {
	case <-h.ack:
	default:
	}
	h.ackPending = true
}

// wait blocks until the app released the surface, or ackTimeout passed;
// then timeoutMsg is logged. Caller does not hold mu.
func (h *surfaceHandoff) wait(mu sync.Locker, logError func(string), timeoutMsg string) {
	select {
	case <-h.ack:
	case <-time.After(h.ackTimeout):
		logError(timeoutMsg)
	}
	mu.Lock()
	h.ackPending = false
	mu.Unlock()
}

// release acknowledges a pending release; with none pending it does
// nothing. Caller does not hold mu.
func (h *surfaceHandoff) release(mu sync.Locker) {
	mu.Lock()
	pending := h.ackPending
	h.ackPending = false
	mu.Unlock()
	if pending {
		select {
		case h.ack <- struct{}{}:
		default:
		}
	}
}
