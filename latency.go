package gogpu

import (
	"sync"

	wgpu "github.com/trogonengine/gpu"
)

// latencyHost is the part of wgpu.Surface that paces frames.
type latencyHost interface {
	SetLatencyMode(wgpu.LatencyMode) error
	BeginLatencyFrame() (uint64, error)
	MarkLatency(wgpu.LatencyMarker)
	LatencyReport(after uint64) (wgpu.LatencyReport, bool)
}

// latencyHostOf returns the surface of a window; replaced in tests.
var latencyHostOf = func(ws *RenderTarget) latencyHost {
	if ws == nil || ws.surface == nil {
		return nil
	}
	return ws.surface
}

type latencyState struct {
	mu   sync.Mutex
	want wgpu.LatencyMode
	// The mode and the surface it was given to. Event loop only: the render
	// thread rests while the loop begins a frame.
	set wgpu.LatencyMode
	on  latencyHost
}

// LowLatencySupported reports whether SetLatencyMode can take effect. It is
// false before Run, on a driver without such a mode, and when
// Config.OptionalFeatures did not ask for wgpu.FeatureLowLatency.
func (a *App) LowLatencySupported() bool {
	return a.renderer != nil && a.renderer.device != nil &&
		a.renderer.device.Features().Contains(wgpu.FeatureLowLatency)
}

// SetLatencyMode chooses how the frames of the primary window are paced, from
// the next frame on. Put wgpu.FeatureLowLatency in Config.OptionalFeatures,
// and see LowLatencySupported. With LowLatency each frame begins when the
// driver says that the GPU will be ready for it, and the events that arrived
// until then belong to it. A frame limiter of your own would add latency
// again: use MinInterval. Safe for concurrent use.
func (a *App) SetLatencyMode(mode wgpu.LatencyMode) {
	a.latency.mu.Lock()
	a.latency.want = mode
	a.latency.mu.Unlock()
}

// LatencyReport returns the times of the oldest finished frame after the given
// number, and false when there is none. Call it from OnUpdate, with the number
// of the last report, until it returns false. The driver keeps 64 frames.
func (a *App) LatencyReport(after uint64) (wgpu.LatencyReport, bool) {
	if a.renderer == nil || a.renderer.primary == nil || a.renderer.primary.latency == nil {
		return wgpu.LatencyReport{}, false
	}
	return a.renderer.primary.latency.LatencyReport(after)
}

// beginLatencyFrame waits until the driver wants the next frame, right before
// the loop reads the events of that frame.
func (a *App) beginLatencyFrame() {
	l := &a.latency
	l.mu.Lock()
	want := l.want
	l.mu.Unlock()
	if a.renderer == nil || a.renderer.primary == nil || (want == wgpu.LatencyMode{} && l.on == nil) {
		return
	}
	ws := a.renderer.primary
	host := latencyHostOf(ws)
	if host == nil {
		return // the surface is being made again
	}
	if want != l.set || host != l.on {
		l.set, l.on = want, host
		a.onRenderThread(func() {
			ws.latency = nil
			_ = ws.joinPresent()
			switch err := host.SetLatencyMode(want); {
			case err != nil:
				slogger().Warn("gogpu: no latency mode", "mode", want, "err", err)
			case want != wgpu.LatencyMode{}:
				ws.latency = host
			}
		})
	}
	if want == (wgpu.LatencyMode{}) {
		l.on = nil // free again from the next frame on
	}
	if ws.latency == nil {
		return
	}
	if _, err := ws.latency.BeginLatencyFrame(); err != nil {
		slogger().Warn("gogpu: the driver no longer paces the frames", "err", err)
	}
	ws.markLatency(wgpu.LatencySimulationStart)
	ws.markLatency(wgpu.LatencyInputSample)
}

// endLatencyUpdate marks the end of OnUpdate.
func (a *App) endLatencyUpdate() {
	if a.renderer != nil && a.renderer.primary != nil {
		a.renderer.primary.markLatency(wgpu.LatencySimulationEnd)
	}
}

func (ws *RenderTarget) markLatency(marker wgpu.LatencyMarker) {
	if ws.latency != nil {
		ws.latency.MarkLatency(marker)
	}
}
