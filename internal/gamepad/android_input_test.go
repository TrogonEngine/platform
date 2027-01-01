package gamepad

import (
	"errors"
	"sync"
	"testing"

	"github.com/trogonengine/platform/input"
	"github.com/trogonengine/platform/internal/platform/android"
)

func TestAndroidPadEvents(t *testing.T) {
	var a Android
	key := android.KeyEvent{Source: android.SourceGamepad, KeyCode: 96, Action: android.KeyActionDown}
	if a.Key(0, key) || a.Axes(0, AndroidAxes{}) {
		t.Fatal("handled while disabled")
	}
	wakes := 0
	if err := a.Start(func() { wakes++ }); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.Cancel(3) {
		t.Fatal("cancel created a phantom controller")
	}
	if a.Key(0, android.KeyEvent{KeyCode: android.KeycodeDpadLeft}) {
		t.Fatal("consumed keyboard arrow")
	}
	for range 2 { // the repeat is handled too, without another report
		if !a.Key(0, key) {
			t.Fatal("unhandled A button")
		}
	}
	key.Action = android.KeyActionUp
	a.Key(0, key)
	a.Axes(0, AndroidAxes{X: -1.5, Y: .75, Z: .5, RZ: -.5, Left: .8, Right: -.2, HatY: -1})
	a.Axes(12, AndroidAxes{HatX: 1})
	h := Hub{Pads: new(input.GamepadsState)}
	a.Poll(&h)
	ids := h.Pads.IDs(nil)
	if len(ids) != 2 || wakes != 4 {
		t.Fatal("controllers or wakeups", ids, wakes)
	}
	if len(h.Events) < 3 || h.Events[1].Kind != input.GamepadButtonDown || h.Events[2].Kind != input.GamepadButtonUp {
		t.Fatal("lost tap", h.Events)
	}
	s, _ := h.Pads.State(ids[0])
	if !s.Pressed(ButtonLT) || !s.Pressed(ButtonDPadUp) || s.Pressed(ButtonSouth) || s.Axis(AxisLeftX) != -1 || s.Axis(AxisRightY) != -.5 || s.Axis(input.GamepadAxisRightTrigger) != 0 {
		t.Fatal("mapping", s)
	}
	other, _ := h.Pads.State(ids[1])
	if !other.Pressed(ButtonDPadRight) || other.Pressed(ButtonLT) {
		t.Fatal("controllers mixed", other)
	}
	if !errors.Is(a.Rumble(ids[1], 1, 1, 0), ErrNoRumble) || !errors.Is(a.Rumble(0, 1, 1, 0), ErrNotConnected) {
		t.Fatal("rumble capabilities")
	}
	a.Cancel(0)
	a.Poll(&h)
	s, _ = h.Pads.State(ids[0])
	other, _ = h.Pads.State(ids[1])
	if s.Pressed(ButtonLT) || s.Axis(AxisLeftX) != 0 || !other.Pressed(ButtonDPadRight) {
		t.Fatal("cancel disturbed another player")
	}
	a.Reset()
	a.Axes(0, AndroidAxes{})
	a.Poll(&h)
	fresh := h.Pads.IDs(nil)
	if len(fresh) != 1 || fresh[0] == ids[0] {
		t.Fatal("stale ID", fresh)
	}
}

func TestAndroidPadTriggerAndQueue(t *testing.T) {
	var a Android
	if err := a.Start(nil); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	h := Hub{Pads: new(input.GamepadsState)}
	k := android.KeyEvent{Source: android.SourceGamepad, KeyCode: 104}
	a.Key(4, k)
	a.Axes(4, AndroidAxes{Left: .35})
	k.Action = android.KeyActionUp
	a.Key(4, k)
	a.Axes(4, AndroidAxes{Left: .25})
	a.Poll(&h)
	id, _ := h.Pads.First()
	s, _ := h.Pads.State(id)
	if !s.Pressed(ButtonLT) || s.Axis(input.GamepadAxisLeftTrigger) != .25 {
		t.Fatal(s)
	}
	for i := range 8193 {
		a.Axes(4, AndroidAxes{Left: float32(i % 2)})
	}
	if len(a.queue) > 2048 {
		t.Fatalf("unbounded queue %d", len(a.queue))
	}
	a.Poll(&h)
	s, _ = h.Pads.State(id)
	if s.Pressed(ButtonLT) {
		t.Fatal("dropped release")
	}
}

func TestAndroidPadConcurrentReset(t *testing.T) {
	var a Android
	if err := a.Start(nil); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	h := Hub{Pads: new(input.GamepadsState)}
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 500 {
			a.Axes(0, AndroidAxes{Y: float32(i % 2)})
		}
	})
	wg.Go(func() {
		for range 100 {
			a.Reset()
		}
	})
	for range 500 {
		a.Poll(&h)
	}
	wg.Wait()
	a.Reset()
	a.Poll(&h)
	if _, ok := h.Pads.First(); ok {
		t.Fatal("still connected")
	}
}
