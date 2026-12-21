package gamepad

import (
	"fmt"
	"testing"
	"time"

	"github.com/trogonengine/platform/input"
)

// TestStandardCodes: the package's codes are the input package's.
func TestStandardCodes(t *testing.T) {
	for code, b := range map[int]input.GamepadButton{
		ButtonSouth: input.GamepadButtonSouth, ButtonEast: input.GamepadButtonEast, ButtonWest: input.GamepadButtonWest,
		ButtonNorth: input.GamepadButtonNorth, ButtonLB: input.GamepadButtonLeftShoulder, ButtonRB: input.GamepadButtonRightShoulder,
		ButtonLT: input.GamepadButtonLeftTrigger, ButtonRT: input.GamepadButtonRightTrigger, ButtonBack: input.GamepadButtonBack,
		ButtonStart: input.GamepadButtonStart, ButtonLeftStick: input.GamepadButtonLeftStick, ButtonRightStick: input.GamepadButtonRightStick,
		ButtonDPadUp: input.GamepadButtonDPadUp, ButtonDPadDown: input.GamepadButtonDPadDown, ButtonDPadLeft: input.GamepadButtonDPadLeft,
		ButtonDPadRight: input.GamepadButtonDPadRight, ButtonGuide: input.GamepadButtonGuide, standardButtons: input.GamepadButtonCount,
	} {
		if code != int(b) {
			t.Errorf("button %d is %d in package input", code, b)
		}
	}
	for code, a := range map[int]input.GamepadAxis{AxisLeftX: input.GamepadAxisLeftX, AxisLeftY: input.GamepadAxisLeftY, AxisRightX: input.GamepadAxisRightX, AxisRightY: input.GamepadAxisRightY} {
		if code != int(a) {
			t.Errorf("axis %d is %d in package input", code, a)
		}
	}
}

func TestMotor(t *testing.T) {
	nan := float32(0)
	nan /= nan
	for v, want := range map[float32]uint16{0: 0, -1: 0, nan: 0, .5: 32768, 1: 65535, 2: 65535} {
		if got := motor(v); got != want {
			t.Errorf("motor(%v) = %d, want %d", v, got, want)
		}
	}
}

func TestTriggerHysteresis(t *testing.T) {
	var held [2]bool
	for i, tc := range []struct {
		v    float32
		down bool
	}{{.29, false}, {.30, true}, {.21, true}, {.20, false}, {.25, false}, {1, true}, {0, false}} {
		var s State
		s.Axes[input.GamepadAxisRightTrigger] = tc.v
		triggerButtons(&s, &held)
		if down := s.Buttons&(1<<ButtonRT) != 0; down != tc.down || s.Buttons&(1<<ButtonLT) != 0 {
			t.Errorf("step %d, %v: buttons %b", i, tc.v, s.Buttons)
		}
	}
}

func events(h *Hub) string {
	var out string
	for _, e := range h.Events {
		switch e.Kind {
		case input.GamepadButtonDown, input.GamepadButtonUp:
			out += fmt.Sprintf("%s %d %d; ", e.Kind, e.ID, e.Button)
		case input.GamepadAxisMotion:
			out += fmt.Sprintf("%s %d %d %v; ", e.Kind, e.ID, e.Axis, e.Value)
		default:
			out += fmt.Sprintf("%s %d; ", e.Kind, e.ID)
		}
	}
	h.Events = h.Events[:0]
	return out
}

// TestHub: the hub turns states into the input state and events: buttons
// in order, a tap between two frames both ways, axes once per flush, and
// the buttons still down released at a disconnect.
func TestHub(t *testing.T) {
	pads := &input.GamepadsState{}
	h := &Hub{Pads: pads}
	at := time.Now()
	h.Connected(7, input.GamepadInfo{Name: "pad"})
	h.Connected(7, input.GamepadInfo{Name: "again"}) // ignored
	if got := events(h); got != "GamepadConnected 7; " {
		t.Errorf("connect: %q", got)
	}
	h.State(7, State{Buttons: 1<<ButtonSouth | 1<<ButtonStart}, at)
	h.State(7, State{Buttons: 1 << ButtonStart}, at)
	h.State(7, State{Buttons: 1 << ButtonStart, Axes: [6]float32{.25}}, at)
	h.State(7, State{Buttons: 1 << ButtonStart, Axes: [6]float32{.5, -1}}, at.Add(time.Millisecond))
	h.State(9, State{Buttons: 1}, at) // not connected
	h.Flush()
	if got, want := events(h), "GamepadButtonDown 7 0; GamepadButtonDown 7 9; GamepadButtonUp 7 0; GamepadAxisMotion 7 0 0.5; GamepadAxisMotion 7 1 -1; "; got != want {
		t.Errorf("events %q\nwant   %q", got, want)
	}
	s, ok := pads.State(7)
	if !ok || !s.JustPressed(input.GamepadButtonSouth) || s.Pressed(input.GamepadButtonSouth) || !s.JustReleased(input.GamepadButtonSouth) ||
		!s.Pressed(input.GamepadButtonStart) || s.Axis(input.GamepadAxisLeftX) != .5 || s.Axis(input.GamepadAxisLeftY) != -1 {
		t.Errorf("state %+v", s)
	}
	h.Flush()
	if got := events(h); got != "" {
		t.Errorf("a flush without motion: %q", got)
	}
	h.Disconnected(7)
	if got, want := events(h), "GamepadButtonUp 7 9; GamepadDisconnected 7; "; got != want {
		t.Errorf("disconnect: %q", got)
	}
	if _, ok := pads.State(7); ok || pads.Count() != 0 {
		t.Error("a disconnected pad is still there")
	}
}

// TestHubFull: a pad past input.MaxGamepads is ignored, then taken once a
// slot frees.
func TestHubFull(t *testing.T) {
	h := &Hub{Pads: &input.GamepadsState{}}
	for id := range input.GamepadID(input.MaxGamepads + 1) {
		h.Connected(id+1, input.GamepadInfo{})
	}
	extra := input.GamepadID(input.MaxGamepads + 1)
	h.State(extra, State{Buttons: 1}, time.Now())
	if h.Pads.Count() != input.MaxGamepads || len(h.Events) != input.MaxGamepads {
		t.Fatalf("%d pads, %d events", h.Pads.Count(), len(h.Events))
	}
	h.Disconnected(3)
	h.Connected(extra+1, input.GamepadInfo{})
	if _, ok := h.Pads.State(extra + 1); !ok {
		t.Error("a freed slot was not taken")
	}
}

func TestHubAllocatesNothing(t *testing.T) {
	h := &Hub{Pads: &input.GamepadsState{}}
	h.Connected(1, input.GamepadInfo{})
	var s State
	step := func() {
		s.Buttons ^= 1<<ButtonSouth | 1<<ButtonGuide
		s.Axes[0] += .01
		h.State(1, s, time.Time{})
		h.Flush()
		h.Events = h.Events[:0]
	}
	step()
	if n := testing.AllocsPerRun(100, step); n != 0 {
		t.Errorf("%v allocations", n)
	}
}
