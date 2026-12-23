//go:build android

package platform

import (
	"errors"
	"sync"
	"time"

	"github.com/gogpu/gpucontext"
	"github.com/trogonengine/platform/internal/gamepad"
	"github.com/trogonengine/platform/internal/platform/android"
)

// ndkNative is androidNative over libandroid.so (ndk_android.go).
type ndkNative struct{}

func (ndkNative) windowSize(window uintptr) (w, h int) {
	return int(ndk.windowWidth.i32(window)), int(ndk.windowHeight.i32(window))
}

func (ndkNative) config(assets uintptr) (density, night int32, ok bool) {
	cfg := ndk.configNew.ptr()
	if cfg == 0 {
		return 0, 0, false
	}
	defer ndk.configDelete.call(cfg)
	ndk.configFromAssets.call(cfg, assets)
	return ndk.configDensity.i32(cfg), ndk.configNight.i32(cfg), true
}

func (ndkNative) finish(activity uintptr) { ndk.activityFinish.call(activity) }

func (ndkNative) logError(msg string) {
	logger().Error(msg)
	logcatWrite(android.LogError, logTag, msg)
}

// theAndroid is the process's activity state.
var theAndroid = newAndroidState(ndkNative{})

// androidPlatform implements PlatformManager over theAndroid.
type androidPlatform struct {
	s *androidState
}

func newPlatformManager() PlatformManager { return &androidPlatform{s: theAndroid} }

// errNoActivity is returned when the program was not started by
// NativeActivity (a plain executable, a test binary).
var errNoActivity = errors.New("android: no NativeActivity; build the app with -buildmode=c-shared " +
	"and start it from an APK whose manifest uses android.app.NativeActivity")

func (p *androidPlatform) GamepadBackend() gamepad.Backend { return &p.s.pads }

func (p *androidPlatform) Init() error {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	if p.s.activity == 0 {
		return errNoActivity
	}
	return nil
}

// firstWindowTimeout bounds how long CreateWindow waits for Android to hand
// over the native window.
const firstWindowTimeout = 10 * time.Second

// CreateWindow returns the activity's window. It waits for the first native
// window, since the renderer needs one to start. Android has one window per
// activity: a second call fails.
func (p *androidPlatform) CreateWindow(config Config) (PlatformWindow, error) {
	s := p.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.winLive {
		return nil, errors.New("android: an activity has a single window")
	}
	deadline := time.Now().Add(firstWindowTimeout)
	timer := time.AfterFunc(firstWindowTimeout, func() {
		s.mu.Lock()
		s.changed.Broadcast()
		s.mu.Unlock()
	})
	defer timer.Stop()
	for s.life.Window() == 0 {
		if s.activity == 0 {
			return nil, errNoActivity
		}
		if time.Now().After(deadline) {
			return nil, errors.New("android: no native window after " + firstWindowTimeout.String())
		}
		s.changed.Wait()
	}
	w := &androidWindow{s: s, id: NewWindowID(), title: config.Title}
	s.winID, s.winLive = w.id, true
	if config.Fullscreen {
		w.setFullscreenLocked(true)
	}
	return w, nil
}

func (p *androidPlatform) PollEvents() Event { return p.s.pollEvent() }
func (p *androidPlatform) WaitEvents()       { p.s.waitEvents() }

func (p *androidPlatform) WakeUp() { p.s.wakeUp() }

// The clipboard needs Java's ClipboardManager, which this backend does not
// reach yet: a private in-process clipboard stands in.
var androidClipboard struct {
	sync.Mutex
	text string
}

func (p *androidPlatform) ClipboardRead() (string, error) {
	androidClipboard.Lock()
	defer androidClipboard.Unlock()
	return androidClipboard.text, nil
}

func (p *androidPlatform) ClipboardWrite(text string) error {
	androidClipboard.Lock()
	defer androidClipboard.Unlock()
	androidClipboard.text = text
	return nil
}

func (p *androidPlatform) DarkMode() bool {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	return p.s.night == android.UIModeNightYes
}

func (p *androidPlatform) ReduceMotion() bool { return false }
func (p *androidPlatform) HighContrast() bool { return false }

// FontScale is Configuration.fontScale in Java; AConfiguration does not
// carry it.
func (p *androidPlatform) FontScale() float32 { return 1 }

func (p *androidPlatform) SubpixelLayout() gpucontext.SubpixelLayout {
	return gpucontext.SubpixelNone
}

func (p *androidPlatform) FontSmoothing() gpucontext.FontSmoothing {
	return gpucontext.FontSmoothingGrayscale
}

func (p *androidPlatform) SetAppName(string) {}

var errNoDialogs = errors.New("android: native file dialogs are not supported")

func (p *androidPlatform) ShowOpenFileDialog(FileDialogOptions) ([]string, error) {
	return nil, errNoDialogs
}

func (p *androidPlatform) ShowSaveFileDialog(FileDialogOptions) (string, error) {
	return "", errNoDialogs
}

// ScaleFactor reports the display's scale before a window exists.
func (p *androidPlatform) ScaleFactor() float64 {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	return p.s.scale()
}

// Destroy ends the app's use of the activity: Android is asked to finish it.
func (p *androidPlatform) Destroy() {
	p.s.windowGone()
	p.s.finish()
}

// androidWindow is the activity's window.
type androidWindow struct {
	s     *androidState
	id    WindowID
	title string

	// Guarded by s.mu.
	fullscreen  bool
	shouldClose bool
	lastScale   float64
}

func (w *androidWindow) ID() WindowID { return w.id }

