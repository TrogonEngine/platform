package platform

import (
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/trogonengine/goffi/ffi"
	"github.com/trogonengine/goffi/types"
	"github.com/trogonengine/platform/internal/platform/darwin"
	"github.com/trogonengine/platform/internal/platform/ios"
)

// The UIKit side of the iOS backend: the Objective-C classes it registers
// (an app delegate, a CAMetalLayer-backed view, a view controller), the
// callbacks UIKit makes into them on the main thread, and UIApplicationMain.
// Every call goes through the Objective-C runtime with goffi, as the macOS
// backend does with AppKit; the darwin package supplies the helpers. The one
// cgo file is main_export_ios.go, the entry point.

// The names of the classes the backend registers.
const (
	iosDelegateClass = "TrogonAppDelegate"
	iosViewClass     = "TrogonMetalView"
	iosVCClass       = "TrogonViewController"
)

const (
	uikitPath      = "/System/Library/Frameworks/UIKit.framework/UIKit"
	foundationPath = "/System/Library/Frameworks/Foundation.framework/Foundation"
)

// uikitNative is iosNative over UIKit.
type uikitNative struct{}

func (uikitNative) setDisplayLinkPaused(paused bool) {
	if ui.displayLink != 0 {
		ui.displayLink.SendBool(uiSel.setPaused, paused)
	}
}

func (uikitNative) showKeyboard(show bool) {
	_ = darwin.PerformOnMain(func() {
		if ui.view == 0 {
			return
		}
		if show {
			ui.view.Send(uiSel.becomeFirstResponder)
		} else {
			ui.view.Send(uiSel.resignFirstResponder)
		}
	}, false)
}

func (uikitNative) setStatusBarHidden(bool) {
	// The view controller answers prefersStatusBarHidden and
	// prefersHomeIndicatorAutoHidden from theIOS; tell UIKit to ask again.
	_ = darwin.PerformOnMain(func() {
		if ui.vc == 0 {
			return
		}
		ui.vc.Send(uiSel.setNeedsStatusBarAppearanceUpdate)
		ui.vc.Send(uiSel.setNeedsUpdateOfHomeIndicatorAutoHidden)
	}, false)
}

func (uikitNative) logError(msg string) { logger().Error(msg) }

// theIOS is the process's UIKit state.
var theIOS = newIOSState(uikitNative{})

// ui holds the UIKit objects; written on the main thread during launch.
var ui struct {
	window, vc, view, layer, displayLink darwin.ID
	idiom                                int64
	mainFn                               func()
	mainStarted                          atomic.Bool
}

// uiDark is the view's userInterfaceStyle, dark or not, kept current by the
// view's trait callbacks.
var uiDark atomic.Bool

// sel holds the selectors the callbacks use, registered once.
var uiSel struct {
	alloc, init, initWithFrame, mainScreen, bounds, nativeScale, frame                        darwin.SEL
	setMultipleTouchEnabled, setContentScaleFactor, contentScaleFactor, layer                 darwin.SEL
	setContentsScale, setOpaque, setView, setRootViewController, makeKeyAndVisible            darwin.SEL
	safeAreaInsets, traitCollection, userInterfaceStyle                                       darwin.SEL
	defaultCenter, addObserverSelectorNameObject, userInfo, objectForKey, cgRectValue         darwin.SEL
	displayLinkWithTargetSelector, addToRunLoopForMode, mainRunLoop, setPaused                darwin.SEL
	allObjects, count, objectAtIndex, locationInView, phase, typ, force, maximumPossibleForce darwin.SEL
	majorRadius, timestamp                                                                    darwin.SEL
	becomeFirstResponder, resignFirstResponder                                                darwin.SEL
	setNeedsStatusBarAppearanceUpdate, setNeedsUpdateOfHomeIndicatorAutoHidden                darwin.SEL
	keyboardFrame, tick, currentDevice, userInterfaceIdiom                                    darwin.SEL
	generalPasteboard, str, setString                                                         darwin.SEL
}

