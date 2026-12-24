package ios

import (
	"math"
	"testing"
)

func TestEdgeInsetsClamp(t *testing.T) {
	got := EdgeInsets(59, -1, 34, math.NaN())
	if got != (Insets{Top: 59, Bottom: 34}) {
		t.Errorf("EdgeInsets = %+v", got)
	}
}

func TestKeyboardOverlap(t *testing.T) {
	view := Rect{0, 0, 393, 852} // iPhone 15 portrait, points
	for _, c := range []struct {
		name string
		kb   Rect
		want float64
	}{
		{"hidden (empty frame)", Rect{}, 0},
		{"off screen below", Rect{0, 852, 393, 336}, 0},
		{"docked", Rect{0, 516, 393, 336}, 336},
		{"taller than the view", Rect{0, -100, 393, 952}, 852},
		{"floating iPad keyboard", Rect{50, 300, 300, 200}, 0},
		{"beside the view", Rect{400, 516, 393, 336}, 0},
		{"rounding at the bottom edge", Rect{0, 516.4, 393, 335.2}, 335.6},
	} {
		if got := KeyboardOverlap(view, c.kb); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: overlap %v, want %v", c.name, got, c.want)
		}
	}
	// A view that does not start at the top of the screen (a split view
	// on iPad) is covered from its own bottom edge.
	if got := KeyboardOverlap(Rect{0, 100, 400, 600}, Rect{0, 400, 400, 300}); got != 300 {
		t.Errorf("offset view: overlap %v, want 300", got)
	}
}

func TestSafeAreaWithKeyboard(t *testing.T) {
	safe := Insets{Top: 59, Bottom: 34}
	if got := SafeArea(safe, 0); got != safe {
		t.Errorf("no keyboard: %+v", got)
	}
	// The home indicator inset is inside the keyboard's.
	if got := SafeArea(safe, 336); got != (Insets{Top: 59, Bottom: 336}) {
		t.Errorf("keyboard: %+v", got)
	}
	if got := SafeArea(safe, 10); got.Bottom != 34 {
		t.Errorf("small overlap must not shrink the inset: %+v", got)
	}
}

func TestInsetsScaled(t *testing.T) {
	in := Insets{Top: 59, Left: 1, Bottom: 34, Right: 2}
	if got := in.Scaled(3); got != (Insets{Top: 177, Left: 3, Bottom: 102, Right: 6}) {
		t.Errorf("Scaled(3) = %+v", got)
	}
	if got := in.Scaled(0); got != in {
		t.Errorf("Scaled(0) = %+v", got)
	}
}