// GetHandle returns the ANativeWindow for the Vulkan surface; Android has no
// display handle.
func (w *androidWindow) GetHandle() (instance, window uintptr) {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	return 0, w.s.life.Window()
}

func (w *androidWindow) LogicalSize() (width, height int) {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	return android.LogicalSize(w.s.physW, w.s.physH, w.s.scale())
}

// PhysicalSize is zero while there is no native window, which tells the app
// there is nothing to draw on.
func (w *androidWindow) PhysicalSize() (width, height int) {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	return w.s.physW, w.s.physH
}

func (w *androidWindow) ScaleFactor() float64 {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	return w.s.scale()
}

func (w *androidWindow) PrepareFrame() PrepareFrameResult {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	w.s.readWindowSize()
	scale := w.s.scale()
	changed := w.lastScale != 0 && w.lastScale != scale
	w.lastScale = scale
	return PrepareFrameResult{
		ScaleChanged:   changed,
		ScaleFactor:    scale,
		PhysicalWidth:  uint32(max(w.s.physW, 0)), //nolint:gosec // clamped non-negative
		PhysicalHeight: uint32(max(w.s.physH, 0)), //nolint:gosec // clamped non-negative
	}
}

// SafeAreaInsets returns the space, in logical DIP, that system bars,
// cutouts and the soft keyboard take from each edge of the window
// (SafeAreaReporter).
func (w *androidWindow) SafeAreaInsets() SafeAreaInsets {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	in := android.InsetsFromContent(w.s.content, w.s.physW, w.s.physH, w.s.scale())
	return SafeAreaInsets{Top: in.Top, Left: in.Left, Bottom: in.Bottom, Right: in.Right}
}

var _ SafeAreaReporter = (*androidWindow)(nil)

func (w *androidWindow) InSizeMove() bool { return false }

func (w *androidWindow) ShouldClose() bool {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	return w.shouldClose
}

func (w *androidWindow) SetTitle(title string) { w.title = title }
func (w *androidWindow) SetMinSize(int, int)   {}
func (w *androidWindow) SetMaxSize(int, int)   {}
func (w *androidWindow) SetCursor(int)         {}
func (w *androidWindow) SetFrameless(bool)     {}
func (w *androidWindow) IsFrameless() bool     { return true }

// SetFullscreen hides the status bar (FLAG_FULLSCREEN). Immersive mode,
// which hides the navigation bar too, needs Java.
func (w *androidWindow) SetFullscreen(fullscreen bool) {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	w.setFullscreenLocked(fullscreen)
}

func (w *androidWindow) setFullscreenLocked(fullscreen bool) {
	w.fullscreen = fullscreen
	if w.s.activity == 0 {
		return
	}
	if fullscreen {
		ndk.setWindowFlags.call(w.s.activity, android.WindowFlagFullscreen, 0)
	} else {
		ndk.setWindowFlags.call(w.s.activity, 0, android.WindowFlagFullscreen)
	}
}

func (w *androidWindow) IsFullscreen() bool {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	return w.fullscreen
}

func (w *androidWindow) SetHitTestCallback(func(x, y float64) gpucontext.HitTestResult) {}
func (w *androidWindow) Minimize()                                                      {}
func (w *androidWindow) Maximize()                                                      {}
func (w *androidWindow) IsMaximized() bool                                              { return false }

// Close requests the window to close: the app's close handler decides, and
// closing the last window finishes the activity.
func (w *androidWindow) Close() {
	w.s.mu.Lock()
	w.shouldClose = true
	w.s.mu.Unlock()
	w.s.push(Event{Type: EventClose, WindowID: w.id})
}

func (w *androidWindow) Show()                        {}
func (w *androidWindow) Hide()                        {}
func (w *androidWindow) SetPosition(int, int)         {}
func (w *androidWindow) SyncFrame()                   {}
func (w *androidWindow) SetCursorMode(int)            {}
func (w *androidWindow) CursorMode() int              { return 0 }
func (w *androidWindow) SetModalFrameCallback(func()) {}
func (w *androidWindow) RequestSize(int, int)         {}
func (w *androidWindow) StartDrag(_ []string, done func(DragResult)) {
	if done != nil {
		done(DragCancelled)
	}
}

// Destroy marks the window gone; the activity finishes with the manager's
// Destroy.
func (w *androidWindow) Destroy() { w.s.windowGone() }

// SurfaceReleased tells that the app no longer uses the GPU surface of a
// native window being destroyed (SurfaceReleaser).
func (w *androidWindow) SurfaceReleased() { w.s.releaseSurface() }

var _ SurfaceReleaser = (*androidWindow)(nil)

// The soft keyboard is the IME the app can drive: enabling the IME shows
// it, disabling hides it. Text arrives as key events; composition, the
// cursor area and surrounding text need Java's InputConnection.

func (w *androidWindow) SetIMEEnabled(enabled bool) {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	if w.s.activity == 0 {
		return
	}
	if enabled {
		ndk.showSoftInput.call(w.s.activity, android.ShowSoftInputImplicit)
	} else {
		ndk.hideSoftInput.call(w.s.activity, 0)
	}
}

func (w *androidWindow) SetIMECursorArea(gpucontext.IMECursorArea)                           {}
func (w *androidWindow) SetIMEContentType(gpucontext.ContentPurpose, gpucontext.ContentHint) {}
func (w *androidWindow) SetIMESurroundingText(gpucontext.IMESurroundingText)                 {}
func (w *androidWindow) CancelIME()                                                          {}
func (w *androidWindow) IMECapabilities() gpucontext.IMECapabilities {
	return 0
}

var _ gpucontext.IMEController = (*androidWindow)(nil)
