package gogpu

import (
	"testing"

	"github.com/gogpu/gputypes"
	wgpu "github.com/trogonengine/gpu"
	"github.com/trogonengine/platform/gpu/types"
)

func TestHDRSurfaceFormats(t *testing.T) {
	standard := gputypes.TextureFormatBGRA8Unorm
	linear := gputypes.TextureFormatRGBA16Float
	packed := gputypes.TextureFormatRGB10A2Unorm
	none := gputypes.TextureFormatUndefined
	scRGB := Config{GraphicsAPI: types.GraphicsAPIVulkan, ScRGB: true}
	hdr10 := Config{GraphicsAPI: types.GraphicsAPIVulkan, HDR10: true}
	caps := func(formats ...gputypes.TextureFormat) *wgpu.SurfaceCapabilities {
		return &wgpu.SurfaceCapabilities{Formats: formats}
	}
	both := caps(standard, linear, packed)
	for _, tc := range []struct {
		name string
		cfg  Config
		caps *wgpu.SurfaceCapabilities
		want gputypes.TextureFormat
	}{
		{"unavailable", scRGB, nil, none},
		{"empty", scRGB, caps(), none},
		{"standard only", scRGB, caps(standard), none},
		{"linear different backend", Config{GraphicsAPI: types.GraphicsAPIGLES, ScRGB: true}, both, none},
		{"linear only", scRGB, caps(standard, linear), linear},
		{"packed only", hdr10, caps(packed), packed},
		{"unavailable HDR10", hdr10, nil, none},
		{"wrong transfer for HDR10", hdr10, caps(standard, linear), none},
		{"wrong transfer for scRGB", scRGB, caps(standard, packed), none},
		{"select linear", scRGB, both, linear},
		{"select packed", hdr10, both, packed},
		{"packed different backend", Config{GraphicsAPI: types.GraphicsAPIDX12, HDR10: true}, both, none},
		{"conflict", Config{GraphicsAPI: types.GraphicsAPIVulkan, ScRGB: true, HDR10: true}, both, none},
		{"unspecified", Config{GraphicsAPI: types.GraphicsAPIVulkan}, both, none},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := hdrSurfaceFormat(&tc.cfg, tc.caps)
			if got != tc.want || (err != nil) != (tc.want == none) {
				t.Fatalf("surface format %v, err %v, want %v", got, err, tc.want)
			}
			if err == nil {
				app := &App{renderer: newTestRendererFull(800, 600, got, "vulkan")}
				if format := app.GPUContextProvider().SurfaceFormat(); format != got {
					t.Fatalf("GPU context reports %v for selected %v surface", format, got)
				}
			}
		})
	}
}
