package gogpu

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/trogonengine/platform/input"
	"github.com/trogonengine/platform/internal/gamepad"
)

// fakeGamepads is a gamepad backend whose Poll runs what the test queues.
type fakeGamepads struct {
	wake    func()
	queue   []func(gamepad.Sink)
	polls   int
	closed  bool
	rumbles []string
}

func (f *fakeGamepads) Start(wake func()) error { f.wake = wake; return nil }

func (f *fakeGamepads) Poll(s gamepad.Sink) {
	f.polls++
	for _, step := range f.queue {
		step(s)
	}
	f.queue = f.queue[:0]
}

func (f *fakeGamepads) Rumble(id input.GamepadID, low, high float32, d time.Duration) error {
	if id != 1 {
		return gamepad.ErrNotConnected
	}
	f.rumbles = append(f.rumbles, fmt.Sprint(low, high, d))
	return nil
}

func (f *fakeGamepads) Close() { f.closed = true }

func newGamepadApp(t *testing.T) (*App, *fakeGamepads, *int) {
	t.Helper()
	app := &App{
		config:      DefaultConfig().WithGamepads(true),
		manager:     &queuedManager{},
		renderLoop:  &mockRenderLoop{},
		invalidator: newInvalidator(func() {}),
	}
	wakes := new(int)
	app.wakeupFn.Store(func() { *wakes++ })
	f := &fakeGamepads{}
	app.startGamepadBackend(f)
	if app.gamepads == nil {
		t.Fatal("not started")
	}
	return app, f, wakes
}

func drain(app *App) []input.GamepadEvent {
	var out []input.GamepadEvent
	for ev, ok := app.PollGamepadEvent(); ok; ev, ok = app.PollGamepadEvent() {
		out = append(out, ev)
	}
	return out
}

func kinds(evs []input.GamepadEvent) string {
	var s string
	for _, e := range evs {
		s += fmt.Sprintf("%s/%d/%d ", e.Kind, e.Button, e.Axis)
	}
	return s
}

// TestGamepadFrame: the pad's events are read with the window's events,
// reach OnGamepad once and PollGamepadEvent until the next frame, and the
// polled state sees a tap that came and went within the frame.
func TestGamepadFrame(t *testing.T) {
	app, f, wakes := newGamepadApp(t)
	var seen []input.GamepadEvent
	app.OnGamepad(func(e input.GamepadEvent) { seen = append(seen, e) })

	f.wake()
	if *wakes != 1 {
		t.Errorf("the backend's wake did not reach the platform: %d", *wakes)
	}
	at := time.Now()
	f.queue = append(f.queue, func(s gamepad.Sink) {
		s.Connected(1, input.GamepadInfo{Name: "pad", Rumble: true})
		s.State(1, gamepad.State{Buttons: 1 << input.GamepadButtonSouth}, at)
		s.State(1, gamepad.State{Axes: [6]float32{.5}}, at)
	})
	app.beginInputFrame()
	app.processEventsMultiThread()
	want := "GamepadConnected/0/0 GamepadButtonDown/0/0 GamepadButtonUp/0/0 GamepadAxisMotion/0/0 "
	if got := kinds(seen); got != want {
		t.Errorf("OnGamepad saw %q, want %q", got, want)
	}
	// A second pump in the same frame (the frame gate) adds, and OnGamepad
	// sees only the new events.
	f.queue = append(f.queue, func(s gamepad.Sink) {
		s.State(1, gamepad.State{Buttons: 1 << input.GamepadButtonStart, Axes: [6]float32{.5}}, at)
	})
	app.processEventsMultiThread()
	if len(seen) != 5 || seen[4].Kind != input.GamepadButtonDown || seen[4].Button != input.GamepadButtonStart {
		t.Errorf("OnGamepad saw %q", kinds(seen))
	}
	if got := kinds(drain(app)); got != kinds(seen) {
		t.Errorf("PollGamepadEvent gave %q", got)
	}
	s, ok := app.Gamepads().State(1)
	if !ok || !s.JustPressed(input.GamepadButtonSouth) || !s.JustReleased(input.GamepadButtonSouth) || !s.Pressed(input.GamepadButtonStart) {
		t.Errorf("state %+v", s)
	}

	app.beginInputFrame()
	if evs := drain(app); len(evs) != 0 {
		t.Errorf("events survived the frame: %q", kinds(evs))
	}
	s, _ = app.Gamepads().State(1)
	if s.JustPressed(input.GamepadButtonSouth) || !s.Pressed(input.GamepadButtonStart) {
		t.Errorf("edges survived the frame: %+v", s)
	}

	if err := app.SetGamepadRumble(1, 1, .5, time.Second); err != nil || len(f.rumbles) != 1 {
		t.Errorf("rumble: %v %v", err, f.rumbles)
	}
	if err := app.SetGamepadRumble(2, 1, .5, time.Second); !errors.Is(err, ErrGamepadNotConnected) {
		t.Errorf("rumble of no pad: %v", err)
	}

	app.stopGamepads()
	if !f.closed || app.Gamepads().Count() != 0 {
		t.Error("stop left the backend open or a pad connected")
	}
	if err := app.SetGamepadRumble(1, 1, 1, time.Second); !errors.Is(err, ErrGamepadsDisabled) {
		t.Errorf("rumble after stop: %v", err)
	}
}

