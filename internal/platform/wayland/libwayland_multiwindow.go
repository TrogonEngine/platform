//go:build linux

package wayland

// libwayland_multiwindow.go — more windows on one connection.
//
// The connection's handle (from OpenLibwayland) owns the wl_display, the
// globals (compositor, xdg_wm_base, decoration manager, fractional scale,
// viewporter) and the seat with its pointer, keyboard and touch. Every other
// window is a child handle from NewToplevel: its own wl_surface, xdg_surface,
// xdg_toplevel, decoration, fractional scale, viewport, frame callback and
// client-side decorations, on the parent's display, event queue and display
// lock. The seat's input carries the wl_surface it is for; OwnsSurface and
// the surface argument of the enter callbacks let the platform route it.

import (
	"fmt"
	"log/slog"
	"sync"
	"unsafe"
)

// ToplevelOptions sets up a window opened with NewToplevel before its first
// commit, so the compositor maps it with its title, ID and size limits.
type ToplevelOptions struct {
	Title string
	AppID string

	// MinWidth, MinHeight, MaxWidth and MaxHeight are logical sizes; 0
	// leaves the limit unset.
	MinWidth, MinHeight int32
	MaxWidth, MaxHeight int32

	Fullscreen bool

	// Callbacks receives the window's xdg_toplevel events: OnConfigure,
	// OnToplevelState and OnClose. Input goes to the connection's callbacks.
	Callbacks *InputCallbacks
}

// displayMutex is the lock of the connection's wl_display, shared by every
// window on it: the render thread presents to any of them, and the main
// thread dispatches all of their events.
func (h *LibwaylandHandle) displayMutex() *sync.Mutex {
	if h.parent != nil {
		return &h.parent.displayMu
	}
	return &h.displayMu
}

// IsChild reports whether h is a window opened with NewToplevel.
func (h *LibwaylandHandle) IsChild() bool { return h.parent != nil }

// OwnsSurface reports whether surface is the wl_surface of a window on this
// connection: h's own or one of the windows opened with NewToplevel.
func (h *LibwaylandHandle) OwnsSurface(surface uintptr) bool {
	if surface == 0 {
		return false
	}
	if surface == h.surface {
		return true
	}
	h.childMu.Lock()
	defer h.childMu.Unlock()
	return h.children[surface] != nil
}

// NewToplevel opens another xdg_toplevel window on h's connection and waits
// for its first configure, as the connection's own window does in
// OpenLibwayland. h must be the connection's handle, with an xdg_wm_base (not
// a layer surface). The new window shares the connection's input: pointer,
// keyboard and touch events name its surface (OwnsSurface).
func (h *LibwaylandHandle) NewToplevel(opts ToplevelOptions) (*LibwaylandHandle, error) {
	if h.parent != nil {
		return nil, fmt.Errorf("wayland: NewToplevel needs the connection's handle")
	}
	if h.xdgWmBase == 0 || h.compositor == 0 {
		return nil, fmt.Errorf("wayland: the connection has no xdg_wm_base for another window")
	}

	h.displayMu.Lock()
	defer h.displayMu.Unlock()

	c := h.newChild()
	c.inputCallbacks = opts.Callbacks
	if err := c.openToplevel(opts); err != nil {
		c.destroyWindowObjects()
		_ = h.flush()
		return nil, err
	}

	h.childMu.Lock()
	if h.children == nil {
		h.children = map[uintptr]*LibwaylandHandle{}
	}
	h.children[c.surface] = c
	h.childMu.Unlock()
	return c, nil
}

// newChild answers a handle for another window on h's connection: the same
// library, display, queue and globals, none of the per-window objects.
func (h *LibwaylandHandle) newChild() *LibwaylandHandle {
	return &LibwaylandHandle{
		libwlCalls:         h.libwlCalls,
		parent:             h,
		display:            h.display,
		appQueue:           h.appQueue,
		registry:           h.registry,
		compositor:         h.compositor,
		xdgWmBase:          h.xdgWmBase,
		decorManager:       h.decorManager,
		fractionalScaleMgr: h.fractionalScaleMgr,
		viewporter:         h.viewporter,
		cursorShapeMgr:     h.cursorShapeMgr,
	}
}

