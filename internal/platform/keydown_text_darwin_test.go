//go:build darwin && !ios

package platform

import (
	"testing"

	"github.com/gogpu/gpucontext"
)

func TestKeyDownInsertsText(t *testing.T) {
	cases := []struct {
		mods gpucontext.Modifiers
		want bool
	}{
		{0, true},
		{gpucontext.ModShift, true},
		{gpucontext.ModAlt, true}, // Option composes characters (é, ø)
		{gpucontext.ModSuper, false},
		{gpucontext.ModSuper | gpucontext.ModShift, false},
	}
	for _, c := range cases {
		if got := keyDownInsertsText(c.mods); got != c.want {
			t.Errorf("keyDownInsertsText(%v) = %v, want %v", c.mods, got, c.want)
		}
	}
}
