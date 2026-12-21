package platform

import (
	"sync"
	"testing"
	"time"

	"github.com/gogpu/gpucontext"
	"github.com/trogonengine/platform/internal/platform/android"
)

// fakeNative stands in for libandroid.so.
type fakeNative struct {
	mu       sync.Mutex
	w, h     int
	density  int32
	night    int32
	finished []uintptr
	errors   []string
}

func (f *fakeNative) windowSize(uintptr) (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.w, f.h
}

func (f *fakeNative) config(uintptr) (int32, int32, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.density, f.night, true
}

func (f *fakeNative) finish(activity uintptr) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finished = append(f.finished, activity)
}

func (f *fakeNative) logError(msg string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errors = append(f.errors, msg)
}

const (
	testActivity = uintptr(0x1000)
	testAssets   = uintptr(0x2000)
	testWindow   = uintptr(0x3000)
)

func newTestAndroid(t *testing.T) (*androidState, *fakeNative) {
	t.Helper()
	n := &fakeNative{w: 1080, h: 2400, density: 420}
	s := newAndroidState(n)
	s.create(testActivity, testAssets)
	return s, n
}

func drain(s *androidState) []Event {
	var out []Event
	for {
		ev := s.pollEvent()
		if ev.Type == EventNone {
			return out
		}
		out = append(out, ev)
	}
}

func eventTypes(evs []Event) []EventType {
	out := make([]EventType, len(evs))
	for i := range evs {
		out[i] = evs[i].Type
	}
	return out
}

func sameTypes(got []Event, want ...EventType) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i].Type != want[i] {
			return false
		}
	}
	return true
}

func TestAndroidStateColdStart(t *testing.T) {
	s, _ := newTestAndroid(t)
	if s.scale() != 420.0/160 {
		t.Fatalf("scale %v from density 420", s.scale())
	}
	s.callback(android.CmdStart, 0)
	s.callback(android.CmdResume, 0)
	s.callback(android.CmdWindowCreated, testWindow)
	s.callback(android.CmdFocusGained, 0)

	evs := drain(s)
	if !sameTypes(evs, EventSurfaceCreated, EventResize, EventFocus) {
		t.Fatalf("events %v", eventTypes(evs))
	}
	r := evs[1]
	if r.PhysicalWidth != 1080 || r.PhysicalHeight != 2400 || r.Width != 411 || r.Height != 914 {
		t.Errorf("resize %+v", r)
	}
	if !evs[2].Focused {
		t.Error("focus event not focused")
	}
}

func TestAndroidStateSurfaceLossWaitsForRelease(t *testing.T) {
	s, _ := newTestAndroid(t)
	s.callback(android.CmdStart, 0)
	s.callback(android.CmdWindowCreated, testWindow)
	s.winID, s.winLive = 7, true
	drain(s)

	done := make(chan struct{})
	go func() {
		s.callback(android.CmdStop, 0)
		s.callback(android.CmdWindowDestroyed, testWindow)
		close(done)
	}()

	// The loop sees the suspension and the loss; the callback blocks until
	// the app released its surface.
	var evs []Event
	deadline := time.Now().Add(2 * time.Second)
	for len(evs) < 2 && time.Now().Before(deadline) {
		s.waitEvents()
		evs = append(evs, drain(s)...)
	}
	if !sameTypes(evs, EventSuspended, EventSurfaceDestroyed) {
		t.Fatalf("events %v", eventTypes(evs))
	}
	if evs[1].WindowID != 7 {
		t.Errorf("surface event for window %d", evs[1].WindowID)
	}
	select {
	case <-done:
		t.Fatal("onNativeWindowDestroyed returned before the surface was released")
	case <-time.After(20 * time.Millisecond):
	}
	s.releaseSurface()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("onNativeWindowDestroyed still blocked after the release")
	}
	if s.ackPending {
		t.Error("acknowledgement still pending")
	}
	// A release with nothing pending is harmless and not remembered.
	s.releaseSurface()
	if len(s.ack) != 0 {
		t.Error("a stray release was queued")
	}
}

