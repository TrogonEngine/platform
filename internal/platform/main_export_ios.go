//go:build trogonios && ios && arm64 && !cgo

package platform

import (
	"runtime/trogonios"
	"unsafe"
)

// The native archive runs package initializers. UIKit starts the app
// from the original main thread when it has finished launching.
//
//go:linkname mainMain main.main
func mainMain()

func init() {
	trogonios.Register(func(argc int32, argv unsafe.Pointer) int32 {
		return iosMain(argc, argv, mainMain)
	})
}
