package android

import "math"

// ScaleFromDensity returns the scale factor of a screen density in dots per
// inch: Android's baseline, 160 dpi (mdpi), is 1. The configuration's
// "default", "any" and "none" values give 1, as for an mdpi screen.
func ScaleFromDensity(dpi int32) float64 {
	if dpi <= DensityDefault || dpi == DensityAny || dpi == DensityNone {
		return 1
	}
	return float64(dpi) / DensityMedium
}

// LogicalSize converts a physical size in pixels to logical DIP at scale,
// rounding to the nearest whole DIP. A non-positive scale counts as 1.
func LogicalSize(physW, physH int, scale float64) (w, h int) {
	if scale <= 0 {
		scale = 1
	}
	return int(math.Round(float64(physW) / scale)), int(math.Round(float64(physH) / scale))
}

// OrientationFromSize returns the orientation of a window of that size:
// OrientationPort, OrientationLand, OrientationSquare, or OrientationAny
// for an empty one.
func OrientationFromSize(w, h int) int32 {
	switch {
	case w <= 0 || h <= 0:
		return OrientationAny
	case w > h:
		return OrientationLand
	case h > w:
		return OrientationPort
	}
	return OrientationSquare
}

// Rect is an ARect: edges in physical pixels, right and bottom exclusive.
type Rect struct {
	Left, Top, Right, Bottom int32
}

// Insets is the space, in logical DIP, that system bars, cutouts and the
// soft keyboard take from each edge of the window.
type Insets struct {
	Left, Top, Right, Bottom float64
}

// InsetsFromContent returns the insets of a content rectangle inside a
// window of physW×physH pixels, in logical DIP at scale. An empty content
// rectangle (not reported yet) gives no insets.
func InsetsFromContent(content Rect, physW, physH int, scale float64) Insets {
	if content.Right <= content.Left || content.Bottom <= content.Top || physW <= 0 || physH <= 0 {
		return Insets{}
	}
	if scale <= 0 {
		scale = 1
	}
	clamp := func(v int32) float64 { return math.Max(float64(v), 0) / scale }
	return Insets{
		Left:   clamp(content.Left),
		Top:    clamp(content.Top),
		Right:  clamp(int32(physW) - content.Right),  //nolint:gosec // window sizes fit in int32
		Bottom: clamp(int32(physH) - content.Bottom), //nolint:gosec // window sizes fit in int32
	}
}
