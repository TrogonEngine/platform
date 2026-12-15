package gogpu

import (
	"errors"
	"testing"

	"github.com/gogpu/gpucontext"
	wgpu "github.com/trogonengine/gpu"
)

func TestSetVSyncOverridesConfig(t *testing.T) {
	app := NewApp(DefaultConfig().WithVSync(true))
	if !app.VSync() {
		t.Error("VSync() is false before SetVSync, want the configured true")
	}
	app.SetVSync(false)
	if app.VSync() {
		t.Error("VSync() is true after SetVSync(false)")
	}
	app.SetVSync(true)
	if !app.VSync() {
		t.Error("VSync() is false after SetVSync(true)")
	}
}

func TestRendererSetVSync(t *testing.T) {
	var fail error
	configures := 0
	old := configureRenderTargetFn
	configureRenderTargetFn = func(*RenderTarget, *wgpu.Device, *wgpu.Adapter) error {
		configures++
		return fail
	}
	t.Cleanup(func() { configureRenderTargetFn = old })

	r := &Renderer{}
	r.setVSync(nil, true) // no window yet

	ws := &RenderTarget{surface: &wgpu.Surface{}, state: SurfaceReady, width: 800, height: 600}
	r.setVSync(ws, true)
	if !ws.vsync || configures != 0 {
		t.Errorf("unconfigured surface: vsync %v after %d configures, want true after none", ws.vsync, configures)
	}

	ws.state = SurfaceConfigured
	r.setVSync(ws, true)
	if configures != 0 {
		t.Errorf("setting the same value configured the surface %d times", configures)
	}
	r.setVSync(ws, false)
	if ws.vsync || configures != 1 || ws.state != SurfaceConfigured {
		t.Errorf("switch: vsync %v, %d configures, state %v", ws.vsync, configures, ws.state)
	}

	// A failed switch must not leave a surface that claims to be configured,
	// and the next frame's resize to the same size must retry it.
	fail = errors.New("refused")
	r.setVSync(ws, true)
	if ws.state != SurfaceReady {
		t.Errorf("state after a failed switch is %v, want SurfaceReady", ws.state)
	}
	fail = nil
	ws.resize(800, 600, nil, nil)
	if ws.state != SurfaceConfigured || configures != 3 {
		t.Errorf("after the retry: state %v, %d configures", ws.state, configures)
	}
}

func TestDisplayCallsWithoutPlatform(t *testing.T) {
	app := NewApp(DefaultConfig())
	if _, err := app.Monitors(); !errors.Is(err, ErrDisplayUnsupported) {
		t.Errorf("Monitors: %v, want ErrDisplayUnsupported", err)
	}
	if err := app.SetFullscreenOn("DP-1"); !errors.Is(err, ErrDisplayUnsupported) {
		t.Errorf("SetFullscreenOn: %v, want ErrDisplayUnsupported", err)
	}
	if got := app.KeyLabel(gpucontext.KeyW); got != "" {
		t.Errorf("KeyLabel: %q, want none", got)
	}
}
