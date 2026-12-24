//go:build darwin

package darwin

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"unsafe"

	"github.com/trogonengine/goffi/ffi"
	"github.com/trogonengine/goffi/types"
)

// Screen describes one display, an NSScreen.
type Screen struct {
	// DisplayID is the CGDirectDisplayID, the NSScreenNumber of the
	// screen's deviceDescription. It stays the same while the display is
	// connected.
	DisplayID uint32
	// Name is the screen's localizedName (macOS 10.15 and later), made
	// unique among the screens; "Display <DisplayID>" without one.
	Name string
	// Frame is the screen in Cocoa screen coordinates, points with the
	// origin at the bottom left of the primary screen.
	Frame NSRect
	// Scale is the backingScaleFactor, pixels per point.
	Scale float64
	// RefreshRate is in hertz, 0 when the system does not report it.
	RefreshRate float64
	// Primary is the first of [NSScreen screens], the one with the menu bar
	// whose frame origin is (0, 0).
	Primary bool
}

var screenSels struct {
	once                   sync.Once
	deviceDescription      SEL
	objectForKey           SEL
	unsignedIntegerValue   SEL
	localizedName          SEL
	screen                 SEL
	maximumFramesPerSecond SEL
	windowDidExitFull      SEL
}

func initScreenSelectors() {
	screenSels.once.Do(func() {
		screenSels.deviceDescription = RegisterSelector("deviceDescription")
		screenSels.objectForKey = RegisterSelector("objectForKey:")
		screenSels.unsignedIntegerValue = RegisterSelector("unsignedIntegerValue")
		screenSels.localizedName = RegisterSelector("localizedName")
		screenSels.screen = RegisterSelector("screen")
		screenSels.maximumFramesPerSecond = RegisterSelector("maximumFramesPerSecond")
		screenSels.windowDidExitFull = RegisterSelector("windowDidExitFullScreen:")
	})
}

// Screens lists the connected displays. Call it on the main thread.
func Screens() []Screen {
	if err := initRuntime(); err != nil {
		return nil
	}
	initSelectors()
	initClasses()
	initScreenSelectors()

	array := classes.NSScreen.Send(selectors.screens)
	if array.IsNil() {
		return nil
	}
	key := NewNSString("NSScreenNumber")
	defer key.Release()

	count := array.GetUint64(selectors.count)
	screens := make([]Screen, 0, count)
	for i := range count {
		s := array.SendPtr(selectors.objectAtIndex, uintptr(i))
		if s.IsNil() {
			continue
		}
		screen := Screen{
			Frame:   s.GetRect(selectors.frame),
			Scale:   s.GetDouble(selectors.backingScaleFactor),
			Primary: i == 0,
		}
		if desc := s.Send(screenSels.deviceDescription); !desc.IsNil() {
			if number := desc.SendPtr(screenSels.objectForKey, key.ID().Ptr()); !number.IsNil() {
				screen.DisplayID = uint32(number.GetUint64(screenSels.unsignedIntegerValue))
			}
		}
		if respondsTo(s, screenSels.localizedName) {
			screen.Name = nsStringToGoString(s.Send(screenSels.localizedName))
		}
		screen.RefreshRate = displayRefreshRate(screen.DisplayID)
		if screen.RefreshRate == 0 && respondsTo(s, screenSels.maximumFramesPerSecond) {
			screen.RefreshRate = float64(s.GetInt64(screenSels.maximumFramesPerSecond))
		}
		screens = append(screens, screen)
	}
	uniqueScreenNames(screens)
	return screens
}

// uniqueScreenNames names screens that have no name and tells apart those
// that share one, such as two monitors of the same model.
func uniqueScreenNames(screens []Screen) {
	seen := map[string]int{}
	for i := range screens {
		if screens[i].Name == "" {
			screens[i].Name = fmt.Sprintf("Display %d", screens[i].DisplayID)
		}
		seen[screens[i].Name]++
	}
	for i := range screens {
		if seen[screens[i].Name] > 1 {
			screens[i].Name = fmt.Sprintf("%s (%d)", screens[i].Name, screens[i].DisplayID)
		}
	}
}

// respondsTo asks -[NSObject respondsToSelector:]. The BOOL is the low byte
// of the returned word.
func respondsTo(obj ID, sel SEL) bool {
	return obj.SendPtr(selectors.respondsToSelector, uintptr(sel))&0xff != 0
}

// screenWithDisplay returns the NSScreen of a CGDirectDisplayID, 0 when it
// is not connected.
func screenWithDisplay(displayID uint32) ID {
	array := classes.NSScreen.Send(selectors.screens)
	if array.IsNil() {
		return 0
	}
	key := NewNSString("NSScreenNumber")
	defer key.Release()
	for i := range array.GetUint64(selectors.count) {
		s := array.SendPtr(selectors.objectAtIndex, uintptr(i))
		desc := s.Send(screenSels.deviceDescription)
		if desc.IsNil() {
			continue
		}
		number := desc.SendPtr(screenSels.objectForKey, key.ID().Ptr())
		if !number.IsNil() && number.GetUint64(screenSels.unsignedIntegerValue) == uint64(displayID) {
			return s
		}
	}
	return 0
}

// --- CoreGraphics display modes ---

var displayCG struct {
	once sync.Once
	err  error

	copyMode, refreshRate, release unsafe.Pointer
	cifCopy, cifRate, cifRelease   *types.CallInterface
}

