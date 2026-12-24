package gogpu

import (
	"sync/atomic"
	"time"

	"github.com/gogpu/gputypes"
	wgpu "github.com/trogonengine/gpu"
)

// FrameGenerator makes the picture to show between the last frame and the one
// that was just drawn. final is that frame, complete with everything drawn over
// it, in the size and format of the surface; it may be sampled, and it is drawn
// over by the next frame. Its work is submitted before it returns, on the
// render thread.
//
// The picture it returns is shown first, and final half a frame later. It must
// allow sampling, hold colors encoded as in final, and stay unchanged until the
// next call. Nil shows final alone, at once: after a cut there is nothing to
// put between.
type FrameGenerator func(final *wgpu.TextureView, width, height uint32) *wgpu.TextureView

type generatorState struct {
	want atomic.Pointer[FrameGenerator]
}

// frameGeneration is the state of a window whose frames alternate with
// generated pictures. While a present is pending it belongs to the goroutine of
// presentLater, and joinPresent takes it back.
type frameGeneration struct {
	from *FrameGenerator // what the app asked for, also when it cannot be had
	make FrameGenerator

	pending  chan error
	ready    time.Time     // when the last generated picture was
	interval time.Duration // between two of them, smoothed
}

// maxPacedInterval is the longest time between two frames that is still taken
// for a frame rate: after a longer one, nobody can tell when the next comes.
const maxPacedInterval = 100 * time.Millisecond

// Replaced in tests, which have no device.
var (
	acquireImageFn           = (*RenderTarget).acquireImage
	frameGenerationSupported = func(r *Renderer) bool {
		return r.device != nil && r.adapter != nil && r.adapter.Info().Backend == gputypes.BackendVulkan
	}
	// gpuFinished waits for a submission, but not for a GPU that hangs.
	gpuFinished = func(r *Renderer, submission uint64) {
		for limit := time.Now().Add(500 * time.Millisecond); r.device.Queue().Poll() < submission && time.Now().Before(limit); {
			time.Sleep(100 * time.Microsecond)
		}
	}
)

// FrameGenerationSupported reports whether SetFrameGenerator can take effect.
// It needs Vulkan, and is false before Run.
func (a *App) FrameGenerationSupported() bool {
	return a.renderer != nil && frameGenerationSupported(a.renderer)
}

// SetFrameGenerator shows a generated picture between every two frames of the
// primary window, from the next frame on, or stops that with nil. The window
// then draws to a texture of its own, and every frame appears half a frame
// later than it would. Safe for concurrent use.
func (a *App) SetFrameGenerator(generate FrameGenerator) {
	if generate == nil {
		a.generator.want.Store(nil)
		return
	}
	a.generator.want.Store(&generate)
}

// GeneratedPacing returns how the generated pictures of the primary window come
// out, smoothed: the time from one of them until its frame is presented, and
// the time between two of them. The motion is even when the first is half the
// second. Both are zero while there are none. Call it from OnUpdate.
func (a *App) GeneratedPacing() (gap, interval time.Duration) {
	if a.renderer == nil || a.renderer.primary == nil {
		return 0, 0
	}
	ws := a.renderer.primary
	return time.Duration(ws.generatedGap.Load()), time.Duration(ws.generatedInterval.Load())
}

// applyFrameGenerator runs on the render thread, between frames.
func (a *App) applyFrameGenerator() {
	ws, want := a.renderer.primary, a.generator.want.Load()
	if ws == nil || ws.generated.from == want {
		return
	}
	if err := ws.joinPresent(); err != nil {
		ws.recoverFromPresentError(err)
	}
	ws.generated = frameGeneration{from: want}
	ws.generatedGap.Store(0)
	ws.generatedInterval.Store(0)
	switch {
	case want == nil:
		if len(ws.debugOverlays) == 0 {
			ws.releaseCompositionTexture()
		}
	case frameGenerationSupported(a.renderer):
		ws.generated.make = *want
	default:
		slogger().Warn("gogpu: no generated frames, which need Vulkan", "backend", a.renderer.backendName)
	}
}

// generating reports whether the frames of the window go through a generator.
func (ws *RenderTarget) generating() bool { return ws.generated.make != nil }

// beginGeneratedFrame starts a frame without an image of the swapchain. The one
// of the last frame may still wait for its present, and only one can be had.
func (ws *RenderTarget) beginGeneratedFrame() bool {
	ws.ensureCompositionTexture()
	if ws.composTex == nil {
		return false
	}
	view, err := ws.renderer.device.CreateTextureView(ws.composTex, nil)
	if err != nil {
		slogger().Error("gogpu: create composition texture view failed", "err", err)
		return false
	}
	ws.currentView = view
	ws.resetFrameState()
	return true
}

