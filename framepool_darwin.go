//go:build darwin

package gogpu

import "github.com/trogonengine/platform/internal/platform/darwin"

func runInFramePool(fn func()) {
	darwin.RunInFramePool(fn)
}
