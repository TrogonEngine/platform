//go:build windows

package platform

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	_ MonitorLister       = (*windowsPlatform)(nil)
	_ MonitorFullscreener = (*win32Window)(nil)
)

var (
	procEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	procEnumDisplaySettings = user32.NewProc("EnumDisplaySettingsW")
)

const (
	monitorInfoPrimary   = 0x1 // MONITORINFOF_PRIMARY
	enumCurrentSettings  = ^uintptr(0)
	dmDisplayFrequencyOK = 0x00400000 // DM_DISPLAYFREQUENCY
)

// monitorInfoEx is the Win32 MONITORINFOEXW structure.
type monitorInfoEx struct {
	monitorInfo
	device [32]uint16 // CCHDEVICENAME
}

// devMode is the Win32 DEVMODEW structure, display variant of its unions.
type devMode struct {
	deviceName         [32]uint16
	specVersion        uint16
	driverVersion      uint16
	size               uint16
	driverExtra        uint16
	fields             uint32
	position           point
	displayOrientation uint32
	displayFixedOutput uint32
	color              int16
	duplex             int16
	yResolution        int16
	ttOption           int16
	collate            int16
	formName           [32]uint16
	logPixels          uint16
	bitsPerPel         uint32
	pelsWidth          uint32
	pelsHeight         uint32
	displayFlags       uint32
	displayFrequency   uint32
	icmMethod          uint32
	icmIntent          uint32
	mediaType          uint32
	ditherType         uint32
	reserved1          uint32
	reserved2          uint32
	panningWidth       uint32
	panningHeight      uint32
}

// monitorEnum collects the HMONITORs EnumDisplayMonitors reports. The
// enumeration is synchronous, so a mutex around the call is enough to share
// one callback: syscall.NewCallback never frees one.
var monitorEnum struct {
	mu       sync.Mutex
	once     sync.Once
	callback uintptr
	found    []uintptr
}

func monitorEnumProc(hMonitor, _, _, _ uintptr) uintptr {
	monitorEnum.found = append(monitorEnum.found, hMonitor)
	return 1 // continue
}

// displayMonitor is one display as Win32 describes it.
type displayMonitor struct {
	Monitor
	rect rect // rcMonitor, physical pixels in virtual-screen coordinates
}

// enumMonitors lists the displays attached to the desktop.
func enumMonitors() ([]displayMonitor, error) {
	monitorEnum.mu.Lock()
	monitorEnum.once.Do(func() { monitorEnum.callback = syscall.NewCallback(monitorEnumProc) })
	monitorEnum.found = monitorEnum.found[:0]
	ok, _, err := syscall.SyscallN(procEnumDisplayMonitors.Addr(), 0, 0, monitorEnum.callback, 0)
	handles := append([]uintptr(nil), monitorEnum.found...)
	monitorEnum.mu.Unlock()
	if ok == 0 {
		return nil, fmt.Errorf("windows: EnumDisplayMonitors failed: %w", err)
	}

	monitors := make([]displayMonitor, 0, len(handles))
	for _, h := range handles {
		var mi monitorInfoEx
		mi.cbSize = uint32(unsafe.Sizeof(mi))
		if r, _, _ := syscall.SyscallN(procGetMonitorInfoW.Addr(), h, uintptr(unsafe.Pointer(&mi))); r == 0 {
			continue // unplugged during the enumeration
		}
		monitors = append(monitors, describeMonitor(&mi, displayRefreshRate(&mi.device)))
	}
	return monitors, nil
}

// describeMonitor builds the Monitor of a MONITORINFOEXW. The process is
// per-monitor DPI aware, so the rectangle is in physical pixels, the size of
// the display's current mode.
func describeMonitor(mi *monitorInfoEx, refresh float64) displayMonitor {
	r := mi.rcMonitor
	return displayMonitor{
		Monitor: Monitor{
			Name:        windows.UTF16ToString(mi.device[:]),
			X:           int(r.left),
			Y:           int(r.top),
			Width:       int(r.right - r.left),
			Height:      int(r.bottom - r.top),
			RefreshRate: refresh,
			Primary:     mi.dwFlags&monitorInfoPrimary != 0,
		},
		rect: r,
	}
}

// displayRefreshRate answers the refresh rate of a display device's current
// mode, or 0 when the driver reports its default (0 or 1 hertz) or nothing.
func displayRefreshRate(device *[32]uint16) float64 {
	var dm devMode
	dm.size = uint16(unsafe.Sizeof(dm))
	r, _, _ := syscall.SyscallN(procEnumDisplaySettings.Addr(),
		uintptr(unsafe.Pointer(&device[0])), enumCurrentSettings, uintptr(unsafe.Pointer(&dm)))
	return refreshFromDevMode(r != 0, &dm)
}

func refreshFromDevMode(ok bool, dm *devMode) float64 {
	if !ok || dm.fields&dmDisplayFrequencyOK == 0 || dm.displayFrequency <= 1 {
		return 0
	}
	return float64(dm.displayFrequency)
}

// Monitors lists the displays attached to the desktop. Names are GDI device
// names such as `\\.\DISPLAY1`; positions and sizes are physical pixels.
func (p *windowsPlatform) Monitors() ([]Monitor, error) {
	found, err := enumMonitors()
	if err != nil {
		return nil, err
	}
	monitors := make([]Monitor, len(found))
	for i, m := range found {
		monitors[i] = m.Monitor
	}
	return monitors, nil
}

// SetFullscreenOn makes the window borderless fullscreen on the named
// display, the same fullscreen SetFullscreen enters, and moves a window that
// is already fullscreen. SetFullscreen(false) restores the window as it was
// before the first of them.
func (w *win32Window) SetFullscreenOn(name string) error {
	monitors, err := enumMonitors()
	if err != nil {
		return err
	}
	for _, m := range monitors {
		if m.Name != name {
			continue
		}
		if !w.fullscreen {
			w.saveAndStripFrame()
			w.fullscreen = true
		}
		w.coverMonitor(m.rect)
		return nil
	}
	return fmt.Errorf("windows: no monitor %q", name)
}
