package platform

import (
	"slices"

	"github.com/gogpu/gpucontext"
	"github.com/trogonengine/platform/internal/gamepad"
	"github.com/trogonengine/platform/internal/platform/android"
)

// Lifecycle and input arrive on different threads. Publish a contact and
// its event under the same lock so a cancellation cannot overtake a down.
func (s *androidState) trackContact(p gpucontext.PointerEvent) bool {
	for i, q := range s.contacts {
		if q.PointerID != p.PointerID || q.PointerType != p.PointerType {
			continue
		}
		switch {
		case p.Type == gpucontext.PointerCancel || p.Type == gpucontext.PointerUp && p.Buttons == 0:
			s.contacts = slices.Delete(s.contacts, i, i+1)
		case p.Type == gpucontext.PointerDown || p.Type == gpucontext.PointerMove || p.Type == gpucontext.PointerUp:
			s.contacts[i] = p
		}
		return true
	}
	switch p.Type {
	case gpucontext.PointerDown:
		s.contacts = append(s.contacts, p)
	case gpucontext.PointerUp, gpucontext.PointerCancel:
		return false
	case gpucontext.PointerMove:
		// Late drag samples after a cancel have no corresponding press.
		// Hover still works for styluses and mice.
		return p.Buttons == 0
	}
	return true
}

func (s *androidState) inputDetached() {
	s.mu.Lock()
	s.cancelInput()
	s.mu.Unlock()
}

// cancelInput ends gestures at their last known coordinates. Caller holds
// mu. The input queue may disappear without sending ACTION_CANCEL.
func (s *androidState) cancelInput() {
	for _, p := range s.contacts {
		p.Type = gpucontext.PointerCancel
		p.Pressure, p.Button, p.Buttons = 0, gpucontext.ButtonNone, gpucontext.ButtonsNone
		s.push(Event{Type: EventPointerUp, WindowID: s.winID, Pointer: p})
	}
	s.contacts = s.contacts[:0]
	s.motion.Reset()
	s.pads.Reset()
}

func (s *androidState) controllerKey(device int32, key android.KeyEvent) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.inputPaused && s.pads.Key(device, key)
}

func (s *androidState) controllerAxes(device int32, axes gamepad.AndroidAxes) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.inputPaused && s.pads.Axes(device, axes)
}
