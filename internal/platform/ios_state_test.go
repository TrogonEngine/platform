package platform

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gogpu/gpucontext"
	"github.com/trogonengine/platform/internal/platform/ios"
)

// fakeUIKit stands in for UIKit.
type fakeUIKit struct {
	mu        sync.Mutex
	paused    []bool
	keyboard  []bool
	statusBar []bool
	errors    []string
}

func (f *fakeUIKit) setDisplayLinkPaused(p bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paused = append(f.paused, p)
}

func (f *fakeUIKit) showKeyboard(show bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keyboard = append(f.keyboard, show)
}

func (f *fakeUIKit) setStatusBarHidden(h bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statusBar = append(f.statusBar, h)
}

func (f *fakeUIKit) logError(msg string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errors = append(f.errors, msg)
}

const testLayer = uintptr(0x4000)

// iPhone 15: 393×852 points at 3×, notch and home indicator.
var (
	testPortrait  = ios.Geometry{W: 393, H: 852, Scale: 3}
	testLandscape = ios.Geometry{W: 852, H: 393, Scale: 3}
	testSafe      = ios.Insets{Top: 59, Bottom: 34}
)

func newTestIOS(t *testing.T) (*iosState, *fakeUIKit) {
	t.Helper()
	n := &fakeUIKit{}
	s := newIOSState(n)
	s.launch(testLayer, testPortrait, testSafe)
	return s, n
}

func drainIOS(s *iosState) []Event {
	var out []Event
	for {
		ev := s.pollEvent()
		if ev.Type == EventNone {
			return out
		}
		out = append(out, ev)
	}
}

func TestIOSStateLaunch(t *testing.T) {
	s, _ := newTestIOS(t)
	if !s.launched || s.layer != testLayer {
		t.Fatalf("launched %v layer %#x", s.launched, s.layer)
	}
	if evs := drainIOS(s); len(evs) != 0 {
		t.Fatalf("launch queued %v: the renderer makes the first surface itself", eventTypes(evs))
	}
	s.callback(ios.CmdDidBecomeActive)
	evs := drainIOS(s)
	if !sameTypes(evs, EventFocus) || !evs[0].Focused {
		t.Fatalf("activation: %v", eventTypes(evs))
	}
}

func TestIOSStateInterruption(t *testing.T) {
	s, n := newTestIOS(t)
	s.winID, s.winLive = 7, true
	s.callback(ios.CmdDidBecomeActive)
	drainIOS(s)

	s.gate.Presented()
	s.callback(ios.CmdWillResignActive)
	evs := drainIOS(s)
	if !sameTypes(evs, EventFocus, EventSuspended) || evs[0].Focused || evs[1].WindowID != 7 {
		t.Fatalf("resign: %+v", evs)
	}
	if !s.gate.Ready() {
		t.Error("a suspended app must not wait for a display link tick")
	}
	s.callback(ios.CmdDidBecomeActive)
	if evs := drainIOS(s); !sameTypes(evs, EventFocus, EventResumed) {
		t.Fatalf("become active: %v", eventTypes(evs))
	}
	if len(n.paused) != 0 {
		t.Errorf("display link paused for an interruption: %v", n.paused)
	}
}

func TestIOSStateBackgroundWaitsForRelease(t *testing.T) {
	s, n := newTestIOS(t)
	s.ackTimeout = time.Hour
	s.winID, s.winLive = 1, true
	s.callback(ios.CmdDidBecomeActive)
	s.callback(ios.CmdWillResignActive)
	drainIOS(s)

	done := make(chan struct{})
	go func() { s.callback(ios.CmdDidEnterBackground); close(done) }()
	// The app's loop sees the surface go.
	var evs []Event
	for len(evs) == 0 {
		s.waitEvents()
		evs = drainIOS(s)
	}
	if !sameTypes(evs, EventSurfaceDestroyed) {
		t.Fatalf("background: %v", eventTypes(evs))
	}
	select {
	case <-done:
		t.Fatal("applicationDidEnterBackground: returned before the surface was released")
	case <-time.After(20 * time.Millisecond):
	}
	s.releaseSurface()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("applicationDidEnterBackground: still blocked after the release")
	}
	if !slices.Equal(n.paused, []bool{true}) {
		t.Errorf("display link pauses %v, want [true]", n.paused)
	}

	s.callback(ios.CmdWillEnterForeground)
	evs = drainIOS(s)
	if !sameTypes(evs, EventSurfaceCreated, EventResize) {
		t.Fatalf("foreground: %v", eventTypes(evs))
	}
	if r := evs[1]; r.Width != 393 || r.Height != 852 || r.PhysicalWidth != 1179 || r.PhysicalHeight != 2556 {
		t.Errorf("resize after foreground %+v", r)
	}
	if !slices.Equal(n.paused, []bool{true, false}) {
		t.Errorf("display link pauses %v, want [true false]", n.paused)
	}
	s.callback(ios.CmdDidBecomeActive)
	if evs := drainIOS(s); !sameTypes(evs, EventFocus, EventResumed) {
		t.Fatalf("active again: %v", eventTypes(evs))
	}
}

