package ios

import (
	"math"
	"time"

	"github.com/gogpu/gpucontext"
)

// Phase is UITouchPhase.
type Phase int64

// The UITouchPhase values a touch handler sees.
const (
	PhaseBegan      Phase = 0
	PhaseMoved      Phase = 1
	PhaseStationary Phase = 2
	PhaseEnded      Phase = 3
	PhaseCancelled  Phase = 4
)

// TouchType is UITouchType.
type TouchType int64

// The UITouchType values.
const (
	TouchDirect          TouchType = 0 // a finger on the screen
	TouchIndirect        TouchType = 1 // a remote's touch surface
	TouchPencil          TouchType = 2 // Apple Pencil
	TouchIndirectPointer TouchType = 3 // a mouse or trackpad (iPadOS 13.4+)
)

// Touch is one UITouch read into plain values.
type Touch struct {
	// Handle is the UITouch object's address. UIKit keeps the same object
	// for a touch from began to ended, so it identifies the touch.
	Handle uintptr
	Phase  Phase
	Type   TouchType
	// X and Y are the location in the view, in points (logical DIP).
	X, Y float64
	// Force and MaxForce are UITouch's force and maximumPossibleForce;
	// MaxForce is 0 on screens without force sensing.
	Force, MaxForce float64
	// MajorRadius is the radius of the contact in points.
	MajorRadius float64
	// Timestamp is the touch's timestamp, seconds of system uptime.
	Timestamp float64
}

// TouchTracker turns UITouch samples into gpucontext pointer events. It
// gives each touch the lowest pointer ID that is free while the touch lasts
// (1, 2, ...), so IDs stay small and stable, and remembers which touch is
// the primary pointer: the first finger down while no other was. It must
// see every touch of the view in order. The zero value is ready to use.
type TouchTracker struct {
	active     map[uintptr]gpucontext.PointerEvent
	primary    uintptr
	hasPrimary bool
}

// Active returns the number of touches in contact.
func (t *TouchTracker) Active() int { return len(t.active) }

// ID returns the pointer ID of a touch in contact, 0 when it is unknown.
func (t *TouchTracker) ID(handle uintptr) int { return t.active[handle].PointerID }

// Translate converts a batch of UIKit touch events. It ignores stationary
// touches and events without a matching start.
func (t *TouchTracker) Translate(touches []Touch) []gpucontext.PointerEvent {
	var out []gpucontext.PointerEvent
	for i := range touches {
		if ev, ok := t.translate(&touches[i]); ok {
			out = append(out, ev)
		}
	}
	return out
}

func (t *TouchTracker) translate(tc *Touch) (gpucontext.PointerEvent, bool) {
	switch tc.Phase {
	case PhaseBegan:
		if t.active == nil {
			t.active = make(map[uintptr]gpucontext.PointerEvent)
		}
		if _, ok := t.active[tc.Handle]; !ok {
			if len(t.active) == 0 {
				t.primary, t.hasPrimary = tc.Handle, true
			}
			t.active[tc.Handle] = gpucontext.PointerEvent{PointerID: t.freeID()}
		}
		ev := t.event(tc, gpucontext.PointerDown, gpucontext.ButtonLeft, true)
		t.active[tc.Handle] = ev
		return ev, true
	case PhaseMoved:
		if _, ok := t.active[tc.Handle]; !ok {
			return gpucontext.PointerEvent{}, false
		}
		ev := t.event(tc, gpucontext.PointerMove, gpucontext.ButtonNone, true)
		t.active[tc.Handle] = ev
		return ev, true
	case PhaseEnded, PhaseCancelled:
		if _, ok := t.active[tc.Handle]; !ok {
			return gpucontext.PointerEvent{}, false
		}
		typ := gpucontext.PointerUp
		button := gpucontext.ButtonLeft
		if tc.Phase == PhaseCancelled {
			typ, button = gpucontext.PointerCancel, gpucontext.ButtonNone
		}
		ev := t.event(tc, typ, button, false)
		delete(t.active, tc.Handle)
		if t.hasPrimary && tc.Handle == t.primary {
			t.hasPrimary = false
		}
		return ev, true
	}
	return gpucontext.PointerEvent{}, false
}

// CancelAll cancels every touch in contact, as when the app leaves the
// foreground with fingers still down, and returns their cancel events in
// pointer ID order.
func (t *TouchTracker) CancelAll() []gpucontext.PointerEvent {
	if len(t.active) == 0 {
		return nil
	}
	out := make([]gpucontext.PointerEvent, 0, len(t.active))
	for id := 1; len(out) < len(t.active); id++ {
		for _, ev := range t.active {
			if ev.PointerID == id {
				ev.Type = gpucontext.PointerCancel
				ev.Pressure, ev.Button, ev.Buttons = 0, gpucontext.ButtonNone, gpucontext.ButtonsNone
				out = append(out, ev)
				break
			}
		}
	}
	clear(t.active)
	t.hasPrimary = false
	return out
}

// freeID returns the lowest pointer ID no touch in contact holds.
func (t *TouchTracker) freeID() int {
	for id := 1; ; id++ {
		used := false
		for _, v := range t.active {
			if v.PointerID == id {
				used = true
				break
			}
		}
		if !used {
			return id
		}
	}
}

// event builds one PointerEvent. contact tells whether the touch is on the
// screen after this event.
func (t *TouchTracker) event(tc *Touch, typ gpucontext.PointerEventType, button gpucontext.Button, contact bool) gpucontext.PointerEvent {
	size := float32(tc.MajorRadius * 2)
	if size <= 0 {
		size = 1
	}
	ev := gpucontext.PointerEvent{
		Type:        typ,
		PointerID:   t.ID(tc.Handle),
		X:           tc.X,
		Y:           tc.Y,
		Width:       size,
		Height:      size,
		PointerType: pointerType(tc.Type),
		IsPrimary:   t.hasPrimary && tc.Handle == t.primary,
		Button:      button,
		Timestamp:   time.Duration(tc.Timestamp * float64(time.Second)),
	}
	if contact {
		ev.Buttons = gpucontext.ButtonsLeft
		ev.Pressure = Pressure(tc.Force, tc.MaxForce)
	}
	if ev.PointerType == gpucontext.PointerTypeMouse {
		ev.IsPrimary = true
		ev.Width, ev.Height = 1, 1
	}
	return ev
}

// Pressure returns the pressure of a touch in [0, 1]: force over the
// maximum possible force, or 0.5 (the W3C value for an active pointer
// without pressure sensing) when the screen does not sense force.
func Pressure(force, maxForce float64) float32 {
	if maxForce <= 0 || math.IsNaN(force) {
		return 0.5
	}
	return float32(min(max(force/maxForce, 0), 1))
}

// pointerType maps a UITouchType to a gpucontext pointer type.
func pointerType(t TouchType) gpucontext.PointerType {
	switch t {
	case TouchPencil:
		return gpucontext.PointerTypePen
	case TouchIndirectPointer:
		return gpucontext.PointerTypeMouse
	}
	return gpucontext.PointerTypeTouch
}