func initUISelectors() {
	r := darwin.RegisterSelector
	uiSel.alloc, uiSel.init, uiSel.initWithFrame = r("alloc"), r("init"), r("initWithFrame:")
	uiSel.mainScreen, uiSel.bounds, uiSel.nativeScale, uiSel.frame = r("mainScreen"), r("bounds"), r("nativeScale"), r("frame")
	uiSel.setMultipleTouchEnabled = r("setMultipleTouchEnabled:")
	uiSel.setContentScaleFactor, uiSel.contentScaleFactor = r("setContentScaleFactor:"), r("contentScaleFactor")
	uiSel.layer, uiSel.setContentsScale, uiSel.setOpaque = r("layer"), r("setContentsScale:"), r("setOpaque:")
	uiSel.setView, uiSel.setRootViewController = r("setView:"), r("setRootViewController:")
	uiSel.makeKeyAndVisible = r("makeKeyAndVisible")
	uiSel.safeAreaInsets = r("safeAreaInsets")
	uiSel.traitCollection, uiSel.userInterfaceStyle = r("traitCollection"), r("userInterfaceStyle")
	uiSel.defaultCenter = r("defaultCenter")
	uiSel.addObserverSelectorNameObject = r("addObserver:selector:name:object:")
	uiSel.userInfo, uiSel.objectForKey, uiSel.cgRectValue = r("userInfo"), r("objectForKey:"), r("CGRectValue")
	uiSel.displayLinkWithTargetSelector = r("displayLinkWithTarget:selector:")
	uiSel.addToRunLoopForMode, uiSel.mainRunLoop = r("addToRunLoop:forMode:"), r("mainRunLoop")
	uiSel.setPaused = r("setPaused:")
	uiSel.allObjects, uiSel.count, uiSel.objectAtIndex = r("allObjects"), r("count"), r("objectAtIndex:")
	uiSel.locationInView, uiSel.phase, uiSel.typ = r("locationInView:"), r("phase"), r("type")
	uiSel.force, uiSel.maximumPossibleForce = r("force"), r("maximumPossibleForce")
	uiSel.majorRadius, uiSel.timestamp = r("majorRadius"), r("timestamp")
	uiSel.becomeFirstResponder, uiSel.resignFirstResponder = r("becomeFirstResponder"), r("resignFirstResponder")
	uiSel.setNeedsStatusBarAppearanceUpdate = r("setNeedsStatusBarAppearanceUpdate")
	uiSel.setNeedsUpdateOfHomeIndicatorAutoHidden = r("setNeedsUpdateOfHomeIndicatorAutoHidden")
	uiSel.keyboardFrame, uiSel.tick = r("trogonKeyboardWillChangeFrame:"), r("trogonDisplayLinkTick:")
	uiSel.currentDevice, uiSel.userInterfaceIdiom = r("currentDevice"), r("userInterfaceIdiom")
	uiSel.generalPasteboard, uiSel.str, uiSel.setString = r("generalPasteboard"), r("string"), r("setString:")
}

// iosMain is TrogonMain: it registers the classes and runs
// UIApplicationMain, which does not return. Main thread.
func iosMain(argc int32, argv unsafe.Pointer, mainFn func()) int32 {
	ui.mainFn = mainFn
	if err := registerUIKitClasses(); err != nil {
		println("trogon: iOS setup failed:", err.Error())
		return 1
	}
	code, err := uiApplicationMain(argc, argv, iosDelegateClass)
	if err != nil {
		println("trogon: UIApplicationMain failed:", err.Error())
		return 1
	}
	return code
}

// uiApplicationMain calls UIApplicationMain(argc, argv, nil, delegate).
func uiApplicationMain(argc int32, argv unsafe.Pointer, delegate string) (int32, error) {
	lib, err := ffi.LoadLibrary(uikitPath)
	if err != nil {
		return 0, err
	}
	fn, err := ffi.GetSymbol(lib, "UIApplicationMain")
	if err != nil {
		return 0, err
	}
	name := darwin.NewNSString(delegate)
	if name == nil {
		return 0, errors.New("ios: cannot make the delegate class name")
	}
	cif := &types.CallInterface{}
	if err := ffi.PrepareCallInterface(cif, types.DefaultCall, types.SInt32TypeDescriptor, []*types.TypeDescriptor{
		types.SInt32TypeDescriptor, types.PointerTypeDescriptor, types.PointerTypeDescriptor, types.PointerTypeDescriptor,
	}); err != nil {
		return 0, err
	}
	var principal uintptr
	delegateID := uintptr(name.ID())
	var result int32
	_, err = ffi.CallFunction(cif, fn, unsafe.Pointer(&result), []unsafe.Pointer{
		unsafe.Pointer(&argc), unsafe.Pointer(&argv), unsafe.Pointer(&principal), unsafe.Pointer(&delegateID),
	})
	return result, err
}

