package ios

import "testing"

func TestOrientationFromSize(t *testing.T) {
	for _, c := range []struct {
		w, h float64
		want Orientation
	}{
		{393, 852, OrientationPortrait},
		{852, 393, OrientationLandscapeRight},
		{500, 500, OrientationPortrait},
		{0, 852, OrientationUnknown},
	} {
		if got := OrientationFromSize(c.w, c.h); got != c.want {
			t.Errorf("OrientationFromSize(%v, %v) = %v, want %v", c.w, c.h, got, c.want)
		}
	}
	if !OrientationLandscapeLeft.IsLandscape() || OrientationPortraitUpsideDown.IsLandscape() {
		t.Error("IsLandscape")
	}
}

func TestGeometrySizes(t *testing.T) {
	g := Geometry{W: 393, H: 852, Scale: 3}
	if w, h := g.LogicalSize(); w != 393 || h != 852 {
		t.Errorf("logical %dx%d", w, h)
	}
	if w, h := g.PhysicalSize(); w != 1179 || h != 2556 {
		t.Errorf("physical %dx%d, want 1179x2556", w, h)
	}
	// iPad mini: fractional points round to whole pixels.
	g = Geometry{W: 744, H: 1133, Scale: 2}
	if w, h := g.PhysicalSize(); w != 1488 || h != 2266 {
		t.Errorf("physical %dx%d", w, h)
	}
	g = Geometry{W: 414, H: 896, Scale: 0}
	if w, h := g.PhysicalSize(); w != 414 || h != 896 {
		t.Errorf("zero scale counts as 1: %dx%d", w, h)
	}
	g = Geometry{W: 320.4, H: -5, Scale: 2}
	if w, h := g.LogicalSize(); w != 320 || h != 0 {
		t.Errorf("logical %dx%d", w, h)
	}
}

func TestGeometryRotation(t *testing.T) {
	portrait := Geometry{W: 393, H: 852, Scale: 3}
	landscape := Geometry{W: 852, H: 393, Scale: 3}
	ch := landscape.Compare(portrait)
	if !ch.Resized || ch.Rescaled || !ch.Reoriented || ch.Orientation != OrientationLandscapeRight {
		t.Errorf("rotation: %+v", ch)
	}
	if w, h := landscape.PhysicalSize(); w != 2556 || h != 1179 {
		t.Errorf("landscape physical %dx%d", w, h)
	}
	unchanged := Geometry{W: 393, H: 852, Scale: 3}
	if ch := unchanged.Compare(portrait); ch.Resized || ch.Rescaled || ch.Reoriented {
		t.Errorf("no change: %+v", ch)
	}
	// The first layout (from nothing) is a resize, not a rotation.
	if ch := portrait.Compare(Geometry{}); !ch.Resized || ch.Reoriented || !ch.Rescaled {
		t.Errorf("first layout: %+v", ch)
	}
	// A move to a screen of another scale (an external display).
	if ch := (Geometry{W: 393, H: 852, Scale: 2}).Compare(portrait); !ch.Resized || !ch.Rescaled || ch.Reoriented {
		t.Errorf("rescale: %+v", ch)
	}
}

func TestSupportedOrientations(t *testing.T) {
	if SupportedOrientations(IdiomPad) != MaskAll || MaskAll != 30 {
		t.Errorf("pad mask %d", SupportedOrientations(IdiomPad))
	}
	if SupportedOrientations(IdiomPhone) != MaskAllButUpsideDown || MaskAllButUpsideDown != 26 {
		t.Errorf("phone mask %d", SupportedOrientations(IdiomPhone))
	}
}
