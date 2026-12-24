package gogpu

import (
	"errors"
	"fmt"
	"image"
	"slices"
	"testing"
	"time"

	wgpu "github.com/trogonengine/gpu"
	"github.com/trogonengine/platform/internal/platform"
)

// generatorApp is latencyApp with a swapchain whose images are written down.
// Its log is only read after joinPresent, as the last present of a frame runs
// on its own goroutine.
func generatorApp(t *testing.T) (*App, *RenderTarget, *[]string, map[string]error) {
	t.Helper()
	app, ws, _, log := latencyApp(t)
	fails := map[string]error{}
	oldAcquire, oldSupported, oldFinished := acquireImageFn, frameGenerationSupported, gpuFinished
	t.Cleanup(func() { acquireImageFn, frameGenerationSupported, gpuFinished = oldAcquire, oldSupported, oldFinished })
	frameGenerationSupported = func(*Renderer) bool { return true }
	held := false
	acquireImageFn = func(ws *RenderTarget, _ platform.PlatformWindow, _ *wgpu.Device, _ *wgpu.Adapter) bool {
		if held {
			t.Error("a second image while one waits for its present")
		}
		*log = append(*log, "acquire")
		if fails["acquire"] != nil {
			return false
		}
		held, ws.currentSurfaceTexture = true, &wgpu.SurfaceTexture{}
		return true
	}
	gpuFinished = func(*Renderer, uint64) { *log = append(*log, "ready") }
	presentSurfaceTextureFn = func(_ *wgpu.Surface, _ *wgpu.SurfaceTexture, damage []image.Rectangle) error {
		held = false
		if damage != nil {
			t.Errorf("only %v is presented", damage)
		}
		*log = append(*log, "present")
		return fails["present"]
	}
	return app, ws, log, fails
}

func TestGeneratedFrameOrder(t *testing.T) {
	app, ws, log, _ := generatorApp(t)
	picture := &wgpu.TextureView{}
	app.SetFrameGenerator(func(*wgpu.TextureView, uint32, uint32) *wgpu.TextureView {
		*log = append(*log, "generate")
		return picture
	})
	frame := func() []string {
		app.runFrame()
		if err := ws.joinPresent(); err != nil {
			t.Fatal(err)
		}
		out := slices.Compact(slices.Clone(*log))
		*log = (*log)[:0]
		return out
	}
	both := []string{"events", "update", "draw", "generate", "acquire", "present", "acquire", "ready", "present"}
	if got := frame(); !slices.Equal(got, both) {
		t.Errorf("a generated picture and its frame: %q, want %q", got, both)
	}
	frame()
	if gap, interval := app.GeneratedPacing(); gap <= 0 || interval <= 0 {
		t.Errorf("pacing of two frames: %v of %v", gap, interval)
	}
	picture = nil
	alone := []string{"events", "update", "draw", "generate", "acquire", "present"}
	if got := frame(); !slices.Equal(got, alone) {
		t.Errorf("a frame alone: %q, want %q", got, alone)
	}
	picture = &wgpu.TextureView{}

	// The markers keep the generated picture out of the frame's times.
	app.SetLatencyMode(wgpu.LatencyMode{LowLatency: true})
	want := []string{"", "acquire", "present", "", "acquire", "rendered", "ready", "present"}
	if got := frame(); len(got) < len(want) || !slices.Equal(got[len(got)-len(want):], want) {
		t.Errorf("with markers: %q, want it to end in %q", got, want)
	}
	app.SetLatencyMode(wgpu.LatencyMode{})
	frame()

	app.SetFrameGenerator(nil)
	plain := []string{"events", "update", "draw", "present"}
	if got := frame(); !slices.Equal(got, plain) || ws.generating() {
		t.Errorf("without a generator: %q, want %q", got, plain)
	}
	if gap, interval := app.GeneratedPacing(); gap != 0 || interval != 0 {
		t.Errorf("pacing without a generator: %v of %v", gap, interval)
	}
}

