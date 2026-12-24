package android

import (
	"testing"
	"time"

	"github.com/gogpu/gpucontext"
)

// pinch is a two-finger gesture as a 440 dpi phone (scale 2.75) reports it:
// the first finger lands, the second joins, both move, the first lifts,
// the second moves alone and lifts.
var pinch = []MotionEvent{
	{Action: MotionActionDown, Source: SourceTouchscreen, EventTime: 1_000_000,
		Pointers: []Pointer{{ID: 0, ToolType: ToolTypeFinger, X: 275, Y: 550, Pressure: 0.6, TouchMajor: 27.5}}},
	{Action: MotionActionPointerDown | 1<<MotionActionPointerIndexShift, Source: SourceTouchscreen, EventTime: 2_000_000,
		Pointers: []Pointer{
			{ID: 0, ToolType: ToolTypeFinger, X: 275, Y: 550, Pressure: 0.6},
			{ID: 1, ToolType: ToolTypeFinger, X: 550, Y: 1100, Pressure: 1.4},
		}},
	{Action: MotionActionMove, Source: SourceTouchscreen, EventTime: 3_000_000,
		Pointers: []Pointer{
			{ID: 0, ToolType: ToolTypeFinger, X: 220, Y: 495, Pressure: 0.5},
			{ID: 1, ToolType: ToolTypeFinger, X: 605, Y: 1155, Pressure: 0.5},
		}},
	{Action: MotionActionPointerUp | 0<<MotionActionPointerIndexShift, Source: SourceTouchscreen, EventTime: 4_000_000,
		Pointers: []Pointer{
			{ID: 0, ToolType: ToolTypeFinger, X: 220, Y: 495},
			{ID: 1, ToolType: ToolTypeFinger, X: 605, Y: 1155},
		}},
	{Action: MotionActionMove, Source: SourceTouchscreen, EventTime: 5_000_000,
		Pointers: []Pointer{{ID: 1, ToolType: ToolTypeFinger, X: 660, Y: 1210, Pressure: 0.5}}},
	{Action: MotionActionUp, Source: SourceTouchscreen, EventTime: 6_000_000,
		Pointers: []Pointer{{ID: 1, ToolType: ToolTypeFinger, X: 660, Y: 1210}}},
}

type wantPointer struct {
	typ     gpucontext.PointerEventType
	id      int
	x, y    float64
	primary bool
	buttons gpucontext.Buttons
}

func checkPointers(t *testing.T, step int, got []gpucontext.PointerEvent, want []wantPointer) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("step %d: %d pointer events, want %d: %+v", step, len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.Type != w.typ || g.PointerID != w.id || !near(g.X, w.x) || !near(g.Y, w.y) ||
			g.IsPrimary != w.primary || g.Buttons != w.buttons {
			t.Errorf("step %d event %d: got {%v id=%d (%.2f,%.2f) primary=%v buttons=%v}, want %+v",
				step, i, g.Type, g.PointerID, g.X, g.Y, g.IsPrimary, g.Buttons, w)
		}
	}
}

func near(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }

func TestTranslateMultiTouch(t *testing.T) {
	const scale = 2.75
	want := [][]wantPointer{
		{{gpucontext.PointerDown, 1, 100, 200, true, gpucontext.ButtonsLeft}},
		{{gpucontext.PointerDown, 2, 200, 400, false, gpucontext.ButtonsLeft}},
		{
			{gpucontext.PointerMove, 1, 80, 180, true, gpucontext.ButtonsLeft},
			{gpucontext.PointerMove, 2, 220, 420, false, gpucontext.ButtonsLeft},
		},
		{{gpucontext.PointerUp, 1, 80, 180, true, gpucontext.ButtonsNone}},
		// The primary finger is gone: the one left is not promoted.
		{{gpucontext.PointerMove, 2, 240, 440, false, gpucontext.ButtonsLeft}},
		{{gpucontext.PointerUp, 2, 240, 440, false, gpucontext.ButtonsNone}},
	}
	var tr MotionTranslator
	for i := range pinch {
		res := tr.Translate(&pinch[i], scale)
		if !res.Handled || res.Scroll != nil {
			t.Fatalf("step %d: handled=%v scroll=%v", i, res.Handled, res.Scroll)
		}
		checkPointers(t, i, res.Pointers, want[i])
		for _, p := range res.Pointers {
			if p.PointerType != gpucontext.PointerTypeTouch {
				t.Errorf("step %d: pointer type %v", i, p.PointerType)
			}
			if p.Timestamp != time.Duration(pinch[i].EventTime) {
				t.Errorf("step %d: timestamp %v", i, p.Timestamp)
			}
		}
	}

	// Pressure is clamped to 1 and the contact size scaled.
	var tr2 MotionTranslator
	tr2.Translate(&pinch[0], scale)
	res := tr2.Translate(&pinch[1], scale)
	if p := res.Pointers[0]; p.Pressure != 1 {
		t.Errorf("pressure = %v, want clamped to 1", p.Pressure)
	}
	first := MotionTranslator{}
	if p := first.Translate(&pinch[0], scale).Pointers[0]; !near(float64(p.Width), 10) || p.Button != gpucontext.ButtonLeft {
		t.Errorf("down: width %v button %v, want 10 and left", p.Width, p.Button)
	}
}

