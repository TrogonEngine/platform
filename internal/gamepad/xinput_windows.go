//go:build windows

package gamepad

import (
	"log/slog"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/trogonengine/platform/input"
)

// XInput 1.4 ships with Windows 8 and later; 9.1.0 with every Windows since
// Vista. Both export the three functions used here.
var (
	xinput14  = windows.NewLazySystemDLL("xinput1_4.dll")
	xinput910 = windows.NewLazySystemDLL("xinput9_1_0.dll")

	xinput14GetState        = xinput14.NewProc("XInputGetState")
	xinput14SetState        = xinput14.NewProc("XInputSetState")
	xinput14GetCapabilities = xinput14.NewProc("XInputGetCapabilities")

	xinput910GetState        = xinput910.NewProc("XInputGetState")
	xinput910SetState        = xinput910.NewProc("XInputSetState")
	xinput910GetCapabilities = xinput910.NewProc("XInputGetCapabilities")
)

const (
	xinputUsers             = 4
	errorDeviceNotConnected = 1167
	xinputFlagGamepad       = 1
	// probeEvery is how often an empty user slot is asked for a pad. Asking
	// an empty slot is slow (it can take a millisecond), so a poll asks at
	// most one.
	probeEvery = time.Second
)

// xinputState is XINPUT_STATE.
type xinputState struct {
	PacketNumber uint32
	Gamepad      xinputGamepad
}

// xinputVibration is XINPUT_VIBRATION.
type xinputVibration struct {
	LeftMotorSpeed, RightMotorSpeed uint16
}

// xinputCapabilities is XINPUT_CAPABILITIES.
type xinputCapabilities struct {
	Type, SubType uint8
	Flags         uint16
	Gamepad       xinputGamepad
	Vibration     xinputVibration
}

// xinputUser is one of XInput's four user slots.
type xinputUser struct {
	id        input.GamepadID // 0 while empty
	packet    uint32
	triggers  [2]bool
	nextProbe time.Time
	stopAt    time.Time // when a timed rumble ends; zero for none
}

// xinput reads Xbox-style pads through XInput. It is sampled: Poll asks
// every connected slot, and at most one empty one.
type xinput struct {
	log   *slog.Logger
	v14   bool // which DLL; set by Start
	ok    bool
	users [xinputUsers]xinputUser
	probe int // the next empty slot to ask
}

func newSystemBackend(cfg Config) Backend { return &xinput{log: cfg.Logger} }

// Start implements [Backend].
func (x *xinput) Start(func()) error {
	switch {
	case xinput14.Load() == nil && xinput14GetState.Find() == nil:
		x.v14, x.ok = true, true
	case xinput910.Load() == nil && xinput910GetState.Find() == nil:
		x.ok = true
	default:
		x.log.Info("gamepad: XInput is not available; no pads")
	}
	return nil
}

func (x *xinput) getState(user int, s *xinputState) uintptr {
	if x.v14 {
		r, _, _ := xinput14GetState.Call(uintptr(user), uintptr(unsafe.Pointer(s))) //nolint:gosec // G103: the struct XInput fills, kept alive by the call
		return r
	}
	r, _, _ := xinput910GetState.Call(uintptr(user), uintptr(unsafe.Pointer(s))) //nolint:gosec // G103: the struct XInput fills, kept alive by the call
	return r
}

func (x *xinput) setState(user int, v *xinputVibration) uintptr {
	if x.v14 {
		r, _, _ := xinput14SetState.Call(uintptr(user), uintptr(unsafe.Pointer(v))) //nolint:gosec // G103: the struct XInput fills, kept alive by the call
		return r
	}
	r, _, _ := xinput910SetState.Call(uintptr(user), uintptr(unsafe.Pointer(v))) //nolint:gosec // G103: the struct XInput fills, kept alive by the call
	return r
}

func (x *xinput) subType(user int) uint8 {
	var c xinputCapabilities
	var r uintptr
	if x.v14 {
		r, _, _ = xinput14GetCapabilities.Call(uintptr(user), xinputFlagGamepad, uintptr(unsafe.Pointer(&c))) //nolint:gosec // G103: the struct XInput fills, kept alive by the call
	} else {
		r, _, _ = xinput910GetCapabilities.Call(uintptr(user), xinputFlagGamepad, uintptr(unsafe.Pointer(&c))) //nolint:gosec // G103: the struct XInput fills, kept alive by the call
	}
	if r != 0 {
		return 0
	}
	return c.SubType
}

// Poll implements [Backend].
func (x *xinput) Poll(sink Sink) {
	if !x.ok {
		return
	}
	now := time.Now()
	probed := false
	for i := range x.users {
		u := &x.users[i]
		if u.id == 0 {
			// Ask the empty slots in turn, one per poll.
			if probed || i != x.probe || now.Before(u.nextProbe) {
				continue
			}
			probed = true
			u.nextProbe = now.Add(probeEvery)
		}
		var s xinputState
		switch r := x.getState(i, &s); {
		case r == 0 && u.id == 0:
			u.id = newID()
			u.packet = s.PacketNumber
			u.triggers = [2]bool{}
			sink.Connected(u.id, xinputInfo(i, x.subType(i)))
			sink.State(u.id, xinputTranslate(s.Gamepad, &u.triggers), now)
			x.log.Info("gamepad: connected", "xinput user", i)
		case r == 0:
			if s.PacketNumber != u.packet {
				u.packet = s.PacketNumber
				sink.State(u.id, xinputTranslate(s.Gamepad, &u.triggers), now)
			}
			if !u.stopAt.IsZero() && now.After(u.stopAt) {
				u.stopAt = time.Time{}
				x.setState(i, &xinputVibration{})
			}
		case u.id != 0:
			// errorDeviceNotConnected, or any other failure: gone.
			sink.Disconnected(u.id)
			x.log.Info("gamepad: disconnected", "xinput user", i)
			*u = xinputUser{nextProbe: now.Add(probeEvery)}
		}
	}
	if probed || x.users[x.probe].id != 0 {
		x.probe = (x.probe + 1) % xinputUsers
	}
}

// Rumble implements [Backend]. XInput has no duration: Poll stops the
// motors once d has passed.
func (x *xinput) Rumble(id input.GamepadID, low, high float32, d time.Duration) error {
	for i := range x.users {
		u := &x.users[i]
		if u.id != id || id == 0 {
			continue
		}
		v := xinputVibration{LeftMotorSpeed: motor(low), RightMotorSpeed: motor(high)}
		if d <= 0 {
			v = xinputVibration{}
		}
		if r := x.setState(i, &v); r != 0 {
			return windows.Errno(r)
		}
		u.stopAt = time.Time{}
		if v != (xinputVibration{}) {
			u.stopAt = time.Now().Add(d)
		}
		return nil
	}
	return ErrNotConnected
}

// Close implements [Backend]: the motors stop.
func (x *xinput) Close() {
	for i := range x.users {
		if x.users[i].id != 0 && !x.users[i].stopAt.IsZero() {
			x.setState(i, &xinputVibration{})
		}
	}
}