func TestIOSStateBackgroundTimesOut(t *testing.T) {
	s, n := newTestIOS(t)
	s.ackTimeout = 10 * time.Millisecond
	s.winID, s.winLive = 1, true
	s.callback(ios.CmdDidEnterBackground)
	if len(n.errors) != 1 {
		t.Fatalf("errors logged: %v", n.errors)
	}
	// A late release must not satisfy the next background entry early.
	s.releaseSurface()
	s.callback(ios.CmdWillEnterForeground)
	s.callback(ios.CmdDidEnterBackground)
	if len(n.errors) != 2 {
		t.Errorf("second background entry returned without waiting: %v", n.errors)
	}
}

func TestIOSStateNoWaitWithoutAppWindow(t *testing.T) {
	s, n := newTestIOS(t)
	s.ackTimeout = time.Hour
	s.callback(ios.CmdDidEnterBackground) // before CreateWindow
	s.callback(ios.CmdWillEnterForeground)
	s.winID, s.winLive = 1, true
	s.windowGone()
	s.callback(ios.CmdDidEnterBackground) // after the app closed it
	if len(n.errors) != 0 {
		t.Errorf("errors %v", n.errors)
	}
}

func TestIOSStateWindowGoneReleasesPendingWait(t *testing.T) {
	s, _ := newTestIOS(t)
	s.ackTimeout = time.Hour
	s.winID, s.winLive = 1, true
	done := make(chan struct{})
	go func() { s.callback(ios.CmdDidEnterBackground); close(done) }()
	for {
		s.mu.Lock()
		pending := s.ackPending
		s.mu.Unlock()
		if pending {
			break
		}
		time.Sleep(time.Millisecond)
	}
	s.windowGone()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("closing the window did not release the waiting callback")
	}
}

func TestIOSStateBackgroundCancelsTouches(t *testing.T) {
	s, _ := newTestIOS(t)
	s.touchInput([]ios.Touch{{Handle: 0xa, Phase: ios.PhaseBegan, X: 10, Y: 20}})
	drainIOS(s)
	s.callback(ios.CmdDidEnterBackground)
	evs := drainIOS(s)
	if !sameTypes(evs, EventSuspended, EventPointerUp, EventSurfaceDestroyed) {
		t.Fatalf("background with a finger down: %v", eventTypes(evs))
	}
	if p := evs[1].Pointer; p.Type != gpucontext.PointerCancel || p.PointerID != 1 {
		t.Errorf("cancel %+v", p)
	}
}

func TestIOSStateMemoryAndTerminate(t *testing.T) {
	s, _ := newTestIOS(t)
	s.winID = 3
	s.callback(ios.CmdMemoryWarning)
	s.callback(ios.CmdWillTerminate)
	evs := drainIOS(s)
	if !sameTypes(evs, EventLowMemory, EventSuspended, EventClose) || !evs[2].Forced || evs[2].WindowID != 3 {
		t.Fatalf("memory and terminate: %+v", evs)
	}
}

func TestIOSStateRotation(t *testing.T) {
	s, _ := newTestIOS(t)
	s.layout(testLandscape, ios.Insets{Left: 59, Right: 59, Bottom: 21})
	evs := drainIOS(s)
	if !sameTypes(evs, EventResize) {
		t.Fatalf("rotation: %v", eventTypes(evs))
	}
	if r := evs[0]; r.Width != 852 || r.Height != 393 || r.PhysicalWidth != 2556 || r.PhysicalHeight != 1179 {
		t.Errorf("landscape resize %+v", r)
	}
	if got := s.safeArea(); got != (SafeAreaInsets{Left: 59, Right: 59, Bottom: 21}) {
		t.Errorf("landscape safe area %+v", got)
	}
	// The same layout again changes nothing.
	s.layout(testLandscape, ios.Insets{Left: 59, Right: 59, Bottom: 21})
	if evs := drainIOS(s); len(evs) != 0 {
		t.Errorf("repeated layout: %v", eventTypes(evs))
	}
	// The status bar hides: same size, other insets.
	s.layout(testLandscape, ios.Insets{Left: 59, Right: 59})
	if evs := drainIOS(s); !sameTypes(evs, EventExpose) {
		t.Errorf("insets only: %v", eventTypes(evs))
	}
	// Another scale (a layout reporting none keeps the old one).
	s.layout(ios.Geometry{W: 852, H: 393}, ios.Insets{Left: 59, Right: 59})
	if evs := drainIOS(s); len(evs) != 0 {
		t.Errorf("layout without a scale: %v", eventTypes(evs))
	}
	s.layout(ios.Geometry{W: 852, H: 393, Scale: 2}, ios.Insets{Left: 59, Right: 59})
	evs = drainIOS(s)
	if !sameTypes(evs, EventScaleChanged, EventResize) || evs[0].ScaleFactor != 2 || evs[1].PhysicalWidth != 1704 {
		t.Errorf("rescale: %+v", evs)
	}
}

