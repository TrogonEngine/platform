package gogpu

import (
	"errors"
	"time"

	"github.com/trogonengine/platform/input"
	"github.com/trogonengine/platform/internal/gamepad"
)

// ErrGamepadsDisabled is returned for a gamepad request to an app without
// Config.Gamepads, or one that is not running.
var ErrGamepadsDisabled = errors.New("gogpu: gamepads are not enabled")

// Errors of SetGamepadRumble.
var (
	ErrGamepadNoRumble     = gamepad.ErrNoRumble
	ErrGamepadNotConnected = gamepad.ErrNotConnected
)

// gamepads is the App's gamepad support. The backend is polled on the main
// thread with the window's events, and the hub turns what it reports into
// the input state and the event queue.
type gamepads struct {
	backend   gamepad.Backend
	hub       gamepad.Hub
	read      int // events PollGamepadEvent has returned this frame
	delivered int // events OnGamepad has seen this frame
}

// Gamepads returns the state of the connected gamepads, for polling:
//
//	pads := app.Gamepads()
//	if id, ok := pads.First(); ok {
//		s, _ := pads.State(id)
//		x, y := s.LeftStick(input.DefaultGamepadDeadzone)
//		jump := s.JustPressed(input.GamepadButtonSouth)
//	}
//
// It is the same as app.Input().Gamepads(). Pads are found only with
// Config.Gamepads.
func (a *App) Gamepads() *input.GamepadsState {
	return a.Input().Gamepads()
}

// OnGamepad registers a callback for gamepad events: connects, disconnects,
// button presses and releases, and axis motion. It runs on the main thread
// while the frame's events are processed, before OnUpdate.
func (a *App) OnGamepad(fn func(input.GamepadEvent)) *App {
	a.onGamepad = fn
	return a
}

// PollGamepadEvent returns the next gamepad event of this frame, SDL-style:
//
//	for ev, ok := app.PollGamepadEvent(); ok; ev, ok = app.PollGamepadEvent() {
//		...
//	}
//
// Events are kept from the start of one frame to the start of the next, as
// PollInputEvent's are. It allocates nothing.
func (a *App) PollGamepadEvent() (input.GamepadEvent, bool) {
	g := a.gamepads
	if g == nil || g.read >= len(g.hub.Events) {
		return input.GamepadEvent{}, false
	}
	g.read++
	return g.hub.Events[g.read-1], true
}

// AddGamepadMappings adds mapping lines in the format of SDL's
// gamecontrollerdb.txt (such as the value of SDL_GAMECONTROLLERCONFIG),
// which win over the built-in ones. Lines for other platforms are skipped.
// They apply to the Linux pads that connect afterwards; call it before Run
// to cover every pad. Bad lines are reported in the error, and the good
// ones are kept.
func (a *App) AddGamepadMappings(lines string) error {
	if a.gamepadMappings == nil {
		a.gamepadMappings = gamepad.BuiltinMappings()
	}
	return a.gamepadMappings.Add([]byte(lines))
}

// SetGamepadRumble runs a pad's two motors for d: low is the low-frequency
// (strong) motor, high the high-frequency (weak) one, each from 0 to 1.
// Zeroes or a d of 0 stop them. GamepadInfo.Rumble says whether a pad can;
// one that cannot returns ErrGamepadNoRumble. Call it from the main thread,
// as from OnUpdate.
func (a *App) SetGamepadRumble(id input.GamepadID, low, high float32, d time.Duration) error {
	if a.gamepads == nil {
		return ErrGamepadsDisabled
	}
	return a.gamepads.backend.Rumble(id, low, high, d)
}

// startGamepads starts reading pads if the config asks for it.
func (a *App) startGamepads() {
	if !a.config.Gamepads || a.gamepads != nil {
		return
	}
	// NativeActivity receives gamepad events on the same queue as
	// touch and keyboard input. Use its backend instead of Linux evdev.
	if m, ok := a.manager.(interface{ GamepadBackend() gamepad.Backend }); ok {
		a.startGamepadBackend(m.GamepadBackend())
		return
	}
	if a.gamepadMappings == nil {
		a.gamepadMappings = gamepad.BuiltinMappings()
	}
	backend := gamepad.New(gamepad.Config{Logger: slogger(), Mappings: a.gamepadMappings})
	a.startGamepadBackend(backend)
}

// startGamepadBackend starts reading pads from backend.
func (a *App) startGamepadBackend(backend gamepad.Backend) {
	g := &gamepads{backend: backend}
	g.hub.Pads = a.Input().Gamepads()
	wake := func() {
		if v := a.wakeupFn.Load(); v != nil {
			if f, ok := v.(func()); ok && f != nil {
				f()
			}
		}
	}
	if err := backend.Start(wake); err != nil {
		slogger().Warn("gogpu: gamepads unavailable", "err", err)
		return
	}
	a.gamepads = g
}

// pollGamepads applies what the backend read since the last poll, and runs
// OnGamepad for the new events. It runs on the main thread with the
// window's events.
func (a *App) pollGamepads() {
	g := a.gamepads
	if g == nil {
		return
	}
	g.backend.Poll(&g.hub)
	g.hub.Flush()
	if a.onGamepad != nil {
		for g.delivered < len(g.hub.Events) {
			g.delivered++
			a.onGamepad(g.hub.Events[g.delivered-1])
		}
	}
	g.delivered = len(g.hub.Events)
}

// beginGamepadFrame empties the gamepad event queue at the start of a frame.
func (a *App) beginGamepadFrame() {
	if g := a.gamepads; g != nil {
		clear(g.hub.Events)
		g.hub.Events = g.hub.Events[:0]
		g.read, g.delivered = 0, 0
	}
}

// stopGamepads stops reading pads and forgets them.
func (a *App) stopGamepads() {
	g := a.gamepads
	if g == nil {
		return
	}
	a.gamepads = nil
	g.backend.Close()
	for _, id := range g.hub.Pads.IDs(nil) {
		g.hub.Pads.Disconnect(id)
	}
}
