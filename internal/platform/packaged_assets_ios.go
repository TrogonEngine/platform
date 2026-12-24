package platform

import (
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

var bundleAssets = sync.OnceValue(func() fs.FS {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	return os.DirFS(filepath.Join(filepath.Dir(exe), "assets"))
})

// PackagedAssets returns the assets/ directory of the app bundle (the
// directory that holds the executable), as Android's APK has one: the same
// relative paths open on both.
func PackagedAssets() fs.FS { return bundleAssets() }
