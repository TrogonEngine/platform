package gogpu

import (
	"testing"

	"github.com/trogonengine/platform/internal/platform"
)

// TestAppID: the application ID is set on the config and an empty one
// falls back to the default the platform layers have always used.
func TestAppID(t *testing.T) {
	if got := DefaultConfig().AppID; got != "" {
		t.Fatalf("default AppID %q", got)
	}
	if got := DefaultConfig().WithAppID("io.github.example.Game").AppID; got != "io.github.example.Game" {
		t.Fatalf("WithAppID: %q", got)
	}
	if got := platform.AppIDOrDefault(""); got != "gogpu" {
		t.Fatalf("AppIDOrDefault empty: %q", got)
	}
	if got := platform.AppIDOrDefault("io.github.example.Game"); got != "io.github.example.Game" {
		t.Fatalf("AppIDOrDefault: %q", got)
	}
}
