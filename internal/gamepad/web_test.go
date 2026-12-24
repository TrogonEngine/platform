package gamepad

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/trogonengine/platform/input"
)

// The id strings browsers give, as their sources format them.
const (
	chromiumXbox      = "Xbox 360 Controller (STANDARD GAMEPAD Vendor: 045e Product: 028e)"
	chromiumDualSense = "Sony Interactive Entertainment DualSense Wireless Controller (STANDARD GAMEPAD Vendor: 054c Product: 0ce6)"
	firefoxSwitch     = "057e-2009-Nintendo Switch Pro Controller"
)

func TestParseWebID(t *testing.T) {
	for _, tc := range []struct {
		id, name        string
		vendor, product uint16
		family          Family
	}{
		{chromiumXbox, "Xbox 360 Controller", 0x045e, 0x028e, Xbox},
		{chromiumDualSense, "Sony Interactive Entertainment DualSense Wireless Controller", 0x054c, 0x0ce6, PlayStation},
		{"Pro Controller (STANDARD GAMEPAD Vendor: 057e Product: 2009)", "Pro Controller", 0x057e, 0x2009, Switch},
		{"Wireless Controller (Vendor: 054c Product: 05c4)", "Wireless Controller", 0x054c, 0x05c4, PlayStation},
		{"Pad (Pro) (STANDARD GAMEPAD Vendor: 2dc8 Product: 3106)", "Pad (Pro)", 0x2dc8, 0x3106, Xbox},
		{"Xbox 360 Controller (XInput STANDARD GAMEPAD)", "Xbox 360 Controller", 0, 0, Xbox},
		{firefoxSwitch, "Nintendo Switch Pro Controller", 0x057e, 0x2009, Switch},
		{"54c-ce6-Wireless Controller", "Wireless Controller", 0x054c, 0x0ce6, PlayStation},
		{"xinput", "xinput", 0, 0, Xbox},
		{"", "", 0, 0, Xbox},
		{"A pad (Vendor: 99999 Product: 1)", "A pad (Vendor: 99999 Product: 1)", 0, 0, Xbox},
		{"12-x-y", "12-x-y", 0, 0, Xbox},
		{strings.Repeat("é", 100), strings.Repeat("é", 64), 0, 0, Xbox},
	} {
		i := webInfo(tc.id)
		if i.Name != tc.name || i.Vendor != tc.vendor || i.Product != tc.product || i.Family != tc.family || !i.Mapped {
			t.Errorf("%q: %+v", tc.id, i)
		}
		// Bus 0: no evdev mapping can fit it.
		if !strings.HasPrefix(i.GUID, "0000") || len(i.GUID) != 32 {
			t.Errorf("%q: GUID %s", tc.id, i.GUID)
		}
	}
}

// encodeWeb writes the layout webReadJS writes.
func encodeWeb(states *[webSlots]webState) []byte {
	var b []byte
	put := func(v float32) { b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v)) }
	for i := range states {
		s := &states[i]
		switch {
		case s.connected && s.standard:
			put(webStandard)
		case s.connected:
			put(webOther)
		default:
			put(webEmpty)
		}
		for j := range s.pressed {
			v := float32(0)
			if s.pressed[j] {
				v = 1
			}
			put(v)
			put(s.value[j])
		}
		for _, v := range s.axes {
			put(v)
		}
	}
	return b
}

// TestWebPads: the browser's states, through the buffer, give connects,
// states and disconnects; an unknown layout is ignored, and a slot that
// another pad took between two samples is a new pad.
func TestWebPads(t *testing.T) {
	ids := [webSlots]string{chromiumXbox, "Weird stick", chromiumDualSense}
	var ignored []string
	w := webPads{id: func(i int) string { return ids[i] }, ignored: func(n string) { ignored = append(ignored, n) }, rumbles: func(i int) bool { return i == 0 }}
	var now [webSlots]webState
	var sink recordSink
	sample := func() string {
		b := encodeWeb(&now)
		if len(b) != webBytes {
			t.Fatalf("%d bytes", len(b))
		}
		var decoded [webSlots]webState
		decodeWeb(b, &decoded)
		sink.calls = nil
		w.sample(&decoded, &sink)
		var out string
		for _, c := range sink.calls {
			switch c.kind {
			case "connected":
				out += fmt.Sprintf("connected %s %v; ", c.info.Name, c.info.Rumble)
			case "state":
				out += fmt.Sprintf("state %b %v; ", c.state.Buttons, c.state.Axes)
			default:
				out += c.kind + "; "
			}
		}
		return out
	}
	now[0] = webState{connected: true, standard: true}
	now[0].pressed[ButtonSouth], now[0].value[ButtonSouth] = true, 1
	now[1] = webState{connected: true}
	if got, want := sample(), "connected Xbox 360 Controller true; state 1 [0 0 0 0 0 0]; "; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if len(ignored) != 1 || ignored[0] != "Weird stick" {
		t.Errorf("ignored %q", ignored)
	}
	if got := sample(); got != "" {
		t.Errorf("no change gave %q", got)
	}
	now[0].axes = [4]float32{.5, -2, 0, float32(math.NaN())}
	now[0].value[ButtonRT] = .75
	if got, want := sample(), "state 10000001 [0.5 -1 0 0 0 0.75]; "; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	// A trigger the browser knows only as a button.
	now[0].value[ButtonRT], now[0].pressed[ButtonLT] = 0, true
	if got, want := sample(), "state 1000001 [0.5 -1 0 0 1 0]; "; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	first := w.slots[0].id
	w.left(0)
	now[2] = webState{connected: true, standard: true}
	got := sample()
	if !strings.HasPrefix(got, "disconnected; connected Xbox 360 Controller") || !strings.Contains(got, "connected Sony") {
		t.Errorf("%q", got)
	}
	if w.slots[0].id == first || w.slotOf(first) != -1 || w.slotOf(w.slots[2].id) != 2 {
		t.Error("a pad back in its slot kept its ID")
	}
	now = [webSlots]webState{}
	if got := sample(); got != "disconnected; disconnected; " {
		t.Errorf("%q", got)
	}
}

func TestWebSampleAllocatesNothing(t *testing.T) {
	w := webPads{id: func(int) string { return chromiumXbox }}
	var now [webSlots]webState
	now[0] = webState{connected: true, standard: true}
	sink := &Hub{Pads: &input.GamepadsState{}}
	w.sample(&now, sink)
	step := func() {
		now[0].axes[0] += .01
		now[0].pressed[ButtonSouth] = !now[0].pressed[ButtonSouth]
		w.sample(&now, sink)
		sink.Flush()
		sink.Events = sink.Events[:0]
	}
	step()
	if n := testing.AllocsPerRun(100, step); n != 0 {
		t.Errorf("%v allocations", n)
	}
}
