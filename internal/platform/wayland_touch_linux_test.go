//go:build linux && !android

package platform

import (
	"testing"

	"github.com/gogpu/gpucontext"
)

func TestWaylandTouchTracking(t *testing.T) {
	w := &waylandWindow{}

	a := w.touchDown(5, 10, 20)
	b := w.touchDown(6, 30, 40)
	if !a.primary || b.primary {
		t.Fatalf("primary = %v, %v; want only the first touch", a.primary, b.primary)
	}
	if _, ok := w.touchMove(5, 11, 21); !ok {
		t.Fatal("move of a touch that is down was dropped")
	}

	up, ok := w.touchUp(5)
	if !ok || up.x != 11 || up.y != 21 || !up.primary {
		t.Fatalf("touch up = %+v (ok %v), want the last position (11, 21), primary", up, ok)
	}
	ev := w.touchEvent(gpucontext.PointerUp, 5, up)
	if ev.X != 11 || ev.Y != 21 || ev.PointerID != 7 || !ev.IsPrimary {
		t.Fatalf("PointerUp = %+v", ev)
	}
	if _, ok := w.touchMove(5, 0, 0); ok {
		t.Error("move after up was accepted")
	}

	c := w.touchDown(7, 50, 60)
	if c.primary {
		t.Error("a touch added while another is down became primary")
	}
	ended := w.touchCancel()
	if len(ended) != 2 || ended[6].x != 30 || ended[7].x != 50 {
		t.Fatalf("cancel ended %+v, want touches 6 and 7", ended)
	}
	if len(w.touches) != 0 {
		t.Error("touches left after cancel")
	}
	if !w.touchDown(8, 0, 0).primary {
		t.Error("first touch after cancel is not primary")
	}
}
