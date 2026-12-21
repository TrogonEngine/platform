//go:build linux && !android

package platform

import (
	"testing"

	"github.com/gogpu/gpucontext"
	"github.com/trogonengine/platform/internal/platform/x11"
)

func TestTranslateX11IMEEvent(t *testing.T) {
	state := gpucontext.IMEState{Composing: true, CompositionText: "か", Cursor: gpucontext.IMETextRange{Start: 3, End: 3}}
	for _, c := range []struct {
		in        x11.PlatformEvent
		want      EventType
		state     gpucontext.IMEState
		committed string
	}{
		{x11.PlatformEvent{Type: x11.EventTypeIMECompositionStart}, EventIMECompositionStart, gpucontext.IMEState{}, ""},
		{x11.PlatformEvent{Type: x11.EventTypeIMECompositionUpdate, IME: &x11.IMEPayload{State: state}}, EventIMECompositionUpdate, state, ""},
		{x11.PlatformEvent{Type: x11.EventTypeIMECompositionEnd, IME: &x11.IMEPayload{Committed: "か"}}, EventIMECompositionEnd, gpucontext.IMEState{}, "か"},
		{x11.PlatformEvent{Type: x11.EventTypeIMECanceled}, EventIMECanceled, gpucontext.IMEState{}, ""},
	} {
		got := translateX11Event(c.in, nil, 7)
		if got.Type != c.want || got.WindowID != 7 {
			t.Errorf("%d: got type %d window %d, want %d", c.in.Type, got.Type, got.WindowID, c.want)
			continue
		}
		var gotState gpucontext.IMEState
		var gotCommitted string
		if got.Payload != nil && got.Payload.IME != nil {
			gotState, gotCommitted = got.Payload.IME.State, got.Payload.IME.Committed
		}
		if gotState != c.state || gotCommitted != c.committed {
			t.Errorf("%d: state %+v committed %q", c.in.Type, gotState, gotCommitted)
		}
	}
}

func TestX11WindowIsAnIMEController(t *testing.T) {
	var w any = (*x11PlatformWindow)(nil)
	if _, ok := w.(gpucontext.IMEController); !ok {
		t.Fatal("x11PlatformWindow does not implement gpucontext.IMEController")
	}
	if got := (&x11PlatformWindow{}).IMECapabilities(); got != gpucontext.IMECapabilityCursorArea {
		t.Errorf("capabilities %v", got)
	}
}
