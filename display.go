package gogpu

import (
	"errors"

	"github.com/gogpu/gpucontext"
	"github.com/trogonengine/platform/internal/platform"
)

// ErrDisplayUnsupported reports a display request this platform has no
// implementation for.
var ErrDisplayUnsupported = errors.New("gogpu: not supported on this platform")

// Monitor describes one connected display.
type Monitor = platform.Monitor

// vsyncOverride is what SetVSync asked for.
type vsyncOverride int32

const (
	vsyncFromConfig vsyncOverride = iota
	vsyncOff
	vsyncOn
)

// SetVSync turns waiting for the display on or off while the app runs. The
// primary window's surface changes with its next frame. Safe for concurrent
// use.
func (a *App) SetVSync(on bool) {
	want := vsyncOff
	if on {
		want = vsyncOn
	}
	a.vsync.Store(int32(want))
}

// VSync reports whether the primary window waits for the display: the last
// SetVSync, or else Config.VSync. Safe for concurrent use.
func (a *App) VSync() bool {
	switch vsyncOverride(a.vsync.Load()) {
	case vsyncOn:
		return true
	case vsyncOff:
		return false
	default:
		return a.config.VSync
	}
}

// Monitors asks the system for the connected displays. It is a round trip to
// the display server, so call it when a menu opens rather than every frame.
// It returns ErrDisplayUnsupported before Run and where the platform can't
// list displays.
func (a *App) Monitors() ([]Monitor, error) {
	lister, ok := a.manager.(platform.MonitorLister)
	if !ok {
		return nil, ErrDisplayUnsupported
	}
	return lister.Monitors()
}

// SetFullscreenOn enters fullscreen on the display with that Monitor.Name. A
// window already fullscreen on another display moves. An error means nothing
// changed, for example because the display was unplugged.
func (a *App) SetFullscreenOn(name string) error {
	window, ok := a.platWindow.(platform.MonitorFullscreener)
	if !ok {
		return ErrDisplayUnsupported
	}
	return window.SetFullscreenOn(name)
}

// KeyLabel returns the character the active keyboard layout prints on a key,
// in upper case, so a prompt can show Z rather than W on a French keyboard. It
// returns "" for keys without one, such as Escape, and where the platform
// can't tell. Call it on the event loop, for example from OnUpdate: the layout
// can change between events.
func (a *App) KeyLabel(key gpucontext.Key) string {
	labels, ok := a.manager.(platform.KeyLabeler)
	if !ok {
		return ""
	}
	return labels.KeyLabel(key)
}
