#!/bin/sh
# Run from the platform module. The fork checks native entry points in trogon/verify-mobile.
set -eu
export CGO_ENABLED=0
go test . ./internal/gamepad ./internal/platform ./internal/platform/android ./internal/platform/ios \
    -run 'Android|IOS|Touch|GamepadNativeProvider|SuspendResume|SurfaceCreated|SurfaceDestroyed'
GOOS=android GOARCH=arm64 go build ./...
# iOS commands require external linking, so check the library packages.
GOOS=ios GOARCH=arm64 go build . ./internal/... ./input ./gpu/... ./sound
