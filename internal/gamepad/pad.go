package gamepad

import (
	"encoding/hex"

	"github.com/trogonengine/platform/input"
)

// AxisRange is an absolute axis's range and present value.
type AxisRange struct{ Value, Min, Max int32 }

// unit maps v to -1 to 1. An axis with no range stays centered.
func (r AxisRange) unit(v int32) float64 {
	if r.Max <= r.Min {
		return 0
	}
	span := float64(r.Max) - float64(r.Min)
	return min(max(2*(float64(v)-float64(r.Min))/span-1, -1), 1)
}

// pad turns a device's kernel events into the standard layout.
type pad struct {
	bindings []binding
	values   []float32 // per binding, as last reported
	axes     map[uint16]AxisRange
	triggers [2]bool
	dirty    bool // changed since the last state
}

// newPad returns the pad for d read through m (nil for the kernel's layout),
// with its axes where axes says.
func newPad(d *Device, m *Mapping, axes map[uint16]AxisRange) *pad {
	p := &pad{bindings: bind(d, m), axes: axes}
	p.values = make([]float32, len(p.bindings))
	p.reset(axes)
	return p
}

// info describes d read through m.
func info(d *Device, m *Mapping) input.GamepadInfo {
	g := d.guid()
	i := input.GamepadInfo{
		Name: d.Name, GUID: hex.EncodeToString(g[:]), Vendor: d.Vendor, Product: d.Product,
		Family: d.family(), Mapped: m != nil,
	}
	if m != nil && m.typed {
		i.Family = m.Family
	}
	return i
}

// reset releases the buttons and puts the axes where axes says, or at rest
// if it does not say.
func (p *pad) reset(axes map[uint16]AxisRange) {
	for i, b := range p.bindings {
		p.values[i] = 0
		if r, ok := axes[b.code]; ok && b.typ == evAbs {
			p.values[i] = p.value(b, r.Value)
		}
	}
	p.triggers = [2]bool{}
	p.dirty = true
}

func (p *pad) change(typ, code uint16, value int32) {
	for i, b := range p.bindings {
		if b.typ == typ && b.code == code {
			if v := p.value(b, value); v != p.values[i] {
				p.values[i] = v
				p.dirty = true
			}
		}
	}
}

// value converts a kernel value for b: 0 to 1 for a button, a trigger or
// half a stick axis, -1 to 1 for a whole one.
func (p *pad) value(b binding, raw int32) float32 {
	if b.typ == evKey {
		if raw != 0 {
			return 1
		}
		return 0
	}
	v := p.axes[b.code].unit(raw)
	if b.invert {
		v = -v
	}
	switch {
	case b.half != 0:
		v = max(v*float64(b.half), 0)
	case b.out.kind != outAxis || b.out.sign != 0:
		if r := p.axes[b.code]; r.Max <= r.Min {
			return 0
		}
		v = (v + 1) / 2
	}
	return float32(v)
}

// state evaluates the pad: sticks from -1 to 1, triggers from 0 to 1, and
// the trigger buttons with their thresholds.
func (p *pad) state() State {
	var s State
	for i, b := range p.bindings {
		v := p.values[i]
		switch b.out.kind {
		case outButton:
			if v > .5 {
				s.Buttons |= 1 << b.out.code
			}
		case outAxis:
			if b.out.sign < 0 {
				v = -v
			}
			a := &s.Axes[b.out.code]
			*a = min(max(*a+v, -1), 1)
		case outTrigger:
			a := &s.Axes[input.GamepadAxisLeftTrigger+input.GamepadAxis(b.out.code)]
			*a = max(*a, v)
		}
	}
	triggerButtons(&s, &p.triggers)
	p.dirty = false
	return s
}
