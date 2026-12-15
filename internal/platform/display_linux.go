//go:build linux

package platform

import (
	"fmt"
	"sync"

	"github.com/gogpu/gpucontext"
	"github.com/trogonengine/platform/internal/platform/wayland"
	"github.com/trogonengine/platform/internal/platform/x11"
)

var (
	_ MonitorLister       = (*x11Platform)(nil)
	_ MonitorLister       = (*waylandPlatform)(nil)
	_ KeyLabeler          = (*x11Platform)(nil)
	_ KeyLabeler          = (*waylandPlatform)(nil)
	_ MonitorFullscreener = (*x11PlatformWindow)(nil)
	_ MonitorFullscreener = (*waylandPlatformWindow)(nil)
)

// Monitors lists the RANDR monitors.
func (p *x11Platform) Monitors() ([]Monitor, error) {
	found, err := p.inner.Monitors()
	if err != nil {
		return nil, err
	}
	monitors := make([]Monitor, 0, len(found))
	for _, m := range found {
		monitors = append(monitors, Monitor{
			Name: m.Name, X: int(m.X), Y: int(m.Y),
			Width: int(m.Width), Height: int(m.Height),
			RefreshRate: m.RefreshRate, Primary: m.Primary,
		})
	}
	return monitors, nil
}

// Monitors lists the compositor's outputs. Wayland has no primary display.
func (p *waylandPlatform) Monitors() ([]Monitor, error) {
	outputs, err := wayland.ListOutputs()
	if err != nil {
		return nil, err
	}
	monitors := make([]Monitor, 0, len(outputs))
	for _, o := range outputs {
		monitors = append(monitors, Monitor{
			Name: o.Name, X: int(o.X), Y: int(o.Y),
			Width: int(o.Width), Height: int(o.Height),
			RefreshRate: float64(o.Refresh) / 1000,
		})
	}
	return monitors, nil
}

func (w *x11PlatformWindow) SetFullscreenOn(name string) error {
	return w.inner().SetFullscreenOn(name)
}

// SetFullscreenOn enters fullscreen on the named output.
func (p *waylandPlatform) SetFullscreenOn(name string) error {
	outputs, err := wayland.ListOutputs()
	if err != nil {
		return err
	}
	for _, o := range outputs {
		if o.Name != name {
			continue
		}
		if p.libwl == nil {
			return fmt.Errorf("wayland: no window to make fullscreen")
		}
		if err := p.libwl.SetFullscreenOn(o.Global, o.Version); err != nil {
			return err
		}
		w := p.primary
		w.eventMu.Lock()
		w.fullscreen = true
		w.eventMu.Unlock()
		return nil
	}
	return fmt.Errorf("wayland: no output %q", name)
}

// evdevByKey inverts evdevToKey. Where two keycodes give one key, the lower
// one wins: it is the one on the main block.
var evdevByKey = sync.OnceValue(func() map[gpucontext.Key]uint32 {
	codes := map[gpucontext.Key]uint32{}
	for code := uint32(255); code > 0; code-- {
		if key := evdevToKey(code); key != gpucontext.KeyUnknown {
			codes[key] = code
		}
	}
	return codes
})

// KeyLabel reads the X server's keyboard mapping.
func (p *x11Platform) KeyLabel(key gpucontext.Key) string {
	code, ok := evdevByKey()[key]
	if !ok {
		return ""
	}
	return p.inner.KeyLabel(uint8(code)) //nolint:gosec // G115: codes are 1 to 255
}

// KeyLabel reads the compositor's keymap, when libxkbcommon is there to.
func (p *waylandPlatform) KeyLabel(key gpucontext.Key) string {
	code, ok := evdevByKey()[key]
	if !ok || p.primary == nil {
		return ""
	}
	labels, ok := p.primary.xkb.(interface{ KeyWithoutModifiers(keycode uint32) uint32 })
	if !ok {
		return ""
	}
	return x11.KeysymLabel(x11.Keysym(labels.KeyWithoutModifiers(code)))
}

func (w *waylandPlatformWindow) SetFullscreenOn(name string) error {
	return w.platform.SetFullscreenOn(name)
}
