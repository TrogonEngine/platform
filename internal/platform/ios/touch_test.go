package ios

import (
	"testing"
	"time"

	"github.com/gogpu/gpucontext"
)

func touch(h uintptr, phase Phase, x, y float64) Touch {
	return Touch{Handle: h, Phase: phase, X: x, Y: y}
}

func TestTouchIDsStableAndReused(t *testing.T) {
	var tr TouchTracker
	evs := tr.Translate([]Touch{touch(0xa, PhaseBegan, 10, 20)})
	if len(evs) != 1 || evs[0].Type != gpucontext.PointerDown || evs[0].PointerID != 1 || !evs[0].IsPrimary {
		t.Fatalf("first finger: %+v", evs)
	}
	evs = tr.Translate([]Touch{touch(0xb, PhaseBegan, 30, 40), touch(0xc, PhaseBegan, 50, 60)})
	if evs[0].PointerID != 2 || evs[1].PointerID != 3 || evs[0].IsPrimary || evs[1].IsPrimary {
		t.Fatalf("second and third fingers: %+v", evs)
	}
	// Moves keep the IDs; stationary touches send nothing.
	evs = tr.Translate([]Touch{touch(0xc, PhaseMoved, 51, 61), touch(0xa, PhaseStationary, 10, 20), touch(0xa, PhaseMoved, 11, 21)})
	if len(evs) != 2 || evs[0].PointerID != 3 || evs[1].PointerID != 1 || evs[1].Type != gpucontext.PointerMove || !evs[1].IsPrimary {
		t.Fatalf("moves: %+v", evs)
	}
	// The second finger lifts: its ID is free for the next one.
	evs = tr.Translate([]Touch{touch(0xb, PhaseEnded, 30, 40)})
	if evs[0].Type != gpucontext.PointerUp || evs[0].PointerID != 2 || evs[0].Buttons != gpucontext.ButtonsNone || evs[0].Pressure != 0 {
		t.Fatalf("lift: %+v", evs[0])
	}
	evs = tr.Translate([]Touch{touch(0xd, PhaseBegan, 0, 0)})
	if evs[0].PointerID != 2 {
		t.Fatalf("reused ID %d, want 2", evs[0].PointerID)
	}
	if tr.Active() != 3 || tr.ID(0xd) != 2 || tr.ID(0xb) != 0 {
		t.Fatalf("active %d id(d)=%d id(b)=%d", tr.Active(), tr.ID(0xd), tr.ID(0xb))
	}
}

func TestTouchPrimaryHandover(t *testing.T) {
	var tr TouchTracker
	tr.Translate([]Touch{touch(1, PhaseBegan, 0, 0), touch(2, PhaseBegan, 0, 0)})
	tr.Translate([]Touch{touch(1, PhaseEnded, 0, 0)})
	// The remaining finger does not become primary mid-gesture.
	if evs := tr.Translate([]Touch{touch(2, PhaseMoved, 1, 1)}); evs[0].IsPrimary {
		t.Fatal("second finger became primary")
	}
	tr.Translate([]Touch{touch(2, PhaseEnded, 0, 0)})
	// A new gesture starts a new primary.
	if evs := tr.Translate([]Touch{touch(3, PhaseBegan, 0, 0)}); !evs[0].IsPrimary || evs[0].PointerID != 1 {
		t.Fatalf("new gesture: %+v", evs[0])
	}
}

func TestTouchUnknownIgnored(t *testing.T) {
	var tr TouchTracker
	if evs := tr.Translate([]Touch{touch(7, PhaseMoved, 0, 0), touch(7, PhaseEnded, 0, 0), touch(7, PhaseCancelled, 0, 0)}); len(evs) != 0 {
		t.Fatalf("touches without a began: %+v", evs)
	}
	// A repeated began keeps the touch's ID.
	tr.Translate([]Touch{touch(7, PhaseBegan, 0, 0)})
	if evs := tr.Translate([]Touch{touch(7, PhaseBegan, 0, 0)}); evs[0].PointerID != 1 || tr.Active() != 1 {
		t.Fatalf("repeated began: %+v active %d", evs[0], tr.Active())
	}
}

func TestTouchCancel(t *testing.T) {
	var tr TouchTracker
	tr.Translate([]Touch{touch(1, PhaseBegan, 0, 0), touch(2, PhaseBegan, 0, 0)})
	evs := tr.Translate([]Touch{touch(2, PhaseCancelled, 0, 0)})
	if evs[0].Type != gpucontext.PointerCancel || evs[0].Button != gpucontext.ButtonNone || evs[0].PointerID != 2 {
		t.Fatalf("cancel: %+v", evs[0])
	}
	tr.Translate([]Touch{touch(3, PhaseBegan, 0, 0), touch(4, PhaseBegan, 0, 0)})
	evs = tr.CancelAll()
	if len(evs) != 3 || evs[0].PointerID != 1 || evs[1].PointerID != 2 || evs[2].PointerID != 3 || !evs[0].IsPrimary {
		t.Fatalf("cancel all: %+v", evs)
	}
	for _, e := range evs {
		if e.Type != gpucontext.PointerCancel {
			t.Fatalf("cancel all type %v", e.Type)
		}
	}
	if tr.Active() != 0 || tr.CancelAll() != nil {
		t.Fatal("cancel all left touches")
	}
}

func TestTouchFields(t *testing.T) {
	var tr TouchTracker
	evs := tr.Translate([]Touch{{
		Handle: 1, Phase: PhaseBegan, Type: TouchPencil, X: 12.5, Y: 7.25,
		Force: 3, MaxForce: 6, MajorRadius: 4, Timestamp: 1.5,
	}})
	e := evs[0]
	if e.X != 12.5 || e.Y != 7.25 {
		t.Errorf("position %v,%v: points are logical DIP as they are", e.X, e.Y)
	}
	if e.PointerType != gpucontext.PointerTypePen || e.Pressure != 0.5 || e.Width != 8 || e.Height != 8 {
		t.Errorf("pencil: %+v", e)
	}
	if e.Button != gpucontext.ButtonLeft || e.Buttons != gpucontext.ButtonsLeft {
		t.Errorf("buttons: %+v", e)
	}
	if e.Timestamp != 1500*time.Millisecond {
		t.Errorf("timestamp %v", e.Timestamp)
	}
	evs = tr.Translate([]Touch{{Handle: 2, Phase: PhaseBegan, Type: TouchIndirectPointer}})
	if evs[0].PointerType != gpucontext.PointerTypeMouse || !evs[0].IsPrimary || evs[0].Width != 1 {
		t.Errorf("pointer: %+v", evs[0])
	}
	evs = tr.Translate([]Touch{{Handle: 3, Phase: PhaseBegan, Type: TouchDirect}})
	if evs[0].PointerType != gpucontext.PointerTypeTouch || evs[0].Width != 1 {
		t.Errorf("finger without a radius: %+v", evs[0])
	}
}

func TestPressure(t *testing.T) {
	for _, c := range []struct {
		force, maxForce float64
		want            float32
	}{
		{0, 0, 0.5},
		{2, 0, 0.5},
		{1, 4, 0.25},
		{8, 4, 1},
		{-1, 4, 0},
	} {
		if got := Pressure(c.force, c.maxForce); got != c.want {
			t.Errorf("Pressure(%v, %v) = %v, want %v", c.force, c.maxForce, got, c.want)
		}
	}
}
