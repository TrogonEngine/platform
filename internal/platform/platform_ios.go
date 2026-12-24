package platform

import (
	"errors"

	"github.com/gogpu/gpucontext"
	"github.com/trogonengine/platform/internal/platform/darwin"
)

// iosPlatform implements PlatformManager over theIOS.
type iosPlatform struct {
	s *iosState
}

func newPlatformManager() PlatformManager { return &iosPlatform{s: theIOS} }

// errNoUIApplication is returned when the program was not started through
// TrogonMain (a plain executable, a test binary).
var errNoUIApplication = errors.New("ios: no UIApplication; build the app with -buildmode=c-archive " +
	"and call TrogonMain from the Objective-C main (docs/IOS.md)")

func (p *iosPlatform) Init() error {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	if !p.s.launched {
		return errNoUIApplication
	}
	return nil
}

// CreateWindow returns the app's full-screen window, made when launching
// finished, before the app's main started. iOS apps have one: a second
// call fails.
func (p *iosPlatform) CreateWindow(config Config) (PlatformWindow, error) {
	s := p.s
	s.mu.Lock()
	if !s.launched {
		s.mu.Unlock()
		return nil, errNoUIApplication
	}
	if s.winLive {
		s.mu.Unlock()
		return nil, errors.New("ios: the app has a single window")
	}
	w := &iosWindow{s: s, id: NewWindowID(), title: config.Title}
	s.winID, s.winLive = w.id, true
	s.mu.Unlock()
	if config.Fullscreen {
		s.setFullscreen(true)
	}
	return w, nil
}

func (p *iosPlatform) PollEvents() Event { return p.s.pollEvent() }
func (p *iosPlatform) WaitEvents()       { p.s.waitEvents() }
func (p *iosPlatform) WakeUp()           { p.s.wakeUp() }

// ClipboardRead reads UIPasteboard's text. iOS 16 and later may ask the
// person to allow the paste.
func (p *iosPlatform) ClipboardRead() (string, error) {
	var text string
	err := darwin.PerformOnMain(func() { text = pasteboardString() }, true)
	return text, err
}

func (p *iosPlatform) ClipboardWrite(text string) error {
	return darwin.PerformOnMain(func() { setPasteboardString(text) }, false)
}

func (p *iosPlatform) DarkMode() bool { return uiDark.Load() }

func (p *iosPlatform) ReduceMotion() bool {
	return uikitBool("UIAccessibilityIsReduceMotionEnabled")
}

func (p *iosPlatform) HighContrast() bool {
	return uikitBool("UIAccessibilityDarkerSystemColorsEnabled")
}

// FontScale would come from preferredContentSizeCategory (Dynamic Type);
// not read yet.
func (p *iosPlatform) FontScale() float32 { return 1 }

func (p *iosPlatform) SubpixelLayout() gpucontext.SubpixelLayout {
	return gpucontext.SubpixelNone
}

func (p *iosPlatform) FontSmoothing() gpucontext.FontSmoothing {
	return gpucontext.FontSmoothingGrayscale
}

func (p *iosPlatform) SetAppName(string) {}

var errIOSNoDialogs = errors.New("ios: native file dialogs are not supported")

func (p *iosPlatform) ShowOpenFileDialog(FileDialogOptions) ([]string, error) {
	return nil, errIOSNoDialogs
}

func (p *iosPlatform) ShowSaveFileDialog(FileDialogOptions) (string, error) {
	return "", errIOSNoDialogs
}

// ScaleFactor reports the view's scale before a window exists.
func (p *iosPlatform) ScaleFactor() float64 {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	return p.s.geom.Scale
}

// Destroy ends the app's use of the window. The UIWindow stays: iOS apps
// do not close it.
func (p *iosPlatform) Destroy() { p.s.windowGone() }

// SystemScaleFactor returns the main screen's scale once launching
// finished, 1 before.
func SystemScaleFactor() float64 {
	theIOS.mu.Lock()
	defer theIOS.mu.Unlock()
	return theIOS.geom.Scale
}

// iosWindow is the app's full-screen UIWindow.
type iosWindow struct {
	s     *iosState
	id    WindowID
	title string

	// Guarded by s.mu.
	shouldClose bool
	lastScale   float64
}

func (w *iosWindow) ID() WindowID { return w.id }

// GetHandle returns the view's CAMetalLayer for the Metal surface; iOS has
// no display handle.
func (w *iosWindow) GetHandle() (instance, window uintptr) {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	return 0, w.s.layer
}

func (w *iosWindow) LogicalSize() (width, height int) {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	return w.s.geom.LogicalSize()
}

func (w *iosWindow) PhysicalSize() (width, height int) {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	return w.s.geom.PhysicalSize()
}

