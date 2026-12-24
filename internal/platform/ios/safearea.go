package ios

import "math"

// Rect is a CGRect: origin and size in points.
type Rect struct {
	X, Y, W, H float64
}

// MaxY returns the rectangle's bottom edge.
func (r Rect) MaxY() float64 { return r.Y + r.H }

// MaxX returns the rectangle's right edge.
func (r Rect) MaxX() float64 { return r.X + r.W }

// Insets is the space, in points (logical DIP), that the status bar, the
// notch or Dynamic Island, the home indicator and the on-screen keyboard
// take from each edge of the view.
type Insets struct {
	Top, Left, Bottom, Right float64
}

// EdgeInsets returns the insets of a UIEdgeInsets (top, left, bottom,
// right), with negative or NaN edges as 0.
func EdgeInsets(top, left, bottom, right float64) Insets {
	clamp := func(v float64) float64 {
		if math.IsNaN(v) || v < 0 {
			return 0
		}
		return v
	}
	return Insets{Top: clamp(top), Left: clamp(left), Bottom: clamp(bottom), Right: clamp(right)}
}

// KeyboardOverlap returns how much of the view, from its bottom edge, the
// on-screen keyboard covers, in points. view and keyboard are in the same
// coordinate space (the screen's). A keyboard that does not reach the
// view's bottom edge (the iPad's floating or split keyboard) or does not
// overlap it covers nothing the app should move content out of.
func KeyboardOverlap(view, keyboard Rect) float64 {
	if keyboard.W <= 0 || keyboard.H <= 0 || view.H <= 0 {
		return 0
	}
	if keyboard.X >= view.MaxX() || keyboard.MaxX() <= view.X {
		return 0
	}
	// A docked keyboard reaches the bottom of the screen; allow a point of
	// rounding.
	if keyboard.MaxY() < view.MaxY()-1 {
		return 0
	}
	top := max(keyboard.Y, view.Y)
	return min(max(view.MaxY()-top, 0), view.H)
}

// SafeArea combines the view's safe-area insets with the keyboard overlap:
// the bottom inset is whichever of the two is larger.
func SafeArea(safe Insets, keyboard float64) Insets {
	safe.Bottom = max(safe.Bottom, keyboard)
	return safe
}

// Scaled returns the insets multiplied by scale, in physical pixels.
func (i Insets) Scaled(scale float64) Insets {
	if scale <= 0 {
		scale = 1
	}
	return Insets{Top: i.Top * scale, Left: i.Left * scale, Bottom: i.Bottom * scale, Right: i.Right * scale}
}