func TestAndroidStateSurfaceLossTimesOut(t *testing.T) {
	s, n := newTestAndroid(t)
	s.ackTimeout = 10 * time.Millisecond
	s.callback(android.CmdWindowCreated, testWindow)
	s.winID, s.winLive = 1, true

	s.callback(android.CmdWindowDestroyed, testWindow)
	if len(n.errors) != 1 {
		t.Fatalf("errors logged: %v", n.errors)
	}
	// A late release from the app must not satisfy the next loss early.
	s.releaseSurface()
	s.callback(android.CmdWindowCreated, testWindow)
	done := make(chan struct{})
	go func() { s.callback(android.CmdWindowDestroyed, testWindow); close(done) }()
	<-done
	if len(n.errors) != 2 {
		t.Errorf("second loss returned without waiting: errors %v", n.errors)
	}
}

func TestAndroidStateNoWaitWithoutAppWindow(t *testing.T) {
	s, n := newTestAndroid(t)
	s.ackTimeout = time.Hour
	s.callback(android.CmdWindowCreated, testWindow)
	s.callback(android.CmdWindowDestroyed, testWindow) // before CreateWindow
	s.callback(android.CmdWindowCreated, testWindow)
	s.winID, s.winLive = 1, true
	s.windowGone()
	s.callback(android.CmdWindowDestroyed, testWindow) // after the app closed it
	evs := drain(s)
	if !sameTypes(evs, EventSurfaceCreated, EventResize, EventSurfaceDestroyed,
		EventSurfaceCreated, EventResize, EventSurfaceDestroyed) {
		t.Errorf("events %v", eventTypes(evs))
	}
	if len(n.errors) != 0 {
		t.Errorf("errors %v", n.errors)
	}
	if s.physW != 0 || s.physH != 0 {
		t.Errorf("size without a window %dx%d", s.physW, s.physH)
	}
}

func TestAndroidStateWindowGoneReleasesPendingWait(t *testing.T) {
	s, _ := newTestAndroid(t)
	s.ackTimeout = time.Hour
	s.callback(android.CmdWindowCreated, testWindow)
	s.winID, s.winLive = 1, true
	done := make(chan struct{})
	go func() { s.callback(android.CmdWindowDestroyed, testWindow); close(done) }()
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

func TestAndroidStateRotationAndConfig(t *testing.T) {
	s, n := newTestAndroid(t)
	s.callback(android.CmdWindowCreated, testWindow)
	drain(s)

	n.w, n.h = 2400, 1080
	s.callback(android.CmdWindowResized, testWindow)
	evs := drain(s)
	if !sameTypes(evs, EventResize) || evs[0].Width != 914 || evs[0].Height != 411 {
		t.Fatalf("rotation %+v", evs)
	}

	// Same density, night mode on: no scale event.
	n.night = android.UIModeNightYes
	s.callback(android.CmdConfigChanged, 0)
	if evs := drain(s); len(evs) != 0 {
		t.Errorf("config without a density change sent %v", eventTypes(evs))
	}
	if s.night != android.UIModeNightYes {
		t.Error("night mode not read")
	}

	// Density change: the scale event carries the new logical size.
	n.density = 480
	s.callback(android.CmdConfigChanged, 0)
	evs = drain(s)
	if !sameTypes(evs, EventScaleChanged, EventResize) {
		t.Fatalf("density change %v", eventTypes(evs))
	}
	if evs[0].ScaleFactor != 3 || evs[0].Width != 800 || evs[0].Height != 360 {
		t.Errorf("scale event %+v", evs[0])
	}
}

func TestAndroidStateOtherSignals(t *testing.T) {
	s, _ := newTestAndroid(t)
	s.callback(android.CmdStart, 0)
	s.callback(android.CmdWindowCreated, testWindow)
	s.callback(android.CmdFocusGained, 0)
	drain(s)
	s.content = android.Rect{Top: 100, Right: 1080, Bottom: 2300}
	s.callback(android.CmdContentRectChanged, 0)
	s.callback(android.CmdWindowRedrawNeeded, testWindow)
	s.callback(android.CmdFocusLost, 0)
	s.callback(android.CmdLowMemory, 0)
	s.callback(android.CmdStop, 0)
	s.callback(android.CmdStart, 0)
	evs := drain(s)
	if !sameTypes(evs, EventExpose, EventExpose, EventFocus, EventLowMemory, EventSuspended, EventResumed) {
		t.Errorf("events %v", eventTypes(evs))
	}
}

func TestAndroidStateFinish(t *testing.T) {
	s, n := newTestAndroid(t)
	s.finish()
	s.finish()
	if len(n.finished) != 1 || n.finished[0] != testActivity {
		t.Fatalf("finish calls %v", n.finished)
	}
	go s.callback(android.CmdDestroy, 0)
	s.waitDestroyed(2 * time.Second)
	if s.activity != 0 {
		t.Error("activity kept after onDestroy")
	}
	s.waitDestroyed(time.Hour) // nothing to wait for any more

	// Finishing without an activity only records it.
	s2 := newAndroidState(n)
	s2.finish()
	s2.waitDestroyed(time.Hour)
	if len(n.finished) != 1 {
		t.Errorf("finish without an activity called the NDK")
	}
}

func TestAndroidStateWaitEventsWakes(t *testing.T) {
	s, _ := newTestAndroid(t)
	done := make(chan struct{})
	go func() { s.waitEvents(); close(done) }()
	s.wakeUp()
	s.wakeUp() // a second wake with one pending must not block
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("waitEvents not woken")
	}
	s.push(Event{Type: EventExpose})
	s.waitEvents() // returns at once: an event is queued
}

