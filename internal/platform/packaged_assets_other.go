//go:build !android && !ios

package platform

import "io/fs"

// PackagedAssets returns the files packaged with the application: the APK's
// assets/ directory on Android, the app bundle's on iOS. Elsewhere there
// are none and it returns nil.
func PackagedAssets() fs.FS { return nil }
