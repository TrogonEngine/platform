//go:build darwin && !ios

package platform

import (
	"testing"

	"github.com/gogpu/gpucontext"
)

func TestMacKeyCodeToKeyExtendedKeys(t *testing.T) {
	cases := map[uint16]gpucontext.Key{
		0x69: gpucontext.KeyF13,
		0x6B: gpucontext.KeyF14,
		0x71: gpucontext.KeyF15,
		0x6A: gpucontext.KeyF16,
		0x40: gpucontext.KeyF17,
		0x4F: gpucontext.KeyF18,
		0x50: gpucontext.KeyF19,
		0x5A: gpucontext.KeyF20,
		0x51: gpucontext.KeyNumpadEqual,
		0x0A: gpucontext.KeyIntlBackslash,
	}
	for code, want := range cases {
		if got := macKeyCodeToKey(code); got != want {
			t.Errorf("macKeyCodeToKey(%#x) = %v, want %v", code, got, want)
		}
	}
}
