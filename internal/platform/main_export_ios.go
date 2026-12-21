//go:build ios && cgo

package platform

// This file is the iOS backend's only cgo. Go on iOS links only through
// the system linker (cmd/link cannot link ios/arm64 itself, so every iOS
// build needs cgo), and an app's process starts in an Objective-C main
// that Xcode links against the Go c-archive: Go exports a C symbol only
// through cgo (//export). It holds no C code. Every UIKit call goes through
// the Objective-C runtime with goffi (uikit_ios.go).

/*
#include <stddef.h>
*/
import "C"

import "unsafe"

// mainMain is the app's main.main. A c-archive runs package initializers
// only; TrogonMain starts main once launching finished.
//
//go:linkname mainMain main.main
func mainMain()

// TrogonMain registers the app delegate, view and view controller classes
// and runs UIApplicationMain; it does not return. The Objective-C main
// calls it on the main thread:
//
//	int main(int argc, char *argv[]) { return TrogonMain(argc, argv); }
//
//export TrogonMain
func TrogonMain(argc C.int, argv **C.char) C.int {
	return C.int(iosMain(int32(argc), unsafe.Pointer(argv), mainMain))
}
