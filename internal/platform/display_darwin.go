//go:build darwin && !ios

package platform

import (
	"fmt"
	"math"

	"github.com/trogonengine/platform/internal/platform/darwin"
)

var (
	_ MonitorLister       = (*darwinPlatform)(nil)
	_ MonitorFullscreener = (*darwinPlatformWindow)(nil)
)

// Monitors lists the NSScreens. Names are the screens' localized names;
// X and Y are the top-left corner in the desktop's points (CoreGraphics
// global coordinates, origin at the top left of the primary screen), and
// Width and Height the backing size in pixels. Call it on the main thread.
func (p *darwinPlatform) Monitors() ([]Monitor, error) {
	screens := darwin.Screens()
	monitors := make([]Monitor, len(screens))
	primaryHeight := 0.0
	for _, s := range screens {
		if s.Primary {
			primaryHeight = s.Frame.Size.Height
		}
	}
	for i, s := range screens {
		monitors[i] = screenMonitor(s, primaryHeight)
	}
	return monitors, nil
}

// screenMonitor converts a screen to a Monitor; primaryHeight is the height
// of the primary screen, against which Cocoa's bottom-left Y is flipped.
func screenMonitor(s darwin.Screen, primaryHeight float64) Monitor {
	scale := s.Scale
	if scale <= 0 {
		scale = 1
	}
	f := s.Frame
	return Monitor{
		Name:        s.Name,
		X:           int(math.Round(f.Origin.X)),
		Y:           int(math.Round(primaryHeight - f.Origin.Y - f.Size.Height)),
		Width:       int(math.Round(f.Size.Width * scale)),
		Height:      int(math.Round(f.Size.Height * scale)),
		RefreshRate: s.RefreshRate,
		Primary:     s.Primary,
	}
}

// SetFullscreenOn enters native fullscreen, the one SetFullscreen enters, on
// the named screen. A window fullscreen on another screen leaves fullscreen
// and enters it again there once AppKit has finished the exit animation.
func (dw *darwinPlatformWindow) SetFullscreenOn(name string) error {
	if dw.window == nil {
		return fmt.Errorf("darwin: no window")
	}
	for _, s := range darwin.Screens() {
		if s.Name == name {
			return dw.window.FullScreenOn(s.DisplayID)
		}
	}
	return fmt.Errorf("darwin: no screen %q", name)
}
