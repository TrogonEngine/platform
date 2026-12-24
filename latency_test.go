package gogpu

import (
	"errors"
	"image"
	"slices"
	"testing"
	"time"

	wgpu "github.com/trogonengine/gpu"
	"github.com/trogonengine/platform/internal/platform"
)

// fakeLatency writes down what the loop asks of a surface.
type fakeLatency struct {
	log   *[]string
	mode  wgpu.LatencyMode
	fails error
}

func (f *fakeLatency) SetLatencyMode(m wgpu.LatencyMode) error {
	*f.log = append(*f.log, "mode")
	f.mode = m
	return f.fails
}

func (f *fakeLatency) BeginLatencyFrame() (uint64, error) {
	*f.log = append(*f.log, "sleep")
	return 1, nil
}

func (f *fakeLatency) MarkLatency(m wgpu.LatencyMarker) {
	*f.log = append(*f.log, map[wgpu.LatencyMarker]string{
		wgpu.LatencySimulationStart: "simulate", wgpu.LatencyInputSample: "input", wgpu.LatencySimulationEnd: "simulated",
		wgpu.LatencyRenderStart: "render", wgpu.LatencyRenderEnd: "rendered",
	}[m])
}

func (f *fakeLatency) LatencyReport(after uint64) (wgpu.LatencyReport, bool) {
	return wgpu.LatencyReport{Frame: after + 1}, true
}

type loggingManager struct {
	mockManager
	log *[]string
}

func (m *loggingManager) PollEvents() platform.Event {
	*m.log = append(*m.log, "events")
	return platform.Event{}
}

// latencyApp returns an app that draws one frame per runFrame and presents it
// to a surface that is not there.
func latencyApp(t *testing.T) (*App, *RenderTarget, *fakeLatency, *[]string) {
	t.Helper()
	newFakeSwapchain(t, nil)
	log := &[]string{}
	oldPresent, oldHost := presentSurfaceTextureFn, latencyHostOf
	presentSurfaceTextureFn = func(*wgpu.Surface, *wgpu.SurfaceTexture, []image.Rectangle) error {
		*log = append(*log, "present")
		return nil
	}
	host := &fakeLatency{log: log}
	latencyHostOf = func(*RenderTarget) latencyHost { return host }
	t.Cleanup(func() { presentSurfaceTextureFn, latencyHostOf = oldPresent, oldHost })

	window := &mockWindow{width: 800, height: 600}
	ws := configuredTestTarget()
	ws.platWindow = window
	ws.renderer.primary = ws
	app := &App{
		manager:    &loggingManager{log: log},
		renderLoop: &mockRenderLoop{},
		renderer:   ws.renderer,
		platWindow: window,
		config:     Config{ContinuousRender: true},
		lastFrame:  time.Now(),
	}
	app.invalidator = newInvalidator(func() {})
	app.onUpdate = func(float64) { *log = append(*log, "update") }
	app.onDraw = func(*Context) {
		*log = append(*log, "draw")
		ws.frameStarted = true
		ws.currentSurfaceTexture = &wgpu.SurfaceTexture{}
	}
	app.registerPrimaryWindow(window, false)
	return app, ws, host, log
}

// The order is what makes the mode work: the wait comes before the events are
// read, and the markers surround the work they name.
func TestLatencyFrameOrder(t *testing.T) {
	app, _, host, log := latencyApp(t)
	frame := func() []string {
		*log = (*log)[:0]
		app.runFrame()
		return slices.Compact(slices.Clone(*log)) // several polls in a row are one
	}
	plain := []string{"events", "update", "draw", "present"}
	if got := frame(); !slices.Equal(got, plain) {
		t.Fatalf("without a mode: %q, want %q", got, plain)
	}

	mode := wgpu.LatencyMode{LowLatency: true, MinInterval: time.Millisecond}
	app.SetLatencyMode(mode)
	paced := []string{"sleep", "simulate", "input", "events", "update", "simulated", "render", "draw", "rendered", "present"}
	if got := frame(); !slices.Equal(got, append([]string{"mode"}, paced...)) {
		t.Fatalf("first frame of the mode: %q", got)
	}
	if host.mode != mode {
		t.Fatalf("mode = %+v, want %+v", host.mode, mode)
	}
	if got := frame(); !slices.Equal(got, paced) {
		t.Fatalf("next frame: %q, want %q", got, paced)
	}
	if r, ok := app.LatencyReport(4); !ok || r.Frame != 5 {
		t.Fatalf("report after 4 = %+v, %v", r, ok)
	}

	// A surface that was lost and made again has to get the mode again.
	again := &fakeLatency{log: log}
	latencyHostOf = func(*RenderTarget) latencyHost { return again }
	if got := frame(); got[0] != "mode" || again.mode != mode {
		t.Fatalf("new surface: %q, mode %+v", got, again.mode)
	}

	app.SetLatencyMode(wgpu.LatencyMode{})
	if got := frame(); !slices.Equal(got, append([]string{"mode"}, plain...)) {
		t.Fatalf("mode turned off: %q", got)
	}
	if got := frame(); !slices.Equal(got, plain) {
		t.Fatalf("after the mode: %q, want %q", got, plain)
	}
	if _, ok := app.LatencyReport(0); ok {
		t.Error("a report without a mode")
	}
}

// A device without the feature draws as before, and is asked once.
func TestLatencyModeUnsupported(t *testing.T) {
	app, _, host, log := latencyApp(t)
	host.fails = errors.New("no such feature")
	app.SetLatencyMode(wgpu.LatencyMode{LowLatency: true})
	app.runFrame()
	app.runFrame()
	got := slices.DeleteFunc(slices.Compact(slices.Clone(*log)), func(s string) bool { return s == "events" })
	if want := []string{"mode", "update", "draw", "present", "update", "draw", "present"}; !slices.Equal(got, want) {
		t.Fatalf("%q, want %q", got, want)
	}
	if app.LowLatencySupported() {
		t.Error("supported without a device")
	}
}