// TestGamepadPollAllocatesNothing: a frame with pad input allocates nothing
// once the queue has grown.
func TestGamepadPollAllocatesNothing(t *testing.T) {
	app, f, _ := newGamepadApp(t)
	app.OnGamepad(func(input.GamepadEvent) {})
	f.queue = append(f.queue, func(s gamepad.Sink) { s.Connected(1, input.GamepadInfo{}) })
	var st gamepad.State
	step := func(s gamepad.Sink) {
		st.Buttons ^= 1
		st.Axes[0] += .01
		s.State(1, st, time.Time{})
	}
	frame := func() {
		app.beginGamepadFrame()
		f.queue = append(f.queue, step)
		app.pollGamepads()
		for {
			if _, ok := app.PollGamepadEvent(); !ok {
				break
			}
		}
	}
	frame()
	if n := testing.AllocsPerRun(100, frame); n != 0 {
		t.Errorf("%v allocations per frame", n)
	}
}

func TestGamepadsDisabled(t *testing.T) {
	app := NewApp(DefaultConfig())
	app.startGamepads()
	if app.gamepads != nil {
		t.Fatal("started without Config.Gamepads")
	}
	app.pollGamepads()
	app.beginGamepadFrame()
	app.stopGamepads()
	if _, ok := app.PollGamepadEvent(); ok {
		t.Error("an event")
	}
	if err := app.SetGamepadRumble(1, 1, 1, time.Second); !errors.Is(err, ErrGamepadsDisabled) {
		t.Error(err)
	}
	if app.Gamepads() != app.Input().Gamepads() || !DefaultConfig().WithGamepads(true).Gamepads {
		t.Error("accessors")
	}
}

func TestAddGamepadMappings(t *testing.T) {
	app := NewApp(DefaultConfig())
	base := gamepad.BuiltinMappings().Len()
	err := app.AddGamepadMappings("03000000341200000500000000010000,Pad,a:b0,platform:Linux,\nnot a line\n" +
		"03000000341200000600000000010000,Mac pad,a:b0,platform:Mac OS X,\n")
	if err == nil || app.gamepadMappings.Len() != base+1 {
		t.Errorf("%v, %d mappings", err, app.gamepadMappings.Len())
	}
}

type nativePadManager struct {
	queuedManager
	pad gamepad.Android
}

func (m *nativePadManager) GamepadBackend() gamepad.Backend { return &m.pad }

func TestGamepadNativeProvider(t *testing.T) {
	m := new(nativePadManager)
	app := &App{config: DefaultConfig().WithGamepads(true), manager: m}
	app.startGamepads()
	defer app.stopGamepads()
	if !m.pad.Axes(1, gamepad.AndroidAxes{X: .25}) {
		t.Fatal("provider not started")
	}
	app.pollGamepads()
	id, ok := app.Gamepads().First()
	if !ok {
		t.Fatal("no pad in input state")
	}
	s, _ := app.Gamepads().State(id)
	if s.Axis(input.GamepadAxisLeftX) != .25 {
		t.Fatal("missing stick", s)
	}
}
