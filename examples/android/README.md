# Android example

Move a finger or the left stick of a controller to change the screen color.
Logcat shows lifecycle changes, controller events and `assets/hello.txt`.
Press Back to quit. On the desktop the same program opens a window.

```sh
ANDROID_HOME=~/Android/Sdk ANDROID_NDK_HOME=~/Android/Sdk/ndk/<version> \
    examples/android/build-apk.sh ./examples/android trogon.apk
adb install -r trogon.apk
adb logcat -s trogon Go
```

`AndroidManifest.xml` is the manifest any app can start from: NativeActivity,
no Java code, Vulkan required, configuration changes handled in place.
See [docs/ANDROID.md](../../docs/ANDROID.md) for how the backend works and
what it does not do yet.
