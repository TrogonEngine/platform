package platform

import "github.com/trogonengine/goffi/ffi"

// newActivityCallback makes a C function pointer that calls fn, through
// goffi's AAPCS64 callback trampolines: no cgo.
func newActivityCallback(fn any) (uintptr, error) { return ffi.NewCallback(fn), nil }
