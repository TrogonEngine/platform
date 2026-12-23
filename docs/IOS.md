# iOS

The platform runs on iOS and iPadOS arm64 (devices, and the simulator on
Apple silicon) as a UIKit app with one full-screen window. This is the first
increment. It cross-compiles and its logic is tested on the host. It has not
been built with Xcode, nor run on a simulator or a device yet: see
[What is verified](#what-is-verified).

## How it starts

Go links iOS programs only through the system linker, so every iOS build has
cgo on and uses Xcode's clang. The app's Go code is built with
`-buildmode=c-archive` and linked into the app's executable with a two-line
Objective-C `main` (`examples/ios/native/main.m`):

```objc
extern int TrogonMain(int argc, char *argv[]);
int main(int argc, char *argv[]) { return TrogonMain(argc, argv); }
```

A c-archive runs package initializers only. `TrogonMain`, exported by the
platform, registers three Objective-C classes through the runtime
(`TrogonAppDelegate`, `TrogonMetalView`, `TrogonViewController`) and calls
`UIApplicationMain` on the main thread; it never returns. When launching
finishes, the delegate makes a `UIWindow` the size of the screen, the view
controller and its view, whose backing layer is a `CAMetalLayer`, starts a
`CADisplayLink` and runs `main.main` in a goroutine. From there the program
is an ordinary gogpu program: `App.Run` builds the renderer on the layer and
runs the loop on its own thread, while UIKit owns the main thread. When
`main` returns, the process exits, as a desktop program does (iOS apps are not
expected to quit themselves).

The app delegate lifecycle is used, not scenes: the Info.plist has no
`UIApplicationSceneManifest`.

### Which files use cgo

Only `internal/platform/main_export_ios.go` (build constraint `ios && cgo`).
It holds no C code: `import "C"` is there for `//export TrogonMain`, since Go
exports a C symbol only through cgo, and an Objective-C `main` has to call
into the archive. With cgo on, the Go runtime's `runtime/cgo` is linked in
too, as in any iOS build. Everything else (UIKit, Foundation, QuartzCore,
`UIApplicationMain` itself) goes through the Objective-C runtime and C calls
with goffi, as the macOS backend does with AppKit. The Android backend has
the same shape: one cgo file for the entry point, `activity_export_android.go`.

`GOOS=ios go build` of the library packages works with `CGO_ENABLED=0` (the
export file is left out); only the app's link needs cgo and Xcode.

## What the backend does

| Area | How |
|------|-----|
| Window | One `UIWindow` with a `TrogonViewController` whose view is `TrogonMetalView` (`+layerClass` is `CAMetalLayer`). `GetHandle` returns the layer; the gogpu renderer makes the surface with `wgpu.SurfaceTargetFromMetalLayer`. |
| Size and scale | The view's bounds in points are the logical size; `contentScaleFactor`, set to the screen's `nativeScale`, is the scale; physical size is points times scale, rounded. Read after every layout pass. |
| Frames | A `CADisplayLink` on the main run loop. After a present the frame gate closes and the next tick opens it and wakes the loop (`FrameGater`), so drawing follows the display's refresh. With the Info.plist's `CADisableMinimumFrameDurationOnPhone`, ProMotion iPhones tick at 120 Hz. Idle apps are not woken by ticks. |
| Lifecycle | `applicationWillResignActive:` → `OnSuspended` (the loop stops ticking and drawing), `applicationDidBecomeActive:` → `OnResumed`. `applicationDidEnterBackground:` also releases the GPU surface: the callback blocks until the render thread dropped it (at most 2 s), since iOS kills an app that submits GPU work in the background; the display link pauses. `applicationWillEnterForeground:` rebuilds the surface on the same layer (`OnSurfaceAvailable`). Memory warnings → `OnMemoryWarning`; `applicationWillTerminate:` → a forced close. |
| Rotation and split view | The view's new bounds after layout send the usual resize events. Allowed orientations: all on iPad, all but upside down on iPhone, intersected with the Info.plist's. |
| Safe area | `Window.SafeArea()` returns `safeAreaInsets` (status bar, notch or Dynamic Island, home indicator) with the bottom raised to the docked on-screen keyboard. Changes request a redraw. |
| Touch | `touchesBegan/Moved/Ended/Cancelled` as pointer events. Each touch gets the lowest free pointer ID (1, 2, ...) for its lifetime; the first finger of a gesture is primary. Pressure from `force` / `maximumPossibleForce` (0.5 without force sensing), contact size from `majorRadius`. Apple Pencil is a pen; iPad mice and trackpads (`UITouchTypeIndirectPointer`) are a mouse. Touches still down when the app resigns active are cancelled at their last position with their original pointer type, including during interruptions that never enter the background. The simulation clock excludes time spent suspended. |
| Keyboard and text | `App.SetIMEEnabled(true/false)` makes the view first responder (the on-screen keyboard shows) or resigns it. The view adopts `UIKeyInput`: `insertText:` sends each character as text input, Return and Tab as Enter and Tab presses; `deleteBackward` sends a Backspace press. Autocorrection and spell checking are off (they need `UITextInput`). |
| Clipboard | `UIPasteboard.generalPasteboard`, on the main thread. Reading may make iOS 16+ ask the person to allow the paste. |
| Appearance | Dark mode from the view's `traitCollection`; reduced motion and darker colors from `UIAccessibilityIsReduceMotionEnabled` and `UIAccessibilityDarkerSystemColorsEnabled`. |
| Fullscreen | `SetFullscreen` hides the status bar and lets the home indicator fade (`prefersStatusBarHidden`, `prefersHomeIndicatorAutoHidden`). The window always covers the screen. |
| Assets | `gogpu.PackagedAssets()` is the bundle's `assets/` directory, the same paths as the APK's `assets/` on Android. |
| Files | iOS sets `HOME` and `TMPDIR` to the app's container, so `os.UserHomeDir`, `os.UserConfigDir` and `os.CreateTemp` work. |

### Shared with Android and macOS

- The lifecycle events (`EventSuspended`, `EventResumed`,
  `EventSurfaceDestroyed`/`EventSurfaceCreated` with `SurfaceReleaser`,
  `EventLowMemory`) and their handling in `app_mobile.go` are Android's.
- `internal/platform/mobile_state.go` holds the event queue and the
  surface handover both mobile backends use.
- `platform.SafeAreaReporter` (public as `Window.SafeArea`) is implemented by
  both mobile windows.
- The Objective-C runtime helpers are the macOS backend's
  (`internal/platform/darwin`). `GOOS=ios` satisfies the `darwin` build
  constraint, so that package builds for iOS as it is; it loads UIKit in
  place of AppKit there (`framework_ios.go`) and does not lock the main
  goroutine (`init.go`). The AppKit backend files in `internal/platform` are
  `darwin && !ios`; macOS builds are unchanged.
- The rules (lifecycle state machine, touch IDs, safe-area and keyboard
  math, geometry and orientation, text mapping, frame gate) live in
  `internal/platform/ios` and `internal/platform/ios_state.go`, which have no
  build tag and are tested on any host.

## Building and running

### With the script (no Xcode project)

`examples/ios/build-app.sh` builds an `.app` from any main package on a Mac
with Xcode installed:

```sh
# Simulator (Apple silicon):
SDK=iphonesimulator examples/ios/build-app.sh ./examples/ios Trogon.app
xcrun simctl install booted Trogon.app
xcrun simctl launch --console booted org.trogonengine.example

# Device:
APP_ID=com.example.trogon IDENTITY="Apple Development: Name (TEAMID)" \
    PROFILE=path/to/profile.mobileprovision \
    examples/ios/build-app.sh ./examples/ios Trogon.app
xcrun devicectl device install app --device <device-id> Trogon.app
```

The steps:

1. `CGO_ENABLED=1 GOOS=ios GOARCH=arm64 CC=$(xcrun --sdk iphoneos -f clang)
   CGO_CFLAGS/CGO_LDFLAGS="-isysroot <sdk> -target arm64-apple-ios15.0"
   go build -buildmode=c-archive -o libtrogon.a <package>`. For the
   simulator the SDK is `iphonesimulator` and the target
   `arm64-apple-ios15.0-simulator`; the Go linker takes the platform from
   the C objects.
2. `clang -target ... -fobjc-arc native/main.m libtrogon.a -framework UIKit
   -framework Foundation -framework QuartzCore -framework Metal -framework
   CoreFoundation -framework Security -lresolv -o Trogon.app/Trogon`.
3. `native/Info.plist` with the bundle ID, name and deployment target filled
   in; `assets/` copied next to the executable.
4. `codesign`, ad hoc for the simulator, with an identity and the profile's
   entitlements for a device.

### With an Xcode project

1. New project, iOS App, Objective-C. Delete the generated `AppDelegate`,
   `SceneDelegate`, `ViewController` and storyboards; remove
   `UIApplicationSceneManifest` and `UIMainStoryboardFile` from Info.plist
   and add the keys of `examples/ios/native/Info.plist` (an empty
   `UILaunchScreen` matters: without a launch screen iOS runs the app
   letterboxed).
2. Replace `main.m` with `examples/ios/native/main.m`.
3. Add a Run Script build phase before "Compile Sources" that runs step 1
   above with `$SDKROOT`, `$PLATFORM_NAME` and `$IPHONEOS_DEPLOYMENT_TARGET`
   and writes `$BUILT_PRODUCTS_DIR/libtrogon.a`; list that file as the
   phase's output.
4. Link `libtrogon.a` (Other Linker Flags: `$(BUILT_PRODUCTS_DIR)/libtrogon.a
   -lresolv`) and the frameworks of step 2; add `assets` as a folder
   reference.

## What is verified

On Linux, without macOS or Xcode:

- `GOOS=ios GOARCH=arm64 CGO_ENABLED=0 go build` of every library package.
  `go vet` itself refuses `GOOS=ios` without cgo (it builds test mains,
  which need the external linker), so the vet analyzers ran through a
  `go/packages` driver over the library packages: clean.
- `GOOS=ios GOARCH=arm64 CGO_ENABLED=1` with clang targeting
  `arm64-apple-ios15.0` and stub C headers standing in for the SDK: the vet
  analyzers (cgocall included) pass on `internal/platform` with the export
  file, and `go build -buildmode=c-archive ./examples/ios` produces an
  archive whose objects are Mach-O arm64 for iOS 15.0 with `_TrogonMain`
  exported. That archive is not usable: the stubs are not the SDK.
- Linux, Windows, macOS (arm64 and amd64), Android and js/wasm builds and
  `go vet` are unchanged; `go test ./...` passes on Linux.
- Host tests cover the lifecycle state machine (cold start, interruptions,
  background round trips, background launch, termination), the surface
  handover and its timeout, touch IDs (reuse, primary hand-over, cancel),
  pressure, safe-area and keyboard-overlap math, geometry on rotation and
  rescale, orientation masks, text mapping and the frame gate.

Not verified, in rough order of risk:

- Nothing has run. Every UIKit call, the class registration (`+layerClass`
  on the metaclass, `UIKeyInput` adoption), goffi callbacks nested inside
  `UIApplicationMain` on the main thread, and the c-archive start (`main.main`
  through `go:linkname`) are untested.
- The gpu module's Metal backend sends a few macOS-only messages
  (`setDisplaySyncEnabled:`, `isLowPower`, `isHeadless`, `isRemovable`,
  `isDepth24Stencil8PixelFormatSupported`); on iOS each raises an exception.
  A gpu change prepared on branch `feat/ios-metal` (not merged) guards them
  with `respondsToSelector:` and maps `GOOS=ios` to the Metal layer target.
  Until a gpu release with it is pinned here, the renderer most likely aborts on iOS when it enumerates
  adapters or configures the surface.
- Whether `dlopen` of `/System/Library/Frameworks/...` by absolute path, as
  goffi does, passes App Store review.
- The `sound` package's darwin backend on iOS (no audio session setup).

## Not done yet

- Scenes: the app delegate lifecycle is used. Apple has said scene-based
  lifecycle becomes required for apps built with a future SDK; moving to a
  `UIWindowSceneDelegate` changes where the window is made and which
  callbacks drive the lifecycle, not the state machine.
- `UITextInput`: marked text (CJK input), autocorrection, the cursor area,
  surrounding text. Hardware keyboards (`pressesBegan:withEvent:`, arrow
  keys, modifiers) and `UIKeyCommand` shortcuts.
- Dynamic Type (`FontScale` is 1), haptics, gamepads (GameController),
  orientation lock at run time, external displays, several windows.
- Logging: stdout and stderr reach Xcode's console and `simctl --console`
  only; `os_log` would put them in Console.app.
- Packaging in the SDK: `trogon`'s `packaging/desktop.py` knows desktops
  only.
