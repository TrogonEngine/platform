package platform

import "runtime/native"

// newActivityCallback makes a C function pointer that calls fn, through
// Trogon Native's AAPCS64 callback trampolines: no cgo.
func newActivityCallback(fn any) (uintptr, error) { return native.NewCallback(fn), nil }
