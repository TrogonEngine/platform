package gogpu

import (
	"fmt"
	"sync"

	"github.com/gogpu/gpucontext"
	wgpu "github.com/trogonengine/gpu"
	"github.com/trogonengine/platform/gpu/types"
	"github.com/trogonengine/platform/internal/platform"
)

// WindowID uniquely identifies a window within the application. Zero is invalid.
type WindowID uint32

// PlatformWindowCloser is an optional interface for platforms that support
// per-window close callbacks (macOS delegate pattern).
type PlatformWindowCloser interface {
	SetOnClose(func() bool)
}

// Window represents an application window with its own rendering surface.
// Each Window tracks per-window callbacks and maintains a reference to the
// underlying platform window and GPU surface state.
//
// In the current implementation, only the primary window (created by Run)
// is supported. Multi-window rendering will be enabled when platforms
// implement PlatformManager.
type Window struct {
	id         WindowID
	platformID platform.WindowID // platform-native ID for event routing
	config     Config
	surface    *RenderTarget
	platWindow platform.PlatformWindow // underlying platform window

	// startHidden: started hidden by Config.StartHidden; drawn, not shown.
	startHidden bool

	// Header configuration
	headerAlignment HeaderAlignment

	// Per-window callbacks
	onDraw       func(*Context)
	onResize     func(int, int)
	onClose      func() bool // return false to reject close
	onKeyPress   func(gpucontext.Key, gpucontext.Modifiers)
	onKeyRelease func(gpucontext.Key, gpucontext.Modifiers)
	onTextInput  func(string)
	onPointer    func(gpucontext.PointerEvent)
	onScroll     func(gpucontext.ScrollEvent)
	visible      bool

	// frameContext is reused by BeginFrame, so a frame allocates no Context.
	frameContext Context
}

// ID returns the unique identifier for this window.
func (w *Window) ID() WindowID {
	return w.id
}

// SetOnDraw sets the per-window draw callback.
// For the primary window, this also updates the App-level onDraw callback
// to maintain backward compatibility.
func (w *Window) SetOnDraw(fn func(*Context)) {
	w.onDraw = fn
}

// SetOnResize sets the per-window resize callback.
//
// A minimized window reports 0x0 on Windows and X11, and its size again when
// restored: guard any division by width or height (aspect ratios,
// projection matrices).
func (w *Window) SetOnResize(fn func(int, int)) {
	w.onResize = fn
}

// SetOnClose sets the close request callback.
// Return false from the callback to reject the close request.
func (w *Window) SetOnClose(fn func() bool) {
	w.onClose = fn
	if closer, ok := w.platWindow.(PlatformWindowCloser); ok {
		if fn == nil {
			closer.SetOnClose(nil)
		} else {
			closer.SetOnClose(w.safeOnClose)
		}
	}
}

// Returns true if the window should close, false otherwise.
// Policy: if the onClose callback panics, we treat it as a rejection of the close
// to avoid losing state. Change this behavior if you prefer to allow close on panic.
func (w *Window) safeOnClose() bool {
	if w == nil || w.onClose == nil {
		return true
	}
	ok := true
	func() {
		defer func() {
			if r := recover(); r != nil {
				slogger().Warn("gogpu: panic in window close callback",
					"windowID", w.id, "panic", r)
				ok = false
			}
		}()
		ok = w.onClose()
	}()
	return ok
}

// SetOnKeyPress sets the per-window key press callback.
func (w *Window) SetOnKeyPress(fn func(gpucontext.Key, gpucontext.Modifiers)) {
	w.onKeyPress = fn
}

// SetOnKeyRelease sets the per-window key release callback.
func (w *Window) SetOnKeyRelease(fn func(gpucontext.Key, gpucontext.Modifiers)) {
	w.onKeyRelease = fn
}

// SetOnTextInput sets the per-window text input callback.
func (w *Window) SetOnTextInput(fn func(string)) {
	w.onTextInput = fn
}

// SetOnPointer sets the per-window pointer event callback.
func (w *Window) SetOnPointer(fn func(gpucontext.PointerEvent)) {
	w.onPointer = fn
}

// SetOnScroll sets the per-window scroll event callback.
func (w *Window) SetOnScroll(fn func(gpucontext.ScrollEvent)) {
	w.onScroll = fn
}

// Close requests this window to close.
func (w *Window) Close() {
	if w.platWindow != nil {
		w.platWindow.Close()
	}
}

// Size returns the logical window size in platform points (DIP), 0x0 while
// the window is minimized on Windows and X11.
func (w *Window) Size() (int, int) {
	if w.platWindow != nil {
		return w.platWindow.LogicalSize()
	}
	return w.config.Width, w.config.Height
}