func (w *iosWindow) ScaleFactor() float64 {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	return w.s.geom.Scale
}

func (w *iosWindow) PrepareFrame() PrepareFrameResult {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	scale := w.s.geom.Scale
	changed := w.lastScale != 0 && w.lastScale != scale
	w.lastScale = scale
	pw, ph := w.s.geom.PhysicalSize()
	return PrepareFrameResult{
		ScaleChanged:   changed,
		ScaleFactor:    scale,
		PhysicalWidth:  uint32(max(pw, 0)), //nolint:gosec // clamped non-negative
		PhysicalHeight: uint32(max(ph, 0)), //nolint:gosec // clamped non-negative
	}
}

// SafeAreaInsets returns the space, in points, that the status bar, the
// notch, the home indicator and the on-screen keyboard take from each edge
// (SafeAreaReporter).
func (w *iosWindow) SafeAreaInsets() SafeAreaInsets { return w.s.safeArea() }

var _ SafeAreaReporter = (*iosWindow)(nil)

// FrameCallbackReady paces frames with the CADisplayLink (FrameGater).
func (w *iosWindow) FrameCallbackReady() bool { return w.s.gate.Ready() }

var _ FrameGater = (*iosWindow)(nil)

// SyncFrame closes the frame gate: the next frame waits for the next
// display refresh.
func (w *iosWindow) SyncFrame() { w.s.gate.Presented() }

func (w *iosWindow) InSizeMove() bool { return false }

func (w *iosWindow) ShouldClose() bool {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	return w.shouldClose
}

func (w *iosWindow) SetTitle(title string) { w.title = title }
func (w *iosWindow) SetMinSize(int, int)   {}
func (w *iosWindow) SetMaxSize(int, int)   {}
func (w *iosWindow) SetCursor(int)         {}
func (w *iosWindow) SetFrameless(bool)     {}
func (w *iosWindow) IsFrameless() bool     { return true }

// SetFullscreen hides the status bar and lets the home indicator fade.
func (w *iosWindow) SetFullscreen(fullscreen bool) { w.s.setFullscreen(fullscreen) }

func (w *iosWindow) IsFullscreen() bool { return w.s.isFullscreen() }

func (w *iosWindow) SetHitTestCallback(func(x, y float64) gpucontext.HitTestResult) {}
func (w *iosWindow) Minimize()                                                      {}
func (w *iosWindow) Maximize()                                                      {}
func (w *iosWindow) IsMaximized() bool                                              { return true }

// Close requests the window to close: the app's close handler decides, and
// closing the last window ends the app's main.
func (w *iosWindow) Close() {
	w.s.mu.Lock()
	w.shouldClose = true
	w.s.mu.Unlock()
	w.s.push(Event{Type: EventClose, WindowID: w.id})
}

func (w *iosWindow) Show()                        {}
func (w *iosWindow) Hide()                        {}
func (w *iosWindow) SetPosition(int, int)         {}
func (w *iosWindow) SetCursorMode(int)            {}
func (w *iosWindow) CursorMode() int              { return 0 }
func (w *iosWindow) SetModalFrameCallback(func()) {}
func (w *iosWindow) RequestSize(int, int)         {}
func (w *iosWindow) StartDrag(_ []string, done func(DragResult)) {
	if done != nil {
		done(DragCancelled)
	}
}

// Destroy marks the window gone.
func (w *iosWindow) Destroy() { w.s.windowGone() }

// SurfaceReleased tells that the app no longer uses the GPU surface while
// the app enters the background (SurfaceReleaser).
func (w *iosWindow) SurfaceReleased() { w.s.releaseSurface() }

var _ SurfaceReleaser = (*iosWindow)(nil)

// The on-screen keyboard is the IME the app can drive: enabling the IME
// makes the view the first responder, which shows it; disabling hides it.
// Text arrives through UIKeyInput as characters and Enter, Tab and
// Backspace presses. Marked text, the cursor area and surrounding text need
// UITextInput, which the view does not adopt yet.

func (w *iosWindow) SetIMEEnabled(enabled bool) { w.s.setTextInput(enabled) }

func (w *iosWindow) SetIMECursorArea(gpucontext.IMECursorArea)                           {}
func (w *iosWindow) SetIMEContentType(gpucontext.ContentPurpose, gpucontext.ContentHint) {}
func (w *iosWindow) SetIMESurroundingText(gpucontext.IMESurroundingText)                 {}
func (w *iosWindow) CancelIME()                                                          {}
func (w *iosWindow) IMECapabilities() gpucontext.IMECapabilities {
	return 0
}

var _ gpucontext.IMEController = (*iosWindow)(nil)
