package gogpu

import "github.com/trogonengine/platform/internal/platform"

// SafeArea is the space, in logical DIP, that system UI takes from each
// edge of a window: the status bar, the notch or Dynamic Island, display
// cutouts, the home indicator and navigation bars, and the on-screen
// keyboard while it shows. Keep controls and text inside it; backgrounds
// may still fill the whole window.
type SafeArea struct {
	Top, Left, Bottom, Right float64
}

// SafeArea returns the window's safe-area insets. They are zero on desktop
// platforms. On Android and iOS they change with rotation and the
// on-screen keyboard; a change requests a redraw, so reading them while
// drawing keeps the layout current.
func (w *Window) SafeArea() SafeArea {
	r, ok := w.platWindow.(platform.SafeAreaReporter)
	if !ok {
		return SafeArea{}
	}
	in := r.SafeAreaInsets()
	return SafeArea{Top: in.Top, Left: in.Left, Bottom: in.Bottom, Right: in.Right}
}
