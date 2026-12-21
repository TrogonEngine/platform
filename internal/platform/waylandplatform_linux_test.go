//go:build linux && !android

package platform

import (
	"errors"
	"testing"
	"time"

	"github.com/gogpu/gpucontext"

	"github.com/trogonengine/platform/internal/platform/eventqueue"
	"github.com/trogonengine/platform/internal/platform/wayland"
)

// TestWaylandASecondLayerSurfaceFailsToOpen checks that a second window
// asking for a layer surface answers an error and opens nothing.
func TestWaylandASecondLayerSurfaceFailsToOpen(t *testing.T) {
	primary := &waylandWindow{}
	p := &waylandPlatform{libwl: &wayland.LibwaylandHandle{}, primary: primary, primaryWindowID: 1}

	window, err := p.CreateWindow(Config{Title: "panel", Width: 320, Height: 40, LayerShell: &LayerShellConfig{}})

	if !errors.Is(err, errWaylandLayerShellWindow) {
		t.Fatalf("CreateWindow error = %v, want errWaylandLayerShellWindow", err)
	}
	if window != nil {
		t.Fatalf("CreateWindow window = %v, want nil", window)
	}
	if len(p.windows) != 0 || p.primaryWindowID != 1 {
		t.Fatalf("CreateWindow changed the windows: %v, primaryWindowID %d", p.windows, p.primaryWindowID)
	}
}

// TestWaylandASecondWindowWithoutXdgShellFailsToOpen checks that a second
// window on a connection that cannot open one answers an error and leaves
// the routing alone.
func TestWaylandASecondWindowWithoutXdgShellFailsToOpen(t *testing.T) {
	primary := newMultiWindowTestWindow(1, nil)
	p := &waylandPlatform{libwl: &wayland.LibwaylandHandle{}, primary: primary, primaryWindowID: 1}

	window, err := p.CreateWindow(Config{Title: "second", Width: 320, Height: 240})

	if err == nil || window != nil {
		t.Fatalf("CreateWindow = %v, %v; want an error and no window", window, err)
	}
	if len(p.windows) != 0 {
		t.Fatalf("CreateWindow routed input to a window that did not open: %v", p.windows)
	}
}

const (
	firstSurface  uintptr = 0x1000
	secondSurface uintptr = 0x2000
)

// newMultiWindowTestWindow is a window with ID id; seat is the window that
// keeps the keyboard state, nil for the seat window itself.
func newMultiWindowTestWindow(id WindowID, seat *waylandWindow) *waylandWindow {
	w := &waylandWindow{winID: id, seat: seat, startTime: time.Now(), currentCursor: -1, repeatFd: -1}
	if seat != nil {
		w.events = seat.events
		w.startTime = seat.startTime
	} else {
		w.events = eventqueue.New[Event](eventqueue.DefaultCapacity)
	}
	return w
}

// newMultiWindowTestPlatform answers a platform with two windows, on
// firstSurface (ID 1, the seat window) and secondSurface (ID 2), and the
// connection's input callbacks.
func newMultiWindowTestPlatform() (*waylandPlatform, *wayland.InputCallbacks, *waylandWindow, *waylandWindow) {
	first := newMultiWindowTestWindow(1, nil)
	second := newMultiWindowTestWindow(2, first)
	p := &waylandPlatform{primary: first, primaryWindowID: 1}
	p.addWindow(firstSurface, first)
	p.addWindow(secondSurface, second)
	callbacks := p.inputCallbacks()
	return p, callbacks, first, second
}

// wantEvents checks that the queue holds events of the given types for the
// given windows, in order.
func wantEvents(t *testing.T, q *eventqueue.Queue[Event], want ...struct {
	typ EventType
	id  WindowID
},
) []Event {
	t.Helper()
	got := drainEvents(q)
	if len(got) != len(want) {
		t.Fatalf("queued %d events %+v, want %d", len(got), got, len(want))
	}
	for i := range got {
		e := &got[i]
		if e.Type != want[i].typ || e.WindowID != want[i].id {
			t.Errorf("event %d is type %d for window %d, want type %d for window %d",
				i, e.Type, e.WindowID, want[i].typ, want[i].id)
		}
	}
	return got
}

type ev = struct {
	typ EventType
	id  WindowID
}

