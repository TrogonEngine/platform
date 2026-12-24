package gogpu

import (
	"testing"
	"time"

	"github.com/trogonengine/platform/input"
	"github.com/trogonengine/platform/internal/platform"
)

// closeRequestedWindow is a platform window whose close was requested: the
// platform sets ShouldClose before the application's close handler runs.
type closeRequestedWindow struct{ mockWindow }

func (*closeRequestedWindow) ShouldClose() bool { return true }

// A close the window's handler vetoed leaves the platform's ShouldClose set;
// the loop must keep running until the application quits.
func TestApp_RunMainLoop_IgnoresPlatformShouldClose(t *testing.T) {
	app := &App{
		manager:       &mockManager{},
		renderLoop:    &mockRenderLoop{},
		platWindow:    &closeRequestedWindow{},
		windowManager: newWindowManager(),
		inputState:    input.New(),
		config:        Config{ContinuousRender: true},
		lastFrame:     time.Now(),
	}
	app.running.Store(true)
	app.invalidator = newInvalidator(func() {})

	frames := 0
	app.onUpdate = func(float64) {
		frames++
		if frames == 3 {
			app.Quit()
		}
	}
	app.runMainLoop()

	if frames != 3 {
		t.Fatalf("frames run = %d, want 3 (the loop ends on Quit, not ShouldClose)", frames)
	}
}

// A redraw requested during a frame whose draw the compositor's frame gate
// blocks must stay pending for the next frame instead of being dropped.
func TestApp_RunFrame_KeepsRedrawRequestedWhileGated(t *testing.T) {
	win := &mockFrameGaterWindow{ready: false}
	mgr := &gateManager{window: win, openAfter: 1 << 30}
	app := &App{
		manager:       mgr,
		renderLoop:    &mockRenderLoop{},
		platWindow:    win,
		windowManager: newWindowManager(),
		lastFrame:     time.Now(),
	}
	app.running.Store(true)
	app.invalidator = newInvalidator(func() {})

	app.onUpdate = func(float64) { app.RequestRedraw() }
	app.runFrame()

	if !app.invalidator.Consume() {
		t.Fatal("redraw requested while the frame gate was closed was dropped")
	}
}

func newVetoingApp(t *testing.T) (*App, platform.WindowID) {
	t.Helper()
	app := &App{
		windowManager:          newWindowManager(),
		renderLoop:             &mockRenderLoop{},
		quitOnLastWindowClosed: false,
	}
	app.running.Store(true)
	pid := platform.NewWindowID()
	app.primaryWindow = &Window{
		id:         app.windowManager.allocate(),
		platformID: pid,
		visible:    true,
		platWindow: &mockWindow{},
		surface:    &RenderTarget{},
	}
	app.primaryPlatformID = pid
	app.windowManager.add(app.primaryWindow)
	app.primaryWindow.SetOnClose(func() bool { return false })
	return app, pid
}

func TestApp_WindowCloseEvent_VetoKeepsPrimary(t *testing.T) {
	app, pid := newVetoingApp(t)
	app.windowCloseEvent(&platform.Event{Type: platform.EventClose, WindowID: pid})
	if app.primaryWindow == nil || !app.running.Load() {
		t.Fatal("vetoed close removed the primary window or stopped the app")
	}
}

// A lost display connection cannot be vetoed: the app stops even when the
// close handler refuses and QuitOnLastWindowClosed is off.
func TestApp_WindowCloseEvent_ForcedIgnoresVeto(t *testing.T) {
	app, pid := newVetoingApp(t)
	app.windowCloseEvent(&platform.Event{Type: platform.EventClose, WindowID: pid, Forced: true})
	if app.primaryWindow != nil {
		t.Error("forced close kept the primary window")
	}
	if app.running.Load() {
		t.Error("forced close of the primary window left the app running")
	}
}

func TestNativeCloseApprovalIsFinal(t *testing.T) {
	app, pid := newVetoingApp(t)
	calls := 0
	app.primaryWindow.SetOnClose(func() bool {
		calls++
		return calls == 1
	})
	if !app.primaryWindow.safeOnClose() {
		t.Fatal("native close rejected")
	}
	app.windowCloseEvent(&platform.Event{Type: platform.EventClose, WindowID: pid, CloseApproved: true})
	if calls != 1 || app.primaryWindow != nil || !app.running.Load() {
		t.Fatalf("approved close: %d callbacks, window kept %v, running %v", calls, app.primaryWindow != nil, app.running.Load())
	}
}
