package android

import "testing"

func TestScaleFromDensity(t *testing.T) {
	tests := []struct {
		dpi  int32
		want float64
	}{
		{DensityDefault, 1},
		{DensityAny, 1},
		{DensityNone, 1},
		{-5, 1},
		{120, 0.75},    // ldpi
		{160, 1},       // mdpi
		{213, 1.33125}, // tvdpi
		{240, 1.5},     // hdpi
		{320, 2},       // xhdpi
		{420, 2.625},   // common phone
		{440, 2.75},
		{480, 3}, // xxhdpi
		{640, 4}, // xxxhdpi
	}
	for _, tt := range tests {
		if got := ScaleFromDensity(tt.dpi); got != tt.want {
			t.Errorf("ScaleFromDensity(%d) = %v, want %v", tt.dpi, got, tt.want)
		}
	}
}

func TestLogicalSize(t *testing.T) {
	tests := []struct {
		pw, ph int
		scale  float64
		w, h   int
	}{
		{1080, 2400, 2.625, 411, 914}, // 411.43, 914.29
		{1440, 3120, 3.5, 411, 891},   // 411.43, 891.43
		{1080, 2340, 2.75, 393, 851},  // 392.73, 850.91
		{800, 1280, 1, 800, 1280},
		{1001, 0, 2, 501, 0}, // 500.5 rounds away from zero
		{640, 480, 0, 640, 480},
		{640, 480, -2, 640, 480},
	}
	for _, tt := range tests {
		if w, h := LogicalSize(tt.pw, tt.ph, tt.scale); w != tt.w || h != tt.h {
			t.Errorf("LogicalSize(%d, %d, %v) = %d×%d, want %d×%d", tt.pw, tt.ph, tt.scale, w, h, tt.w, tt.h)
		}
	}
}

func TestOrientationFromSize(t *testing.T) {
	tests := []struct {
		w, h int
		want int32
	}{
		{1080, 2400, OrientationPort},
		{2400, 1080, OrientationLand},
		{1000, 1000, OrientationSquare},
		{0, 1000, OrientationAny},
	}
	for _, tt := range tests {
		if got := OrientationFromSize(tt.w, tt.h); got != tt.want {
			t.Errorf("OrientationFromSize(%d, %d) = %d, want %d", tt.w, tt.h, got, tt.want)
		}
	}
}

func TestInsetsFromContent(t *testing.T) {
	// Portrait phone, 2.75 scale: 66 px status bar, 132 px navigation bar.
	got := InsetsFromContent(Rect{Left: 0, Top: 66, Right: 1080, Bottom: 2340 - 132}, 1080, 2340, 2.75)
	want := Insets{Top: 24, Bottom: 48}
	if got != want {
		t.Errorf("portrait insets = %+v, want %+v", got, want)
	}
	// Landscape with a cutout on the left.
	got = InsetsFromContent(Rect{Left: 110, Top: 0, Right: 2340, Bottom: 1080}, 2340, 1080, 2.75)
	if got != (Insets{Left: 40}) {
		t.Errorf("landscape insets = %+v", got)
	}
	if got := InsetsFromContent(Rect{}, 1080, 2340, 2.75); got != (Insets{}) {
		t.Errorf("unreported content = %+v, want none", got)
	}
	// A content rectangle past the window clamps to zero.
	if got := InsetsFromContent(Rect{Left: -10, Top: 0, Right: 200, Bottom: 100}, 100, 100, 0); got != (Insets{}) {
		t.Errorf("oversized content = %+v, want none", got)
	}
}
