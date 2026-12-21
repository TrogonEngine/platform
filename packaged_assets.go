package gogpu

import (
	"io/fs"

	"github.com/trogonengine/platform/internal/platform"
)

// PackagedAssets returns the files packaged with the application, read-only.
// On Android it is the APK's assets/ directory, through AAssetManager: paths
// are relative to assets/, and since AAssetManager lists files only,
// ReadDir shows no subdirectories (a file's full path still opens). On iOS
// it is the assets/ directory of the app bundle, so the same paths open. On
// other platforms it returns nil: desktop apps read their files from disk.
//
// It is available once the platform runs the app's main, before Run.
func PackagedAssets() fs.FS { return platform.PackagedAssets() }
