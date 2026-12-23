package platform

import (
	"sync"
	"time"

	"github.com/gogpu/gpucontext"
	"github.com/trogonengine/platform/internal/platform/ios"
)

// The iOS backend's state machine and event queue. This file has no build
// tag so that its rules run in the host's tests: UIKit is reached only
// through iosNative, which uikit_ios.go implements with the Objective-C
// runtime and the tests with a fake.
//
// The process starts in Objective-C: a two-line main calls TrogonMain
// (main_export_ios.go), which registers the app delegate, view and view
// controller classes and runs UIApplicationMain on the main thread. When
// launching finishes, the delegate makes the window, the view and its
// CAMetalLayer and starts the app's main in a goroutine. The UIKit
// callbacks run on the main thread: they update iosState under its lock and
// queue events, which the app's loop polls on its own thread as on the
// desktop and on Android.

// iosNative is what iosState asks of UIKit.
type iosNative interface {
	// setDisplayLinkPaused pauses or resumes the CADisplayLink. Main thread
	// only: it is called from the lifecycle callbacks.
	setDisplayLinkPaused(paused bool)
	// showKeyboard makes the view the first responder, which shows the
	// on-screen keyboard, or resigns it. Any thread.
	showKeyboard(show bool)
	// setStatusBarHidden hides or shows the status bar and the home
	// indicator. Any thread.
	setStatusBarHidden(hidden bool)
	// logError reports a backend error.
	logError(msg string)
}

// iosState is the process-wide state the UIKit callbacks and the platform
// manager share. One window: the full-screen UIWindow of the app.
type iosState struct {
	native iosNative

	mu sync.Mutex

	life     ios.Lifecycle
	launched bool
	layer    uintptr // CAMetalLayer*, set at launch

	geom     ios.Geometry // the view's bounds in points and its scale
	safe     ios.Insets   // the view's safeAreaInsets
	keyboard float64      // points of the view the keyboard covers

	// winID is the app's window once CreateWindow returned it, 0 before.
	// Until then the renderer holds no surface, so entering the
	// background needs no acknowledgement; nor after winLive is cleared.
	winID   WindowID
	winLive bool

	fullscreen bool
	textInput  bool

	touches ios.TouchTracker

	// The background waits for the app to release its GPU surface;
	// ackPending is guarded by mu.
	surfaceHandoff

	// gate paces frames with the display link; it locks itself.
	gate ios.FrameGate

	mobileQueue
}

// iosSurfaceAckTimeout bounds how long applicationDidEnterBackground:
// waits for the app to release the GPU surface. iOS gives the callback
// about five seconds before it kills the app.
const iosSurfaceAckTimeout = 2 * time.Second

func newIOSState(native iosNative) *iosState {
	return &iosState{
		native:         native,
		mobileQueue:    newMobileQueue(),
		surfaceHandoff: newSurfaceHandoff(iosSurfaceAckTimeout),
		geom:           ios.Geometry{Scale: 1},
	}
}

// launch records the view made by the app delegate and applies the launch.
func (s *iosState) launch(layer uintptr, g ios.Geometry, safe ios.Insets) {
	s.mu.Lock()
	s.layer = layer
	s.geom = g
	s.safe = safe
	s.launched = true
	s.mu.Unlock()
	s.apply(ios.CmdLaunched)
}

// callback applies a delegate callback and, when the app enters the
// background, waits until the app released its GPU surface.
func (s *iosState) callback(cmd ios.Command) {
	if s.apply(cmd) {
		s.wait(&s.mu, s.native.logError,
			"ios: the app did not release its GPU surface in time; entering the background anyway")
	}
}

// apply runs one delegate callback through the lifecycle and queues what
// the app must hear. It returns true when the caller must wait for the app
// to release the GPU surface before returning to UIKit.
func (s *iosState) apply(cmd ios.Command) (wait bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sig := range s.life.Apply(cmd) {
		if s.applySignal(sig) {
			wait = true
		}
	}
	return wait
}

// applySignal queues the events of one signal. Caller holds mu.
func (s *iosState) applySignal(sig ios.Signal) (wait bool) {
	id := s.winID
	switch sig {
	case ios.SigResumed:
		s.push(Event{Type: EventResumed, WindowID: id})
	case ios.SigSuspended:
		s.push(Event{Type: EventSuspended, WindowID: id})
		// An interruption can end without ever entering background.
		s.pushPointers(s.touches.CancelAll())
		// The loop stops drawing; it must not wait for a tick either.
		s.gate.Open()
	case ios.SigSurfaceCreated:
		s.native.setDisplayLinkPaused(false)
		s.push(Event{Type: EventSurfaceCreated, WindowID: id})
		s.push(s.resizeEvent())
	case ios.SigSurfaceDestroyed:
		// Fingers still down will never lift in this view.
		s.pushPointers(s.touches.CancelAll())
		s.native.setDisplayLinkPaused(true)
		s.gate.Open()
		if s.winLive {
			s.begin()
			wait = true
		}
		s.push(Event{Type: EventSurfaceDestroyed, WindowID: id})
	case ios.SigFocusGained, ios.SigFocusLost:
		s.push(Event{Type: EventFocus, WindowID: id, Focused: sig == ios.SigFocusGained})
	case ios.SigLowMemory:
		s.push(Event{Type: EventLowMemory, WindowID: id})
	case ios.SigTerminate:
		// The process ends when the callback returns: the app's close
		// handlers cannot veto it.
		s.push(Event{Type: EventClose, WindowID: id, Forced: true})
	}
	return wait
}