func TestTranslateCancel(t *testing.T) {
	var tr MotionTranslator
	tr.Translate(&pinch[0], 1)
	tr.Translate(&pinch[1], 1)
	res := tr.Translate(&MotionEvent{Action: MotionActionCancel, Source: SourceTouchscreen, Pointers: pinch[1].Pointers}, 1)
	checkPointers(t, 0, res.Pointers, []wantPointer{
		{gpucontext.PointerCancel, 1, 275, 550, true, gpucontext.ButtonsNone},
		{gpucontext.PointerCancel, 2, 550, 1100, false, gpucontext.ButtonsNone},
	})
	// A new gesture after the cancel gets a new primary.
	res = tr.Translate(&MotionEvent{Action: MotionActionDown, Source: SourceTouchscreen,
		Pointers: []Pointer{{ID: 3, ToolType: ToolTypeFinger, X: 1, Y: 2}}}, 1)
	if !res.Pointers[0].IsPrimary || res.Pointers[0].PointerID != 4 {
		t.Errorf("down after cancel: %+v", res.Pointers[0])
	}
}

func TestTranslateMouse(t *testing.T) {
	mouse := func(action, buttons int32, x, y float32) *MotionEvent {
		return &MotionEvent{Action: action, Source: SourceMouse, ButtonState: buttons,
			Pointers: []Pointer{{ID: 0, ToolType: ToolTypeMouse, X: x, Y: y}}}
	}
	var tr MotionTranslator
	steps := []struct {
		ev     *MotionEvent
		want   []wantPointer
		button gpucontext.Button
	}{
		{mouse(MotionActionHoverEnter, 0, 20, 40), []wantPointer{{gpucontext.PointerEnter, 1, 10, 20, true, 0}}, gpucontext.ButtonNone},
		{mouse(MotionActionHoverMove, 0, 22, 42), []wantPointer{{gpucontext.PointerMove, 1, 11, 21, true, 0}}, gpucontext.ButtonNone},
		{mouse(MotionActionHoverExit, 0, 22, 42), []wantPointer{{gpucontext.PointerLeave, 1, 11, 21, true, 0}}, gpucontext.ButtonNone},
		{mouse(MotionActionDown, ButtonPrimary, 22, 42), []wantPointer{{gpucontext.PointerDown, 1, 11, 21, true, gpucontext.ButtonsLeft}}, gpucontext.ButtonLeft},
		// The BUTTON_PRESS that follows ACTION_DOWN repeats it: nothing new.
		{mouse(MotionActionButtonPress, ButtonPrimary, 22, 42), nil, 0},
		{mouse(MotionActionButtonPress, ButtonPrimary|ButtonSecondary, 22, 42),
			[]wantPointer{{gpucontext.PointerDown, 1, 11, 21, true, gpucontext.ButtonsLeft | gpucontext.ButtonsRight}}, gpucontext.ButtonRight},
		{mouse(MotionActionMove, ButtonPrimary|ButtonSecondary, 24, 44),
			[]wantPointer{{gpucontext.PointerMove, 1, 12, 22, true, gpucontext.ButtonsLeft | gpucontext.ButtonsRight}}, gpucontext.ButtonNone},
		{mouse(MotionActionButtonRelease, ButtonPrimary, 24, 44),
			[]wantPointer{{gpucontext.PointerUp, 1, 12, 22, true, gpucontext.ButtonsLeft}}, gpucontext.ButtonRight},
		// The last button's release comes as BUTTON_RELEASE then ACTION_UP:
		// one up event, from ACTION_UP.
		{mouse(MotionActionButtonRelease, 0, 24, 44), nil, 0},
		{mouse(MotionActionUp, 0, 24, 44), []wantPointer{{gpucontext.PointerUp, 1, 12, 22, true, 0}}, gpucontext.ButtonLeft},
		{mouse(MotionActionDown, ButtonSecondary, 24, 44), []wantPointer{{gpucontext.PointerDown, 1, 12, 22, true, gpucontext.ButtonsRight}}, gpucontext.ButtonRight},
		{mouse(MotionActionUp, 0, 24, 44), []wantPointer{{gpucontext.PointerUp, 1, 12, 22, true, 0}}, gpucontext.ButtonRight},
	}
	for i, s := range steps {
		res := tr.Translate(s.ev, 2)
		checkPointers(t, i, res.Pointers, s.want)
		for _, p := range res.Pointers {
			if p.PointerType != gpucontext.PointerTypeMouse || p.Button != s.button {
				t.Errorf("step %d: type %v button %v, want mouse %v", i, p.PointerType, p.Button, s.button)
			}
		}
	}
}

