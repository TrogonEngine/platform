package gamepad

import (
	"encoding/hex"
	"fmt"

	"github.com/trogonengine/platform/input"
)

// What does not need Windows of the XInput backend, so that it is tested
// everywhere: the structs XInput fills and their translation.

// xinputGamepad is XINPUT_GAMEPAD.
type xinputGamepad struct {
	Buttons                   uint16
	LeftTrigger, RightTrigger uint8
	ThumbLX, ThumbLY          int16
	ThumbRX, ThumbRY          int16
}

// The XINPUT_GAMEPAD_ button bits, by the standard button they are.
var xinputButtons = [...]struct {
	bit    uint16
	button uint8
}{
	{0x1000, ButtonSouth}, {0x2000, ButtonEast}, {0x4000, ButtonWest}, {0x8000, ButtonNorth},
	{0x0100, ButtonLB}, {0x0200, ButtonRB}, {0x0020, ButtonBack}, {0x0010, ButtonStart},
	{0x0040, ButtonLeftStick}, {0x0080, ButtonRightStick},
	{0x0001, ButtonDPadUp}, {0x0002, ButtonDPadDown}, {0x0004, ButtonDPadLeft}, {0x0008, ButtonDPadRight},
	{0x0400, ButtonGuide}, // only XInputGetStateEx reports it
}

// xinputTranslate converts an XInput pad's state. XInput's sticks point up
// for positive Y; the standard layout's point down. held carries the
// trigger buttons' hysteresis.
func xinputTranslate(g xinputGamepad, held *[2]bool) State {
	var s State
	for _, b := range xinputButtons {
		if g.Buttons&b.bit != 0 {
			s.Buttons |= 1 << b.button
		}
	}
	stick := func(v int16) float32 { return unit(float32(v) / 32767) }
	s.Axes[input.GamepadAxisLeftX] = stick(g.ThumbLX)
	s.Axes[input.GamepadAxisLeftY] = -stick(g.ThumbLY)
	s.Axes[input.GamepadAxisRightX] = stick(g.ThumbRX)
	s.Axes[input.GamepadAxisRightY] = -stick(g.ThumbRY)
	s.Axes[input.GamepadAxisLeftTrigger] = float32(g.LeftTrigger) / 255
	s.Axes[input.GamepadAxisRightTrigger] = float32(g.RightTrigger) / 255
	triggerButtons(&s, held)
	return s
}

// xinputInfo describes the pad in an XInput user slot. Its GUID is SDL's
// for XInput pads: "xinput" and the device subtype.
func xinputInfo(user int, subType uint8) input.GamepadInfo {
	var g [16]byte
	copy(g[:], "xinput")
	g[6] = subType
	return input.GamepadInfo{
		Name:   fmt.Sprintf("XInput Controller #%d", user+1),
		GUID:   hex.EncodeToString(g[:]),
		Family: input.GamepadFamilyXbox, Mapped: true, Rumble: true,
	}
}
