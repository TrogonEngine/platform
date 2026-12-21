package gamepad

import (
	"encoding/binary"
	"encoding/hex"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/trogonengine/platform/input"
)

// A browser numbers the controls of a pad it knows as this package does
// (the W3C Standard Gamepad) and gives their state, not events. web_js.go
// copies the state of every pad into one buffer per poll, laid out as below,
// and webPads turns the states into connects, disconnects and states. This
// file holds what does not need a browser, so that it is tested everywhere.

// The buffer: little-endian float32s, webStride for each slot of the
// browser's list. They are the slot's kind, then pressed and value of each
// button, then the axes.
const (
	webSlots  = 8
	webAxes   = 4
	webStride = 1 + 2*standardButtons + webAxes
	webBytes  = 4 * webStride * webSlots

	// The kinds of slot.
	webEmpty    = 0
	webOther    = 1 // a pad without the standard mapping
	webStandard = 2
)

// webState is the state of one slot.
type webState struct {
	connected, standard bool
	pressed             [standardButtons]bool
	value               [standardButtons]float32
	axes                [webAxes]float32
}

// decodeWeb reads what the page wrote. b has webBytes bytes.
func decodeWeb(b []byte, out *[webSlots]webState) {
	next := func() float32 {
		v := math.Float32frombits(binary.LittleEndian.Uint32(b))
		b = b[4:]
		return v
	}
	for i := range out {
		s := &out[i]
		kind := next()
		s.connected, s.standard = kind != webEmpty, kind == webStandard
		for j := range s.pressed {
			s.pressed[j] = next() != 0
			s.value[j] = next()
		}
		for j := range s.axes {
			s.axes[j] = next()
		}
	}
}

// state converts a slot to the standard state. The triggers' buttons follow
// their values with the package's thresholds, not the browser's.
func (s *webState) state(held *[2]bool) State {
	var out State
	for i, down := range s.pressed {
		if down {
			out.Buttons |= 1 << i
		}
	}
	for i, v := range s.axes {
		out.Axes[i] = unit(v)
	}
	for i := range 2 {
		v := s.value[ButtonLT+i]
		if v != v {
			v = 0
		}
		v = min(max(v, 0), 1)
		if v == 0 && s.pressed[ButtonLT+i] { // a trigger that is only a button
			v = 1
		}
		out.Axes[input.GamepadAxisLeftTrigger+input.GamepadAxis(i)] = v
	}
	triggerButtons(&out, held)
	return out
}

// maxWebName bounds a pad's name.
const maxWebName = 128

// webInfo describes a pad from the browser's id string. Chromium writes
// "name (STANDARD GAMEPAD Vendor: 045e Product: 028e)" and Firefox
// "045e-028e-name", without leading zeros on some systems. Either may know
// no IDs, as for an XInput pad. The GUID has bus 0, so that no evdev
// mapping fits it.
func webInfo(id string) input.GamepadInfo {
	d := Device{}
	d.Name, d.Vendor, d.Product = parseWebID(id)
	g := d.guid()
	return input.GamepadInfo{Name: d.Name, GUID: hex.EncodeToString(g[:]), Vendor: d.Vendor, Product: d.Product, Family: d.family(), Mapped: true}
}

func parseWebID(id string) (name string, vendor, product uint16) {
	name = id
	defer func() {
		if len(name) > maxWebName {
			name = strings.ToValidUTF8(name[:maxWebName], "")
		}
	}()
	ids := func(v, p string) bool {
		a, errA := strconv.ParseUint(v, 16, 16)
		b, errB := strconv.ParseUint(p, 16, 16)
		if errA != nil || errB != nil {
			return false
		}
		vendor, product = uint16(a), uint16(b)
		return true
	}
	if i := strings.LastIndex(id, " ("); i >= 0 && strings.HasSuffix(id, ")") {
		note := id[i+2 : len(id)-1]
		_, numbers, _ := strings.Cut(note, "Vendor: ")
		if v, p, ok := strings.Cut(numbers, " Product: "); ok && ids(v, p) || strings.HasSuffix(note, "STANDARD GAMEPAD") {
			name = id[:i]
			return
		}
	}
	if f := strings.SplitN(id, "-", 3); len(f) == 3 && ids(f[0], f[1]) {
		name = f[2]
	}
	return
}

// webPad is the pad in one slot.
type webPad struct {
	connected bool
	id        input.GamepadID // 0 for a pad that is not standard
	triggers  [2]bool
	last      State
}

// webPads follows the browser's pads. The zero value with id set has seen
// none.
type webPads struct {
	id      func(slot int) string // the browser's id of the pad in a slot
	ignored func(name string)     // a pad without the standard mapping
	rumbles func(slot int) bool   // whether a pad can rumble; nil for none
	slots   [webSlots]webPad
	gone    [webSlots]bool // slots a pad left since the last sample
}

// left notes that the pad in a slot was unplugged, in case another one is
// there by the next sample.
func (w *webPads) left(slot int) {
	if slot >= 0 && slot < webSlots {
		w.gone[slot] = true
	}
}

// slotOf returns the slot of a connected standard pad, or -1.
func (w *webPads) slotOf(id input.GamepadID) int {
	for i := range w.slots {
		if w.slots[i].id == id && id != 0 {
			return i
		}
	}
	return -1
}

// sample reports what changed since the last one.
func (w *webPads) sample(now *[webSlots]webState, sink Sink) {
	at := time.Now()
	for i := range w.slots {
		p, s := &w.slots[i], &now[i]
		if p.connected && (!s.connected || w.gone[i]) {
			if p.id != 0 {
				sink.Disconnected(p.id)
			}
			*p = webPad{}
		}
		if s.connected && !p.connected {
			p.connected = true
			if !s.standard {
				if w.ignored != nil {
					w.ignored(w.id(i))
				}
				continue
			}
			p.id = newID()
			info := webInfo(w.id(i))
			info.Rumble = w.rumbles != nil && w.rumbles(i)
			sink.Connected(p.id, info)
			p.last = s.state(&p.triggers)
			sink.State(p.id, p.last, at)
			continue
		}
		if p.id != 0 {
			if st := s.state(&p.triggers); st != p.last {
				p.last = st
				sink.State(p.id, st, at)
			}
		}
	}
	w.gone = [webSlots]bool{}
}
