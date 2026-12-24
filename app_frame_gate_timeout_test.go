package gogpu

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/trogonengine/platform/internal/platform"
)

// hiddenWaylandManager is a platform manager for a window the compositor
// sends no frame callbacks to (minimized, other workspace): the frame gate
// never opens, and WaitEvents blocks until WakeUp, as the real one does.
type hiddenWaylandManager struct {
	mockManager
	wake  chan struct{}
	waits atomic.Int32
}

func newHiddenWaylandManager() *hiddenWaylandManager {
	return &hiddenWaylandManager{wake: make(chan struct{}, 1)}
}

func (m *hiddenWaylandManager) WaitEvents() {
	m.waits.Add(1)
	<-m.wake
}

func (m *hiddenWaylandManager) WakeUp() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *hiddenWaylandManager) PollEvents() platform.Event { return platform.Event{} }

// runFrameWithin runs one frame and fails the test if it does not return.
func runFrameWithin(t *testing.T, app *App, limit time.Duration) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		app.runFrame()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("runFrame did not return within %v: the frame gate wait never ends", limit)
	}
}

// A continuously rendering app whose frame gate never opens still ticks
// onUpdate after the gate timeout, without drawing.
func TestApp_RunFrame_FrameGateTimesOutWhileHidden(t *testing.T) {
	saved := frameGateTimeout
	frameGateTimeout = 20 * time.Millisecond
	t.Cleanup(func() { frameGateTimeout = saved })

	win := &mockFrameGaterWindow{ready: false}
	mgr := newHiddenWaylandManager()
	app := &App{
		manager:       mgr,
		renderLoop:    &mockRenderLoop{},
		platWindow:    win,
		windowManager: newWindowManager(),
		config:        Config{ContinuousRender: true},
		lastFrame:     time.Now(),
	}
	app.running.Store(true)
	app.invalidator = newInvalidator(func() {})
	updates := 0
	app.onUpdate = func(float64) { updates++ }

	for range 3 {
		runFrameWithin(t, app, 5*time.Second)
	}
	if updates != 3 {
		t.Errorf("onUpdate calls = %d over 3 frames, want 3", updates)
	}
	if mgr.waits.Load() < 3 {
		t.Errorf("WaitEvents calls = %d, want the loop to block on each frame", mgr.waits.Load())
	}
}

// A redraw requested while hidden is not lost when the gate wait times out:
// it stays pending for the frame after the compositor opens the gate.
func TestApp_RunFrame_FrameGateTimeoutKeepsRedrawPending(t *testing.T) {
	saved := frameGateTimeout
	frameGateTimeout = 20 * time.Millisecond
	t.Cleanup(func() { frameGateTimeout = saved })

	win := &mockFrameGaterWindow{ready: false}
	mgr := newHiddenWaylandManager()
	app := &App{
		manager:       mgr,
		renderLoop:    &mockRenderLoop{},
		platWindow:    win,
		windowManager: newWindowManager(),
		lastFrame:     time.Now(),
	}
	app.running.Store(true)
	app.invalidator = newInvalidator(func() {})
	app.RequestRedraw()

	runFrameWithin(t, app, 5*time.Second)
	if !app.invalidator.Consume() {
		t.Error("the redraw requested while hidden was dropped when the gate wait timed out")
	}
}
