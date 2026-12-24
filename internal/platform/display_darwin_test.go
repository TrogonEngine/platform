//go:build darwin && !ios

package platform

import (
	"testing"

	"github.com/trogonengine/platform/internal/platform/darwin"
)

func TestScreenMonitor(t *testing.T) {
	primary := darwin.Screen{
		Name: "Built-in", Primary: true, Scale: 2, RefreshRate: 120,
		Frame: darwin.NSRect{Size: darwin.NSSize{Width: 1512, Height: 982}},
	}
	// An external display to the right, its top 200 points above the
	// primary's: Cocoa puts its origin at the primary's bottom-left.
	external := darwin.Screen{
		Name: "DELL", Scale: 1, RefreshRate: 60,
		Frame: darwin.NSRect{Origin: darwin.NSPoint{X: 1512, Y: -98}, Size: darwin.NSSize{Width: 1920, Height: 1280}},
	}
	if got, want := screenMonitor(primary, 982), (Monitor{Name: "Built-in", Width: 3024, Height: 1964, RefreshRate: 120, Primary: true}); got != want {
		t.Errorf("primary = %+v, want %+v", got, want)
	}
	if got, want := screenMonitor(external, 982), (Monitor{Name: "DELL", X: 1512, Y: -200, Width: 1920, Height: 1280, RefreshRate: 60}); got != want {
		t.Errorf("external = %+v, want %+v", got, want)
	}
}
