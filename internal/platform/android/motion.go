package android

import (
	"time"

	"github.com/gogpu/gpucontext"
)

// Pointer is one pointer of an AMotionEvent, read into plain values.
// Positions are physical pixels relative to the window.
type Pointer struct {
	ID       int32
	ToolType int32
	X, Y     float32
	Pressure float32
	// TouchMajor is the length of the contact's major axis in pixels.
	TouchMajor float32
	// VScroll and HScroll are AXIS_VSCROLL and AXIS_HSCROLL, read for
	// ACTION_SCROLL only.
	VScroll, HScroll float32
}

// MotionEvent is an AMotionEvent read into plain values: the action with its
// pointer index, the current sample of every pointer (history samples are
// not read) and the event's state.
type MotionEvent struct {
	Action      int32
	Source      int32
	ButtonState int32
	MetaState   int32
	EventTime   int64 // nanoseconds, uptime clock
	Pointers    []Pointer
}

// ActionMasked returns the action without its pointer index.
func (ev *MotionEvent) ActionMasked() int32 { return ev.Action & MotionActionMask }

// ActionIndex returns the index of the pointer a POINTER_DOWN or POINTER_UP
// concerns.
func (ev *MotionEvent) ActionIndex() int {
	return int((ev.Action & MotionActionPointerIndexMask) >> MotionActionPointerIndexShift)
}

// MotionResult is what a MotionEvent becomes.
type MotionResult struct {
	Pointers []gpucontext.PointerEvent
	Scroll   *gpucontext.ScrollEvent
	// Handled is AInputQueue_finishEvent's flag: false for events this
	// backend does not translate (joysticks), which then reach the system.
	Handled bool
}

// MotionTranslator turns motion events into gpucontext pointer and scroll
// events. It remembers which touch is the primary pointer and which mouse
// buttons are down, so it must see every motion event of the window in
// order. The zero value is ready to use.
type MotionTranslator struct {
	primary    int32
	hasPrimary bool
	buttons    int32 // mouse buttons reported down so far
}

// Reset forgets the pointers in contact, as when the input queue goes away.
func (t *MotionTranslator) Reset() { *t = MotionTranslator{} }

// Translate converts ev. scale is the window's scale factor; positions and
// sizes are divided by it to give logical DIP.
func (t *MotionTranslator) Translate(ev *MotionEvent, scale float64) MotionResult {
	if ev.Source&SourceClassPointer == 0 || len(ev.Pointers) == 0 {
		return MotionResult{}
	}
	if scale <= 0 {
		scale = 1
	}
	res := MotionResult{Handled: true}
	idx := ev.ActionIndex()
	if idx >= len(ev.Pointers) {
		idx = 0
	}
	switch ev.ActionMasked() {
	case MotionActionDown:
		p := ev.Pointers[idx]
		t.primary, t.hasPrimary = p.ID, true
		button := gpucontext.ButtonLeft
		if p.ToolType == ToolTypeMouse {
			button = buttonFromBits(ev.ButtonState)
			t.buttons = ev.ButtonState
		}
		res.Pointers = append(res.Pointers, t.pointer(ev, p, gpucontext.PointerDown, button, true, scale))
	case MotionActionPointerDown:
		p := ev.Pointers[idx]
		res.Pointers = append(res.Pointers, t.pointer(ev, p, gpucontext.PointerDown, gpucontext.ButtonLeft, true, scale))
	case MotionActionMove:
		for _, p := range ev.Pointers {
			res.Pointers = append(res.Pointers, t.pointer(ev, p, gpucontext.PointerMove, gpucontext.ButtonNone, true, scale))
		}
	case MotionActionPointerUp:
		p := ev.Pointers[idx]
		res.Pointers = append(res.Pointers, t.pointer(ev, p, gpucontext.PointerUp, gpucontext.ButtonLeft, false, scale))
		if t.hasPrimary && p.ID == t.primary {
			t.hasPrimary = false
		}
	case MotionActionUp:
		p := ev.Pointers[idx]
		button := gpucontext.ButtonLeft
		if p.ToolType == ToolTypeMouse {
			if released := t.buttons &^ ev.ButtonState; released != 0 {
				button = buttonFromBits(released)
			}
			t.buttons = ev.ButtonState
		}
		res.Pointers = append(res.Pointers, t.pointer(ev, p, gpucontext.PointerUp, button, false, scale))
		t.hasPrimary = false
	case MotionActionCancel:
		for _, p := range ev.Pointers {
			res.Pointers = append(res.Pointers, t.pointer(ev, p, gpucontext.PointerCancel, gpucontext.ButtonNone, false, scale))
		}
		t.hasPrimary = false
		t.buttons = 0
	case MotionActionHoverEnter:
		res.Pointers = append(res.Pointers, t.pointer(ev, ev.Pointers[0], gpucontext.PointerEnter, gpucontext.ButtonNone, false, scale))
	case MotionActionHoverMove:
		res.Pointers = append(res.Pointers, t.pointer(ev, ev.Pointers[0], gpucontext.PointerMove, gpucontext.ButtonNone, false, scale))
	case MotionActionHoverExit:
		res.Pointers = append(res.Pointers, t.pointer(ev, ev.Pointers[0], gpucontext.PointerLeave, gpucontext.ButtonNone, false, scale))
	case MotionActionButtonPress:
		// The press that came with ACTION_DOWN is already reported; this
		// is a further button pressed while one is held.
		if newly := ev.ButtonState &^ t.buttons; newly != 0 && t.hasPrimary {
			res.Pointers = append(res.Pointers, t.pointer(ev, ev.Pointers[0], gpucontext.PointerDown, buttonFromBits(newly), true, scale))
		}
		t.buttons |= ev.ButtonState
	case MotionActionButtonRelease:
		// With no button left, ACTION_UP follows and reports the release.
		if released := t.buttons &^ ev.ButtonState; released != 0 && ev.ButtonState != 0 {
			res.Pointers = append(res.Pointers, t.pointer(ev, ev.Pointers[0], gpucontext.PointerUp, buttonFromBits(released), true, scale))
			t.buttons = ev.ButtonState
		}
	case MotionActionScroll:
		p := ev.Pointers[0]
		res.Scroll = &gpucontext.ScrollEvent{
			X: float64(p.X) / scale,
			Y: float64(p.Y) / scale,
			// Android's VSCROLL is positive when the wheel turns away from
			// the user (content moves up); gpucontext's DeltaY is positive
			// for content scrolling down.
			DeltaX:    float64(p.HScroll),
			DeltaY:    -float64(p.VScroll),
			DeltaMode: gpucontext.ScrollDeltaLine,
			Modifiers: ModifiersFromMeta(ev.MetaState),
			Timestamp: time.Duration(ev.EventTime),
		}
	default:
		// ACTION_OUTSIDE and unknown actions carry nothing for the app.
		res.Handled = false
	}
	return res
}