// PhysicalSize returns the GPU framebuffer size in device pixels, 0x0 while
// the window is minimized on Windows and X11.
func (w *Window) PhysicalSize() (int, int) {
	if w.platWindow != nil {
		return w.platWindow.PhysicalSize()
	}
	return w.config.Width, w.config.Height
}

// Visible reports the visibility state tracked by the app. On Wayland,
// the app treats the primary window as visible from startup because the
// compositor can show it once a buffer is presented.
func (w *Window) Visible() bool {
	return w.visible
}

// renders reports whether the render loop draws this window. A window that
// started hidden by Config.StartHidden is drawn before its first Show.
func (w *Window) renders() bool {
	return w.visible || w.startHidden
}

// Show makes the window visible and gives it input focus, without
// [Config.NoFocus].
func (w *Window) Show() {
	if w.platWindow != nil {
		w.platWindow.Show()
	}
	w.visible = true
	w.startHidden = false
}

// Hide hides the window.
func (w *Window) Hide() {
	if w.platWindow != nil {
		w.platWindow.Hide()
	}
	w.visible = false
	w.startHidden = false
}

// SetPosition moves the window to the given logical screen position
// (top-left origin, DIP). On Wayland the compositor owns toplevel placement.
func (w *Window) SetPosition(x, y int) {
	if w.platWindow != nil {
		w.platWindow.SetPosition(x, y)
	}
}

// SetSize resizes the window content area to the given logical size (DIP).
func (w *Window) SetSize(width, height int) {
	if w.platWindow != nil {
		w.platWindow.RequestSize(width, height)
	}
}

// WindowManager tracks all open windows in the application.
// Thread-safe: all methods are protected by a read-write mutex.
type WindowManager struct {
	mu      sync.RWMutex
	windows map[WindowID]*Window
	order   []WindowID // insertion order for deterministic render iteration
	focused WindowID   // currently focused window, zero if none
	// ID pool
	freeIDs       []WindowID                    // available IDs for reuse
	nextID        WindowID                      // 1, 2, 3... (monotonically increasing when pool is empty)
	platformIndex map[platform.WindowID]*Window // for routing platform events by platform ID
}

// newWindowManager creates a new empty WindowManager.
func newWindowManager() *WindowManager {
	return &WindowManager{
		windows:       make(map[WindowID]*Window, 8),
		platformIndex: make(map[platform.WindowID]*Window, 8),
		nextID:        1,
	}
}

// add registers a window in the manager.
// If no window has focus yet, the new window receives focus.
func (wm *WindowManager) add(w *Window) {
	wm.mu.Lock()
	defer wm.mu.Unlock()

	wm.windows[w.id] = w
	wm.order = append(wm.order, w.id)

	if w.platformID != 0 {
		wm.platformIndex[w.platformID] = w
	}

	if wm.focused == 0 {
		wm.focused = w.id
	}
}

// remove unregisters a window from the manager.
// If the removed window had focus, focus moves to the first remaining window.
func (wm *WindowManager) remove(id WindowID) {
	wm.mu.Lock()
	defer wm.mu.Unlock()

	w, ok := wm.windows[id]
	if !ok {
		return
	}

	if w.platformID != 0 {
		delete(wm.platformIndex, w.platformID)
	}

	delete(wm.windows, id)
	for i, wid := range wm.order {
		if wid == id {
			wm.order = append(wm.order[:i], wm.order[i+1:]...)
			break
		}
	}
	if wm.focused == id {
		wm.focused = 0
		if len(wm.order) > 0 {
			wm.focused = wm.order[0]
		}
	}
}

// get returns the window with the given ID, or nil if not found.
func (wm *WindowManager) get(id WindowID) *Window {
	wm.mu.RLock()
	defer wm.mu.RUnlock()
	return wm.windows[id]
}

// count returns the number of tracked windows.
func (wm *WindowManager) count() int {
	wm.mu.RLock()
	defer wm.mu.RUnlock()
	return len(wm.windows)
}

// focusedWindow returns the currently focused window, or nil if none.
// Used to hand the IME on when a window closes, and by the VSync strategy:
// focused window = Fifo, others = Immediate (ADR-010).
func (wm *WindowManager) focusedWindow() *Window {
	wm.mu.RLock()
	defer wm.mu.RUnlock()
	if wm.focused == 0 {
		return nil
	}
	return wm.windows[wm.focused]
}

// setFocus changes the focused window and adjusts VSync strategy.
// Called when platform sends focus events (EventFocus).
func (wm *WindowManager) setFocus(id WindowID) {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	if _, ok := wm.windows[id]; ok {
		wm.focused = id
	}
}

