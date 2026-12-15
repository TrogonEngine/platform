package platform

import "github.com/gogpu/gpucontext"

// Monitor describes one connected display.
type Monitor struct {
	// Name identifies the display while it stays connected, such as "DP-1".
	Name string
	// X and Y are the top left corner in the desktop's own coordinates.
	X, Y int
	// Width and Height are the size of the current mode in pixels.
	Width, Height int
	// RefreshRate is in hertz, or 0 when the system does not report it.
	RefreshRate float64
	// Primary reports the display the desktop treats as its main one.
	Primary bool
}

// MonitorLister is implemented by a PlatformManager that can list displays.
type MonitorLister interface {
	// Monitors asks the system for the connected displays. It is a round trip
	// to the display server: call it when a menu opens, not every frame.
	Monitors() ([]Monitor, error)
}

// MonitorFullscreener is implemented by a PlatformWindow that can go
// fullscreen on a chosen display.
type MonitorFullscreener interface {
	// SetFullscreenOn enters fullscreen on the named display, moving a window
	// that is already fullscreen on another one.
	SetFullscreenOn(name string) error
}

// KeyLabeler is implemented by a PlatformManager that knows the keyboard
// layout.
type KeyLabeler interface {
	// KeyLabel returns what the active layout prints on a key, or "" when the
	// key types no visible character. Call it on the event loop's thread.
	KeyLabel(key gpucontext.Key) string
}
