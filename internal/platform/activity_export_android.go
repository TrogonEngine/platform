//go:build android && cgo

package platform

// This file is the backend's only cgo: Go exports a C symbol from a shared
// library only through cgo, and -buildmode=c-shared, the only way to give
// NativeActivity a library to load, requires cgo and the NDK's linker in
// any case (cmd/link cannot link a c-shared library internally). It
// holds no C code. Every other NDK call goes through goffi.

/*
#include <stddef.h>
*/
import "C"

import "unsafe"

// mainMain is the app's main.main. A c-shared library runs package
// initializers only; ANativeActivity_onCreate starts main.
//
//go:linkname mainMain main.main
func mainMain()

// ANativeActivity_onCreate is the entry point NativeActivity looks up in the
// library the manifest names (android.app.lib_name).
//
//export ANativeActivity_onCreate
func ANativeActivity_onCreate(activity, savedState unsafe.Pointer, savedStateSize C.size_t) {
	androidOnCreate(uintptr(activity), uintptr(savedState), uintptr(savedStateSize), mainMain)
}
