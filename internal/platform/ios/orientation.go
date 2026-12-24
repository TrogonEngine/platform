package ios

import (
	"fmt"
	"math"
)

// Orientation is UIInterfaceOrientation.
type Orientation int64

// The UIInterfaceOrientation values. LandscapeLeft and LandscapeRight are
// named after the side of the home button, so they are the device's
// LandscapeRight and LandscapeLeft.
const (
	OrientationUnknown            Orientation = 0
	OrientationPortrait           Orientation = 1
	OrientationPortraitUpsideDown Orientation = 2
	OrientationLandscapeLeft      Orientation = 4
	OrientationLandscapeRight     Orientation = 3
)

func (o Orientation) String() string {
	switch o {
	case OrientationUnknown:
		return "Unknown"
	case OrientationPortrait:
		return "Portrait"
	case OrientationPortraitUpsideDown:
		return "PortraitUpsideDown"
	case OrientationLandscapeLeft:
		return "LandscapeLeft"
	case OrientationLandscapeRight:
		return "LandscapeRight"
	}
	return fmt.Sprintf("Orientation(%d)", int64(o))
}

// IsLandscape reports whether the interface is wider than tall in o.
func (o Orientation) IsLandscape() bool {
	return o == OrientationLandscapeLeft || o == OrientationLandscapeRight
}

// OrientationFromSize returns the orientation class of a view of that size:
// OrientationLandscapeRight when it is wider than tall, OrientationPortrait
// when taller or square, OrientationUnknown when it is empty. UIKit's
// bounds already follow the interface orientation, so this is all a full
// screen view needs; which landscape it is does not change the size.
func OrientationFromSize(w, h float64) Orientation {
	switch {
	case w <= 0 || h <= 0:
		return OrientationUnknown
	case w > h:
		return OrientationLandscapeRight
	}
	return OrientationPortrait
}

// UIInterfaceOrientationMask values.
const (
	MaskPortrait           uint64 = 1 << OrientationPortrait
	MaskPortraitUpsideDown uint64 = 1 << OrientationPortraitUpsideDown
	MaskLandscapeLeft      uint64 = 1 << OrientationLandscapeLeft
	MaskLandscapeRight     uint64 = 1 << OrientationLandscapeRight
	MaskLandscape                 = MaskLandscapeLeft | MaskLandscapeRight
	MaskAll                       = MaskPortrait | MaskPortraitUpsideDown | MaskLandscape
	MaskAllButUpsideDown          = MaskPortrait | MaskLandscape
)

// UIUserInterfaceIdiom values.
const (
	IdiomPhone int64 = 0
	IdiomPad   int64 = 1
)

// SupportedOrientations returns the orientations the view controller
// allows: every one on an iPad, all but upside down elsewhere (Apple's
// default; the phone's upside-down portrait has no home indicator room).
func SupportedOrientations(idiom int64) uint64 {
	if idiom == IdiomPad {
		return MaskAll
	}
	return MaskAllButUpsideDown
}

// Geometry is the view's size in points and its contentScaleFactor.
type Geometry struct {
	W, H  float64
	Scale float64
}

// LogicalSize returns the size in whole points (logical DIP), rounded.
func (g Geometry) LogicalSize() (w, h int) {
	return int(math.Round(max(g.W, 0))), int(math.Round(max(g.H, 0)))
}

// PhysicalSize returns the size in pixels: points times the scale,
// rounded. A non-positive scale counts as 1. This is the CAMetalLayer's
// drawable size.
func (g Geometry) PhysicalSize() (w, h int) {
	scale := g.Scale
	if scale <= 0 {
		scale = 1
	}
	return int(math.Round(max(g.W, 0) * scale)), int(math.Round(max(g.H, 0) * scale))
}

// Orientation returns the orientation class of the geometry.
func (g Geometry) Orientation() Orientation { return OrientationFromSize(g.W, g.H) }

// GeometryChange tells what differs between two geometries.
type GeometryChange struct {
	Resized     bool // the logical or the physical size differs
	Rescaled    bool // the scale differs
	Reoriented  bool // portrait became landscape, or the other way round
	Orientation Orientation
}

// Compare returns what changed from old to g.
func (g Geometry) Compare(old Geometry) GeometryChange {
	ow, oh := old.LogicalSize()
	nw, nh := g.LogicalSize()
	opw, oph := old.PhysicalSize()
	npw, nph := g.PhysicalSize()
	return GeometryChange{
		Resized:     ow != nw || oh != nh || opw != npw || oph != nph,
		Rescaled:    old.Scale != g.Scale,
		Reoriented:  old.Orientation() != g.Orientation() && old.Orientation() != OrientationUnknown,
		Orientation: g.Orientation(),
	}
}
