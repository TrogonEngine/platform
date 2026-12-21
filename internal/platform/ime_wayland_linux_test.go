//go:build linux && !android

package platform

import (
	"testing"

	"github.com/gogpu/gpucontext"
)

func TestWaylandWindowIMEController(t *testing.T) {
	// Without text-input-v3 every call is a no-op.
	bare := &waylandPlatformWindow{platform: &waylandPlatform{}}
	bare.SetIMEEnabled(true)
	bare.SetIMECursorArea(gpucontext.IMECursorArea{})
	bare.SetIMEContentType(gpucontext.ContentPurposeName, 0)
	bare.SetIMESurroundingText(gpucontext.IMESurroundingText{})
	bare.CancelIME()
	if bare.IMECapabilities() != 0 {
		t.Fatal("capabilities without text input")
	}

	h := newTextInputHarness(t)
	w := &waylandPlatformWindow{platform: &waylandPlatform{textInput: h.ti}}
	w.SetIMEEnabled(true)
	w.SetIMECursorArea(gpucontext.IMECursorArea{X: 1, Y: 2, Width: 3, Height: 4})
	w.SetIMEContentType(gpucontext.ContentPurposeName, 0)
	w.SetIMESurroundingText(gpucontext.IMESurroundingText{Text: "a", Cursor: 1, Anchor: 1})
	h.ti.TextInputEnter(testSurface)
	h.ti.syncIfDirty()
	h.expect("window requests", h.conn.take(), []string{"enable", "content 0x0 7", "rect 1 2 3 4", `surrounding "a" 1 1`, "cause 1", "commit"})
	h.done("x", 1, 1, "", 0, 0)
	w.CancelIME()
	h.ti.syncIfDirty()
	h.expect("window cancel", h.takeEvents(), []string{"IMECompositionStart", `IMECompositionUpdate "x" 1-1 sel 0-0`, "IMECanceled"})
	if w.IMECapabilities() != h.ti.IMECapabilities() {
		t.Fatal("window capabilities")
	}
}
