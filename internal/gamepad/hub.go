package gamepad

import (
	"time"

	"github.com/trogonengine/platform/input"
)

// Hub is the [Sink] the app uses: it keeps Pads and appends to Events.
// Button changes are reported as they come, so a press and release between
// two frames are both seen; axis motion waits for Flush, which reports each
// axis that moved once.
//
// A Hub is used from one goroutine. It allocates nothing once Events has
// grown to its largest size.
type Hub struct {
	Pads   *input.GamepadsState
	Events []input.GamepadEvent

	pads [input.MaxGamepads]hubPad
}

// hubPad is what the hub last reported of a connected pad.
type hubPad struct {
	id      input.GamepadID
	buttons uint32
	axes    [input.GamepadAxisCount]float32 // as last set
	sent    [input.GamepadAxisCount]float32 // as last reported in an event
	at      time.Time                       // when axes last changed
}

func (h *Hub) pad(id input.GamepadID) *hubPad {
	for i := range h.pads {
		if h.pads[i].id == id {
			return &h.pads[i]
		}
	}
	return nil
}

// Connected implements [Sink]. A pad past input.MaxGamepads is ignored, and
// so are its later reports.
func (h *Hub) Connected(id input.GamepadID, info input.GamepadInfo) {
	if id == 0 || h.pad(id) != nil {
		return
	}
	p := h.pad(0)
	if p == nil || !h.Pads.Connect(id, info) {
		return
	}
	*p = hubPad{id: id}
	h.Events = append(h.Events, input.GamepadEvent{Kind: input.GamepadConnected, ID: id, Time: time.Now()})
}

// Disconnected implements [Sink]. The buttons still down are reported
// released first.
func (h *Hub) Disconnected(id input.GamepadID) {
	p := h.pad(id)
	if p == nil {
		return
	}
	now := time.Now()
	h.buttons(p, 0, now)
	h.Pads.Disconnect(id)
	*p = hubPad{}
	h.Events = append(h.Events, input.GamepadEvent{Kind: input.GamepadDisconnected, ID: id, Time: now})
}

// State implements [Sink].
func (h *Hub) State(id input.GamepadID, s State, at time.Time) {
	p := h.pad(id)
	if p == nil {
		return
	}
	h.buttons(p, s.Buttons, at)
	for i, v := range s.Axes {
		if v != p.axes[i] {
			if p.axes == p.sent {
				p.at = at
			}
			p.axes[i] = v
			h.Pads.SetAxis(id, input.GamepadAxis(i), v)
		}
	}
}

func (h *Hub) buttons(p *hubPad, buttons uint32, at time.Time) {
	buttons &= 1<<input.GamepadButtonCount - 1
	changed := p.buttons ^ buttons
	for b := input.GamepadButton(0); changed != 0; b++ {
		bit := uint32(1) << b
		if changed&bit == 0 {
			continue
		}
		changed &^= bit
		down := buttons&bit != 0
		h.Pads.SetButton(p.id, b, down)
		e := input.GamepadEvent{Kind: input.GamepadButtonUp, ID: p.id, Button: b, Time: at}
		if down {
			e.Kind, e.Value = input.GamepadButtonDown, 1
		}
		h.Events = append(h.Events, e)
	}
	p.buttons = buttons
}

// Flush reports the axes that moved since the last Flush.
func (h *Hub) Flush() {
	for i := range h.pads {
		p := &h.pads[i]
		if p.id == 0 || p.axes == p.sent {
			continue
		}
		for a, v := range p.axes {
			if v != p.sent[a] {
				h.Events = append(h.Events, input.GamepadEvent{Kind: input.GamepadAxisMotion, ID: p.id, Axis: input.GamepadAxis(a), Value: v, Time: p.at})
			}
		}
		p.sent = p.axes
	}
}
