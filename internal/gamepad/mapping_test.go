package gamepad

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/trogonengine/platform/input"
)

// near reports whether s is at rest, up to the rounding of an 8-bit stick
// whose center is not on a step.
func near(s State, want State) bool {
	if s.Buttons != want.Buttons {
		return false
	}
	for i, v := range s.Axes {
		if d := v - want.Axes[i]; d > .01 || d < -.01 {
			return false
		}
	}
	return true
}

// TestGamepadMapping: pressing each control of each supported layout gives
// its W3C code, through the mapping and through the kernel's default layout
// alike.
func TestGamepadMapping(t *testing.T) {
	// The kernel code of every control, by position on the pad.
	xpad := map[uint16]uint16{0x130: 0, 0x131: 1, 0x133: 2, 0x134: 3, 0x136: 4, 0x137: 5, 0x13a: 8, 0x13b: 9, 0x13d: 10, 0x13e: 11, 0x13c: 16}
	sony := map[uint16]uint16{0x130: 0, 0x131: 1, 0x134: 2, 0x133: 3, 0x136: 4, 0x137: 5, 0x13a: 8, 0x13b: 9, 0x13d: 10, 0x13e: 11, 0x13c: 16}
	nintendo := map[uint16]uint16{}
	for k, v := range sony {
		nintendo[k] = v
	}
	stick16, stick8 := AxisRange{0, -32768, 32767}, AxisRange{128, 0, 255}
	trigger := AxisRange{0, 0, 255}
	hat := AxisRange{0, -1, 1}
	for _, tc := range []struct {
		fixture, node string
		buttons       map[uint16]uint16
		stick         AxisRange
		analog        bool
		family        Family
	}{
		{"xbox", "event5", xpad, stick16, true, Xbox},
		{"dualsense", "event6", sony, stick8, true, PlayStation},
		{"switch-pro", "event9", nintendo, stick16, false, Switch},
		{"steam-virtual", "event20", xpad, stick16, true, Xbox},
	} {
		for _, db := range []*Mappings{BuiltinMappings(), nil} {
			t.Run(fmt.Sprintf("%s/mapped=%v", tc.fixture, db != nil), func(t *testing.T) {
				devs := fixture(t, tc.fixture)
				d := devs[slices.IndexFunc(devs, func(d Device) bool { return d.Node == tc.node })]
				m := db.Find(&d)
				if db != nil && m == nil {
					t.Fatal("no mapping")
				}
				axes := map[uint16]AxisRange{absX: tc.stick, absY: tc.stick, absRX: tc.stick, absRY: tc.stick, absHat0X: hat, absHat0Y: hat}
				if tc.analog {
					axes[absZ], axes[absRZ] = trigger, trigger
				}
				p := newPad(&d, m, axes)
				if f := info(&d, m).Family; f != tc.family {
					t.Errorf("family %s", f)
				}
				neutral := func(what string) {
					t.Helper()
					if s := p.state(); !near(s, State{}) {
						t.Fatalf("%s: not at rest: %+v", what, s)
					}
				}
				neutral("connected")
				for code, want := range tc.buttons {
					p.change(evKey, code, 1)
					if s := p.state(); s.Buttons != 1<<want {
						t.Errorf("key %#x: buttons %b, want %d", code, s.Buttons, want)
					}
					p.change(evKey, code, 0)
					neutral("key released")
				}
				for _, h := range []struct {
					code uint16
					v    int32
					want uint16
				}{{absHat0Y, -1, 12}, {absHat0Y, 1, 13}, {absHat0X, -1, 14}, {absHat0X, 1, 15}} {
					p.change(evAbs, h.code, h.v)
					if s := p.state(); s.Buttons != 1<<h.want {
						t.Errorf("hat %#x=%d: buttons %b, want %d", h.code, h.v, s.Buttons, h.want)
					}
					p.change(evAbs, h.code, 0)
					neutral("hat centered")
				}
				for i, code := range []uint16{absX, absY, absRX, absRY} {
					for _, v := range []int32{tc.stick.Min, tc.stick.Max} {
						p.change(evAbs, code, v)
						var want State
						want.Axes[i] = 1
						if v == tc.stick.Min {
							want.Axes[i] = -1
						}
						if s := p.state(); !near(s, want) {
							t.Errorf("axis %#x=%d: %+v", code, v, s)
						}
					}
					p.change(evAbs, code, tc.stick.Value)
					neutral("stick centered")
				}
				// Analog triggers through their axes, digital ones (the
				// Switch's ZL and ZR) through their buttons.
				for i, code := range []uint16{absZ, absRZ} {
					typ, full := uint16(evAbs), int32(255)
					if !tc.analog {
						typ, code, full = evKey, btnTL2+uint16(i), 1
					}
					p.change(typ, code, full)
					var want State
					want.Buttons = 1 << (6 + i)
					want.Axes[input.GamepadAxisLeftTrigger+input.GamepadAxis(i)] = 1
					if s := p.state(); !near(s, want) {
						t.Errorf("trigger %d: %+v", i, s)
					}
					p.change(typ, code, 0)
					neutral("trigger released")
				}
			})
		}
	}
}

