//go:build linux && !android

package platform

import (
	"os"
	"testing"
	"time"

	"github.com/gogpu/gpucontext"
)

func TestEvdevByKey(t *testing.T) {
	for key, want := range map[gpucontext.Key]uint32{
		gpucontext.KeyW: 17, gpucontext.KeyEscape: 1, gpucontext.KeyEnter: 28,
	} {
		if got := evdevByKey()[key]; got != want {
			t.Errorf("key %v has evdev code %d, want %d", key, got, want)
		}
	}
}

// TestDisplayServer runs against a real display server. Set
// GOGPU_TEST_DISPLAY_SERVER=1 with WAYLAND_DISPLAY or DISPLAY naming a private
// one: it opens a window and makes it fullscreen on every monitor in turn.
func TestDisplayServer(t *testing.T) {
	if os.Getenv("GOGPU_TEST_DISPLAY_SERVER") == "" {
		t.Skip("GOGPU_TEST_DISPLAY_SERVER is not set")
	}
	manager := newPlatformManager()
	if err := manager.Init(); err != nil {
		t.Fatal(err)
	}
	defer manager.Destroy()
	window, err := manager.CreateWindow(Config{Title: "display test", Width: 320, Height: 240})
	if err != nil {
		t.Fatal(err)
	}
	defer window.Destroy()
	window.Show()
	pump := func() {
		for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			manager.PollEvents()
		}
	}
	pump()

	monitors, err := manager.(MonitorLister).Monitors()
	if err != nil || len(monitors) == 0 {
		t.Fatalf("monitors %+v, error %v", monitors, err)
	}
	for _, m := range monitors {
		t.Logf("%+v", m)
		if m.Name == "" || m.Width <= 0 || m.Height <= 0 {
			t.Errorf("incomplete monitor %+v", m)
		}
		if err := window.(MonitorFullscreener).SetFullscreenOn(m.Name); err != nil {
			t.Errorf("fullscreen on %s: %v", m.Name, err)
		}
		pump()
		if !window.IsFullscreen() {
			t.Errorf("not fullscreen on %s", m.Name)
		}
		w, h := window.PhysicalSize()
		t.Logf("window is %dx%d on %s", w, h, m.Name)
	}
	if err := window.(MonitorFullscreener).SetFullscreenOn("no such monitor"); err == nil {
		t.Error("fullscreen on a monitor that isn't there succeeded")
	}
	if got := manager.(KeyLabeler).KeyLabel(gpucontext.KeyEscape); got != "" {
		t.Errorf("Escape is labeled %q", got)
	}
	t.Logf("W is labeled %q", manager.(KeyLabeler).KeyLabel(gpucontext.KeyW))
}
