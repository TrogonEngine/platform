//go:build android

package platform

import (
	"fmt"
	"math"
	"runtime"
	"unsafe"

	"github.com/trogonengine/goffi/ffi"
	"github.com/trogonengine/goffi/types"
)

// The NDK entry points the Android backend calls, loaded from libandroid.so
// and liblog.so through goffi: no cgo is involved. Every C pointer is held as
// a uintptr; it is never Go memory.

// cfn is one C function and its prepared call interface.
type cfn struct {
	name string
	sym  unsafe.Pointer
	cif  types.CallInterface
}

var (
	tPtr  = types.PointerTypeDescriptor
	tI32  = types.SInt32TypeDescriptor
	tU32  = types.UInt32TypeDescriptor
	tI64  = types.SInt64TypeDescriptor
	tF32  = types.FloatTypeDescriptor
	tVoid = types.VoidTypeDescriptor
)

func (f *cfn) load(lib unsafe.Pointer, ret *types.TypeDescriptor, args ...*types.TypeDescriptor) error {
	sym, err := ffi.GetSymbol(lib, f.name)
	if err != nil {
		return err
	}
	if err := ffi.PrepareCallInterface(&f.cif, types.DefaultCall, ret, args); err != nil {
		return fmt.Errorf("%s: %w", f.name, err)
	}
	f.sym = sym
	return nil
}

// call calls f with integer and pointer arguments and returns the raw
// result register. Arguments are passed by value: a C pointer as its
// address, an int32 in the low half of the word.
func (f *cfn) call(args ...uintptr) uint64 {
	var avalue [6]unsafe.Pointer
	for i := range args {
		avalue[i] = unsafe.Pointer(&args[i])
	}
	var ret uint64
	_, _ = ffi.CallFunction(&f.cif, f.sym, unsafe.Pointer(&ret), avalue[:len(args)])
	return ret
}

func (f *cfn) i32(args ...uintptr) int32   { return int32(uint32(f.call(args...))) } //nolint:gosec // C int result
func (f *cfn) ptr(args ...uintptr) uintptr { return uintptr(f.call(args...)) }
func (f *cfn) f32(args ...uintptr) float32 { return math.Float32frombits(uint32(f.call(args...))) }

// ndkFuncs holds every function the backend uses.
type ndkFuncs struct {
	// liblog
	logWrite cfn

	// ANativeActivity
	activityFinish, showSoftInput, hideSoftInput, setWindowFlags cfn

	// ANativeWindow
	windowWidth, windowHeight cfn

	// AConfiguration
	configNew, configFromAssets, configDelete, configDensity, configOrientation, configNight cfn

	// ALooper
	looperPrepare, looperPollOnce, looperWake cfn

	// AInputQueue
	queueAttach, queueDetach, queueGetEvent, queuePreDispatch, queueFinish cfn

	// AInputEvent, AKeyEvent
	eventType, eventSource, eventDevice                                        cfn
	keyAction, keyCode, keyMeta, keyFlags, keyRepeat, keyTime                  cfn
	motionAction, motionButtons, motionMeta, motionTime, motionCount, motionID cfn
	motionTool, motionX, motionY, motionPressure, motionTouchMajor, motionAxis cfn

	// AAssetManager
	assetOpen, assetRead, assetSeek, assetLength, assetClose, dirOpen, dirNext, dirClose cfn
}

var ndk ndkFuncs

