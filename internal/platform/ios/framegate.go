package ios

import "sync"

// FrameGate paces rendering with CADisplayLink. After a frame is presented
// the gate closes; the next display link tick opens it and wakes the loop,
// so the app draws at most one frame per display refresh and starts it
// right after the refresh. While the gate is open, ticks do nothing: an
// idle app is not woken 60 or 120 times a second.
//
// Ticks come on the main thread, presents on the render thread and checks
// on the event loop, so the gate locks. The zero value is open.
type FrameGate struct {
	mu      sync.Mutex
	pending bool // a frame was presented and no tick has come since
}

// Ready reports whether a frame may be drawn now.
func (g *FrameGate) Ready() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.pending
}

// Presented closes the gate until the next tick.
func (g *FrameGate) Presented() {
	g.mu.Lock()
	g.pending = true
	g.mu.Unlock()
}

// Tick is a display link tick. It opens the gate and reports whether it
// was closed, that is whether the loop waits for this tick and must be
// woken.
func (g *FrameGate) Tick() (wake bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	wake = g.pending
	g.pending = false
	return wake
}

// Open opens the gate without a tick, for when the display link is paused
// (the app in the background) so no wait outlives it.
func (g *FrameGate) Open() { g.Tick() }
