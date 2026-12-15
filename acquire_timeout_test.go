package gogpu

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/gogpu/wgpu"
)

// fakeSwapchain counts the acquires and configures of the surfaces of a test.
type fakeSwapchain struct {
	acquires, configures int
	acquireErr           error // the answer of every acquire
}

// newFakeSwapchain replaces the acquire and configure of every surface for the
// rest of the test.
func newFakeSwapchain(t *testing.T, acquireErr error) *fakeSwapchain {
	t.Helper()
	fake := &fakeSwapchain{acquireErr: acquireErr}
	oldAcquire, oldConfigure := acquireSurfaceTextureFn, configureRenderTargetFn
	acquireSurfaceTextureFn = func(*wgpu.Surface) (*wgpu.SurfaceTexture, bool, error) {
		fake.acquires++
		if fake.acquireErr == nil {
			return &wgpu.SurfaceTexture{}, false, nil // has no view: the frame ends here
		}
		return nil, false, fake.acquireErr
	}
	configureRenderTargetFn = func(*RenderTarget, *wgpu.Device, *wgpu.Adapter) error {
		fake.configures++
		return nil
	}
	t.Cleanup(func() { acquireSurfaceTextureFn, configureRenderTargetFn = oldAcquire, oldConfigure })
	return fake
}

func configuredTestTarget() *RenderTarget {
	return &RenderTarget{
		renderer: &Renderer{},
		surface:  &wgpu.Surface{},
		state:    SurfaceConfigured,
		width:    800,
		height:   600,
	}
}

// newOnDemandApp returns an App that draws on demand, with no redraw pending.
func newOnDemandApp() *App {
	return &App{
		renderLoop:  &mockRenderLoop{},
		renderer:    &Renderer{},
		invalidator: newInvalidator(func() {}),
	}
}

// warnRecords returns what is logged at warning level and above through
// slog.Default for the rest of the test.
func warnRecords(t *testing.T) *bytes.Buffer {
	t.Helper()
	var records bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&records, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &records
}

// A swapchain with no free image in time is healthy. The frame is skipped as a
// whole, after one wait, and an app that draws on demand keeps its redraw: it
// already consumed the invalidation, so nothing else would draw the frame. Only
// a second timeout in a row reconfigures the surface.
func TestAcquireTimeoutSkipsTheFrameAndKeepsTheRedraw(t *testing.T) {
	records := errorRecords(t)
	fake := newFakeSwapchain(t, fmt.Errorf("acquire: %w", wgpu.ErrTimeout))
	ws := configuredTestTarget()
	app := newOnDemandApp()
	tex := &Texture{texture: newMockWgpuTexture(), width: 8, height: 8}
	draw := func(ctx *Context) {
		ctx.Clear(0, 0, 0, 1)
		if view := ctx.SurfaceView(); view != nil {
			t.Error("SurfaceView of a skipped frame is not nil")
		}
		if enc := ctx.CommandEncoder(); enc != nil {
			t.Error("CommandEncoder of a skipped frame is not nil")
		}
		if err := ctx.DrawTexture(tex, 0, 0); err != nil {
			t.Errorf("DrawTexture on a skipped frame: %v", err)
		}
		if err := ctx.PresentTexture(tex); !errors.Is(err, wgpu.ErrTimeout) {
			t.Errorf("PresentTexture on a skipped frame = %v, want one matching wgpu.ErrTimeout", err)
		}
	}

	for i, configures := range []int{0, 1, 1, 2} {
		frame := i + 1
		app.renderFrameGPU([]windowFrame{{window: &Window{surface: ws}, onDraw: draw, scale: 1}})
		if fake.acquires != frame {
			t.Fatalf("%d acquires after %d frames, want one wait per frame", fake.acquires, frame)
		}
		if !app.invalidator.Consume() {
			t.Fatalf("frame %d timed out and left no redraw pending", frame)
		}
		if fake.configures != configures {
			t.Errorf("%d configures after %d timeouts in a row, want %d", fake.configures, frame, configures)
		}
	}
	if ws.state != SurfaceConfigured {
		t.Errorf("state after a timeout = %v, want SurfaceConfigured", ws.state)
	}
	if records.Len() != 0 {
		t.Errorf("a timeout logged an error: %s", records)
	}
}

// An image between two timeouts shows that the compositor is only slow, so the
// surface is left alone. The manual BeginFrame path has no per-frame reset of
// its own.
func TestBeginFrameTimeoutsWithAnImageBetweenDoNotReconfigure(t *testing.T) {
	fake := newFakeSwapchain(t, nil)
	ws := configuredTestTarget()
	for i, err := range []error{wgpu.ErrTimeout, nil, wgpu.ErrTimeout, nil, wgpu.ErrTimeout} {
		fake.acquireErr = err
		ws.beginFrame(nil, nil, nil)
		if fake.acquires != i+1 {
			t.Fatalf("%d acquires after %d frames, want one each", fake.acquires, i+1)
		}
	}
	if fake.configures != 0 {
		t.Errorf("timeouts with an image between them reconfigured the surface %d times, want 0", fake.configures)
	}
}

