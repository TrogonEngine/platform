//go:build darwin

package darwin

import (
	"errors"
	"runtime"
	"sync"
	"unsafe"

	"github.com/trogonengine/goffi/ffi"
	"github.com/trogonengine/goffi/types"
)

// Objective-C runtime calls the UIKit backend needs beyond the AppKit
// backend's: class methods (+layerClass), protocol conformance (UIKeyInput)
// and a point returned from a call with an argument (-[UITouch
// locationInView:]). Resolved on first use, so macOS never loads them.

var objcExtra struct {
	once           sync.Once
	err            error
	objectGetClass unsafe.Pointer
	getProtocol    unsafe.Pointer
	addProtocol    unsafe.Pointer
}

func initObjcExtra() error {
	objcExtra.once.Do(func() {
		if err := initRuntime(); err != nil {
			objcExtra.err = err
			return
		}
		for _, sym := range []struct {
			name string
			dst  *unsafe.Pointer
		}{
			{"object_getClass", &objcExtra.objectGetClass},
			{"objc_getProtocol", &objcExtra.getProtocol},
			{"class_addProtocol", &objcExtra.addProtocol},
		} {
			p, err := ffi.GetSymbol(objcRT.libobjc, sym.name)
			if err != nil {
				objcExtra.err = errors.Join(ErrSymbolNotFound, err)
				return
			}
			*sym.dst = p
		}
	})
	return objcExtra.err
}

// callPtrs calls a C function taking and returning pointer-sized values.
func callPtrs(fn unsafe.Pointer, args ...uintptr) (uintptr, error) {
	argTypes := make([]*types.TypeDescriptor, len(args))
	argPtrs := make([]unsafe.Pointer, len(args))
	for i := range args {
		argTypes[i] = types.PointerTypeDescriptor
		argPtrs[i] = unsafe.Pointer(&args[i])
	}
	cif := &types.CallInterface{}
	if err := ffi.PrepareCallInterface(cif, types.DefaultCall, types.PointerTypeDescriptor, argTypes); err != nil {
		return 0, err
	}
	var result uintptr
	if _, err := ffi.CallFunction(cif, fn, unsafe.Pointer(&result), argPtrs); err != nil {
		return 0, err
	}
	return result, nil
}

// MetaClass returns the metaclass of cls, where its class methods live:
// ClassAddMethod on it adds a class method. 0 on failure.
func MetaClass(cls Class) Class {
	if cls == 0 || initObjcExtra() != nil {
		return 0
	}
	meta, err := callPtrs(objcExtra.objectGetClass, uintptr(cls))
	if err != nil {
		return 0
	}
	return Class(meta)
}

// AddProtocol declares that cls conforms to the named protocol. It
// reports false when the protocol is unknown or the runtime refused.
func AddProtocol(cls Class, protocol string) bool {
	if cls == 0 || initObjcExtra() != nil {
		return false
	}
	name := append([]byte(protocol), 0)
	// The name travels as a uintptr, which neither the GC nor the stack
	// copier sees: pin it for the call (P1-FFI-001).
	var pinner runtime.Pinner
	pinner.Pin(&name[0])
	proto, err := callPtrs(objcExtra.getProtocol, uintptr(unsafe.Pointer(&name[0])))
	pinner.Unpin()
	if err != nil || proto == 0 {
		return false
	}
	ok, err := callPtrs(objcExtra.addProtocol, uintptr(cls), proto)
	return err == nil && ok&0xff != 0
}

// SendPtrGetPoint sends a message with one pointer argument whose result is
// a CGPoint, such as -[UITouch locationInView:].
func (id ID) SendPtrGetPoint(sel SEL, arg uintptr) NSPoint {
	if id == 0 || sel == 0 || initRuntime() != nil {
		return NSPoint{}
	}
	cif := &types.CallInterface{}
	if err := ffi.PrepareCallInterface(cif, types.DefaultCall, nsPointType, []*types.TypeDescriptor{
		types.PointerTypeDescriptor, types.PointerTypeDescriptor, types.PointerTypeDescriptor,
	}); err != nil {
		return NSPoint{}
	}
	args := [3]uintptr{uintptr(id), uintptr(sel), arg}
	var result [2]float64
	if _, err := ffi.CallFunction(cif, objcMsgSendFn(nsPointType), unsafe.Pointer(&result), []unsafe.Pointer{
		unsafe.Pointer(&args[0]), unsafe.Pointer(&args[1]), unsafe.Pointer(&args[2]),
	}); err != nil {
		return NSPoint{}
	}
	return NSPoint{X: result[0], Y: result[1]}
}

// GoString returns the contents of an NSString, "" for nil.
func GoString(nsstr ID) string {
	if nsstr == 0 {
		return ""
	}
	initSelectors()
	// lengthOfBytesUsingEncoding: NSUTF8StringEncoding (4).
	n := nsstr.SendUint(RegisterSelector("lengthOfBytesUsingEncoding:"), 4)
	p := NSStringUTF8Ptr(nsstr)
	if p == nil || n == 0 {
		return ""
	}
	return string(unsafe.Slice((*byte)(p), int(n)))
}