// TestMappingFormat reads the forms of source the shipped lines do not use.
func TestMappingFormat(t *testing.T) {
	db := &Mappings{}
	d := Device{Bus: 3, Vendor: 0x1234, Product: 5, Version: 0x100, Abs: 1<<absX | 1<<absY | 1<<absZ}
	for c := range 4 {
		d.Keys[(btnJoystick+c)/64] |= 1 << ((btnJoystick + c) % 64)
	}
	line := func(controls string) string {
		g := d.guid()
		return hex.EncodeToString(g[:]) + ",Old Pad," + controls + ",platform:Linux,"
	}
	if err := db.Add([]byte(line("a:b1,leftx:a0~,-lefty:b2,+lefty:b3,dpup:-a1,dpdown:+a1,lefttrigger:a2,misc1:b0,paddle1:b9"))); err != nil {
		t.Fatal(err)
	}
	r := AxisRange{0, -100, 100}
	p := newPad(&d, db.Find(&d), map[uint16]AxisRange{absX: r, absY: r, absZ: {-100, -100, 100}})
	lt := State{Buttons: 1 << ButtonLT}
	lt.Axes[input.GamepadAxisLeftTrigger] = 1
	for _, tc := range []struct {
		typ, code uint16
		v, rest   int32
		want      State
	}{
		{evKey, btnJoystick + 1, 1, 0, State{Buttons: 1 << ButtonSouth}},
		{evKey, btnJoystick, 1, 0, State{}},
		{evAbs, absX, 100, 0, State{Axes: [6]float32{-1, 0}}},
		{evKey, btnJoystick + 2, 1, 0, State{Axes: [6]float32{0, -1}}},
		{evKey, btnJoystick + 3, 1, 0, State{Axes: [6]float32{0, 1}}},
		{evAbs, absY, -100, 0, State{Buttons: 1 << ButtonDPadUp}},
		{evAbs, absY, 100, 0, State{Buttons: 1 << ButtonDPadDown}},
		{evAbs, absZ, 100, -100, lt},
	} {
		p.change(tc.typ, tc.code, tc.v)
		if got := p.state(); got != tc.want {
			t.Errorf("%#x/%#x=%d: %+v, want %+v", tc.typ, tc.code, tc.v, got, tc.want)
		}
		p.change(tc.typ, tc.code, tc.rest)
	}

	// Another version of the model uses the mapping, but not if only one
	// of the two has the kernel driver's layout.
	other := d
	other.Version = 0x101
	if db.Find(&other) == nil {
		t.Error("another version has no mapping")
	}
	other.Version |= driverLayout
	if db.Find(&other) != nil {
		t.Error("a raw layout's mapping was used for the driver's layout")
	}
}

