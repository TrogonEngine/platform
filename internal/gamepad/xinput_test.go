package gamepad

import (
	"testing"

	"github.com/trogonengine/platform/input"
)

// TestXInputTranslate: every XInput button lands on its standard button,
// the sticks' Y turns to point down, and the triggers keep their thresholds.
func TestXInputTranslate(t *testing.T) {
	var held [2]bool
	bits := map[uint16]uint8{
		0x1000: ButtonSouth, 0x2000: ButtonEast, 0x4000: ButtonWest, 0x8000: ButtonNorth,
		0x0100: ButtonLB, 0x0200: ButtonRB, 0x0020: ButtonBack, 0x0010: ButtonStart,
		0x0040: ButtonLeftStick, 0x0080: ButtonRightStick, 0x0400: ButtonGuide,
		0x0001: ButtonDPadUp, 0x0002: ButtonDPadDown, 0x0004: ButtonDPadLeft, 0x0008: ButtonDPadRight,
	}
	for bit, want := range bits {
		if s := xinputTranslate(xinputGamepad{Buttons: bit}, &held); s != (State{Buttons: 1 << want}) {
			t.Errorf("bit %#x: %+v", bit, s)
		}
	}
	s := xinputTranslate(xinputGamepad{ThumbLX: 32767, ThumbLY: 32767, ThumbRX: -32768, ThumbRY: -16384, LeftTrigger: 255, RightTrigger: 51}, &held)
	want := State{Buttons: 1 << ButtonLT, Axes: [6]float32{1, -1, -1, 16384. / 32767, 1, .2}}
	if s != want {
		t.Errorf("axes %+v, want %+v", s, want)
	}
	// The left trigger let go to 0.25 stays down; the right at 0.2 stays up.
	s = xinputTranslate(xinputGamepad{LeftTrigger: 64, RightTrigger: 51}, &held)
	if s.Buttons != 1<<ButtonLT {
		t.Errorf("hysteresis: %b", s.Buttons)
	}
}

func TestXInputInfo(t *testing.T) {
	i := xinputInfo(2, 1)
	if i.Name != "XInput Controller #3" || i.GUID != "78696e70757401000000000000000000" || i.Family != input.GamepadFamilyXbox || !i.Mapped || !i.Rumble {
		t.Errorf("%+v", i)
	}
}
