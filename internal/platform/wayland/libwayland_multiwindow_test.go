//go:build linux

package wayland

import (
	"testing"
	"unsafe"
)

const (
	testFirstSurface  uintptr = 0x1000
	testSecondSurface uintptr = 0x2000
	testCSDSurface    uintptr = 0x3000
)

// newTestConnection answers a connection's handle with its own window on
// testFirstSurface and a second window, opened with NewToplevel, on
// testSecondSurface.
func newTestConnection() (conn, second *LibwaylandHandle) {
	conn = &LibwaylandHandle{
		display:    0xd15,
		appQueue:   0xa99,
		compositor: 0xc0,
		xdgWmBase:  0xb0,
		surface:    testFirstSurface,
		xdgSurface: 0xf1,
	}
	second = conn.newChild()
	second.surface = testSecondSurface
	conn.children = map[uintptr]*LibwaylandHandle{testSecondSurface: second}
	return conn, second
}

func TestOwnsSurfaceKnowsEveryWindowOnTheConnection(t *testing.T) {
	conn, second := newTestConnection()
	for _, c := range []struct {
		surface uintptr
		want    bool
	}{
		{testFirstSurface, true},
		{testSecondSurface, true},
		{testCSDSurface, false},
		{0, false},
	} {
		if got := conn.OwnsSurface(c.surface); got != c.want {
			t.Errorf("OwnsSurface(%#x) = %v, want %v", c.surface, got, c.want)
		}
	}

	second.detachFromParent()
	if conn.OwnsSurface(testSecondSurface) {
		t.Error("a closed window's surface still routes input")
	}
}

func TestNewChildSharesTheConnectionNotTheWindow(t *testing.T) {
	conn, _ := newTestConnection()
	conn.fnProxyMarshal = unsafe.Pointer(&conn.display) // any symbol
	conn.decorManager, conn.fractionalScaleMgr, conn.viewporter = 0xde, 0xf5, 0x7e
	conn.xdgToplevel, conn.viewport, conn.csdActive = 0x71, 0x7f, true

	c := conn.newChild()

	if c.parent != conn || !c.IsChild() || conn.IsChild() {
		t.Fatal("the child does not name its connection")
	}
	if c.display != conn.display || c.appQueue != conn.appQueue || c.compositor != conn.compositor ||
		c.xdgWmBase != conn.xdgWmBase || c.decorManager != conn.decorManager ||
		c.fractionalScaleMgr != conn.fractionalScaleMgr || c.viewporter != conn.viewporter ||
		c.fnProxyMarshal != conn.fnProxyMarshal {
		t.Error("the child does not share the connection's objects and symbols")
	}
	if c.surface != 0 || c.xdgSurface != 0 || c.xdgToplevel != 0 || c.viewport != 0 || c.csdActive {
		t.Error("the child starts with the connection window's objects")
	}
}

// The render thread presents to any window under the lock the main thread
// dispatches every window's events under: one lock per connection.
func TestWindowsOnAConnectionShareTheDisplayLock(t *testing.T) {
	conn, second := newTestConnection()

	second.DisplayLock()
	if conn.displayMu.TryLock() {
		conn.displayMu.Unlock()
		t.Fatal("a second window's display lock is not the connection's")
	}
	second.DisplayUnlock()
	if !conn.displayMu.TryLock() {
		t.Fatal("the connection's display lock stayed held")
	}
	conn.displayMu.Unlock()
}

func TestNewToplevelNeedsTheConnectionsXdgShell(t *testing.T) {
	conn, second := newTestConnection()
	if _, err := second.NewToplevel(ToplevelOptions{}); err == nil {
		t.Error("NewToplevel on a window's handle succeeded")
	}
	if _, err := (&LibwaylandHandle{}).NewToplevel(ToplevelOptions{}); err == nil {
		t.Error("NewToplevel without xdg_wm_base succeeded")
	}
	if len(conn.children) != 1 {
		t.Errorf("failed opens changed the windows: %v", conn.children)
	}
}

// useInputHandler makes h the connection whose seat callbacks fire.
func useInputHandler(t *testing.T, h *LibwaylandHandle) {
	t.Helper()
	previous := inputCallbackHandle
	inputCallbackHandle = h
	t.Cleanup(func() { inputCallbackHandle = previous })
}