func TestIOSStateKeyboard(t *testing.T) {
	s, n := newTestIOS(t)
	s.setTextInput(true)
	s.setTextInput(true)
	s.keyboardChanged(336)
	s.keyboardChanged(336)
	if evs := drainIOS(s); !sameTypes(evs, EventExpose) {
		t.Fatalf("keyboard shown: %v", eventTypes(evs))
	}
	if got := s.safeArea(); got != (SafeAreaInsets{Top: 59, Bottom: 336}) {
		t.Errorf("safe area with the keyboard %+v", got)
	}
	s.setTextInput(false)
	s.keyboardChanged(0)
	if got := s.safeArea(); got != (SafeAreaInsets{Top: 59, Bottom: 34}) {
		t.Errorf("safe area without the keyboard %+v", got)
	}
	if !slices.Equal(n.keyboard, []bool{true, false}) {
		t.Errorf("keyboard calls %v", n.keyboard)
	}
}

func TestIOSStateTextInput(t *testing.T) {
	s, _ := newTestIOS(t)
	s.winID = 2
	s.textInputEvents(ios.InsertText("hi\n"))
	s.textInputEvents([]ios.TextInput{ios.DeleteBackward()})
	evs := drainIOS(s)
	if !sameTypes(evs, EventChar, EventChar, EventKeyDown, EventKeyUp, EventKeyDown, EventKeyUp) {
		t.Fatalf("text: %v", eventTypes(evs))
	}
	if evs[0].Char != 'h' || evs[1].Char != 'i' || evs[2].Key != gpucontext.KeyEnter || evs[4].Key != gpucontext.KeyBackspace || evs[5].WindowID != 2 {
		t.Errorf("text events %+v", evs)
	}
}

func TestIOSStateTouches(t *testing.T) {
	s, _ := newTestIOS(t)
	s.winID = 5
	s.touchInput([]ios.Touch{
		{Handle: 0xa, Phase: ios.PhaseBegan, X: 10, Y: 20},
		{Handle: 0xb, Phase: ios.PhaseBegan, X: 30, Y: 40},
	})
	s.touchInput([]ios.Touch{{Handle: 0xb, Phase: ios.PhaseMoved, X: 31, Y: 41}})
	s.touchInput([]ios.Touch{{Handle: 0xa, Phase: ios.PhaseEnded, X: 10, Y: 20}})
	s.touchInput([]ios.Touch{{Handle: 0xb, Phase: ios.PhaseCancelled}})
	evs := drainIOS(s)
	if !sameTypes(evs, EventPointerDown, EventPointerDown, EventPointerMove, EventPointerUp, EventPointerUp) {
		t.Fatalf("touches: %v", eventTypes(evs))
	}
	if evs[1].Pointer.PointerID != 2 || evs[2].Pointer.X != 31 || evs[4].Pointer.Type != gpucontext.PointerCancel || evs[0].WindowID != 5 {
		t.Errorf("touch events %+v", evs)
	}
}

func TestIOSStateFrameGate(t *testing.T) {
	s, _ := newTestIOS(t)
	s.displayLinkTick() // open gate: no wake-up
	select {
	case <-s.wake:
		t.Fatal("a tick on an open gate woke the loop")
	default:
	}
	s.gate.Presented()
	s.displayLinkTick()
	select {
	case <-s.wake:
	default:
		t.Fatal("the tick after a present did not wake the loop")
	}
	if !s.gate.Ready() {
		t.Error("gate closed after the tick")
	}
}

func TestIOSStateFullscreen(t *testing.T) {
	s, n := newTestIOS(t)
	s.setFullscreen(true)
	s.setFullscreen(true)
	if !s.isFullscreen() {
		t.Error("not fullscreen")
	}
	s.setFullscreen(false)
	if !slices.Equal(n.statusBar, []bool{true, false}) {
		t.Errorf("status bar calls %v", n.statusBar)
	}
}
