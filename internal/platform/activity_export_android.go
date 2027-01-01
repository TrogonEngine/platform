//go:build trogonshared && android && arm64 && !cgo

package platform

import (
	"runtime/trogonshared"
	"unsafe"
)

// Start the app only on the first activity.
//
//go:linkname mainMain main.main
func mainMain()

func init() {
	trogonshared.Register(func(activity, state unsafe.Pointer, size uintptr) int32 {
		androidOnCreate(uintptr(activity), uintptr(state), size, mainMain)
		return 0
	})
}