func TestAndroidStateKeyInput(t *testing.T) {
	s, _ := newTestAndroid(t)
	s.winID = 3
	letter := android.KeyEvent{Action: android.KeyActionDown, KeyCode: android.KeycodeA, MetaState: android.MetaShiftOn}
	if !s.keyInput(letter) {
		t.Error("letter not handled")
	}
	evs := drain(s)
	if !sameTypes(evs, EventKeyDown, EventChar) {
		t.Fatalf("letter events %v", eventTypes(evs))
	}
	if evs[0].WindowID != 3 || evs[0].Key != gpucontext.KeyA || evs[1].Char != 'A' {
		t.Errorf("letter %+v %+v", evs[0], evs[1])
	}
	if evs[0].Payload == nil || evs[0].Payload.LayoutText != "A" {
		t.Errorf("layout text payload %+v", evs[0].Payload)
	}

	s.keyInput(android.KeyEvent{Action: android.KeyActionDown, KeyCode: android.KeycodeBack})
	s.keyInput(android.KeyEvent{Action: android.KeyActionUp, KeyCode: android.KeycodeBack})
	evs = drain(s)
	if !sameTypes(evs, EventKeyDown, EventKeyUp, EventClose) {
		t.Errorf("back events %v", eventTypes(evs))
	}

	if s.keyInput(android.KeyEvent{Action: android.KeyActionDown, KeyCode: android.KeycodeVolumeUp}) {
		t.Error("volume key kept from the system")
	}
}

func TestAndroidStateMotionInput(t *testing.T) {
	s, _ := newTestAndroid(t)
	s.winID = 3
	var tr android.MotionTranslator
	down := &android.MotionEvent{
		Action: android.MotionActionDown, Source: android.SourceTouchscreen,
		Pointers: []android.Pointer{{ID: 0, X: 420, Y: 840, Pressure: 1, ToolType: android.ToolTypeFinger}},
	}
	if !s.motionInput(down, &tr) {
		t.Error("touch not handled")
	}
	evs := drain(s)
	if !sameTypes(evs, EventPointerDown) || evs[0].WindowID != 3 || evs[0].Pointer.X != 160 {
		t.Fatalf("touch events %+v", evs)
	}
	cancel := *down
	cancel.Action = android.MotionActionCancel
	s.motionInput(&cancel, &tr)
	evs = drain(s)
	if !sameTypes(evs, EventPointerUp) || evs[0].Pointer.Type != gpucontext.PointerCancel {
		t.Errorf("cancel %+v", evs)
	}

	wheel := &android.MotionEvent{
		Action: android.MotionActionScroll, Source: android.SourceMouse,
		Pointers: []android.Pointer{{ID: 0, X: 10, Y: 10, ToolType: android.ToolTypeMouse, VScroll: 1}},
	}
	s.motionInput(wheel, &tr)
	evs = drain(s)
	if len(evs) == 0 || evs[len(evs)-1].Type != EventScroll {
		t.Errorf("wheel %v", eventTypes(evs))
	}
}

func TestPointerEventType(t *testing.T) {
	for in, want := range map[gpucontext.PointerEventType]EventType{
		gpucontext.PointerDown:   EventPointerDown,
		gpucontext.PointerUp:     EventPointerUp,
		gpucontext.PointerCancel: EventPointerUp,
		gpucontext.PointerEnter:  EventPointerEnter,
		gpucontext.PointerLeave:  EventPointerLeave,
		gpucontext.PointerMove:   EventPointerMove,
	} {
		if got := pointerEventType(in); got != want {
			t.Errorf("%v → %v, want %v", in, got, want)
		}
	}
}
