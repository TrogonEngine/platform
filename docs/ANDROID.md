# Android

The platform runs on Android arm64, API 29 and up, as a
[NativeActivity](https://developer.android.com/reference/android/app/NativeActivity)
app: the APK has no Java or Kotlin code. This is the first increment. It
cross-builds and its logic is tested on the host. It has not run on a device
or an emulator yet.

## How it starts

NativeActivity loads `lib/arm64-v8a/libmain.so` from the APK and calls its
`ANativeActivity_onCreate`. The app is built with `-buildmode=c-shared`. A
c-shared library runs package initializers only. The platform exports
`ANativeActivity_onCreate`, registers the activity callbacks and starts
`main.main` in a goroutine. From there the program is an ordinary gogpu
program: `App.Run` waits for the first native window, builds the renderer on
it and runs the loop. When `main` returns, the activity is finished and the
process exits, as a desktop program does.

### Why there is one cgo file

Everything that calls the NDK goes through goffi: `libandroid.so` and
`liblog.so` are opened at run time, and the activity callbacks are goffi
callbacks (AAPCS64 trampolines, which work on Android arm64 in both cgo
modes). The entry point is the exception. `internal/platform/activity_export_android.go`
exports `ANativeActivity_onCreate` with cgo. It holds no C code. Without
cgo, none of the ways out works:

- Go exports a C symbol only through cgo (`//export`); the
  `//go:cgo_export_dynamic` directive is refused outside cgo-generated files.
- `cmd/link` cannot link a c-shared library itself: `-buildmode=c-shared`
  requires external linking, and the go command refuses that without cgo
  ("requires external (cgo) linking, but cgo is not enabled").
- An executable cannot be what NativeActivity loads, and a separate process
  cannot draw on the activity's window.

So building an APK needs the NDK's clang as `CC`. `GOOS=android GOARCH=arm64
go build ./...` with cgo off still builds and vets everything (the export
file is left out); only the APK build needs the NDK.

## What the backend does

| Area | How |
|------|-----|
| Window | One window per activity. `GetHandle` returns the `ANativeWindow`; the gpu module's Vulkan HAL creates the surface with `VK_KHR_android_surface`. Size from `ANativeWindow_getWidth/Height`. |
| Scale | Density from `AConfiguration` (160 dpi is 1.0). Logical size is the pixel size divided by it, rounded. A density change sends `EventScaleChanged`. |
| Lifecycle | `internal/platform/android.Lifecycle` turns the callbacks into signals. `onStop` → `OnSuspended` (the loop blocks, no update, no frame), `onStart` after a stop → `OnResumed`. `onPause`/`onResume` are tracked only. |
| Surface loss | `onNativeWindowDestroyed` sends `EventSurfaceDestroyed` and blocks until the app has released the GPU surface on the render thread (`SurfaceReleaser`), at most 3 s. A new window sends `EventSurfaceCreated`; the surface is rebuilt and `OnSurfaceAvailable` fires. Device, pipelines and textures stay. |
| Rotation | The manifest's `configChanges` keeps the activity; the window is resized and the usual resize events follow. A recreated activity (changes the manifest leaves out) joins the running app. |
| Touch | `AInputQueue` on its own thread and looper. Multi-touch as pointer events with stable IDs (Android ID + 1), the first finger primary; cancel as `PointerCancel`. Mouse buttons, hover, wheel (`ScrollDeltaLine`), stylus and eraser. Positions in DIP. |
| Keys | Key codes to `gpucontext.Key`, meta state to modifiers, a US-layout fallback for `EventChar` and layout text. Volume, media, call and power keys also reach the system. |
| Back | `KeyBrowserBack` press and release, then a close request: the window's close handler can veto it (`app.PrimaryWindow().SetOnClose`). Accepted, the app ends. |
| Soft keyboard | `App.SetIMEEnabled(true/false)` shows and hides it (`ANativeActivity_showSoftInput`). |
| Logging | stdout (info) and stderr (warning) go to logcat, tag `trogon`, a line per entry. Go's own crash output reaches logcat by itself. |
| Files | `HOME`, `FILESDIR` and `TMPDIR` point into the app's internal storage, so `os.UserConfigDir` and `os.CreateTemp` work. |
| Assets | `gogpu.PackagedAssets()` is an `fs.FS` over the APK's `assets/` (AAssetManager). A `.pak` there loads with `fs.ReadFile` and `assets.OpenPakBytes`. |
| Fullscreen | `SetFullscreen` sets `FLAG_FULLSCREEN` (status bar hidden). |

## Building an APK

`examples/android/build-apk.sh` builds a debug APK from any main package:

```sh
ANDROID_HOME=~/Android/Sdk ANDROID_NDK_HOME=~/Android/Sdk/ndk/<version> \
    examples/android/build-apk.sh ./examples/android trogon.apk
adb install -r trogon.apk
adb logcat -s trogon Go
```

It needs Go, the NDK (r26 or later), an SDK build-tools release (`aapt2`,
`zipalign`, `apksigner`), a platform's `android.jar` and `zip`. The steps:

1. `CGO_ENABLED=1 GOOS=android GOARCH=arm64 CC=<ndk>/aarch64-linux-android29-clang go build -buildmode=c-shared -o lib/arm64-v8a/libmain.so`,
   linked for 16 KiB pages (`-Wl,-z,max-page-size=16384`).
2. `aapt2 link` compiles `examples/android/AndroidManifest.xml` (package name
   from `APP_ID`) and packs `assets/`.
3. `zip` adds `lib/`, `zipalign -P 16` aligns, `apksigner` signs with a
   debug keystore it makes when `KEYSTORE` is unset.

Steps 2 and 3 were run on this machine with a stand-in `libmain.so` and gave a
valid, signed APK (`aapt2 dump badging` reads NativeActivity, `native-code:
arm64-v8a`). Step 1 is untested: there was no NDK.

## Not done yet

- Running on a device or an emulator: the whole runtime path (goffi
  callbacks on the Java thread, input looper, surface handover) is untested.
- Text input: native code gets no keyboard layout and no `InputConnection`,
  so soft-keyboard text beyond ASCII, composition and `ACTION_MULTIPLE`
  characters need a Java side (GameActivity's GameTextInput, or a small
  InputConnection through JNI).
- Clipboard (in-process only), immersive mode, safe-area insets as public API
  (the window computes them), font scale (`Configuration.fontScale` is Java
  only), vibration, orientation lock at run time: all through JNI.
- Saved instance state (`onSaveInstanceState` returns none).
- Gamepads (`AInputEvent` joystick axes and buttons go to the system now).
- Audio: the `sound` package has no AAudio backend.
- History samples of a move (`AMotionEvent_getHistorical*`) are not read.
- Packaging in the SDK: `trogon`'s `packaging/desktop.py` knows desktops only.

## What iOS will need

Not implemented; what the same design needs there:

- goffi on `ios/arm64`: the darwin/arm64 code is close, but goffi marks iOS
  "TODO: support ios" and Go requires cgo for iOS executables, so the entry
  is a cgo `main` (or a c-archive linked by Xcode) as on Android.
- UIKit through the Objective-C runtime (`objc_msgSend` via goffi, as the
  macOS backend does with AppKit): a `UIApplicationDelegate` and a
  `UIViewController` whose view is backed by a `CAMetalLayer`.
- The renderer: the Metal HAL takes a `CAMetalLayer`, as on macOS.
- Lifecycle: `sceneDidEnterBackground` / `willEnterForeground` map to the
  same `EventSuspended` / `EventResumed`; the layer stays, so no surface loss
  in the usual case.
- Touch from `touchesBegan/Moved/Ended/Cancelled` through the same pointer
  translation shape; safe area from `safeAreaInsets`.
- Packaging: an `.app` bundle with `Info.plist`, code signing and a
  provisioning profile, which needs Xcode on macOS.