// A compositor that keeps every image is only woken by a new swapchain. If that
// cannot be configured, the surface is handled as after an outdated one.
func TestRepeatedTimeoutsHandleAFailedReconfigure(t *testing.T) {
	newFakeSwapchain(t, wgpu.ErrTimeout)
	configureRenderTargetFn = func(*RenderTarget, *wgpu.Device, *wgpu.Adapter) error {
		return wgpu.ErrSurfaceZeroArea
	}
	ws := configuredTestTarget()
	for range maxAcquireTimeoutRun {
		ws.recoverFromAcquireError(wgpu.ErrTimeout, nil, nil)
	}
	if ws.state != SurfaceReady {
		t.Errorf("state = %v, want SurfaceReady, waiting for the window to be restored", ws.state)
	}
}

// Every other acquire error recovers as it did before timeouts had a case.
func TestAcquireErrorsOtherThanTimeoutsStillRecover(t *testing.T) {
	for _, test := range []struct {
		name       string
		err        error
		configures int
		state      SurfaceState
		logsError  bool
	}{
		{"outdated", wgpu.ErrSurfaceOutdated, 1, SurfaceConfigured, false},
		{"lost", wgpu.ErrSurfaceLost, 0, SurfaceLost, true},
		{"device lost", wgpu.ErrDeviceLost, 1, SurfaceConfigured, true},
		{"unknown", errors.New("broken swapchain"), 1, SurfaceConfigured, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			records := errorRecords(t)
			fake := newFakeSwapchain(t, fmt.Errorf("acquire: %w", test.err))
			ws := configuredTestTarget()
			app := newOnDemandApp()

			app.renderFrameGPU([]windowFrame{{
				window: &Window{surface: ws},
				onDraw: func(ctx *Context) { ctx.MarkPreserveContent() },
				scale:  1,
			}})

			if fake.configures != test.configures {
				t.Errorf("configured %d times, want %d", fake.configures, test.configures)
			}
			if ws.state != test.state {
				t.Errorf("state = %v, want %v", ws.state, test.state)
			}
			if logged := records.Len() != 0; logged != test.logsError {
				t.Errorf("logged an error: %v, want %v (%s)", logged, test.logsError, records)
			}
			if !app.invalidator.Consume() {
				t.Error("no redraw is pending for the frame that was not drawn")
			}
		})
	}
}

// A present that finds the surface outdated draws the frame again at once. If
// that second acquire times out, the frame is still owed.
func TestRenderAgainAfterOutdatedPresentKeepsTheRedrawOnTimeout(t *testing.T) {
	fake := newFakeSwapchain(t, wgpu.ErrTimeout)
	oldPresent := presentSurfaceTextureFn
	presentSurfaceTextureFn = func(*wgpu.Surface, *wgpu.SurfaceTexture, []image.Rectangle) error {
		return wgpu.ErrSurfaceOutdated
	}
	t.Cleanup(func() { presentSurfaceTextureFn = oldPresent })
	ws := configuredTestTarget()
	ws.platWindow = &mockWindow{width: 800, height: 600}
	app := newOnDemandApp()
	draws := 0

	app.renderFrameGPU([]windowFrame{{
		window: &Window{surface: ws},
		onDraw: func(ctx *Context) {
			draws++
			if draws == 1 { // this one gets an image
				ws.frameStarted = true
				ws.currentSurfaceTexture = &wgpu.SurfaceTexture{}
				return
			}
			ctx.MarkPreserveContent()
		},
		scale: 1,
	}})

	if draws != 2 || fake.acquires != 1 {
		t.Fatalf("%d draws and %d acquires, want 2 and 1", draws, fake.acquires)
	}
	if !app.invalidator.Consume() {
		t.Error("the frame was neither presented nor queued again")
	}
}

// A surface that never gets an image leaves a trace, but not one per frame.
func TestAcquireTimeoutsWarnOncePerInterval(t *testing.T) {
	newFakeSwapchain(t, wgpu.ErrTimeout)
	records := warnRecords(t)
	ws := configuredTestTarget()
	warnings := func() int { return strings.Count(records.String(), "level=WARN") }

	for range 5 {
		ws.recoverFromAcquireError(wgpu.ErrTimeout, nil, nil)
	}
	if got := warnings(); got != 1 {
		t.Fatalf("5 timeouts in a row logged %d warnings, want 1: %s", got, records)
	}

	ws.acquireTimeoutLogged = ws.acquireTimeoutLogged.Add(-acquireTimeoutLogInterval)
	ws.recoverFromAcquireError(wgpu.ErrTimeout, nil, nil)
	if got := warnings(); got != 2 {
		t.Fatalf("a timeout after the interval logged %d warnings in all, want 2: %s", got, records)
	}
	if !strings.Contains(records.String(), "skipped=5") {
		t.Errorf("the second warning does not count the 5 frames skipped since the first: %s", records)
	}
	if time.Since(ws.acquireTimeoutLogged) > time.Minute {
		t.Error("the second warning did not restart the interval")
	}
}
