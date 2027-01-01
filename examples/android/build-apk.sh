#!/bin/sh
# trogon-mobile-nocgo-v1
# Builds a debug APK of a gogpu / Trogon Engine main package for Android
# arm64 (API 29+), as a NativeActivity app with no Java code.
#
#   ANDROID_HOME=~/Android/Sdk TROGON_GO=/path/to/trogon/go \
#       examples/android/build-apk.sh [package] [output.apk]
#
# package defaults to ./examples/android, output to trogon.apk. Run it from
# the module root (or any directory where "go build package" works).
#
# Needs Trogon Go and SDK build tools (aapt2, zipalign,
# apksigner) and a platform's android.jar. Optional settings:
#   APP_ID      application ID (default org.trogonengine.example)
#   MANIFEST    manifest (default: AndroidManifest.xml next to this script)
#   ASSETS      directory packed as assets/ (default: assets/ next to the
#               package, if there is one)
#   KEYSTORE    signing keystore; a debug one is made in
#               ~/.android/trogon-debug.keystore when unset
#   KS_PASS     its password (default "android", the debug convention)
#   LIBMAIN     a libmain.so built already: skips the Go build
#   TROGON_GO   Go executable selected by Studio (defaults to go on PATH)
set -eu

here=$(cd "$(dirname "$0")" && pwd)
pkg=${1:-./examples/android}
out=${2:-trogon.apk}
app_id=${APP_ID:-org.trogonengine.example}
manifest=${MANIFEST:-$here/AndroidManifest.xml}
api=29

: "${ANDROID_HOME:?set ANDROID_HOME to the Android SDK}"
build_tools=${BUILD_TOOLS:-$(ls -d "$ANDROID_HOME"/build-tools/*/ | sort -V | tail -n 1)}
platform_jar=${PLATFORM_JAR:-$(ls "$ANDROID_HOME"/platforms/android-*/android.jar | sort -V | tail -n 1)}
for tool in aapt2 zipalign apksigner; do
    [ -x "$build_tools/$tool" ] || { echo "missing $build_tools/$tool" >&2; exit 1; }
done

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/apk/lib/arm64-v8a"

# 1. The app as a shared library. c-shared runs package initializers only;
#    the platform's ANativeActivity_onCreate starts main.main.
if [ -n "${LIBMAIN:-}" ]; then
    cp "$LIBMAIN" "$work/apk/lib/arm64-v8a/libmain.so"
else
    (
        export CGO_ENABLED=0 GOOS=android GOARCH=arm64
        tool=${TROGON_GO:-go}
        printf 'Android API %s cgo-free c-shared using %s\n' "$api" "$tool"
        "$tool" env -json GOVERSION GOROOT GOOS GOARCH CGO_ENABLED
        "$tool" build -buildmode=c-shared -trimpath -tags=trogonshared,trogon_build_release \
            -ldflags='-s -w -linkmode=internal' \
            -o "$work/apk/lib/arm64-v8a/libmain.so" "$pkg"
    )
fi
# Apply the same cgo-free contract to prebuilt libraries.
tool=${TROGON_GO:-go}
"$tool" version -m "$work/apk/lib/arm64-v8a/libmain.so" > "$work/build-info"
for setting in CGO_ENABLED=0 GOOS=android GOARCH=arm64 -buildmode=c-shared; do
    grep -Fqx "$(printf '\tbuild\t%s' "$setting")" "$work/build-info" || {
        echo "libmain.so must be a cgo-free Android ARM64 Go shared library (missing $setting)" >&2
        exit 1
    }
done

# 2. Manifest and assets: aapt2 compiles the manifest into a resource-only
#    APK and stores assets/ uncompressed-or-not as it sees fit.
sed "s/package=\"[^\"]*\"/package=\"$app_id\"/" "$manifest" > "$work/AndroidManifest.xml"
assets=${ASSETS:-}
if [ -z "$assets" ] && [ -d "$pkg/assets" ]; then
    assets=$pkg/assets
fi
set -- link -o "$work/base.apk" --manifest "$work/AndroidManifest.xml" -I "$platform_jar"
if [ -n "$assets" ]; then
    set -- "$@" -A "$assets"
fi
"$build_tools/aapt2" "$@"

# 3. The library goes in lib/arm64-v8a/.
(cd "$work/apk" && zip -q -r "$work/base.apk" lib)

# 4. Align (16 KiB for shared libraries) and sign.
"$build_tools/zipalign" -f -P 16 4 "$work/base.apk" "$work/aligned.apk"
keystore=${KEYSTORE:-$HOME/.android/trogon-debug.keystore}
ks_pass=${KS_PASS:-android}
if [ ! -f "$keystore" ]; then
    mkdir -p "$(dirname "$keystore")"
    keytool -genkeypair -keystore "$keystore" -storepass "$ks_pass" -keypass "$ks_pass" \
        -alias trogondebug -keyalg RSA -keysize 2048 -validity 10000 \
        -dname "CN=Trogon Debug,O=Trogon Engine,C=US" >/dev/null 2>&1
fi
"$build_tools/apksigner" sign --ks "$keystore" --ks-pass "pass:$ks_pass" --out "$out" "$work/aligned.apk"
"$build_tools/apksigner" verify "$out"
echo "built $out"