// registerUIKitClasses registers the delegate, view and view controller
// classes, once.
func registerUIKitClasses() error {
	initUISelectors()
	r := darwin.RegisterSelector
	var errs []error
	add := func(cls darwin.Class, name string, fn any, enc string) {
		if !darwin.ClassAddMethod(cls, r(name), ffi.NewCallback(fn), enc) {
			errs = append(errs, errors.New("ios: cannot add method "+name))
		}
	}
	alloc := func(super, name string) darwin.Class {
		cls := darwin.AllocateClassPair(darwin.GetClass(super), name)
		if cls == 0 {
			errs = append(errs, errors.New("ios: cannot make class "+name+" from "+super))
		}
		return cls
	}

	// The app delegate: the lifecycle.
	del := alloc("UIResponder", iosDelegateClass)
	if del != 0 {
		add(del, "application:didFinishLaunchingWithOptions:", func(_, _, _, _ uintptr) uintptr {
			didFinishLaunching()
			return 1
		}, "B@:@@")
		lifecycle := func(cmd ios.Command) func(_, _, _ uintptr) {
			return func(_, _, _ uintptr) { theIOS.callback(cmd) }
		}
		add(del, "applicationWillResignActive:", lifecycle(ios.CmdWillResignActive), "v@:@")
		add(del, "applicationDidBecomeActive:", lifecycle(ios.CmdDidBecomeActive), "v@:@")
		add(del, "applicationDidEnterBackground:", lifecycle(ios.CmdDidEnterBackground), "v@:@")
		add(del, "applicationWillEnterForeground:", lifecycle(ios.CmdWillEnterForeground), "v@:@")
		add(del, "applicationDidReceiveMemoryWarning:", lifecycle(ios.CmdMemoryWarning), "v@:@")
		add(del, "applicationWillTerminate:", lifecycle(ios.CmdWillTerminate), "v@:@")
		darwin.AddProtocol(del, "UIApplicationDelegate")
		darwin.RegisterClassPair(del)
	}

	// The view: CAMetalLayer-backed, touches, layout, UIKeyInput.
	view := alloc("UIView", iosViewClass)
	if view != 0 {
		add(view, "layoutSubviews", func(self, _ uintptr) { viewLayout(darwin.ID(self)) }, "v@:")
		add(view, "safeAreaInsetsDidChange", func(self, _ uintptr) { viewLayout(darwin.ID(self)) }, "v@:")
		add(view, "traitCollectionDidChange:", func(self, _, _ uintptr) { readTraits(darwin.ID(self)) }, "v@:@")
		touches := func(self, _, set, _ uintptr) { theIOS.touchInput(readTouches(darwin.ID(self), darwin.ID(set))) }
		for _, name := range []string{"touchesBegan:withEvent:", "touchesMoved:withEvent:",
			"touchesEnded:withEvent:", "touchesCancelled:withEvent:"} {
			add(view, name, touches, "v@:@@")
		}
		yes := func(_, _ uintptr) uintptr { return 1 }
		add(view, "canBecomeFirstResponder", yes, "B@:")
		// hasText YES keeps the keyboard's delete key live: the app owns
		// the text and decides what a Backspace does.
		add(view, "hasText", yes, "B@:")
		add(view, "insertText:", func(_, _, text uintptr) {
			theIOS.textInputEvents(ios.InsertText(darwin.GoString(darwin.ID(text))))
		}, "v@:@")
		add(view, "deleteBackward", func(_, _ uintptr) {
			theIOS.textInputEvents([]ios.TextInput{ios.DeleteBackward()})
		}, "v@:")
		// UITextInputTraits: autocorrection and spell checking need the
		// document context of UITextInput, which the view does not give.
		add(view, "autocorrectionType", yes, "q@:") // UITextAutocorrectionTypeNo
		add(view, "spellCheckingType", yes, "q@:")  // UITextSpellCheckingTypeNo
		add(view, "trogonKeyboardWillChangeFrame:", func(_, _, note uintptr) { keyboardWillChangeFrame(darwin.ID(note)) }, "v@:@")
		add(view, "trogonDisplayLinkTick:", func(_, _, _ uintptr) { theIOS.displayLinkTick() }, "v@:@")
		if !darwin.AddProtocol(view, "UIKeyInput") {
			errs = append(errs, errors.New("ios: cannot adopt UIKeyInput"))
		}
		darwin.RegisterClassPair(view)
		// +layerClass makes the view's own layer a CAMetalLayer, so it
		// follows the view through rotations and resizes.
		metal := darwin.GetClass("CAMetalLayer")
		if meta := darwin.MetaClass(view); meta != 0 && metal != 0 {
			add(meta, "layerClass", func(_, _ uintptr) uintptr { return uintptr(metal) }, "#@:")
		} else {
			errs = append(errs, errors.New("ios: cannot make the view CAMetalLayer-backed"))
		}
	}

	// The view controller: status bar, home indicator, orientations.
	vc := alloc("UIViewController", iosVCClass)
	if vc != 0 {
		fullscreen := func(_, _ uintptr) uintptr {
			if theIOS.isFullscreen() {
				return 1
			}
			return 0
		}
		add(vc, "prefersStatusBarHidden", fullscreen, "B@:")
		add(vc, "prefersHomeIndicatorAutoHidden", fullscreen, "B@:")
		add(vc, "supportedInterfaceOrientations", func(_, _ uintptr) uintptr {
			return uintptr(ios.SupportedOrientations(ui.idiom))
		}, "Q@:")
		darwin.RegisterClassPair(vc)
	}
	return errors.Join(errs...)
}