// Nothing may touch the surface while the present of a frame is pending.
func TestGeneratedFrameJoinsBeforeSurfaceChanges(t *testing.T) {
	for name, change := range map[string]func(*App, *RenderTarget){
		"configure": func(_ *App, ws *RenderTarget) {
			defer func() { _ = recover() }() // there is no device to configure with
			_ = ws.configure(nil, nil)
		},
		"minimize":        func(_ *App, ws *RenderTarget) { ws.resize(0, 0, nil, nil) },
		"release":         func(_ *App, ws *RenderTarget) { ws.destroy() },
		"other generator": func(a *App, _ *RenderTarget) { a.SetFrameGenerator(nil); a.applyFrameGenerator() },
		"latency mode": func(a *App, _ *RenderTarget) {
			a.SetLatencyMode(wgpu.LatencyMode{Track: true})
			a.beginLatencyFrame()
		},
	} {
		t.Run(name, func(t *testing.T) {
			app, ws, _, _ := generatorApp(t)
			app.SetFrameGenerator(func(*wgpu.TextureView, uint32, uint32) *wgpu.TextureView { return &wgpu.TextureView{} })
			finish := make(chan struct{})
			gpuFinished = func(*Renderer, uint64) { <-finish }
			app.runFrame()
			if ws.generated.pending == nil {
				t.Fatal("no present is pending")
			}
			time.AfterFunc(20*time.Millisecond, func() { close(finish) })
			change(app, ws)
			select {
			case <-finish:
			default:
				t.Error("the change did not wait for the present")
			}
			if ws.generated.pending != nil {
				t.Error("a present is still pending")
			}
		})
	}
}

func TestGeneratedFrameFailures(t *testing.T) {
	app, ws, log, fails := generatorApp(t)
	configures := 0
	configureRenderTargetFn = func(*RenderTarget, *wgpu.Device, *wgpu.Adapter) error {
		configures++
		return nil
	}
	app.SetFrameGenerator(func(*wgpu.TextureView, uint32, uint32) *wgpu.TextureView { return &wgpu.TextureView{} })
	app.runFrame()
	_ = ws.joinPresent()

	// An outdated surface is found when the generated picture is presented. The
	// frame itself then goes out on the new swapchain, without waiting.
	*log = (*log)[:0]
	fails["present"] = fmt.Errorf("present: %w", wgpu.ErrSurfaceOutdated)
	app.runFrame()
	if configures == 0 || ws.generated.pending != nil {
		t.Errorf("%d configures, pending %v", configures, ws.generated.pending != nil)
	}

	// Or by the pending present, which the next frame joins.
	delete(fails, "present")
	app.runFrame()
	if err := ws.joinPresent(); err != nil {
		t.Fatal(err)
	}
	configures = 0
	broken := make(chan error, 1)
	broken <- fmt.Errorf("present: %w", wgpu.ErrSurfaceOutdated)
	ws.generated.pending = broken
	app.runFrame()
	if configures != 1 {
		t.Errorf("%d configures after the pending present failed, want 1", configures)
	}
	_ = ws.joinPresent()

	// No image: the frame is asked for again, and the loop goes on.
	fails["acquire"] = errors.New("no image")
	app.invalidator.Consume()
	app.runFrame()
	if !app.invalidator.Consume() || ws.generated.pending != nil {
		t.Error("a frame without an image was not asked for again")
	}
	delete(fails, "acquire")
	app.runFrame()
	if ws.generated.pending == nil {
		t.Error("the window did not recover")
	}
	_ = ws.joinPresent()
}

func TestFrameGeneratorUnsupported(t *testing.T) {
	app, ws, _, _ := generatorApp(t)
	frameGenerationSupported = func(*Renderer) bool { return false }
	app.SetFrameGenerator(func(*wgpu.TextureView, uint32, uint32) *wgpu.TextureView {
		t.Error("called")
		return nil
	})
	records := warnRecords(t)
	app.runFrame()
	app.runFrame()
	if app.FrameGenerationSupported() || ws.generating() || records.String() == "" {
		t.Error("accepted on a backend that cannot pace it, or refused in silence")
	}
}

func TestGeneratedFramePace(t *testing.T) {
	var g frameGeneration
	now := time.Now()
	step := func(d time.Duration) time.Duration { now = now.Add(d); return g.pace(now) }
	if d := step(0); d != 0 {
		t.Errorf("the first frame waits %v", d)
	}
	for range 20 {
		step(10 * time.Millisecond)
	}
	if d := step(10 * time.Millisecond); d < 4900*time.Microsecond || d > 5100*time.Microsecond {
		t.Errorf("frames of 10 ms wait %v, want half of it", d)
	}
	if d := step(30 * time.Millisecond); d > 8*time.Millisecond {
		t.Errorf("one slow frame makes the next wait %v", d)
	}
	g.ready = time.Time{} // a cut
	if d := step(time.Hour); d == 0 {
		t.Error("a cut forgets the frame rate")
	}
	if d := step(time.Second); d != 0 {
		t.Errorf("after a second without frames the next waits %v", d)
	}
}
