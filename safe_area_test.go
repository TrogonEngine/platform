package gogpu

import (
	"testing"

	"github.com/trogonengine/platform/internal/platform"
)

// insetWindow reports fixed safe-area insets, as the mobile windows do.
type insetWindow struct {
	mockWindow
	in platform.SafeAreaInsets
}

func (w *insetWindow) SafeAreaInsets() platform.SafeAreaInsets { return w.in }

func TestWindowSafeArea(t *testing.T) {
	win := &insetWindow{in: platform.SafeAreaInsets{Top: 59, Left: 1, Bottom: 34, Right: 2}}
	w := &Window{platWindow: win}
	if got := w.SafeArea(); got != (SafeArea{Top: 59, Left: 1, Bottom: 34, Right: 2}) {
		t.Errorf("SafeArea() = %+v", got)
	}
	if got := (&Window{platWindow: &mockWindow{}}).SafeArea(); got != (SafeArea{}) {
		t.Errorf("desktop window: SafeArea() = %+v, want zero", got)
	}
	if got := (&Window{}).SafeArea(); got != (SafeArea{}) {
		t.Errorf("window without a platform window: SafeArea() = %+v, want zero", got)
	}
}
