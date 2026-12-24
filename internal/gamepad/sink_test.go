package gamepad

import (
	"time"

	"github.com/trogonengine/platform/input"
)

// call is one call a backend made to a recordSink.
type call struct {
	kind  string // "connected", "disconnected" or "state"
	id    input.GamepadID
	info  input.GamepadInfo
	state State
}

// recordSink records what a backend reports.
type recordSink struct{ calls []call }

func (s *recordSink) Connected(id input.GamepadID, info input.GamepadInfo) {
	s.calls = append(s.calls, call{kind: "connected", id: id, info: info})
}

func (s *recordSink) Disconnected(id input.GamepadID) {
	s.calls = append(s.calls, call{kind: "disconnected", id: id})
}

func (s *recordSink) State(id input.GamepadID, st State, _ time.Time) {
	s.calls = append(s.calls, call{kind: "state", id: id, state: st})
}