// openToplevel creates the child's surface and its xdg_toplevel role, makes
// the first commit and waits for the first configure. The caller holds the
// display lock.
func (h *LibwaylandHandle) openToplevel(opts ToplevelOptions) error {
	initXdgInterfaces()
	initXdgListeners()
	initInputToplevelListeners()

	surface, err := h.marshalConstructor(h.compositor, 0, h.surfaceInterface)
	if err != nil {
		return fmt.Errorf("wayland: create surface: %w", err)
	}
	h.surface = surface

	xdgSurf, err := h.marshalConstructorObj(h.xdgWmBase, 2, unsafe.Pointer(&xdg.surface), h.surface)
	if err != nil {
		return fmt.Errorf("wayland: create xdg_surface: %w", err)
	}
	h.xdgSurface = xdgSurf
	xdgHandlesMu.Lock()
	xdgSurfaceHndls[xdgSurf] = h
	xdgHandlesMu.Unlock()
	if err := h.addListener(xdgSurf, uintptr(unsafe.Pointer(&xdgSurfaceListener[0]))); err != nil {
		return fmt.Errorf("wayland: add xdg_surface listener: %w", err)
	}

	toplevel, err := h.marshalConstructor(xdgSurf, 1, unsafe.Pointer(&xdg.toplevel))
	if err != nil {
		return fmt.Errorf("wayland: create xdg_toplevel: %w", err)
	}
	h.xdgToplevel = toplevel
	toplevelHandlesMu.Lock()
	toplevelHandles[toplevel] = h
	toplevelHandlesMu.Unlock()
	// Before the first commit, so the first configure reaches OnConfigure.
	if err := h.addListener(toplevel, uintptr(unsafe.Pointer(&inputToplevelListener[0]))); err != nil {
		return fmt.Errorf("wayland: add xdg_toplevel listener: %w", err)
	}

	h.createToplevelDecoration()
	if h.toplevelDecor != 0 {
		xdgHandlesMu.Lock()
		toplevelDecorHndls[h.toplevelDecor] = h
		xdgHandlesMu.Unlock()
	}
	if err := h.createSurfaceScale(); err != nil {
		slog.Warn("wayland: fractional scale for a new window failed", "err", err)
	}

	h.SetTitle(opts.Title)
	h.SetAppID(opts.AppID)
	if opts.MinWidth > 0 || opts.MinHeight > 0 {
		h.SetMinSize(opts.MinWidth, opts.MinHeight)
	}
	if opts.MaxWidth > 0 || opts.MaxHeight > 0 {
		h.SetMaxSize(opts.MaxWidth, opts.MaxHeight)
	}
	if opts.Fullscreen {
		h.SetFullscreen()
	}

	h.marshalVoid(h.surface, 6) // wl_surface::commit, with no buffer
	if err := h.flush(); err != nil {
		return fmt.Errorf("wayland: flush new window: %w", err)
	}
	if err := h.WaitForConfigure(); err != nil {
		return err
	}
	h.marshalVoid(h.surface, 6)
	if err := h.flush(); err != nil {
		return fmt.Errorf("wayland: flush new window: %w", err)
	}
	return nil
}

// closeToplevel destroys a window opened with NewToplevel and leaves the
// connection and its other windows open. The GPU surface made from it must
// be gone first.
func (h *LibwaylandHandle) closeToplevel() {
	mu := h.displayMutex()
	mu.Lock()
	defer mu.Unlock()
	h.detachFromParent()
	h.destroyWindowObjects()
	_ = h.flush()
}

// detachFromParent stops routing input by h's surface.
func (h *LibwaylandHandle) detachFromParent() {
	if h.parent == nil {
		return
	}
	h.parent.childMu.Lock()
	if h.parent.children[h.surface] == h {
		delete(h.parent.children, h.surface)
	}
	h.parent.childMu.Unlock()
}

// closeChildren destroys every window opened with NewToplevel on h.
func (h *LibwaylandHandle) closeChildren() {
	h.childMu.Lock()
	children := make([]*LibwaylandHandle, 0, len(h.children))
	for _, c := range h.children {
		children = append(children, c)
	}
	h.children = nil
	h.childMu.Unlock()
	for _, c := range children {
		c.destroyWindowObjects()
	}
}

// DestroyWindow destroys the connection's own window (its surface, role,
// decorations, scale and app menu objects) and keeps the connection, its
// input and its other windows. The GPU surface made from it must be gone
// first. A window opened with NewToplevel is closed with Close instead.
func (h *LibwaylandHandle) DestroyWindow() {
	if h.parent != nil {
		h.closeToplevel()
		return
	}
	if h.surface == 0 || h.IsLayerShell() {
		return
	}
	h.displayMu.Lock()
	defer h.displayMu.Unlock()
	h.DestroyKDEAppmenu()
	h.destroyWindowObjects()
	_ = h.flush()
}

// destroyWindowObjects destroys h's per-window objects in reverse creation
// order, telling the compositor with each destroy request, and leaves the
// connection's objects alone. The caller holds the display lock or has
// stopped the render thread.
func (h *LibwaylandHandle) destroyWindowObjects() {
	if callback := h.detachFrameCallback(); callback != 0 {
		h.proxyDestroy(callback)
	}
	xdgHandlesMu.Lock()
	delete(xdgSurfaceHndls, h.xdgSurface)
	delete(toplevelDecorHndls, h.toplevelDecor)
	xdgHandlesMu.Unlock()
	h.UnregisterToplevel()

	h.destroyCSD()
	if h.toplevelDecor != 0 {
		h.marshalVoid(h.toplevelDecor, 0) // zxdg_toplevel_decoration_v1::destroy
		h.proxyDestroy(h.toplevelDecor)
		h.toplevelDecor = 0
	}
	h.destroySurfaceScale()
	if h.parent != nil {
		for global, output := range h.outputs {
			h.proxyDestroy(output)
			delete(h.outputs, global)
		}
	}
	if h.xdgToplevel != 0 {
		h.marshalVoid(h.xdgToplevel, 0) // xdg_toplevel::destroy
		h.proxyDestroy(h.xdgToplevel)
		h.xdgToplevel = 0
	}
	if h.xdgSurface != 0 {
		h.marshalVoid(h.xdgSurface, 0) // xdg_surface::destroy
		h.proxyDestroy(h.xdgSurface)
		h.xdgSurface = 0
	}
	if h.surface != 0 {
		h.marshalVoid(h.surface, 0) // wl_surface::destroy
		h.proxyDestroy(h.surface)
		h.surface = 0
	}
}
