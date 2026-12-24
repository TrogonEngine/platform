// Package gamepad finds the system's gamepads and reads them in the W3C
// Standard Gamepad layout, for the platform's input state.
//
// A [Backend] finds pads and reads them; the app calls its Poll once a frame
// on the thread that handles the window's events, and Poll reports what
// changed to a [Sink], normally a [Hub], which keeps input.GamepadsState and
// the event queue. Backends:
//
//   - Linux: evdev without cgo. It classifies every input device from the
//     capability bits sysfs publishes, opens only the ones that are pads and
//     follows hot-plug through inotify. It never opens a keyboard or a
//     mouse. Pads are mapped to the standard layout by a mapping database in
//     SDL's format, or by the kernel's documented gamepad layout.
//   - Windows: XInput (xinput1_4.dll, or xinput9_1_0.dll).
//   - Browser: the Gamepad API's standard mapping.
//   - Elsewhere (macOS for now): no pads.
//
// Buttons and axes are numbered as in input.GamepadButton and
// input.GamepadAxis, by position: button 0 is the bottom face button on
// every pad, whatever is printed on it.
package gamepad

import (
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/trogonengine/platform/input"
)

// Button codes of the standard layout, as the mapping database numbers them.
// They equal the input.GamepadButton constants (a test checks it).
const (
	ButtonSouth      = 0
	ButtonEast       = 1
	ButtonWest       = 2
	ButtonNorth      = 3
	ButtonLB         = 4
	ButtonRB         = 5
	ButtonLT         = 6
	ButtonRT         = 7
	ButtonBack       = 8
	ButtonStart      = 9
	ButtonLeftStick  = 10
	ButtonRightStick = 11
	ButtonDPadUp     = 12
	ButtonDPadDown   = 13
	ButtonDPadLeft   = 14
	ButtonDPadRight  = 15
	ButtonGuide      = 16
	standardButtons  = 17
)

// Stick axis codes; the triggers follow them in State.Axes.
const (
	AxisLeftX  = 0
	AxisLeftY  = 1
	AxisRightX = 2
	AxisRightY = 3
)

// Family is whose symbols a pad's buttons carry.
type Family = input.GamepadFamily

// The families.
const (
	Xbox        = input.GamepadFamilyXbox
	PlayStation = input.GamepadFamilyPlayStation
	Switch      = input.GamepadFamilySwitch
)

// State is a pad's state in the standard layout: the buttons that are down,
// one bit per input.GamepadButton, and the axes in input.GamepadAxis order,
// without a dead zone.
type State struct {
	Buttons uint32
	Axes    [input.GamepadAxisCount]float32
}

// Sink receives what a [Backend] reports. Its methods are called from the
// goroutine that calls Poll.
type Sink interface {
	// Connected reports a pad that can be read now; it is at rest until the
	// first State.
	Connected(id input.GamepadID, info input.GamepadInfo)
	// Disconnected reports a pad that is gone, or no longer read.
	Disconnected(id input.GamepadID)
	// State reports a pad's state after a change; at is when it was read.
	State(id input.GamepadID, s State, at time.Time)
}

// Backend finds pads and reads them.
type Backend interface {
	// Start starts looking for pads. wake is called, from any goroutine,
	// when Poll has something to report, so an app that waits for events
	// wakes up; backends that must be sampled never call it. A system with
	// no pads to find is not an error.
	Start(wake func()) error
	// Poll reports to sink what changed since the last call. It runs on the
	// thread that handles the window's events, once per frame. It allocates
	// nothing in the steady state, apart from the browser's, which pays for
	// one call into JavaScript per poll while a pad is known.
	Poll(sink Sink)
	// Rumble sets a pad's two motors, low frequency (the strong, left one)
	// and high frequency, from 0 to 1, for d; zeroes or d of 0 stop them.
	// It returns ErrNoRumble for a pad that cannot rumble.
	Rumble(id input.GamepadID, low, high float32, d time.Duration) error
	// Close stops reading and releases the devices.
	Close()
}

// Errors of Rumble.
var (
	ErrNoRumble     = errors.New("gamepad: this pad cannot rumble")
	ErrNotConnected = errors.New("gamepad: no such pad")
)

// Config configures a backend.
type Config struct {
	Logger *slog.Logger // nil discards
	// Mappings are the mappings evdev pads are read with; nil is the
	// built-in ones.
	Mappings *Mappings
}

// New returns the system's backend.
func New(cfg Config) Backend {
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.Mappings == nil {
		cfg.Mappings = BuiltinMappings()
	}
	return newSystemBackend(cfg)
}

// lastID is the last pad ID given out; IDs are never reused.
var lastID atomic.Uint32

func newID() input.GamepadID { return input.GamepadID(lastID.Add(1)) }

// unit clamps v to -1 to 1, NaN to 0.
func unit(v float32) float32 {
	if v != v {
		return 0
	}
	return min(max(v, -1), 1)
}

// triggerButtons sets the trigger buttons of s from its trigger axes, with
// hysteresis: held[i] says whether trigger i was down.
func triggerButtons(s *State, held *[2]bool) {
	for i := range held {
		v := s.Axes[input.GamepadAxisLeftTrigger+input.GamepadAxis(i)]
		held[i] = v >= input.GamepadTriggerPress || held[i] && v > input.GamepadTriggerRelease
		if held[i] {
			s.Buttons |= 1 << (ButtonLT + i)
		} else {
			s.Buttons &^= 1 << (ButtonLT + i)
		}
	}
}

// motor converts 0 to 1 to a motor's magnitude.
func motor(v float32) uint16 {
	if v != v || v <= 0 {
		return 0
	}
	return uint16(min(v, 1)*0xffff + .5)
}