// endGeneratedFrame is endFrameForSurface for a window with a generator.
func (r *Renderer) endGeneratedFrame(ws *RenderTarget) (redraw bool) {
	ws.flushClear(r.device, r)
	if err := ws.submitFrameEncoder(r); err != nil {
		slogger().Error("gogpu: submit frame failed", "err", err)
	}
	between := ws.generated.make(ws.composView, ws.width, ws.height)
	ws.releaseFrame()
	defer func() {
		ws.releaseFrame()
		r.endFrameStats(redraw)
	}()

	// The GPU already works on this frame while the last one waits for its turn.
	if err := ws.joinPresent(); err != nil {
		ws.recoverFromPresentError(err)
	}
	ws.frameNumber++
	attempt := syncFrameForPresent(ws)
	shown := false
	if between != nil {
		ws.markLatency(wgpu.LatencyExtraStart)
		if r.drawToSwapchain(ws, between, false) {
			_, shown = ws.presentAll()
		}
		ws.markLatency(wgpu.LatencyExtraEnd)
	}
	if !shown {
		ws.generated.ready = time.Time{} // the pace starts again
	}
	ready := r.lastSubmission
	if !r.drawToSwapchain(ws, ws.composView, true) {
		finishPresentationSync(ws, attempt, shown)
		return true
	}
	ws.markLatency(wgpu.LatencyRenderEnd)
	if shown {
		ws.presentLater(ready)
		return false
	}
	redraw, shown = ws.presentAll()
	finishPresentationSync(ws, attempt, shown)
	return redraw
}

// drawToSwapchain acquires an image and copies picture to it.
func (r *Renderer) drawToSwapchain(ws *RenderTarget, picture *wgpu.TextureView, overlays bool) bool {
	ws.acquireTimedOut = false
	acquired := acquireImageFn(ws, ws.platWindow, r.device, r.adapter)
	if !acquired && ws.CanRender() && !ws.acquireTimedOut {
		acquired = acquireImageFn(ws, ws.platWindow, r.device, r.adapter) // it was outdated
	}
	if !acquired {
		return false
	}
	r.blitToSwapchain(ws, picture)
	if overlays {
		ws.drawDebugOverlays()
	}
	if err := ws.submitFrameEncoder(r); err != nil {
		slogger().Error("gogpu: submit frame failed", "err", err)
	}
	return true
}

// presentAll presents now, and everything: the damage of a frame says what
// changed since the frame before, which is not the last picture shown.
func (ws *RenderTarget) presentAll() (reconfigured, presented bool) {
	ws.overlaysDrawn = true
	reconfigured, presented = ws.present()
	ws.releaseFrame()
	return reconfigured, presented
}

// presentLater presents the acquired image half a frame after the GPU finished
// the given submission, which drew the picture shown before it. The render
// thread goes on with the next frame meanwhile.
func (ws *RenderTarget) presentLater(submission uint64) {
	image := ws.currentSurfaceTexture
	ws.surface.SealTexture()
	ws.overlaysDrawn = false
	for _, ds := range ws.damageSources {
		ds.Reset()
	}
	done := make(chan error, 1)
	ws.generated.pending = done
	go func() {
		gpuFinished(ws.renderer, submission)
		ready := time.Now()
		time.Sleep(ws.generated.pace(ready))
		lockDisplay(ws.platWindow)
		err := presentSurfaceTextureFn(ws.surface, image, nil)
		unlockDisplay(ws.platWindow)
		gap := int64(time.Since(ready))
		if last := ws.generatedGap.Load(); last != 0 {
			gap = last + (gap-last)/4
		}
		ws.generatedGap.Store(gap)
		ws.generatedInterval.Store(int64(ws.generated.interval))
		done <- err
	}()
}

// joinPresent waits until a pending present is done. Everything that acquires
// an image, or that changes or releases the surface, calls it first.
func (ws *RenderTarget) joinPresent() error {
	done := ws.generated.pending
	if done == nil {
		return nil
	}
	ws.generated.pending = nil
	return <-done
}

// pace returns how long the frame waits after its generated picture, which was
// ready at now.
func (g *frameGeneration) pace(now time.Time) time.Duration {
	since := now.Sub(g.ready)
	first := g.ready.IsZero()
	g.ready = now
	switch {
	case first: // keep what is known of the rate
	case since > maxPacedInterval:
		g.interval = 0
	case g.interval == 0:
		g.interval = since
	default:
		g.interval += (since - g.interval) / 4
	}
	return g.interval / 2
}
