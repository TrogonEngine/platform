package gogpu

import (
	"testing"

	"github.com/gogpu/gputypes"
	wgpu "github.com/trogonengine/gpu"
)

func TestPreferredCanvasFormat(t *testing.T) {
	if DefaultConfig().PreferCanvasFormat {
		t.Fatal("BGRA-only consumers must opt in to a format change")
	}
	bgra, rgba := gputypes.TextureFormatBGRA8Unorm, gputypes.TextureFormatRGBA8Unorm
	for _, tc := range []struct {
		name string
		caps *wgpu.SurfaceCapabilities
		want gputypes.TextureFormat
	}{
		{"missing", nil, bgra},
		{"empty", &wgpu.SurfaceCapabilities{}, bgra},
		{"unsupported", &wgpu.SurfaceCapabilities{Formats: []gputypes.TextureFormat{gputypes.TextureFormatRGBA16Float, rgba}}, bgra},
		{"bgra", &wgpu.SurfaceCapabilities{Formats: []gputypes.TextureFormat{bgra, rgba}}, bgra},
		{"rgba", &wgpu.SurfaceCapabilities{Formats: []gputypes.TextureFormat{rgba, bgra}}, rgba},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Renderer{surfaceFormat: bgra, primary: &RenderTarget{format: bgra}}
			r.selectCanvasFormat(tc.caps)
			if r.surfaceFormat != tc.want || r.primary.format != tc.want {
				t.Fatalf("renderer %v, surface %v, want %v", r.surfaceFormat, r.primary.format, tc.want)
			}
		})
	}
}
