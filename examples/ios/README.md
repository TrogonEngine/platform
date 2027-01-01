# iOS example

The smallest app for the iOS backend: the screen's color follows your
finger, a two-finger tap shows or hides the on-screen keyboard, typed text,
the lifecycle, the safe area and `assets/hello.txt` are logged. On the
desktop the same program opens a window.

On a Mac with Xcode, select the Trogon Go fork and build for the Apple silicon simulator.

```sh
export TROGON_GO=/path/to/trogon-go/trogon/go
SDK=iphonesimulator examples/ios/build-app.sh ./examples/ios Trogon.app
xcrun simctl boot "iPhone 15"     # any installed simulator
xcrun simctl install booted Trogon.app
xcrun simctl launch --console booted org.trogonengine.example
```

For a device, with a development certificate and a provisioning profile for
the bundle ID:

```sh
APP_ID=com.example.trogon IDENTITY="Apple Development: Name (TEAMID)" \
    PROFILE=~/Downloads/Trogon_Dev.mobileprovision \
    examples/ios/build-app.sh ./examples/ios Trogon.app
xcrun devicectl device install app --device <device-id> Trogon.app
```

`native/main.m` is the whole native side; `native/Info.plist` is the plist
any app can start from (they sit in their own directory: Go refuses
Objective-C files in a package without cgo). See
[docs/IOS.md](../../docs/IOS.md) for how the backend works, how to use an
Xcode project instead, and what is not verified yet.