// loadNDK resolves the NDK functions. It runs once, from the first onCreate.
func loadNDK() error {
	android, err := ffi.LoadLibrary("libandroid.so")
	if err != nil {
		return err
	}
	logLib, err := ffi.LoadLibrary("liblog.so")
	if err != nil {
		return err
	}
	n := &ndk
	type entry struct {
		lib  unsafe.Pointer
		f    *cfn
		name string
		ret  *types.TypeDescriptor
		args []*types.TypeDescriptor
	}
	a := android
	entries := []entry{
		{logLib, &n.logWrite, "__android_log_write", tI32, []*types.TypeDescriptor{tI32, tPtr, tPtr}},

		{a, &n.activityFinish, "ANativeActivity_finish", tVoid, []*types.TypeDescriptor{tPtr}},
		{a, &n.showSoftInput, "ANativeActivity_showSoftInput", tVoid, []*types.TypeDescriptor{tPtr, tU32}},
		{a, &n.hideSoftInput, "ANativeActivity_hideSoftInput", tVoid, []*types.TypeDescriptor{tPtr, tU32}},
		{a, &n.setWindowFlags, "ANativeActivity_setWindowFlags", tVoid, []*types.TypeDescriptor{tPtr, tU32, tU32}},

		{a, &n.windowWidth, "ANativeWindow_getWidth", tI32, []*types.TypeDescriptor{tPtr}},
		{a, &n.windowHeight, "ANativeWindow_getHeight", tI32, []*types.TypeDescriptor{tPtr}},

		{a, &n.configNew, "AConfiguration_new", tPtr, nil},
		{a, &n.configFromAssets, "AConfiguration_fromAssetManager", tVoid, []*types.TypeDescriptor{tPtr, tPtr}},
		{a, &n.configDelete, "AConfiguration_delete", tVoid, []*types.TypeDescriptor{tPtr}},
		{a, &n.configDensity, "AConfiguration_getDensity", tI32, []*types.TypeDescriptor{tPtr}},
		{a, &n.configOrientation, "AConfiguration_getOrientation", tI32, []*types.TypeDescriptor{tPtr}},
		{a, &n.configNight, "AConfiguration_getUiModeNight", tI32, []*types.TypeDescriptor{tPtr}},

		{a, &n.looperPrepare, "ALooper_prepare", tPtr, []*types.TypeDescriptor{tI32}},
		{a, &n.looperPollOnce, "ALooper_pollOnce", tI32, []*types.TypeDescriptor{tI32, tPtr, tPtr, tPtr}},
		{a, &n.looperWake, "ALooper_wake", tVoid, []*types.TypeDescriptor{tPtr}},

		{a, &n.queueAttach, "AInputQueue_attachLooper", tVoid, []*types.TypeDescriptor{tPtr, tPtr, tI32, tPtr, tPtr}},
		{a, &n.queueDetach, "AInputQueue_detachLooper", tVoid, []*types.TypeDescriptor{tPtr}},
		{a, &n.queueGetEvent, "AInputQueue_getEvent", tI32, []*types.TypeDescriptor{tPtr, tPtr}},
		{a, &n.queuePreDispatch, "AInputQueue_preDispatchEvent", tI32, []*types.TypeDescriptor{tPtr, tPtr}},
		{a, &n.queueFinish, "AInputQueue_finishEvent", tVoid, []*types.TypeDescriptor{tPtr, tPtr, tI32}},

		{a, &n.eventType, "AInputEvent_getType", tI32, []*types.TypeDescriptor{tPtr}},
		{a, &n.eventSource, "AInputEvent_getSource", tI32, []*types.TypeDescriptor{tPtr}},
		{a, &n.eventDevice, "AInputEvent_getDeviceId", tI32, []*types.TypeDescriptor{tPtr}},
		{a, &n.keyAction, "AKeyEvent_getAction", tI32, []*types.TypeDescriptor{tPtr}},
		{a, &n.keyCode, "AKeyEvent_getKeyCode", tI32, []*types.TypeDescriptor{tPtr}},
		{a, &n.keyMeta, "AKeyEvent_getMetaState", tI32, []*types.TypeDescriptor{tPtr}},
		{a, &n.keyFlags, "AKeyEvent_getFlags", tI32, []*types.TypeDescriptor{tPtr}},
		{a, &n.keyRepeat, "AKeyEvent_getRepeatCount", tI32, []*types.TypeDescriptor{tPtr}},
		{a, &n.keyTime, "AKeyEvent_getEventTime", tI64, []*types.TypeDescriptor{tPtr}},
		{a, &n.motionAction, "AMotionEvent_getAction", tI32, []*types.TypeDescriptor{tPtr}},
		{a, &n.motionButtons, "AMotionEvent_getButtonState", tI32, []*types.TypeDescriptor{tPtr}},
		{a, &n.motionMeta, "AMotionEvent_getMetaState", tI32, []*types.TypeDescriptor{tPtr}},
		{a, &n.motionTime, "AMotionEvent_getEventTime", tI64, []*types.TypeDescriptor{tPtr}},
		{a, &n.motionCount, "AMotionEvent_getPointerCount", tPtr, []*types.TypeDescriptor{tPtr}}, // size_t
		{a, &n.motionID, "AMotionEvent_getPointerId", tI32, []*types.TypeDescriptor{tPtr, tPtr}},
		{a, &n.motionTool, "AMotionEvent_getToolType", tI32, []*types.TypeDescriptor{tPtr, tPtr}},
		{a, &n.motionX, "AMotionEvent_getX", tF32, []*types.TypeDescriptor{tPtr, tPtr}},
		{a, &n.motionY, "AMotionEvent_getY", tF32, []*types.TypeDescriptor{tPtr, tPtr}},
		{a, &n.motionPressure, "AMotionEvent_getPressure", tF32, []*types.TypeDescriptor{tPtr, tPtr}},
		{a, &n.motionTouchMajor, "AMotionEvent_getTouchMajor", tF32, []*types.TypeDescriptor{tPtr, tPtr}},
		{a, &n.motionAxis, "AMotionEvent_getAxisValue", tF32, []*types.TypeDescriptor{tPtr, tI32, tPtr}},

		{a, &n.assetOpen, "AAssetManager_open", tPtr, []*types.TypeDescriptor{tPtr, tPtr, tI32}},
		{a, &n.assetRead, "AAsset_read", tI32, []*types.TypeDescriptor{tPtr, tPtr, tPtr}},
		{a, &n.assetSeek, "AAsset_seek64", tI64, []*types.TypeDescriptor{tPtr, tI64, tI32}},
		{a, &n.assetLength, "AAsset_getLength64", tI64, []*types.TypeDescriptor{tPtr}},
		{a, &n.assetClose, "AAsset_close", tVoid, []*types.TypeDescriptor{tPtr}},
		{a, &n.dirOpen, "AAssetManager_openDir", tPtr, []*types.TypeDescriptor{tPtr, tPtr}},
		{a, &n.dirNext, "AAssetDir_getNextFileName", tPtr, []*types.TypeDescriptor{tPtr}},
		{a, &n.dirClose, "AAssetDir_close", tVoid, []*types.TypeDescriptor{tPtr}},
	}
	for _, e := range entries {
		e.f.name = e.name
		if err := e.f.load(e.lib, e.ret, e.args...); err != nil {
			return err
		}
	}
	return nil
}

