package platform

import (
	"testing"

	"github.com/gogpu/gpucontext"
	"github.com/trogonengine/platform/input"
	"github.com/trogonengine/platform/internal/gamepad"
	"github.com/trogonengine/platform/internal/platform/android"
	"github.com/trogonengine/platform/internal/platform/ios"
)

func TestAndroidCancelOnInterruption(t *testing.T) {
	s, _ := newTestAndroid(t)
	s.callback(android.CmdStart, 0)
	s.callback(android.CmdWindowCreated, testWindow)
	s.callback(android.CmdFocusGained, 0)
	if err := s.pads.Start(nil); err != nil {
		t.Fatal(err)
	}
	defer s.pads.Close()
	h := gamepad.Hub{Pads: new(input.GamepadsState)}
	if !s.controllerAxes(42, gamepad.AndroidAxes{X: 1}) {
		t.Fatal("pad ignored")
	}
	s.pads.Poll(&h)
	f := &android.MotionEvent{Action: android.MotionActionDown, Source: android.SourceTouchscreen, Pointers: []android.Pointer{{ID: 2, X: 420, Y: 840, Pressure: 1, ToolType: android.ToolTypeFinger}}}
	s.motionInput(f)
	f.Action = android.MotionActionMove
	f.Pointers[0].Y = 420
	s.motionInput(f)
	drain(s)
	s.callback(android.CmdFocusLost, 0)
	events := drain(s)
	if !sameTypes(events, EventPointerUp, EventFocus) {
		t.Fatal(eventTypes(events))
	}
	if p := events[0].Pointer; p.Type != gpucontext.PointerCancel || p.PointerID != 3 || p.Pressure != 0 || p.X != 160 || p.Y != 160 || p.Buttons != 0 {
		t.Fatal(p)
	}
	if s.controllerAxes(42, gamepad.AndroidAxes{X: 1}) || s.motionInput(f) {
		t.Fatal("input while paused")
	}
	s.pads.Poll(&h)
	if _, ok := h.Pads.First(); ok {
		t.Fatal("controller remained pressed")
	}
	s.callback(android.CmdFocusGained, 0)
	s.motionInput(f)
	f.Action = android.MotionActionDown
	s.motionInput(f)
	s.inputDetached()
	if got := drain(s); !sameTypes(got, EventFocus, EventPointerDown, EventPointerUp) {
		t.Fatal(eventTypes(got))
	}
}

func TestIOSCancelOnInterruption(t *testing.T) {
	s, _ := newTestIOS(t)
	s.callback(ios.CmdDidBecomeActive)
	s.touchInput([]ios.Touch{{Handle: 3, Type: ios.TouchPencil, Phase: ios.PhaseBegan, X: 30, Y: 10}})
	s.touchInput([]ios.Touch{{Handle: 3, Type: ios.TouchPencil, Phase: ios.PhaseMoved, X: 40, Y: 10}})
	drainIOS(s)
	s.callback(ios.CmdWillResignActive)
	events := drainIOS(s)
	if !sameTypes(events, EventFocus, EventSuspended, EventPointerUp) {
		t.Fatal(eventTypes(events))
	}
	if p := events[2].Pointer; p.Type != gpucontext.PointerCancel || p.PointerType != gpucontext.PointerTypePen || p.X != 40 || p.Y != 10 || p.Pressure != 0 || p.Buttons != 0 {
		t.Fatal(p)
	}
	s.callback(ios.CmdDidBecomeActive)
	s.touchInput([]ios.Touch{{Handle: 3, Type: ios.TouchPencil, Phase: ios.PhaseEnded}})
	if got := drainIOS(s); !sameTypes(got, EventFocus, EventResumed) {
		t.Fatal(eventTypes(got))
	}
}