func TestTranslateScroll(t *testing.T) {
	var tr MotionTranslator
	res := tr.Translate(&MotionEvent{Action: MotionActionScroll, Source: SourceMouse, MetaState: MetaCtrlOn, EventTime: 7,
		Pointers: []Pointer{{ToolType: ToolTypeMouse, X: 30, Y: 60, VScroll: 1, HScroll: -0.5}}}, 3)
	if !res.Handled || len(res.Pointers) != 0 || res.Scroll == nil {
		t.Fatalf("scroll result %+v", res)
	}
	want := gpucontext.ScrollEvent{X: 10, Y: 20, DeltaX: -0.5, DeltaY: -1, DeltaMode: gpucontext.ScrollDeltaLine,
		Modifiers: gpucontext.ModControl, Timestamp: 7}
	if *res.Scroll != want {
		t.Errorf("scroll = %+v, want %+v", *res.Scroll, want)
	}
}

func TestTranslatePen(t *testing.T) {
	var tr MotionTranslator
	res := tr.Translate(&MotionEvent{Action: MotionActionDown, Source: SourceStylus,
		Pointers: []Pointer{{ID: 0, ToolType: ToolTypeEraser, X: 4, Y: 4, Pressure: 0.25}}}, 1)
	p := res.Pointers[0]
	if p.PointerType != gpucontext.PointerTypePen || p.Button != gpucontext.ButtonEraser ||
		p.Buttons != gpucontext.ButtonsEraser || p.Pressure != 0.25 {
		t.Errorf("eraser down = %+v", p)
	}
}

func TestTranslateIgnoresNonPointerSources(t *testing.T) {
	var tr MotionTranslator
	res := tr.Translate(&MotionEvent{Action: MotionActionMove, Source: SourceJoystick,
		Pointers: []Pointer{{X: 1, Y: 1}}}, 1)
	if res.Handled || len(res.Pointers) != 0 {
		t.Errorf("joystick motion: %+v", res)
	}
	res = tr.Translate(&MotionEvent{Action: MotionActionOutside, Source: SourceTouchscreen,
		Pointers: []Pointer{{X: 1, Y: 1}}}, 1)
	if res.Handled || len(res.Pointers) != 0 {
		t.Errorf("outside: %+v", res)
	}
	// A pointer index past the pointers is read as index 0, never out of range.
	res = tr.Translate(&MotionEvent{Action: MotionActionPointerDown | 5<<MotionActionPointerIndexShift,
		Source: SourceTouchscreen, Pointers: []Pointer{{ID: 2}}}, 0)
	if len(res.Pointers) != 1 || res.Pointers[0].PointerID != 3 {
		t.Errorf("bad index: %+v", res)
	}
}