func TestWaylandPointerEventsGoToTheWindowThePointerEntered(t *testing.T) {
	_, cb, first, _ := newMultiWindowTestPlatform()
	q := first.events

	cb.OnPointerEnter(1, secondSurface, 10, 20)
	cb.OnPointerMotion(5, 11, 21)
	cb.OnPointerButton(2, 6, wayland.ButtonLeft, wayland.PointerButtonStatePressed)
	cb.OnPointerAxis(7, wayland.PointerAxisVerticalScroll, 3)
	got := wantEvents(t, q,
		ev{EventPointerEnter, 2}, ev{EventPointerMove, 2}, ev{EventPointerDown, 2}, ev{EventScroll, 2})
	if got[2].Pointer.X != 11 || got[2].Pointer.Y != 21 {
		t.Errorf("button at %v,%v, want the second window's 11,21", got[2].Pointer.X, got[2].Pointer.Y)
	}

	cb.OnPointerLeave(3, secondSurface)
	cb.OnPointerEnter(4, firstSurface, 1, 2)
	cb.OnPointerMotion(8, 3, 4)
	wantEvents(t, q, ev{EventPointerLeave, 2}, ev{EventPointerEnter, 1}, ev{EventPointerMove, 1})

	// The first window never saw the button: its button state is its own.
	if b := first.getButtons(); b != gpucontext.ButtonsNone {
		t.Errorf("first window buttons = %v, want none", b)
	}
}

func TestWaylandPointerEventsOutsideTheWindowsAreDropped(t *testing.T) {
	_, cb, first, _ := newMultiWindowTestPlatform()

	cb.OnPointerEnter(1, 0x9999, 1, 1) // a decoration subsurface, say
	cb.OnPointerMotion(2, 2, 2)
	cb.OnPointerButton(3, 3, wayland.ButtonLeft, wayland.PointerButtonStatePressed)
	cb.OnPointerLeave(4, 0)

	if got := drainEvents(first.events); len(got) != 0 {
		t.Fatalf("pointer outside the windows queued %+v, want nothing", got)
	}
}

func TestWaylandKeyboardEventsGoToTheFocusedWindow(t *testing.T) {
	_, cb, first, second := newMultiWindowTestPlatform()
	q := first.events

	cb.OnKeyboardModifiers(1, 1, 0, 0, 0) // Shift
	cb.OnKeyboardEnter(2, secondSurface, nil)
	cb.OnKeyboardKey(3, 4, 30, wayland.KeyStatePressed) // A
	cb.OnKeyboardKey(4, 5, 30, wayland.KeyStateReleased)
	got := wantEvents(t, q, ev{EventFocus, 2}, ev{EventKeyDown, 2}, ev{EventChar, 2}, ev{EventKeyUp, 2})
	if !got[0].Focused {
		t.Error("keyboard enter queued a focus loss")
	}
	if got[1].Mods&gpucontext.ModShift == 0 || got[2].Char != 'A' {
		t.Errorf("key in the second window: mods %v char %q, want Shift and 'A'", got[1].Mods, got[2].Char)
	}

	// The second window's pointer events carry the seat's modifiers.
	cb.OnPointerEnter(5, secondSurface, 0, 0)
	if mods := drainEvents(q)[0].Pointer.Modifiers; mods&gpucontext.ModShift == 0 {
		t.Errorf("pointer modifiers in the second window = %v, want Shift", mods)
	}

	cb.OnKeyboardLeave(6, secondSurface)
	cb.OnKeyboardKey(7, 8, 30, wayland.KeyStatePressed) // no focus: dropped
	cb.OnKeyboardEnter(8, firstSurface, nil)
	cb.OnKeyboardKey(9, 10, 30, wayland.KeyStateReleased)
	wantEvents(t, q, ev{EventFocus, 2}, ev{EventFocus, 1}, ev{EventKeyUp, 1})
	if second.keyTarget != 0 || first.keyTarget != 1 {
		t.Errorf("key targets: seat %d, second %d; want the first window's 1 on the seat", first.keyTarget, second.keyTarget)
	}
}