// resizeEvent builds an EventResize for the current geometry. Caller holds
// mu.
func (s *iosState) resizeEvent() Event {
	w, h := s.geom.LogicalSize()
	pw, ph := s.geom.PhysicalSize()
	return Event{
		Type: EventResize, WindowID: s.winID,
		Width: w, Height: h, PhysicalWidth: pw, PhysicalHeight: ph,
	}
}

// layout applies the view's geometry and safe-area insets after UIKit laid
// it out: at launch, on rotation, on a split-view resize, when the status
// bar shows or hides.
func (s *iosState) layout(g ios.Geometry, safe ios.Insets) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g.Scale <= 0 {
		g.Scale = s.geom.Scale
	}
	ch := g.Compare(s.geom)
	s.geom = g
	insetsChanged := safe != s.safe
	s.safe = safe
	if ch.Rescaled {
		w, h := g.LogicalSize()
		s.push(Event{Type: EventScaleChanged, WindowID: s.winID, ScaleFactor: g.Scale, Width: w, Height: h})
	}
	if ch.Resized {
		s.push(s.resizeEvent())
	} else if insetsChanged {
		s.push(Event{Type: EventExpose, WindowID: s.winID})
	}
}

// keyboardChanged records how much of the view the on-screen keyboard
// covers, in points.
func (s *iosState) keyboardChanged(overlap float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if overlap == s.keyboard {
		return
	}
	s.keyboard = overlap
	s.push(Event{Type: EventExpose, WindowID: s.winID})
}

// safeArea returns the safe-area insets with the keyboard in, in logical
// DIP.
func (s *iosState) safeArea() SafeAreaInsets {
	s.mu.Lock()
	defer s.mu.Unlock()
	in := ios.SafeArea(s.safe, s.keyboard)
	return SafeAreaInsets{Top: in.Top, Left: in.Left, Bottom: in.Bottom, Right: in.Right}
}

// touchInput queues the pointer events of one touches callback.
func (s *iosState) touchInput(touches []ios.Touch) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pushPointers(s.touches.Translate(touches))
}

// pushPointers queues pointer events. Caller holds mu.
func (s *iosState) pushPointers(evs []gpucontext.PointerEvent) {
	for _, p := range evs {
		s.events.Push(Event{Type: pointerEventType(p.Type), WindowID: s.winID, Pointer: p})
	}
	if len(evs) > 0 {
		s.wakeUp()
	}
}

// textInputEvents queues UIKeyInput text: insertText: or deleteBackward.
func (s *iosState) textInputEvents(in []ios.TextInput) {
	s.mu.Lock()
	id := s.winID
	s.mu.Unlock()
	for _, ti := range in {
		if ti.Key != 0 {
			s.events.Push(Event{Type: EventKeyDown, WindowID: id, Key: ti.Key})
			s.events.Push(Event{Type: EventKeyUp, WindowID: id, Key: ti.Key})
			continue
		}
		s.events.Push(Event{Type: EventChar, WindowID: id, Char: ti.Char})
	}
	if len(in) > 0 {
		s.wakeUp()
	}
}

// displayLinkTick is a CADisplayLink tick: it opens the frame gate and
// wakes the loop when the loop waits for it.
func (s *iosState) displayLinkTick() {
	if s.gate.Tick() {
		s.wakeUp()
	}
}

// setTextInput shows or hides the on-screen keyboard.
func (s *iosState) setTextInput(enabled bool) {
	s.mu.Lock()
	changed := enabled != s.textInput
	s.textInput = enabled
	s.mu.Unlock()
	if changed {
		s.native.showKeyboard(enabled)
	}
}

// setFullscreen hides or shows the status bar and the home indicator.
func (s *iosState) setFullscreen(fullscreen bool) {
	s.mu.Lock()
	changed := fullscreen != s.fullscreen
	s.fullscreen = fullscreen
	s.mu.Unlock()
	if changed {
		s.native.setStatusBarHidden(fullscreen)
	}
}

// isFullscreen reports whether the status bar is hidden.
func (s *iosState) isFullscreen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fullscreen
}

// releaseSurface acknowledges a pending background entry.
func (s *iosState) releaseSurface() { s.release(&s.mu) }

// windowGone tells that the app is done with its window: a later
// background entry needs no acknowledgement, and one pending is released.
func (s *iosState) windowGone() {
	s.mu.Lock()
	s.winLive = false
	s.mu.Unlock()
	s.releaseSurface()
}