// didFinishLaunching makes the window, the view controller and the view,
// starts the display link and the app's main. Main thread.
func didFinishLaunching() {
	screen := darwin.ID(darwin.GetClass("UIScreen")).Send(uiSel.mainScreen)
	bounds := screen.GetRect(uiSel.bounds)
	scale := screen.GetDouble(uiSel.nativeScale)
	if scale <= 0 {
		scale = 1
	}
	ui.idiom = darwin.ID(darwin.GetClass("UIDevice")).Send(uiSel.currentDevice).GetInt64(uiSel.userInterfaceIdiom)

	window := darwin.ID(darwin.GetClass("UIWindow")).Send(uiSel.alloc).SendRect(uiSel.initWithFrame, bounds)
	vc := darwin.ID(darwin.GetClass(iosVCClass)).Send(uiSel.alloc).Send(uiSel.init)
	view := darwin.ID(darwin.GetClass(iosViewClass)).Send(uiSel.alloc).SendRect(uiSel.initWithFrame, bounds)
	if window == 0 || vc == 0 || view == 0 {
		theIOS.native.logError("ios: cannot make the window, view controller or view")
		return
	}
	view.SendBool(uiSel.setMultipleTouchEnabled, true)
	// nativeScale, not scale: the drawable matches the panel's pixels.
	view.SendDouble(uiSel.setContentScaleFactor, scale)
	layer := view.Send(uiSel.layer)
	layer.SendDouble(uiSel.setContentsScale, scale)
	layer.SendBool(uiSel.setOpaque, true)
	vc.SendPtr(uiSel.setView, uintptr(view))
	window.SendPtr(uiSel.setRootViewController, uintptr(vc))
	window.Send(uiSel.makeKeyAndVisible)
	ui.window, ui.vc, ui.view, ui.layer = window, vc, view, layer
	readTraits(view)

	if note := uikitConstant(uikitPath, "UIKeyboardWillChangeFrameNotification"); note != 0 {
		center := darwin.ID(darwin.GetClass("NSNotificationCenter")).Send(uiSel.defaultCenter)
		center.SendPtrs(uiSel.addObserverSelectorNameObject, uintptr(view), uintptr(uiSel.keyboardFrame), uintptr(note), 0)
	}
	link := darwin.ID(darwin.GetClass("CADisplayLink")).SendPtrs(uiSel.displayLinkWithTargetSelector, uintptr(view), uintptr(uiSel.tick))
	if modes := uikitConstant(foundationPath, "NSRunLoopCommonModes"); link != 0 && modes != 0 {
		runLoop := darwin.ID(darwin.GetClass("NSRunLoop")).Send(uiSel.mainRunLoop)
		link.SendPtrs(uiSel.addToRunLoopForMode, uintptr(runLoop), uintptr(modes))
		ui.displayLink = link
	}

	b := view.GetRect(uiSel.bounds)
	theIOS.launch(uintptr(layer), ios.Geometry{W: b.Size.Width, H: b.Size.Height, Scale: scale}, readSafeArea(view))
	if ui.mainStarted.CompareAndSwap(false, true) {
		go runIOSMain()
	}
}

// runIOSMain runs the app's main. When it returns the program is over, as
// on the desktop, although iOS apps are not expected to quit themselves.
func runIOSMain() {
	ui.mainFn()
	os.Exit(0)
}

// viewLayout reads the view's geometry and safe area after a layout pass.
func viewLayout(view darwin.ID) {
	b := view.GetRect(uiSel.bounds)
	g := ios.Geometry{W: b.Size.Width, H: b.Size.Height, Scale: view.GetDouble(uiSel.contentScaleFactor)}
	theIOS.layout(g, readSafeArea(view))
}

// readSafeArea reads -[UIView safeAreaInsets]. UIEdgeInsets is four
// doubles (top, left, bottom, right), returned like a CGRect.
func readSafeArea(view darwin.ID) ios.Insets {
	in := view.GetRect(uiSel.safeAreaInsets)
	return ios.EdgeInsets(in.Origin.X, in.Origin.Y, in.Size.Width, in.Size.Height)
}

