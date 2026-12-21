//go:build linux && !android

package platform

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/gogpu/gpucontext"
)

// keyLabelLayouts maps an XKB layout to what its keys print, by position:
// KeyW is the key right of the top row's first, wherever the layout puts W.
var keyLabelLayouts = map[string]map[gpucontext.Key]string{
	"us": {gpucontext.KeyQ: "Q", gpucontext.KeyW: "W", gpucontext.KeyZ: "Z", gpucontext.KeyY: "Y"},
	"fr": {gpucontext.KeyQ: "A", gpucontext.KeyW: "Z", gpucontext.KeyA: "Q", gpucontext.KeyE: "E"},
	"de": {gpucontext.KeyZ: "Y", gpucontext.KeyY: "Z", gpucontext.KeyW: "W"},
}

// TestKeyLabels checks the labels of physical keys against real keyboard
// layouts. On X11 it switches the layout of the display under the running
// program, so set GOGPU_TEST_KEY_LABELS only on a private one (Xvfb). A
// Wayland client can't switch layouts: there the variable names the layout
// the compositor was started with.
func TestKeyLabels(t *testing.T) {
	layout := os.Getenv("GOGPU_TEST_KEY_LABELS")
	if layout == "" {
		t.Skip("GOGPU_TEST_KEY_LABELS is not set")
	}
	manager := newPlatformManager()
	if err := manager.Init(); err != nil {
		t.Fatal(err)
	}
	defer manager.Destroy()
	window, err := manager.CreateWindow(Config{Title: "key labels", Width: 320, Height: 240})
	if err != nil {
		t.Fatal(err)
	}
	defer window.Destroy()
	window.Show()
	labels := manager.(KeyLabeler)
	// The new layout arrives as an event, so it applies once the next
	// poll has seen it.
	settle := func(want map[gpucontext.Key]string) {
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			manager.PollEvents()
			right := true
			for key, label := range want {
				right = right && labels.KeyLabel(key) == label
			}
			if right {
				return
			}
		}
	}
	check := func(name string) {
		t.Helper()
		want, ok := keyLabelLayouts[name]
		if !ok {
			t.Fatalf("no expectation for layout %q", name)
		}
		settle(want)
		for key, label := range want {
			if got := labels.KeyLabel(key); got != label {
				t.Errorf("%s: key %v is labeled %q, want %q", name, key, got, label)
			}
		}
	}
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		check(layout)
		return
	}
	set := func(name string) {
		t.Helper()
		if out, err := exec.Command("setxkbmap", name).CombinedOutput(); err != nil {
			t.Skipf("setxkbmap %s: %v %s", name, err, out)
		}
	}
	defer set("us")
	for _, name := range []string{"fr", "de", "us"} {
		set(name)
		check(name)
	}
}
