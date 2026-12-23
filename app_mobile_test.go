package gogpu

import (
	"errors"
	"testing"
	"time"

	wgpu "github.com/trogonengine/gpu"
	"github.com/trogonengine/platform/internal/platform"
)

// releasingWindow records SurfaceReleased, as the Android window does.
type releasingWindow struct {
	mockWindow
	released int
}

func (w *releasingWindow) SurfaceReleased() { w.released++ }

var _ platform.SurfaceReleaser = (*releasingWindow)(nil)

// newMobileApp returns an app with a primary window on win whose render
// target has no surface yet, and a renderer without a device.
func newMobileApp(win platform.PlatformWindow) (*App, platform.WindowID) {
	r := &Renderer{}
	ws := &RenderTarget{renderer: r, platWindow: win, state: SurfaceConfigured}
	r.primary = ws
	app := &App{
		windowManager: newWindowManager(),
		renderLoop:    &mockRenderLoop{},
		renderer:      r,
		platWindow:    win,
		lifecycle:     AppRunning,
	}
	id := platform.NewWindowID()
	app.primaryWindow = &Window{id: app.windowManager.allocate(), platformID: id, platWindow: win, surface: ws, visible: true}
	app.windowManager.add(app.primaryWindow)
	app.invalidator = newInvalidator(func() {})
	return app, id
}

func TestApp_SuspendResumeLowMemory(t *testing.T) {
	app, id := newMobileApp(&mockWindow{})
	var calls []string
	app.OnSuspended(func() { calls = append(calls, "suspended") })
	app.OnResumed(func() { calls = append(calls, "resumed") })
	app.OnMemoryWarning(func() { calls = append(calls, "memory") })

	app.classifyEvent(&platform.Event{Type: platform.EventSuspended, WindowID: id}, nil, nil)
	if app.Lifecycle() != AppSuspended {
		t.Fatalf("lifecycle after suspend = %v", app.Lifecycle())
	}
	app.classifyEvent(&platform.Event{Type: platform.EventLowMemory}, nil, nil)
	app.invalidator.Consume()
	resumed := time.Now()
	app.lastFrame = resumed.Add(-time.Hour)
	app.classifyEvent(&platform.Event{Type: platform.EventResumed, WindowID: id}, nil, nil)
	if app.lastFrame.Before(resumed) {
		t.Fatal("first delta still includes time in background")
	}
	if app.Lifecycle() != AppRunning {
		t.Fatalf("lifecycle after resume = %v", app.Lifecycle())
	}
	if !app.invalidator.Consume() {
		t.Error("resume did not request a frame")
	}
	if want := []string{"suspended", "memory", "resumed"}; len(calls) != 3 || calls[0] != want[0] || calls[1] != want[1] || calls[2] != want[2] {
		t.Errorf("callbacks %v, want %v", calls, want)
	}
}

func TestApp_SurfaceDestroyedReleasesThenAcknowledges(t *testing.T) {
	win := &releasingWindow{}
	app, id := newMobileApp(win)
	ws := app.primaryWindow.surface
	ws.frameStarted = true

	var order []string
	app.OnSurfaceDestroyed(func() {
		order = append(order, "callback")
		if win.released != len(order)-1 {
			t.Error("the platform was told before the app dropped its surfaces")
		}
	})
	app.classifyEvent(&platform.Event{Type: platform.EventSurfaceDestroyed, WindowID: id}, nil, nil)

	if win.released != 1 {
		t.Fatalf("SurfaceReleased called %d times, want 1", win.released)
	}
	if ws.state != SurfaceNone || ws.surface != nil || ws.frameStarted {
		t.Errorf("render target after release: state %v surface %v frameStarted %v", ws.state, ws.surface, ws.frameStarted)
	}
	if len(order) != 1 {
		t.Errorf("OnSurfaceDestroyed called %d times, want 1", len(order))
	}
	if ws.CanRender() {
		t.Error("a released target can render")
	}

	// An event without a window ID concerns the primary window.
	app.classifyEvent(&platform.Event{Type: platform.EventSurfaceDestroyed}, nil, nil)
	if win.released != 2 {
		t.Errorf("SurfaceReleased called %d times for the ID-less event, want 2", win.released)
	}
}

