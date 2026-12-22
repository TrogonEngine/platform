package gogpu

import (
	"testing"

	"github.com/gogpu/gputypes"
	wgpu "github.com/trogonengine/gpu"
	"github.com/trogonengine/platform/gpu/types"
)

func TestSupportsScRGB(t *testing.T) {
	standard := gputypes.TextureFormatBGRA8Unorm
	float := gputypes.TextureFormatRGBA16Float
	caps := func(formats ...gputypes.TextureFormat) *wgpu.SurfaceCapabilities {
		return &wgpu.SurfaceCapabilities{Formats: formats}
	}
	for _, tc := range []struct {
		name string
		api  types.GraphicsAPI
		caps *wgpu.SurfaceCapabilities
		want bool
	}{
		{"unavailable", types.GraphicsAPIVulkan, nil, false},
		{"empty", types.GraphicsAPIVulkan, caps(), false},
		{"standard only", types.GraphicsAPIVulkan, caps(standard), false},
		{"different backend", types.GraphicsAPIGLES, caps(float), false},
		{"float available", types.GraphicsAPIVulkan, caps(standard, float), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := supportsScRGB(tc.api, tc.caps); got != tc.want {
				t.Fatalf("supportsScRGB() = %t, want %t", got, tc.want)
			}
		})
	}
}