// allocate returns a fresh WindowID, reusing freed IDs when possible.
// Thread-safe.
func (wm *WindowManager) allocate() WindowID {
	wm.mu.Lock()
	defer wm.mu.Unlock()

	if len(wm.freeIDs) > 0 {
		// pop from pool
		id := wm.freeIDs[len(wm.freeIDs)-1]
		wm.freeIDs = wm.freeIDs[:len(wm.freeIDs)-1]
		return id
	}
	id := wm.nextID
	wm.nextID++
	return id
}

// release returns a WindowID back to the pool for future reuse.
// Thread-safe.
func (wm *WindowManager) release(id WindowID) {
	wm.mu.Lock()
	defer wm.mu.Unlock()

	wm.freeIDs = append(wm.freeIDs, id)
}

// getByPlatformID returns the window with the given platform ID, or nil.
// Used for routing platform events (where the event carries the platform's window ID).
func (wm *WindowManager) getByPlatformID(pid platform.WindowID) *Window {
	wm.mu.RLock()
	defer wm.mu.RUnlock()
	return wm.platformIndex[pid]
}

// NewWindow creates a new secondary window with its own rendering surface.
// The window is registered in the WindowManager and participates in the
// multi-window frame loop. Set OnDraw via Window.SetOnDraw() to render content.
//
// Must be called after Run() has started (the renderer must be initialized).
// The GPU surface is created on the render thread. Secondary windows default
// to VSync off (Immediate present mode) following ADR-010 strategy.
//
// The primary window (created by Run) is always available via PrimaryWindow().
//
// On Wayland every window is an xdg_toplevel on the primary window's
// connection and shares its seat; a layer-shell app opens no second window.
func (a *App) NewWindow(config Config) (*Window, error) {
	if a.manager == nil || a.renderer == nil {
		return nil, fmt.Errorf("%w: NewWindow called before Run()", ErrNotInitialized)
	}

	// Create platform window via PlatformManager.
	config.AppID = a.config.AppID // one application, one ID for all its windows
	platWindow, err := a.manager.CreateWindow(platformWindowConfig(config, a.config.GraphicsAPI))
	if err != nil {
		return nil, fmt.Errorf("gogpu: create window: %w", err)
	}

	// Create GPU surface for the new window on the render thread.
	// GPU operations are thread-bound; surface creation must happen there.
	var surface *wgpu.Surface
	var surfaceErr error
	if err := a.renderLoop.RunOnRenderThreadVoid(func() {
		displayHandle, windowHandle := platWindow.GetHandle()
		surface, surfaceErr = newSurfaceFromHandles(a.renderer.instance, displayHandle, windowHandle)
	}); err != nil {
		surfaceErr = err
	}
	if surfaceErr != nil {
		platWindow.Destroy()
		return nil, fmt.Errorf("gogpu: create surface: %w", surfaceErr)
	}

	// Create RenderTarget for this window.
	ws := &RenderTarget{
		renderer:    a.renderer,
		platWindow:  platWindow,
		surface:     surface,
		format:      a.renderer.surfaceFormat,
		vsync:       false, // Secondary windows: Immediate (ADR-010 VSync strategy)
		transparent: config.Transparent,
		state:       SurfaceReady,
	}

	// Configure surface with initial dimensions on the render thread.
	if err := a.renderLoop.RunOnRenderThreadVoid(func() {
		pw, ph := platWindow.PhysicalSize()
		if pw > 0 && ph > 0 {
			ws.width = uint32(pw)  //nolint:gosec // G115: validated positive above
			ws.height = uint32(ph) //nolint:gosec // G115: validated positive above
			if cfgErr := ws.configure(a.renderer.device, a.renderer.adapter); cfgErr != nil {
				slogger().Warn("gogpu: failed to configure secondary surface", "err", cfgErr)
			} else {
				ws.state = SurfaceConfigured
			}
		}
	}); err != nil {
		// The render thread stopped between surface creation and
		// configuration; it can no longer release the surface either.
		platWindow.Destroy()
		return nil, fmt.Errorf("gogpu: configure surface: %w", err)
	}

	// Show the window now that the GPU surface is ready — mirrors the primary
	// window path in app.go where Show() is called after GPU init.
	if !config.StartHidden {
		platWindow.Show()
	}

	// Allocate internal ID
	internalID := a.windowManager.allocate()

	// Create Window and register in WindowManager.
	w := &Window{
		id:              internalID,
		platformID:      platWindow.ID(),
		config:          config,
		surface:         ws,
		platWindow:      platWindow,
		headerAlignment: config.HeaderAlignment,
		visible:         !config.StartHidden,
		startHidden:     config.StartHidden,
	}

	applyHeaderAlignment(platWindow, config.HeaderAlignment)
	a.windowManager.add(w)

	// Install live-resize hook for macOS so this window re-renders during drag.
	// Without it, AppKit stretches the last frame to fill the new window size.
	// Mirrors the primary window hook Run installs. A HostLoop installs none,
	// so nothing draws inside its PumpEvents.
	if lr, ok := platWindow.(platform.LiveResizeRenderer); ok && a.loopOwner != loopOwnerHostLoop {
		capturedW := w
		capturedWS := ws
		lr.SetLiveResizeHook(func() {
			if a.renderLoop == nil {
				return
			}
			physW, physH := platWindow.PhysicalSize()
			if physW > 0 && physH > 0 {
				a.onRenderThread(func() {
					capturedWS.resize(physW, physH, a.renderer.device, a.renderer.adapter)
				})
			}
			logW, logH := platWindow.LogicalSize()
			if capturedW.onResize != nil && logW > 0 && logH > 0 {
				capturedW.onResize(logW, logH)
			}
			a.renderFrameMultiThread()
		})
	}

	// Request a redraw so the new window gets its first frame.
	if a.invalidator != nil {
		a.invalidator.Invalidate()
	}

	return w, nil
}