func TestApp_SurfaceDestroyedWithoutWindowStillCallsBack(t *testing.T) {
	app := &App{windowManager: newWindowManager(), renderLoop: &mockRenderLoop{}}
	called := false
	app.OnSurfaceDestroyed(func() { called = true })
	app.classifyEvent(&platform.Event{Type: platform.EventSurfaceDestroyed}, nil, nil)
	if !called {
		t.Error("OnSurfaceDestroyed not called")
	}
}

func TestApp_SurfaceCreatedRebuildsReleasedSurface(t *testing.T) {
	app, id := newMobileApp(&mockWindow{})
	ws := app.primaryWindow.surface
	ws.state = SurfaceNone

	old := recreateSurfaceFn
	defer func() { recreateSurfaceFn = old }()
	rebuilt := 0
	recreateSurfaceFn = func(target *RenderTarget) error {
		if target != ws {
			t.Error("rebuilt another target")
		}
		rebuilt++
		target.state = SurfaceConfigured
		return nil
	}
	available := 0
	app.OnSurfaceAvailable(func() { available++ })

	app.classifyEvent(&platform.Event{Type: platform.EventSurfaceCreated, WindowID: id}, nil, nil)
	if rebuilt != 1 || available != 1 {
		t.Fatalf("rebuilt %d, surface-available callbacks %d, want 1 and 1", rebuilt, available)
	}
	if !app.invalidator.Consume() {
		t.Error("no frame requested for the new surface")
	}

	// The startup window: the renderer already has its surface.
	ws.surface = &wgpu.Surface{}
	app.classifyEvent(&platform.Event{Type: platform.EventSurfaceCreated, WindowID: id}, nil, nil)
	if rebuilt != 1 || available != 1 {
		t.Errorf("an existing surface was rebuilt: rebuilt %d, callbacks %d", rebuilt, available)
	}
}

func TestApp_SurfaceCreatedFailureStartsRecovery(t *testing.T) {
	app, id := newMobileApp(&mockWindow{})
	ws := app.primaryWindow.surface
	ws.state = SurfaceNone

	old := recreateSurfaceFn
	defer func() { recreateSurfaceFn = old }()
	errNoSurface := errors.New("no surface")
	recreateSurfaceFn = func(*RenderTarget) error { return errNoSurface }

	app.classifyEvent(&platform.Event{Type: platform.EventSurfaceCreated, WindowID: id}, nil, nil)
	if ws.state != SurfaceLost {
		t.Errorf("state after failed rebuild = %v, want SurfaceLost", ws.state)
	}
	if surf, _ := app.renderer.ConsumeLoss(); !errors.Is(surf, errNoSurface) {
		t.Errorf("recorded loss = %v, want the rebuild error", surf)
	}
}

// waitCountingManager counts WaitEvents calls.
type waitCountingManager struct {
	mockManager
	waits int
}

func (m *waitCountingManager) WaitEvents() { m.waits++ }

func TestApp_RunFrameSuspendedSkipsUpdateAndDraw(t *testing.T) {
	mgr := &waitCountingManager{}
	app := &App{
		manager:       mgr,
		renderLoop:    &mockRenderLoop{},
		windowManager: newWindowManager(),
		config:        Config{ContinuousRender: true},
		lifecycle:     AppSuspended,
		lastFrame:     time.Now(),
	}
	app.invalidator = newInvalidator(func() {})
	updates := 0
	app.onUpdate = func(float64) { updates++ }

	app.runFrame()
	if mgr.waits != 1 || updates != 0 {
		t.Errorf("suspended frame: %d waits, %d updates; want 1 and 0", mgr.waits, updates)
	}

	app.lifecycle = AppRunning
	app.runFrame()
	if updates != 1 {
		t.Errorf("running frame: %d updates, want 1", updates)
	}
}

func TestRenderTarget_ResizeWithoutSurfaceWaits(t *testing.T) {
	old := configureRenderTargetFn
	defer func() { configureRenderTargetFn = old }()
	configured := 0
	configureRenderTargetFn = func(*RenderTarget, *wgpu.Device, *wgpu.Adapter) error { configured++; return nil }

	ws := &RenderTarget{width: 100, height: 100, state: SurfaceNone}
	ws.resize(200, 300, nil, nil)
	if configured != 0 || ws.state != SurfaceNone {
		t.Errorf("resize without a surface configured %d times, state %v", configured, ws.state)
	}
}