// pointer builds one PointerEvent. contact tells whether the pointer touches
// the screen (or a mouse button is held) after this event.
func (t *MotionTranslator) pointer(ev *MotionEvent, p Pointer, typ gpucontext.PointerEventType, button gpucontext.Button, contact bool, scale float64) gpucontext.PointerEvent {
	pe := gpucontext.PointerEvent{
		Type:        typ,
		PointerID:   int(p.ID) + 1, // gpucontext IDs are non-zero; a mouse's 0 becomes 1
		X:           float64(p.X) / scale,
		Y:           float64(p.Y) / scale,
		Width:       float32(float64(p.TouchMajor) / scale),
		Height:      float32(float64(p.TouchMajor) / scale),
		PointerType: pointerType(p.ToolType),
		IsPrimary:   t.hasPrimary && p.ID == t.primary,
		Button:      button,
		Modifiers:   ModifiersFromMeta(ev.MetaState),
		Timestamp:   time.Duration(ev.EventTime),
	}
	switch pe.PointerType {
	case gpucontext.PointerTypeMouse:
		pe.Buttons = buttonsFromBits(ev.ButtonState)
		pe.IsPrimary = true
		pe.Width, pe.Height = 1, 1
		if pe.Buttons != gpucontext.ButtonsNone {
			pe.Pressure = 0.5
		}
	default:
		if contact {
			pe.Buttons = gpucontext.ButtonsLeft
			if p.ToolType == ToolTypeEraser {
				pe.Buttons = gpucontext.ButtonsEraser
			}
		}
		pe.Pressure = min(max(p.Pressure, 0), 1)
		if typ == gpucontext.PointerUp || typ == gpucontext.PointerCancel {
			pe.Pressure = 0
		}
	}
	if typ == gpucontext.PointerDown && p.ToolType == ToolTypeEraser {
		pe.Button = gpucontext.ButtonEraser
	}
	return pe
}

// pointerType maps a tool type to a gpucontext pointer type.
func pointerType(tool int32) gpucontext.PointerType {
	switch tool {
	case ToolTypeMouse:
		return gpucontext.PointerTypeMouse
	case ToolTypeStylus, ToolTypeEraser:
		return gpucontext.PointerTypePen
	default:
		return gpucontext.PointerTypeTouch
	}
}

// buttonFromBits returns the lowest button of an Android button state,
// ButtonLeft when none is set (a tap without a reported button).
func buttonFromBits(state int32) gpucontext.Button {
	switch {
	case state&(ButtonPrimary|ButtonStylusPrimary) != 0:
		return gpucontext.ButtonLeft
	case state&(ButtonSecondary|ButtonStylusSecondary) != 0:
		return gpucontext.ButtonRight
	case state&ButtonTertiary != 0:
		return gpucontext.ButtonMiddle
	case state&ButtonBack != 0:
		return gpucontext.ButtonX1
	case state&ButtonForward != 0:
		return gpucontext.ButtonX2
	}
	return gpucontext.ButtonLeft
}

// buttonsFromBits maps an Android button state to gpucontext buttons.
func buttonsFromBits(state int32) gpucontext.Buttons {
	var b gpucontext.Buttons
	if state&(ButtonPrimary|ButtonStylusPrimary) != 0 {
		b |= gpucontext.ButtonsLeft
	}
	if state&(ButtonSecondary|ButtonStylusSecondary) != 0 {
		b |= gpucontext.ButtonsRight
	}
	if state&ButtonTertiary != 0 {
		b |= gpucontext.ButtonsMiddle
	}
	if state&ButtonBack != 0 {
		b |= gpucontext.ButtonsX1
	}
	if state&ButtonForward != 0 {
		b |= gpucontext.ButtonsX2
	}
	return b
}