// cptr turns a C address into an unsafe.Pointer without the
// uintptr-to-pointer conversion go vet flags: the address is native
// memory, never a Go object the collector tracks.
func cptr(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

// peekPtr reads a pointer-sized field of a native structure.
func peekPtr(addr uintptr) uintptr { return *(*uintptr)(cptr(addr)) }

// peekI32 reads an int32 field of a native structure.
func peekI32(addr uintptr) int32 { return *(*int32)(cptr(addr)) }

// pokePtr writes a pointer-sized field of a native structure.
func pokePtr(addr, v uintptr) { *(*uintptr)(cptr(addr)) = v }

// goString copies a NUL-terminated C string.
func goString(p uintptr) string {
	if p == 0 {
		return ""
	}
	n := 0
	for *(*byte)(cptr(p + uintptr(n))) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(cptr(p)), n))
}

// withCString calls fn with the address of a NUL-terminated copy of s,
// pinned for the call.
func withCString(s string, fn func(uintptr)) {
	b := make([]byte, len(s)+1)
	copy(b, s)
	var pin runtime.Pinner
	pin.Pin(&b[0])
	defer pin.Unpin()
	fn(uintptr(unsafe.Pointer(&b[0])))
}

// logcatWrite writes one logcat entry.
func logcatWrite(priority int32, tag, text string) {
	if ndk.logWrite.sym == nil {
		return
	}
	withCString(tag, func(ctag uintptr) {
		withCString(text, func(ctext uintptr) {
			ndk.logWrite.call(uintptr(priority), ctag, ctext) //nolint:gosec // small positive priority
		})
	})
}
