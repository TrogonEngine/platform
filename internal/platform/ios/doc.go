// Package ios holds the parts of the iOS backend that need no device: the
// UIApplication lifecycle state machine, the translation of UITouch samples
// into gpucontext pointer events, safe-area and keyboard-overlap math,
// orientation and size math, the CADisplayLink frame gate and the mapping
// of UIKeyInput text to key and character input.
//
// Nothing here calls UIKit, so every file builds and is tested on any host.
// The calls themselves (the Objective-C runtime through Trogon Native) live in
// internal/platform's *_ios.go files, which read the native objects into
// the plain values this package works on.
package ios
