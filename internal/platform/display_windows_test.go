//go:build windows

package platform

import (
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The structures must match the Win32 headers byte for byte.
func TestDisplayStructLayout(t *testing.T) {
	var dm devMode
	for _, c := range []struct {
		name      string
		got, want uintptr
	}{
		{"sizeof(DEVMODEW)", unsafe.Sizeof(dm), 220},
		{"DEVMODEW.dmFields", unsafe.Offsetof(dm.fields), 72},
		{"DEVMODEW.dmPelsWidth", unsafe.Offsetof(dm.pelsWidth), 172},
		{"DEVMODEW.dmDisplayFrequency", unsafe.Offsetof(dm.displayFrequency), 184},
		{"sizeof(MONITORINFOEXW)", unsafe.Sizeof(monitorInfoEx{}), 104},
	} {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}

func TestRefreshFromDevMode(t *testing.T) {
	for _, c := range []struct {
		ok     bool
		fields uint32
		hz     uint32
		want   float64
	}{
		{true, dmDisplayFrequencyOK, 144, 144},
		{true, dmDisplayFrequencyOK, 1, 0}, // the hardware default
		{true, dmDisplayFrequencyOK, 0, 0},
		{true, 0, 60, 0},
		{false, dmDisplayFrequencyOK, 60, 0},
	} {
		dm := devMode{fields: c.fields, displayFrequency: c.hz}
		if got := refreshFromDevMode(c.ok, &dm); got != c.want {
			t.Errorf("refreshFromDevMode(%v, fields %#x, %d Hz) = %v, want %v", c.ok, c.fields, c.hz, got, c.want)
		}
	}
}

func TestDescribeMonitor(t *testing.T) {
	var mi monitorInfoEx
	mi.rcMonitor = rect{left: -1920, top: 0, right: 0, bottom: 1080}
	mi.dwFlags = monitorInfoPrimary
	copy(mi.device[:], windows.StringToUTF16(`\\.\DISPLAY2`))
	got := describeMonitor(&mi, 59.94)
	want := Monitor{Name: `\\.\DISPLAY2`, X: -1920, Y: 0, Width: 1920, Height: 1080, RefreshRate: 59.94, Primary: true}
	if got.Monitor != want || got.rect != mi.rcMonitor {
		t.Errorf("describeMonitor = %+v, want %+v", got, want)
	}
}

func TestWindowsMonitorsAndFullscreenOn(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	p := newPlatformManager().(*windowsPlatform)
	if err := p.Init(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		p.Destroy()
		windows.NewLazySystemDLL("ole32.dll").NewProc("OleUninitialize").Call()
	}()

	monitors, err := p.Monitors()
	if err != nil {
		t.Fatal(err)
	}
	if len(monitors) == 0 {
		t.Fatal("no monitors")
	}
	primaries := 0
	for _, m := range monitors {
		t.Logf("%+v", m)
		if m.Name == "" || m.Width <= 0 || m.Height <= 0 {
			t.Errorf("incomplete monitor %+v", m)
		}
		if m.Primary {
			primaries++
		}
	}
	if primaries != 1 {
		t.Errorf("%d primary monitors, want 1", primaries)
	}

	created, err := p.CreateWindow(Config{Title: "Fullscreen on test", Width: 320, Height: 240})
	if err != nil {
		t.Fatal(err)
	}
	w := created.(*win32Window)
	w.Show()

	if err := w.SetFullscreenOn("no such display"); err == nil {
		t.Error("SetFullscreenOn accepted an unknown display")
	}
	if w.IsFullscreen() {
		t.Fatal("a failed SetFullscreenOn changed the window")
	}

	for _, m := range monitors {
		if err := w.SetFullscreenOn(m.Name); err != nil {
			t.Fatal(err)
		}
		if !w.IsFullscreen() {
			t.Fatal("SetFullscreenOn did not enter fullscreen")
		}
		assertFullscreenBounds(t, w)
		var bounds rect
		user32.NewProc("GetWindowRect").Call(uintptr(w.hwnd), uintptr(unsafe.Pointer(&bounds)))
		if int(bounds.left) != m.X || int(bounds.top) != m.Y {
			t.Errorf("fullscreen on %s at %d,%d, want %d,%d", m.Name, bounds.left, bounds.top, m.X, m.Y)
		}
	}

	w.SetFullscreen(false)
	assertWindowVisible(t, w, true)
	if width, height := w.LogicalSize(); width != 320 || height != 240 {
		t.Errorf("restored client size = %dx%d, want 320x240", width, height)
	}
	style, _, _ := procGetWindowLongPtrW.Call(uintptr(w.hwnd), gwlStyle)
	if style&wsOverlappedWindow != wsOverlappedWindow {
		t.Errorf("restored window is missing decorations: style=%#x", style)
	}
}