func loadDisplayCG() error {
	lib, err := ffi.LoadLibrary("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
	if err != nil {
		return err
	}
	for _, s := range []struct {
		name string
		fn   *unsafe.Pointer
	}{
		{"CGDisplayCopyDisplayMode", &displayCG.copyMode},
		{"CGDisplayModeGetRefreshRate", &displayCG.refreshRate},
		{"CGDisplayModeRelease", &displayCG.release},
	} {
		if *s.fn, err = ffi.GetSymbol(lib, s.name); err != nil {
			return err
		}
	}
	displayCG.cifCopy = &types.CallInterface{}
	if err := ffi.PrepareCallInterface(displayCG.cifCopy, types.DefaultCall,
		types.PointerTypeDescriptor, []*types.TypeDescriptor{types.UInt32TypeDescriptor}); err != nil {
		return err
	}
	displayCG.cifRate = &types.CallInterface{}
	if err := ffi.PrepareCallInterface(displayCG.cifRate, types.DefaultCall,
		types.DoubleTypeDescriptor, []*types.TypeDescriptor{types.PointerTypeDescriptor}); err != nil {
		return err
	}
	displayCG.cifRelease = &types.CallInterface{}
	return ffi.PrepareCallInterface(displayCG.cifRelease, types.DefaultCall,
		types.VoidTypeDescriptor, []*types.TypeDescriptor{types.PointerTypeDescriptor})
}

// displayRefreshRate answers the refresh rate of a display's current mode
// (CGDisplayModeGetRefreshRate), 0 when CoreGraphics has none, as for most
// built-in panels.
func displayRefreshRate(displayID uint32) float64 {
	displayCG.once.Do(func() { displayCG.err = loadDisplayCG() })
	if displayCG.err != nil || displayID == 0 {
		return 0
	}
	var mode unsafe.Pointer
	args := [1]unsafe.Pointer{unsafe.Pointer(&displayID)}
	if _, err := ffi.CallFunction(displayCG.cifCopy, displayCG.copyMode, unsafe.Pointer(&mode), args[:]); err != nil || mode == nil {
		return 0
	}
	var rate float64
	modeArg := [1]unsafe.Pointer{unsafe.Pointer(&mode)}
	_, _ = ffi.CallFunction(displayCG.cifRate, displayCG.refreshRate, unsafe.Pointer(&rate), modeArg[:])
	_, _ = ffi.CallFunction(displayCG.cifRelease, displayCG.release, nil, modeArg[:])
	if math.IsNaN(rate) || rate < 0 {
		return 0
	}
	return rate
}

// --- fullscreen on a chosen screen ---

// ErrNoScreen reports a display that is not connected.
var ErrNoScreen = errors.New("darwin: no such screen")

// FullScreenOn enters native fullscreen on the screen of a display. A
// window that is fullscreen on another screen leaves fullscreen first; the
// windowDidExitFullScreen: delegate then moves it and enters again, since a
// fullscreen space cannot move between displays. Call it on the main thread.
func (w *Window) FullScreenOn(displayID uint32) error {
	initSelectors()
	initClasses()
	initScreenSelectors()
	screen := screenWithDisplay(displayID)
	if screen.IsNil() {
		return ErrNoScreen
	}

	w.mu.Lock()
	nsWindow := w.nsWindow
	visible := w.visible
	w.mu.Unlock()
	if nsWindow.IsNil() {
		return nil
	}

	if w.IsFullScreen() {
		if nsWindow.Send(screenSels.screen) == screen {
			return nil
		}
		w.mu.Lock()
		w.fullscreenTarget, w.hasFullscreenTarget = displayID, true
		w.mu.Unlock()
		w.ToggleFullScreen() // leave; didExitFullScreen enters on the target
		return nil
	}

	moveWindowToScreen(nsWindow, screen)
	if !visible {
		// toggleFullScreen: needs a visible window; Show enters it.
		w.mu.Lock()
		w.fullscreenOnShow = true
		w.mu.Unlock()
		return nil
	}
	w.ToggleFullScreen()
	return nil
}

// didExitFullScreen finishes a FullScreenOn that had to leave fullscreen on
// another screen first.
func (w *Window) didExitFullScreen() {
	w.mu.Lock()
	target, ok := w.fullscreenTarget, w.hasFullscreenTarget
	w.hasFullscreenTarget = false
	nsWindow := w.nsWindow
	w.mu.Unlock()
	if !ok || nsWindow.IsNil() {
		return
	}
	screen := screenWithDisplay(target)
	if screen.IsNil() {
		return // unplugged meanwhile: stay windowed
	}
	moveWindowToScreen(nsWindow, screen)
	w.ToggleFullScreen()
}

// moveWindowToScreen centers a window's frame in a screen's visible frame,
// keeping its size, so fullscreen opens on that screen.
func moveWindowToScreen(nsWindow, screen ID) {
	frame := nsWindow.GetRect(selectors.frame)
	visible := screen.GetRect(selectors.visibleFrame)
	origin := centeredOrigin(frame.Size, visible)
	nsWindow.SendPoint(selectors.setFrameOrigin, origin)
}

// centeredOrigin is the origin that centers a frame of size in area, kept at
// or right of and above area's origin when the frame is larger.
func centeredOrigin(size NSSize, area NSRect) NSPoint {
	x := area.Origin.X + max(0, (area.Size.Width-size.Width)/2)
	y := area.Origin.Y + max(0, (area.Size.Height-size.Height)/2)
	return NSPoint{X: x, Y: y}
}
