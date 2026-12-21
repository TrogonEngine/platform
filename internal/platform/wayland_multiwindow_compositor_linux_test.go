//go:build linux

package platform

import (
	"os"
	"testing"
	"time"
)

// TestWaylandMultiWindowOnACompositor opens, uses and closes several windows
// on a real compositor. It needs one, so it runs only with
// TROGON_WAYLAND_COMPOSITOR_TEST=1 and WAYLAND_DISPLAY set, for example in a
// private session:
//
//	dbus-run-session -- kwin_wayland --virtual --no-lockscreen --exit-with-session ./run.sh
//	dbus-run-session -- mutter --headless --wayland --no-x11 --virtual-monitor 800x600 -- ./run.sh
//
// with HOME and the XDG directories pointing at a throwaway directory, so the
// compositor does not write to the real session's settings. No GPU is used:
// the windows get no buffers.
func TestWaylandMultiWindowOnACompositor(t *testing.T) {
	if os.Getenv("TROGON_WAYLAND_COMPOSITOR_TEST") != "1" || os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("needs a compositor: TROGON_WAYLAND_COMPOSITOR_TEST=1 and WAYLAND_DISPLAY")
	}
	p, ok := newPlatformManager().(*waylandPlatform)
	if !ok {
		t.Fatal("WAYLAND_DISPLAY is set and the platform is not Wayland")
	}
	if err := p.Init(); err != nil {
		t.Fatal(err)
	}
	defer p.Destroy()

	first, err := p.CreateWindow(Config{Title: "first", Width: 320, Height: 240, Resizable: true})
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.CreateWindow(Config{Title: "second", AppID: "test.second", Width: 200, Height: 150, Resizable: true})
	if err != nil {
		t.Fatalf("second window: %v", err)
	}
	fixed, err := p.CreateWindow(Config{Title: "fixed", Width: 100, Height: 100})
	if err != nil {
		t.Fatalf("third window: %v", err)
	}
	t.Logf("decorations: first CSD %v, second CSD %v",
		p.libwl.CSDActive(), second.(*waylandPlatformWindow).libwayland().CSDActive())

	ids := map[WindowID]bool{first.ID(): true, second.ID(): true, fixed.ID(): true}
	if len(ids) != 3 {
		t.Fatalf("window IDs %d %d %d are not distinct", first.ID(), second.ID(), fixed.ID())
	}
	d1, s1 := first.GetHandle()
	d2, s2 := second.GetHandle()
	d3, s3 := fixed.GetHandle()
	if d1 == 0 || d1 != d2 || d1 != d3 {
		t.Errorf("displays %#x %#x %#x, want one connection", d1, d2, d3)
	}
	if s1 == 0 || s2 == 0 || s3 == 0 || s1 == s2 || s2 == s3 || s1 == s3 {
		t.Errorf("surfaces %#x %#x %#x, want three", s1, s2, s3)
	}
	for _, w := range []PlatformWindow{second, fixed} {
		if !w.(*waylandPlatformWindow).libwayland().InitialConfigureReceived() {
			t.Errorf("window %d opened before its first configure", w.ID())
		}
	}
	if w, h := second.LogicalSize(); w <= 0 || h <= 0 {
		t.Errorf("second window size %dx%d", w, h)
	}

	// Requests on one window leave the connection healthy.
	second.SetTitle("second, renamed")
	second.SetMinSize(100, 80)
	second.(*waylandPlatformWindow).RequestSize(260, 180)
	second.SetFullscreen(true)
	second.SetFullscreen(false)
	second.SetCursor(2)
	second.Minimize()
	pump(t, p, 300*time.Millisecond)

	// Closing a window leaves the others open.
	second.Destroy()
	if err := p.libwl.Roundtrip(); err != nil {
		t.Fatalf("roundtrip after closing a window: %v", err)
	}
	if p.libwl.OwnsSurface(s2) || p.findWaylandWindowBySurface(s2) != nil {
		t.Error("the closed window's surface still routes input")
	}
	if !p.libwl.OwnsSurface(s3) || p.findWaylandWindowBySurface(s3) == nil {
		t.Error("closing a window stopped another's input")
	}

	// So does closing the first one, which holds the connection.
	first.Destroy()
	if err := p.libwl.Roundtrip(); err != nil {
		t.Fatalf("roundtrip after closing the first window: %v", err)
	}
	fourth, err := p.CreateWindow(Config{Title: "fourth", Width: 150, Height: 150, Resizable: true})
	if err != nil {
		t.Fatalf("a window after the first closed: %v", err)
	}
	fourth.SetTitle("fourth, renamed")
	pump(t, p, 200*time.Millisecond)
	fixed.Destroy()
	fourth.Destroy()
	if err := p.libwl.Roundtrip(); err != nil {
		t.Fatalf("roundtrip after closing every window: %v", err)
	}
}

// pump dispatches the connection's events for d and fails on a lost
// connection.
func pump(t *testing.T, p *waylandPlatform, d time.Duration) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); {
		e := p.PollEvents()
		if e.Type == EventClose && e.Forced {
			t.Fatalf("connection lost: %+v", e)
		}
		if e.Type == EventNone {
			time.Sleep(5 * time.Millisecond)
		}
	}
}