func TestWaylandTouchPointsStayWithTheWindowTheyStartedIn(t *testing.T) {
	_, cb, first, second := newMultiWindowTestPlatform()
	q := first.events

	cb.OnTouchDown(1, 1, firstSurface, 0, 5, 5)
	cb.OnTouchDown(2, 2, secondSurface, 1, 7, 7)
	cb.OnTouchMotion(3, 1, 8, 8)
	cb.OnTouchMotion(4, 0, 6, 6)
	cb.OnTouchUp(5, 5, 1)
	got := wantEvents(t, q,
		ev{EventPointerDown, 1}, ev{EventPointerDown, 2}, ev{EventPointerMove, 2}, ev{EventPointerMove, 1}, ev{EventPointerUp, 2})
	if !got[1].Pointer.IsPrimary {
		t.Error("the first touch in the second window is not its primary touch")
	}

	cb.OnTouchDown(6, 6, secondSurface, 2, 1, 1)
	cb.OnTouchCancel()
	got = drainEvents(q)
	cancels := map[WindowID]int{}
	for _, e := range got[1:] {
		if e.Pointer.Type != gpucontext.PointerCancel {
			t.Fatalf("touch cancel queued %+v", e)
		}
		cancels[e.WindowID]++
	}
	if cancels[1] != 1 || cancels[2] != 1 {
		t.Errorf("touch cancel ended %v touches by window, want one in each", cancels)
	}
	if len(first.touches) != 0 || len(second.touches) != 0 {
		t.Errorf("touches left after cancel: %v, %v", first.touches, second.touches)
	}
}

func TestWaylandConfigureAndCloseAreEachWindowsOwn(t *testing.T) {
	p, _, first, second := newMultiWindowTestPlatform()
	first.width, first.height = 320, 240
	second.width, second.height = 200, 100

	tl := p.toplevelCallbacks(second)
	tl.OnToplevelState(true, false)
	tl.OnConfigure(640, 480, true)
	got := wantEvents(t, first.events, ev{EventFocus, 2}, ev{EventResize, 2})
	if got[1].Width != 640 || got[1].Height != 480 {
		t.Errorf("resize to %dx%d, want 640x480", got[1].Width, got[1].Height)
	}
	if w, h := (&waylandPlatformWindow{platform: p, id: 2, win: second}).LogicalSize(); w != 640 || h != 480 {
		t.Errorf("second window size %dx%d, want 640x480", w, h)
	}
	if w, h := (&waylandPlatformWindow{platform: p, id: 1}).LogicalSize(); w != 320 || h != 240 {
		t.Errorf("first window size %dx%d, want it unchanged at 320x240", w, h)
	}
	if !second.isMaximized() || first.isMaximized() {
		t.Error("the maximized state went to the wrong window")
	}

	tl.OnClose()
	wantEvents(t, first.events, ev{EventClose, 2})
	if !(&waylandPlatformWindow{platform: p, id: 2, win: second}).ShouldClose() {
		t.Error("the second window does not report its close")
	}
	if (&waylandPlatformWindow{platform: p, id: 1}).ShouldClose() {
		t.Error("closing the second window closed the first")
	}
}

func TestWaylandDestroyedWindowGetsNoMoreInput(t *testing.T) {
	p, cb, first, second := newMultiWindowTestPlatform()

	cb.OnPointerEnter(1, secondSurface, 1, 1)
	cb.OnKeyboardEnter(2, secondSurface, nil)
	drainEvents(first.events)

	p.destroyWindow(second)
	if p.findWaylandWindowBySurface(secondSurface) != nil {
		t.Fatal("the destroyed window still receives input for its surface")
	}
	cb.OnPointerMotion(3, 2, 2)
	cb.OnKeyboardKey(4, 5, 30, wayland.KeyStatePressed)
	cb.OnPointerLeave(5, 0) // the compositor's leave for the destroyed surface
	cb.OnKeyboardLeave(6, 0)
	if got := drainEvents(first.events); len(got) != 0 {
		t.Fatalf("input after the window was destroyed queued %+v, want nothing", got)
	}

	// The first window goes on.
	cb.OnPointerEnter(7, firstSurface, 1, 1)
	wantEvents(t, first.events, ev{EventPointerEnter, 1})
}

func TestWaylandEachWindowKeepsItsCursor(t *testing.T) {
	p, cb, first, second := newMultiWindowTestPlatform()
	p.libwl = &wayland.LibwaylandHandle{} // no cursor-shape protocol: nothing is sent

	(&waylandPlatformWindow{platform: p, id: 2, win: second}).SetCursor(3)
	(&waylandPlatformWindow{platform: p, id: 1}).SetCursor(1)
	cb.OnPointerEnter(1, secondSurface, 0, 0)

	if first.requestedCursor != 1 || second.requestedCursor != 3 {
		t.Errorf("requested cursors: first %d, second %d; want 1 and 3", first.requestedCursor, second.requestedCursor)
	}
}