// TestMappingLimits: every bound is checked, bad lines are refused one by
// one, and the good ones around them are kept.
func TestMappingLimits(t *testing.T) {
	const guid = "03000000341200000500000000010000"
	for _, tc := range []struct{ name, line, want string }{
		{"short GUID", "0300,x,a:b0,", "32 hex digits"},
		{"bad GUID", strings.Repeat("z", 32) + ",x,a:b0,", "GUID"},
		{"no controls", guid + ",x", "want GUID"},
		{"no value", guid + ",x,a,", "no value"},
		{"empty source", guid + ",x,a:,", "not a button"},
		{"unknown source", guid + ",x,a:q1,", "not a button"},
		{"button out of range", guid + ",x,a:b99999,", "not a button"},
		{"huge button", guid + ",x,a:b99999999999999999999,", "not a button"},
		{"axis out of range", guid + ",x,leftx:a64,", "not a button"},
		{"negative", guid + ",x,a:b-1,", "not a button"},
		{"bad hat", guid + ",x,dpup:h0.3,", "not a button"},
		{"hat without mask", guid + ",x,dpup:h0,", "not a button"},
		{"half a button", guid + ",x,a:+b1,", "not a button"},
		{"half a button control", guid + ",x,+a:b1,", "not a button"},
		{"unknown control, bad source", guid + ",x,misc9:zz,", "not a button"},
		{"long line", guid + "," + strings.Repeat("x", maxLine) + ",a:b0,", "limit is 2048"},
		{"many fields", guid + ",x," + strings.Repeat("a:b0,", maxSources+2), "fields"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := &Mappings{}
			good := strings.Replace(guid, "05", "06", 1) + ",good,a:b0,\n"
			err := db.Add([]byte("# comment\n" + tc.line + "\n" + good))
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "line 2") {
				t.Errorf("error %v", err)
			}
			if db.Len() != 1 {
				t.Errorf("%d mappings kept", db.Len())
			}
		})
	}
	db := &Mappings{}
	if err := db.Add(make([]byte, maxDatabase+1)); err == nil || db.exact != nil {
		t.Error("an oversized database was read", err)
	}
	for _, skipped := range []string{
		"xinput,XInput Controller,a:b0,platform:Windows,",
		guid + ",x,a:b0,platform:Mac OS X,",
		guid + ",x,a:b1,hint:SDL_GAMECONTROLLER_USE_BUTTON_LABELS:=1,platform:Linux,",
	} {
		if err := db.Add([]byte(skipped)); err != nil || db.Len() != 0 {
			t.Errorf("%s: %v, %d mappings", skipped, err, db.Len())
		}
	}
	var many strings.Builder
	for i := range maxMappings + 1 {
		fmt.Fprintf(&many, "0300000034120000%02x%02x000000010000,x,a:b0,\n", i&255, i>>8)
	}
	if err := db.Add([]byte(many.String())); err == nil || db.Len() != maxMappings {
		t.Errorf("%d mappings, %v", db.Len(), err)
	}
	var bad strings.Builder
	for range 1000 {
		bad.WriteString("bad line\n")
	}
	if err := db.Add([]byte(bad.String())); err == nil || strings.Count(err.Error(), "\n") >= maxErrors {
		t.Error("unbounded errors")
	}
}

func FuzzMappings(f *testing.F) {
	f.Add(builtin)
	f.Add([]byte("03000000341200000500000000010000,x,a:b1,leftx:a0~,+lefty:b3,-lefty:-a2,dpup:h0.1,"))
	d := Device{Abs: ^uint64(0)}
	for i := range d.Keys {
		d.Keys[i] = ^uint64(0)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		db := &Mappings{}
		_ = db.Add(data)
		for _, m := range db.exact {
			newPad(&d, m, nil).state()
		}
	})
}

// TestMappingDBLicense: the shipped database says where it comes from and
// under what license, and is the file that statement was made about. A
// change to the file needs its origin checked again: update the hash only
// for lines written for this project.
func TestMappingDBLicense(t *testing.T) {
	const reviewed = "c4cd1abcaf091fca9e795ec320acdb09e3ccac253536af4e37630f4e587526bd"
	if got := fmt.Sprintf("%x", sha256.Sum256(builtin)); got != reviewed {
		t.Errorf("mappings.txt is %s; the reviewed file is %s", got, reviewed)
	}
	text := string(builtin)
	for _, want := range []string{"# Origin: original work for The Waterworks, moved to the platform module.", "# License: the license of this repository (MIT).", "No line is copied from\n# SDL_GameControllerDB (zlib)"} {
		if !strings.Contains(text, want) {
			t.Errorf("mappings.txt does not say %q", want)
		}
	}
	db := &Mappings{}
	if err := db.Add(builtin); err != nil {
		t.Fatal(err)
	}
	lines := 0
	for l := range strings.Lines(text) {
		if l[0] != '#' && l[0] != '\n' {
			lines++
		}
	}
	if db.Len() != lines || lines == 0 {
		t.Errorf("%d mappings from %d lines", db.Len(), lines)
	}
}
