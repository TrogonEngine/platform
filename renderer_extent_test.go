package gogpu

import (
	"errors"
	"testing"

	wgpu "github.com/trogonengine/gpu"
)

type testExtentSurface struct {
	width, height uint32
	err           error
}

func (s testExtentSurface) Configure(*wgpu.Device, *wgpu.SurfaceConfiguration) error { return s.err }
func (s testExtentSurface) ActualExtent() (uint32, uint32)                           { return s.width, s.height }

func TestRenderTargetConfiguredExtent(t *testing.T) {
	ws := new(RenderTarget)
	cfg := &wgpu.SurfaceConfiguration{Width: 240, Height: 156}
	for _, size := range [][2]uint32{{160, 128}, {320, 240}, {0, 0}, {240, 0}, {160, 128}} {
		surface := testExtentSurface{width: size[0], height: size[1]}
		if err := ws.configureExtent(surface, nil, cfg); err != nil {
			t.Fatal(err)
		}
		if size[0] == 0 || size[1] == 0 {
			size = [2]uint32{240, 156}
		}
		if ws.width != size[0] || ws.height != size[1] {
			t.Fatalf("got %dx%d, expected %v", ws.width, ws.height, size)
		}
	}
	if err := ws.configureExtent(testExtentSurface{err: wgpu.ErrSurfaceZeroArea}, nil, cfg); !errors.Is(err, wgpu.ErrSurfaceZeroArea) || ws.width != 160 || ws.height != 128 {
		t.Fatal("failed configuration changed previous extent", err, ws.width, ws.height)
	}
}

func TestPrepareFrameResizeFailure(t *testing.T) {
	fake := newFakeSwapchain(t, nil)
	ws := configuredTestTarget()
	configureRenderTargetFn = func(ws *RenderTarget, _ *wgpu.Device, _ *wgpu.Adapter) error {
		fake.configures++
		if ws.width != 160 || ws.height != 128 {
			t.Fatal("wrong request", ws.width, ws.height)
		}
		return wgpu.ErrSurfaceZeroArea
	}
	if ws.beginFrame(&mockWindow{width: 160, height: 128, scaleFactor: 1}, nil, nil) || fake.acquires != 0 || fake.configures != 1 || ws.state != SurfaceReady || ws.width != 800 || ws.height != 600 {
		t.Fatalf("failed resize left state %v size %dx%d, acquires %d, configures %d", ws.state, ws.width, ws.height, fake.acquires, fake.configures)
	}
}