// readTraits reads the view's userInterfaceStyle (2 is dark).
func readTraits(view darwin.ID) {
	style := view.Send(uiSel.traitCollection).GetInt64(uiSel.userInterfaceStyle)
	uiDark.Store(style == 2)
}

// readTouches reads the UITouch objects of a touches callback's NSSet.
func readTouches(view, set darwin.ID) []ios.Touch {
	all := set.Send(uiSel.allObjects)
	n := all.GetUint64(uiSel.count)
	out := make([]ios.Touch, 0, n)
	for i := range n {
		t := all.SendUint(uiSel.objectAtIndex, i)
		if t == 0 {
			continue
		}
		pt := t.SendPtrGetPoint(uiSel.locationInView, uintptr(view))
		out = append(out, ios.Touch{
			Handle:      uintptr(t),
			Phase:       ios.Phase(t.GetInt64(uiSel.phase)),
			Type:        ios.TouchType(t.GetInt64(uiSel.typ)),
			X:           pt.X,
			Y:           pt.Y,
			Force:       t.GetDouble(uiSel.force),
			MaxForce:    t.GetDouble(uiSel.maximumPossibleForce),
			MajorRadius: t.GetDouble(uiSel.majorRadius),
			Timestamp:   t.GetDouble(uiSel.timestamp),
		})
	}
	return out
}

// keyboardWillChangeFrame reads where the keyboard ends up from a
// UIKeyboardWillChangeFrameNotification.
func keyboardWillChangeFrame(note darwin.ID) {
	key := uikitConstant(uikitPath, "UIKeyboardFrameEndUserInfoKey")
	if note == 0 || key == 0 || ui.window == 0 {
		return
	}
	value := note.Send(uiSel.userInfo).SendPtr(uiSel.objectForKey, uintptr(key))
	if value == 0 {
		return
	}
	kb := value.GetRect(uiSel.cgRectValue)
	// The keyboard frame is in screen coordinates; the full-screen window's
	// frame is too.
	wf := ui.window.GetRect(uiSel.frame)
	theIOS.keyboardChanged(ios.KeyboardOverlap(
		ios.Rect{X: wf.Origin.X, Y: wf.Origin.Y, W: wf.Size.Width, H: wf.Size.Height},
		ios.Rect{X: kb.Origin.X, Y: kb.Origin.Y, W: kb.Size.Width, H: kb.Size.Height},
	))
}

var uikitConstants sync.Map // library + "\x00" + name -> darwin.ID

// uikitConstant returns the value of an exported NSString constant, such
// as a notification name, 0 when it cannot be found.
func uikitConstant(library, name string) darwin.ID {
	key := library + "\x00" + name
	if v, ok := uikitConstants.Load(key); ok {
		return v.(darwin.ID)
	}
	lib, err := ffi.LoadLibrary(library)
	if err != nil {
		return 0
	}
	p, err := ffi.GetSymbol(lib, name)
	if err != nil || p == nil {
		return 0
	}
	id := *(*darwin.ID)(p)
	uikitConstants.Store(key, id)
	return id
}

// uikitBool calls a UIKit function that takes nothing and returns a BOOL,
// such as UIAccessibilityIsReduceMotionEnabled.
func uikitBool(name string) bool {
	lib, err := ffi.LoadLibrary(uikitPath)
	if err != nil {
		return false
	}
	fn, err := ffi.GetSymbol(lib, name)
	if err != nil {
		return false
	}
	cif := &types.CallInterface{}
	if err := ffi.PrepareCallInterface(cif, types.DefaultCall, types.UInt8TypeDescriptor, nil); err != nil {
		return false
	}
	var result uint8
	if _, err := ffi.CallFunction(cif, fn, unsafe.Pointer(&result), nil); err != nil {
		return false
	}
	return result != 0
}

// pasteboardString reads the general pasteboard's text. Main thread.
func pasteboardString() string {
	pb := darwin.ID(darwin.GetClass("UIPasteboard")).Send(uiSel.generalPasteboard)
	return darwin.GoString(pb.Send(uiSel.str))
}

// setPasteboardString writes text to the general pasteboard. Main thread.
func setPasteboardString(text string) {
	pb := darwin.ID(darwin.GetClass("UIPasteboard")).Send(uiSel.generalPasteboard)
	s := darwin.NewNSString(text)
	if pb == 0 || s == nil {
		return
	}
	pb.SendPtr(uiSel.setString, uintptr(s.ID()))
	s.Release()
}
