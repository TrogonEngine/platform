package gamepad

import (
	"fmt"
	"math/bits"
	"strconv"
	"strings"
)

// Event types and codes of the kernel's input-event-codes.h that the
// package uses.
const (
	evKey = 0x01
	evAbs = 0x03

	keyQ, keyP    = 16, 25
	btnLeft       = 0x110
	btnJoystick   = 0x120
	btnSouth      = 0x130 // BTN_A, BTN_GAMEPAD
	btnEast       = 0x131 // BTN_B
	btnNorth      = 0x133 // BTN_X
	btnWest       = 0x134 // BTN_Y
	btnTL         = 0x136
	btnTR         = 0x137
	btnTL2        = 0x138
	btnTR2        = 0x139
	btnSelect     = 0x13a
	btnStart      = 0x13b
	btnMode       = 0x13c
	btnThumbL     = 0x13d
	btnThumbR     = 0x13e
	btnToolPen    = 0x140
	btnToolFinger = 0x145
	btnDPadUp     = 0x220
	btnDPadRight  = 0x223
	keyCount      = 0x300

	absX     = 0x00
	absY     = 0x01
	absZ     = 0x02
	absRX    = 0x03
	absRY    = 0x04
	absRZ    = 0x05
	absGas   = 0x09
	absBrake = 0x0a
	absHat0X = 0x10
	absHat0Y = 0x11
	absHat3Y = 0x17
	absCount = 0x40

	relX = 0x00
	relY = 0x01

	propPointer       = 0x00
	propAccelerometer = 0x06

	ffCount = 0x80
)

// KeyBits is the set of keys and buttons a device has, by kernel code.
type KeyBits [keyCount / 64]uint64

// Has reports whether the set holds code.
func (k *KeyBits) Has(code int) bool { return k[code/64]&(1<<(code%64)) != 0 }

// Device is an input device as the kernel describes it.
type Device struct {
	ID   string // unique while the device is connected
	Node string // the event node's name, such as "event5"

	Name, Phys                    string
	Bus, Vendor, Product, Version uint16

	Keys  KeyBits
	Abs   uint64               // absolute axes, one bit per code
	Rel   uint64               // relative axes
	Props uint64               // INPUT_PROP_ bits
	FF    [ffCount / 64]uint64 // force-feedback effects
}

func (d *Device) hasAbs(code int) bool { return d.Abs&(1<<code) != 0 }

func (d *Device) has(codes ...int) bool {
	for _, c := range codes {
		if !d.Keys.Has(c) {
			return false
		}
	}
	return true
}

func (d *Device) anyKey(lo, hi int) bool {
	for c := lo; c <= hi; c++ {
		if d.Keys.Has(c) {
			return true
		}
	}
	return false
}

// steamVirtual reports whether d is a pad Steam Input made. They carry
// Valve's vendor ID and a product ID no real pad has.
func (d *Device) steamVirtual() bool { return d.Vendor == 0x28de && d.Product == 0x11ff }

// Class is what kind of device an event node is.
type Class uint8

// The classes. Only a Gamepad is always read; a Joystick (a flight stick, a
// wheel, or an old pad with numbered buttons) is read if a mapping names it.
const (
	Other Class = iota
	Gamepad
	Joystick
	Keyboard
	Mouse
	Touchpad
	Motion // the accelerometer and gyroscope of a pad
)

// String returns the class's name.
func (c Class) String() string {
	names := [...]string{"other", "gamepad", "joystick", "keyboard", "mouse", "touchpad", "motion"}
	if int(c) < len(names) {
		return names[c]
	}
	return fmt.Sprintf("Class(%d)", uint8(c))
}

// Classify tells what d is from its capability bits, never from its name
// (§15.14).
func Classify(d *Device) Class {
	has := func(p int) bool { return d.Props&(1<<p) != 0 }
	sticks := d.hasAbs(absX) && d.hasAbs(absY)
	dpad := d.hasAbs(absHat0X) && d.hasAbs(absHat0Y) || d.anyKey(btnDPadUp, btnDPadRight)
	letters := true
	for c := keyQ; c <= keyP; c++ {
		letters = letters && d.Keys.Has(c)
	}
	switch {
	case has(propAccelerometer):
		return Motion
	case letters:
		// Before the pad test: some keyboards declare axes, and even pad
		// buttons, that they never send.
		return Keyboard
	case d.has(btnToolPen):
		return Other // a drawing tablet
	case has(propPointer), d.has(btnToolFinger):
		return Touchpad
	case d.Rel&(1<<relX|1<<relY) == 1<<relX|1<<relY && d.has(btnLeft):
		return Mouse
	case d.has(btnSouth) && (sticks || dpad):
		return Gamepad
	case d.anyKey(btnJoystick, btnSouth-1) && sticks:
		return Joystick
	}
	return Other
}

// Select returns the devices to read as pads, in the order given. known
// reports whether a mapping names a device.
//
//   - While Steam Input shows a virtual pad, physical pads are ignored:
//     each press would otherwise arrive twice. Steam does not say which
//     physical pad is behind which virtual one, so all of them are.
//   - Of several pad nodes with one physical path, the node with the most
//     controls is kept.
func Select(devs []Device, known func(*Device) bool) []Device {
	var pads []Device
	steam := false
	for i := range devs {
		d := &devs[i]
		c := Classify(d)
		if c != Gamepad && (c != Joystick || !known(d)) {
			continue
		}
		steam = steam || d.steamVirtual()
		pads = append(pads, *d)
	}
	out := pads[:0]
	at := map[string]int{}
	for j := range pads {
		d := &pads[j]
		if steam && !d.steamVirtual() {
			continue
		}
		if d.Phys == "" {
			out = append(out, *d)
			continue
		}
		if i, ok := at[d.Phys]; !ok {
			at[d.Phys] = len(out)
			out = append(out, *d)
		} else if d.controls() > out[i].controls() {
			out[i] = *d
		}
	}
	return out
}

func (d *Device) controls() int {
	n := bits.OnesCount64(d.Abs)
	for _, w := range d.Keys {
		n += bits.OnesCount64(w)
	}
	return n
}

// family tells whose symbols the pad carries from its vendor.
func (d *Device) family() Family {
	switch d.Vendor {
	case 0x054c:
		return PlayStation
	case 0x057e:
		return Switch
	}
	return Xbox
}

// parseBits reads a capability bitmap as sysfs and /proc print it: hex
// words of one kernel long each, the most significant first.
func parseBits(s string, wordBits int, out []uint64) error {
	if len(s) > 1024 {
		return fmt.Errorf("gamepad: capability bitmap of %d bytes", len(s))
	}
	words := strings.Fields(s)
	for i, w := range words {
		v, err := strconv.ParseUint(w, 16, wordBits)
		if err != nil {
			return fmt.Errorf("gamepad: capability bitmap %q: %w", s, err)
		}
		bit := (len(words) - 1 - i) * wordBits
		if v == 0 {
			continue
		}
		if bit/64 >= len(out) {
			return fmt.Errorf("gamepad: capability bitmap %q is too long", s)
		}
		out[bit/64] |= v << (bit % 64)
	}
	return nil
}
