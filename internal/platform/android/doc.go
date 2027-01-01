// Package android holds the parts of the Android backend that need no
// device: NDK constants, the translation of recorded input events into
// gpucontext events, the NativeActivity lifecycle state machine, density and
// size math, an fs.FS over the APK's assets and the logcat line writer.
//
// Nothing here calls into the NDK, so every file builds and is tested on any
// host. The calls themselves (libandroid.so and liblog.so through Trogon Native)
// live in internal/platform's *_android.go files, which read the native
// structures into the plain values this package works on.
package android