// PrimaryWindow returns the primary application window.
// This is the window created by Run() and is always available after
// the renderer has been initialized.
//
// Returns nil if called before Run().
func (a *App) PrimaryWindow() *Window {
	return a.primaryWindow
}

// WindowCount returns the number of open windows.
// Returns 0 if called before Run().
func (a *App) WindowCount() int {
	if a.windowManager == nil {
		return 0
	}
	return a.windowManager.count()
}

// platformWindowConfig is the platform part of a window Config, the same for
// the primary window and NewWindow. api is the app's graphics API (window
// transparency on DX12 goes through DirectComposition).
func platformWindowConfig(config Config, api types.GraphicsAPI) platform.Config {
	return platform.Config{
		Title:       config.Title,
		AppID:       config.AppID,
		Width:       config.Width,
		Height:      config.Height,
		Resizable:   config.Resizable,
		Fullscreen:  config.Fullscreen,
		Frameless:   config.Frameless,
		Transparent: config.Transparent,
		UseDirectComposition: config.Transparent &&
			api == GraphicsAPIDX12,
		MinWidth:          config.MinWidth,
		MinHeight:         config.MinHeight,
		MaxWidth:          config.MaxWidth,
		MaxHeight:         config.MaxHeight,
		Icon:              config.Icon,
		LayerShell:        layerShellFromConfig(config.LayerShell),
		TabbingMode:       int(config.TabbingMode),
		TabbingIdentifier: config.TabbingIdentifier,
		NoFocus:           config.NoFocus,
	}
}

// closeSecondaryWindow removes a secondary window and releases its GPU and
// platform resources. The GPU surface is released on the render thread.
// Does nothing if the window is the primary window (use Quit() instead).
// closeWindow closes any window (primary or secondary) — destroys surface and platform window.
// ADR-026: all windows are equal, no special "primary" treatment.
func (a *App) closeSecondaryWindow(id WindowID) {
	w := a.windowManager.get(id)
	if w == nil {
		return
	}

	a.windowManager.remove(id)
	a.windowManager.release(id)

	// Clear the live resize hook before destroying the surface so AppKit
	// cannot fire windowDidResize: on a torn-down RenderTarget.
	if lr, ok := w.platWindow.(platform.LiveResizeRenderer); ok {
		lr.SetLiveResizeHook(nil)
	}

	// Release GPU surface on the render thread.
	if surface := w.surface; surface != nil {
		a.onRenderThread(func() {
			surface.destroy()
		})
		w.surface = nil
	}

	// The IME follows the focus: hand it to the window that keeps the focus
	// instead of leaving it on (or dropping it from) the closed one.
	if a.detachIMEWindow(w.platWindow) {
		if next := a.windowManager.focusedWindow(); next != nil && next.platWindow != nil {
			a.attachIMEWindow(next.platWindow)
		}
	}

	// Destroy the platform window. Hide it first: on Linux the primary
	// window's Destroy is a no-op (the platform tears it down at shutdown),
	// and it must not stay on screen showing its last frame while the app
	// runs on with other windows.
	if w.platWindow != nil {
		w.platWindow.Hide()
		w.platWindow.Destroy()
		// A closed *Window must not reach a platform window again: on X11 a
		// destroyed secondary window's methods fall through to the primary.
		w.platWindow = nil
	}

	w.visible = false
	if a.eventSource != nil {
		// Touches on the closed window will never be released.
		a.eventSource.resetGestureRecognizer()
	}

	if a.onAnyWindowClosed != nil {
		a.onAnyWindowClosed(id)
	}
}
