package gogpu

import (
	"time"

	"github.com/trogonengine/platform/internal/platform"
)

// Mobile lifecycle (ADR-026). Android and iOS send these events. Desktops
// never do. The native window of a mobile app comes and goes while the app
// runs: the GPU surface is released when it goes and rebuilt when it comes
// back, on the render thread, while the device, pipelines and resources
// stay.

// handleLifecycleEvent applies a mobile lifecycle event.
func (a *App) handleLifecycleEvent(event *platform.Event) {
	switch event.Type {
	case platform.EventSuspended:
		a.lifecycle = AppSuspended
		if a.onSuspended != nil {
			a.onSuspended()
		}
	case platform.EventResumed:
		// The suspended interval must not advance the first simulation tick.
		a.lastFrame = time.Now()
		a.lifecycle = AppRunning
		if a.onResumed != nil {
			a.onResumed()
		}
		a.RequestRedraw()
	case platform.EventSurfaceDestroyed:
		a.releaseNativeSurface(event)
	case platform.EventSurfaceCreated:
		a.restoreNativeSurface(event)
	case platform.EventLowMemory:
		if a.onMemoryWarning != nil {
			a.onMemoryWarning()
		}
	}
}

// lifecycleWindow returns the window an event concerns; an event without a
// window ID concerns the primary window.
func (a *App) lifecycleWindow(event *platform.Event) *Window {
	if a.windowManager != nil && event.WindowID != 0 {
		if w := a.windowManager.getByPlatformID(event.WindowID); w != nil {
			return w
		}
	}
	return a.primaryWindow
}

// releaseNativeSurface drops the GPU surface of a window whose native
// surface goes away, then lets the platform destroy the native one. The
// platform holds it until SurfaceReleased, so this must run to the end
// whatever the app does.
func (a *App) releaseNativeSurface(event *platform.Event) {
	if a.onSurfaceDestroyed != nil {
		a.onSurfaceDestroyed()
	}
	w := a.lifecycleWindow(event)
	if w == nil {
		return
	}
	if ws := w.surface; ws != nil && a.renderer != nil {
		a.onRenderThread(func() {
			// Frames already submitted may still present to the surface.
			a.renderer.WaitForGPU()
			ws.releaseSurface()
		})
	}
	if r, ok := w.platWindow.(platform.SurfaceReleaser); ok {
		r.SurfaceReleased()
	}
}

// restoreNativeSurface builds the GPU surface again on a window whose native
// surface is back. The first native window needs nothing: the renderer made
// its surface at start.
func (a *App) restoreNativeSurface(event *platform.Event) {
	w := a.lifecycleWindow(event)
	if w == nil || w.surface == nil || a.renderer == nil {
		return
	}
	ws := w.surface
	rebuilt := false
	a.onRenderThread(func() {
		if ws.surface != nil {
			return
		}
		rebuilt = true
		if err := recreateSurfaceFn(ws); err != nil {
			// The frame loop's recovery takes it from here and escalates
			// to a device loss if it keeps failing.
			ws.state = SurfaceLost
			ws.noteSurfaceLost(err)
		}
	})
	if rebuilt && a.onSurfaceAvailable != nil {
		a.onSurfaceAvailable()
	}
	a.RequestRedraw()
}

// releaseSurface releases the GPU surface and the frame state that refers to
// it, keeping the target's other resources. Render-thread only, between
// frames.
func (ws *RenderTarget) releaseSurface() {
	_ = ws.joinPresent()
	ws.releaseFrame()
	ws.frameStarted = false
	if ws.surface != nil {
		ws.surface.Release()
		ws.surface = nil
	}
	ws.state = SurfaceNone
}