func TestSeatEnterEventsNameTheWindowsSurface(t *testing.T) {
	conn, _ := newTestConnection()
	var entered, left, focused, unfocused, touched []uintptr
	conn.inputCallbacks = &InputCallbacks{
		OnPointerEnter:  func(_ uint32, s uintptr, _, _ float64) { entered = append(entered, s) },
		OnPointerLeave:  func(_ uint32, s uintptr) { left = append(left, s) },
		OnKeyboardEnter: func(_ uint32, s uintptr, _ []uint32) { focused = append(focused, s) },
		OnKeyboardLeave: func(_ uint32, s uintptr) { unfocused = append(unfocused, s) },
		OnTouchDown: func(_, _ uint32, s uintptr, _ int32, _, _ float64) {
			touched = append(touched, s)
		},
	}
	useInputHandler(t, conn)

	for _, s := range []uintptr{testFirstSurface, testSecondSurface, testCSDSurface} {
		inputPointerEnterCb(0, 0, 1, s, 256, 256)
		inputPointerLeaveCb(0, 0, 2, s)
		inputKeyboardEnterCb(0, 0, 3, s, 0)
		inputKeyboardLeaveCb(0, 0, 4, s)
		inputTouchDownCb(0, 0, 5, 6, s, 0, 256, 256)
	}
	inputPointerLeaveCb(0, 0, 7, 0) // a destroyed window's surface

	ours := []uintptr{testFirstSurface, testSecondSurface}
	for name, got := range map[string][]uintptr{
		"pointer enter": entered, "keyboard enter": focused, "touch down": touched,
	} {
		if len(got) != 2 || got[0] != ours[0] || got[1] != ours[1] {
			t.Errorf("%s reached %#x, want the two windows' surfaces %#x", name, got, ours)
		}
	}
	if len(left) != 3 || left[2] != 0 {
		t.Errorf("pointer leave reached %#x, want both windows and the destroyed one (0)", left)
	}
	if len(unfocused) != 3 {
		t.Errorf("keyboard leave reached %#x, want every leave", unfocused)
	}
}

// Each window's xdg_toplevel events reach its own callbacks.
func TestToplevelEventsReachTheirOwnWindow(t *testing.T) {
	conn, second := newTestConnection()
	var firstClosed, secondClosed int
	var secondSize [2]int32
	conn.inputCallbacks = &InputCallbacks{OnClose: func() { firstClosed++ }}
	second.inputCallbacks = &InputCallbacks{
		OnClose:     func() { secondClosed++ },
		OnConfigure: func(w, h int32, _ bool) { secondSize = [2]int32{w, h} },
	}
	conn.xdgToplevel, second.xdgToplevel = 0x71, 0x72
	toplevelHandlesMu.Lock()
	toplevelHandles[conn.xdgToplevel] = conn
	toplevelHandles[second.xdgToplevel] = second
	toplevelHandlesMu.Unlock()
	t.Cleanup(func() {
		conn.UnregisterToplevel()
		second.UnregisterToplevel()
	})

	inputToplevelConfigureCb(0, second.xdgToplevel, 640, 480, 0)
	inputToplevelCloseCb(0, second.xdgToplevel)

	if secondSize != [2]int32{640, 480} || second.configuredW != 640 || conn.configuredW != 0 {
		t.Errorf("configure: second got %v (configured %d), first configured %d",
			secondSize, second.configuredW, conn.configuredW)
	}
	if secondClosed != 1 || firstClosed != 0 {
		t.Errorf("close reached the first window %d times and the second %d, want 0 and 1", firstClosed, secondClosed)
	}
}

// Closing a window takes it out of the callback maps, so a late event for
// its proxies reaches nothing.
func TestClosedWindowLeavesTheCallbackMaps(t *testing.T) {
	_, second := newTestConnection()
	second.xdgToplevel = 0 // zero proxies: no requests are marshaled
	toplevelHandlesMu.Lock()
	toplevelHandles[0x7777] = second
	toplevelHandlesMu.Unlock()
	second.xdgToplevel = 0x7777
	closed := 0
	second.inputCallbacks = &InputCallbacks{OnClose: func() { closed++ }}

	second.UnregisterToplevel()
	second.detachFromParent()
	inputToplevelCloseCb(0, 0x7777)

	if closed != 0 {
		t.Error("a closed window still receives its toplevel's events")
	}
	if second.parent.OwnsSurface(testSecondSurface) {
		t.Error("a closed window still routes input")
	}
}
