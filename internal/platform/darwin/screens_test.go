//go:build darwin

package darwin

import "testing"

func TestUniqueScreenNames(t *testing.T) {
	screens := []Screen{
		{DisplayID: 1, Name: "Built-in Retina Display"},
		{DisplayID: 5, Name: "DELL U2720Q"},
		{DisplayID: 7, Name: "DELL U2720Q"},
		{DisplayID: 9},
	}
	uniqueScreenNames(screens)
	want := []string{"Built-in Retina Display", "DELL U2720Q (5)", "DELL U2720Q (7)", "Display 9"}
	for i, s := range screens {
		if s.Name != want[i] {
			t.Errorf("screen %d named %q, want %q", i, s.Name, want[i])
		}
	}
}

func TestCenteredOrigin(t *testing.T) {
	area := NSRect{Origin: NSPoint{X: 1440, Y: -200}, Size: NSSize{Width: 1920, Height: 1055}}
	if got := centeredOrigin(NSSize{Width: 800, Height: 600}, area); got != (NSPoint{X: 1440 + 560, Y: -200 + 227.5}) {
		t.Errorf("centered origin = %+v", got)
	}
	// A frame larger than the area keeps to the area's origin.
	if got := centeredOrigin(NSSize{Width: 4000, Height: 3000}, area); got != area.Origin {
		t.Errorf("origin of an oversized frame = %+v, want %+v", got, area.Origin)
	}
}
