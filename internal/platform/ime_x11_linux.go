//go:build linux && !android

package platform

import (
	"github.com/gogpu/gpucontext"
	"github.com/trogonengine/platform/internal/platform/x11"
)

// The X11 window implements gpucontext.IMEController through XIM, the X
// Input Method protocol (x11/xim.go): ibus, fcitx and the other frameworks
// serve it. Nothing connects to the input method until the app first enables
// the IME. Without an XIM server the calls change nothing and composition
// never starts; keys keep typing through the keyboard layout and Compose.
//
// XIM has no content type and no surrounding text, so only the cursor area
// reaches the input method: it places the candidate window there.

func (w *x11PlatformWindow) ximController() *x11.XIMController {
	return w.inner().XIM(w.platform.WakeUp)
}

func (w *x11PlatformWindow) SetIMEEnabled(enabled bool) {
	if x := w.ximController(); x != nil {
		x.SetIMEEnabled(enabled)
	}
}

func (w *x11PlatformWindow) SetIMECursorArea(area gpucontext.IMECursorArea) {
	if x := w.ximController(); x != nil {
		x.SetIMECursorArea(area)
	}
}

// SetIMEContentType does nothing: XIM has no content type.
func (w *x11PlatformWindow) SetIMEContentType(gpucontext.ContentPurpose, gpucontext.ContentHint) {}

// SetIMESurroundingText does nothing: XIM servers do not take surrounding
// text.
func (w *x11PlatformWindow) SetIMESurroundingText(gpucontext.IMESurroundingText) {}

func (w *x11PlatformWindow) CancelIME() {
	if x := w.ximController(); x != nil {
		x.CancelIME()
	}
}

func (w *x11PlatformWindow) IMECapabilities() gpucontext.IMECapabilities {
	return gpucontext.IMECapabilityCursorArea
}

var _ gpucontext.IMEController = (*x11PlatformWindow)(nil)

// translateX11IMEEvent converts the XIM client's IME lifecycle events.
func translateX11IMEEvent(event x11.PlatformEvent, windowID WindowID) Event {
	var kind EventType
	switch event.Type {
	case x11.EventTypeIMECompositionStart:
		kind = EventIMECompositionStart
	case x11.EventTypeIMECompositionUpdate:
		kind = EventIMECompositionUpdate
	case x11.EventTypeIMECompositionEnd:
		kind = EventIMECompositionEnd
	case x11.EventTypeIMECanceled:
		kind = EventIMECanceled
	default:
		return Event{Type: EventNone}
	}
	e := Event{Type: kind, WindowID: windowID}
	if event.IME != nil {
		e.Payload = &EventPayload{IME: &IMEEvent{State: event.IME.State, Committed: event.IME.Committed}}
	}
	return e
}
