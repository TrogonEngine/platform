package gogpu

import wgpu "github.com/trogonengine/gpu"

// newSurfaceFromHandles creates the wgpu surface of the iOS window's
// CAMetalLayer. It names the target kind explicitly: the gpu module's
// legacy mapping (Instance.CreateSurface) knows "darwin" and not "ios".
func newSurfaceFromHandles(instance *wgpu.Instance, _, windowHandle uintptr) (*wgpu.Surface, error) {
	return instance.CreateSurfaceUnsafe(wgpu.SurfaceTargetFromMetalLayer(windowHandle))
}
