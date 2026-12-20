//go:build linux && !android

package platform

import "github.com/gogpu/gpucontext"

// The Wayland window implements gpucontext.IMEController through
// text-input-v3 (U7b). Without zwp_text_input_manager_v3 every method is a
// no-op and IMECapabilities reports none.

func (w *waylandPlatformWindow) textInput() *textInputV3 { return w.platform.textInput }

func (w *waylandPlatformWindow) SetIMEEnabled(enabled bool) {
	if t := w.textInput(); t != nil {
		t.SetIMEEnabled(enabled)
	}
}

func (w *waylandPlatformWindow) SetIMECursorArea(area gpucontext.IMECursorArea) {
	if t := w.textInput(); t != nil {
		t.SetIMECursorArea(area)
	}
}

func (w *waylandPlatformWindow) SetIMEContentType(purpose gpucontext.ContentPurpose, hints gpucontext.ContentHint) {
	if t := w.textInput(); t != nil {
		t.SetIMEContentType(purpose, hints)
	}
}

func (w *waylandPlatformWindow) SetIMESurroundingText(text gpucontext.IMESurroundingText) {
	if t := w.textInput(); t != nil {
		t.SetIMESurroundingText(text)
	}
}

func (w *waylandPlatformWindow) CancelIME() {
	if t := w.textInput(); t != nil {
		t.CancelIME()
	}
}

func (w *waylandPlatformWindow) IMECapabilities() gpucontext.IMECapabilities {
	if t := w.textInput(); t != nil {
		return t.IMECapabilities()
	}
	return 0
}

var _ gpucontext.IMEController = (*waylandPlatformWindow)(nil)
