#!/bin/sh
# trogon-mobile-nocgo-v1
# Builds an iOS .app of a gogpu / Trogon Engine main package, without an
# Xcode project or gomobile: the Go code as a c-archive, native/main.m linked
# against it, native/Info.plist and assets/ copied in, then signed. Runs on
# macOS with Xcode (its command line tools, xcrun and an iOS SDK) installed.
#
#   examples/ios/build-app.sh [package] [output.app]
#
# package defaults to ./examples/ios, output to Trogon.app. Run it from the
# module root (or any directory where "go build package" works). Settings:
#   SDK         iphoneos (device, default) or iphonesimulator (Apple
#               silicon simulator)
#   MIN_IOS     deployment target (default 15.0)
#   TROGON_GO   Go executable selected by Studio (defaults to go on PATH)
#   APP_ID      bundle identifier (default org.trogonengine.example)
#   APP_NAME    executable and bundle name (default Trogon)
#   ASSETS      directory copied as assets/ (default: assets/ next to the
#               package, if there is one)
#   IDENTITY    codesign identity for a device build, such as
#               "Apple Development: Name (TEAMID)"; "-" (ad hoc, the
#               default) only runs on the simulator
#   PROFILE     provisioning profile embedded in a device build; its
#               entitlements are signed in
set -eu

here=$(cd "$(dirname "$0")" && pwd)
pkg=${1:-./examples/ios}
out=${2:-Trogon.app}
sdk=${SDK:-iphoneos}
min_ios=${MIN_IOS:-15.0}
app_id=${APP_ID:-org.trogonengine.example}
name=${APP_NAME:-Trogon}
identity=${IDENTITY:--}

case $sdk in
iphoneos) target=arm64-apple-ios$min_ios platform=iPhoneOS ;;
iphonesimulator) target=arm64-apple-ios$min_ios-simulator platform=iPhoneSimulator ;;
*) echo "SDK must be iphoneos or iphonesimulator" >&2; exit 1 ;;
esac
sysroot=$(xcrun --sdk "$sdk" --show-sdk-path)
cc=$(xcrun --sdk "$sdk" --find clang)

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# 1. Go emits the ARM64 object and its startup function. Xcode's
# archiver indexes the object for the Objective-C link in step 2.
(
    export CGO_ENABLED=0 GOOS=ios GOARCH=arm64
    tool=${TROGON_GO:-go}
    ar=$(xcrun --sdk "$sdk" --find ar)
    printf '%s %s cgo-free c-archive using %s\n' "$sdk" "$target" "$tool"
    "$tool" env -json GOVERSION GOROOT GOOS GOARCH CGO_ENABLED
    "$tool" build -buildmode=c-archive -trimpath -tags=trogonios,trogon_build_release \
        -ldflags="-trogonios=$sdk -trogoniosmin=$min_ios '-extar=$ar'" \
        -o "$work/libtrogon.a" "$pkg"
)

# 2. The executable: main.m and the archive, with the frameworks the Go
#    runtime and the backend use (UIKit, Metal and QuartzCore are opened at
#    run time; linking them keeps the loader honest).
rm -rf "$out"
mkdir -p "$out"
"$cc" -isysroot "$sysroot" -target "$target" -fobjc-arc -O2 \
    -o "$out/$name" "$here/native/main.m" "$work/libtrogon.a" \
    -framework UIKit -framework Foundation -framework QuartzCore -framework Metal \
    -framework CoreFoundation -framework Security -lresolv

# 3. Info.plist with the build settings filled in, and the assets.
sed -e "s/\$(EXECUTABLE_NAME)/$name/" -e "s/\$(PRODUCT_NAME)/$name/" \
    -e "s/\$(PRODUCT_BUNDLE_IDENTIFIER)/$app_id/" \
    -e "s/\$(PLATFORM_NAME)/$platform/" \
    -e "s/\$(IPHONEOS_DEPLOYMENT_TARGET)/$min_ios/" \
    "$here/native/Info.plist" > "$out/Info.plist"
plutil -convert binary1 "$out/Info.plist"
assets=${ASSETS:-}
if [ -z "$assets" ] && [ -d "$pkg/assets" ]; then
    assets=$pkg/assets
fi
if [ -n "$assets" ]; then
    cp -R "$assets" "$out/assets"
fi

# 4. Sign. A device needs a real identity and a provisioning profile.
if [ -n "${PROFILE:-}" ]; then
    cp "$PROFILE" "$out/embedded.mobileprovision"
    security cms -D -i "$PROFILE" > "$work/profile.plist"
    plutil -extract Entitlements xml1 -o "$work/entitlements.plist" "$work/profile.plist"
    codesign --force --sign "$identity" --entitlements "$work/entitlements.plist" "$out"
else
    codesign --force --sign "$identity" "$out"
fi
echo "built $out"
