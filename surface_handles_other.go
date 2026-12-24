//go:build !ios

package gogpu

import wgpu "github.com/trogonengine/gpu"

// newSurfaceFromHandles creates the wgpu surface of a platform window's
// handles (PlatformWindow.GetHandle) with the gpu module's legacy
// per-OS rules.
func newSurfaceFromHandles(instance *wgpu.Instance, displayHandle, windowHandle uintptr) (*wgpu.Surface, error) {
	return instance.CreateSurface(displayHandle, windowHandle)
}
