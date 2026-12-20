//go:build !linux && !windows && !(js && wasm)

package gamepad

import (
	"time"

	"github.com/trogonengine/platform/input"
)

// none finds no pads. macOS will read them through the GameController
// framework; until then it has none.
type none struct{}

func newSystemBackend(Config) Backend { return none{} }

func (none) Start(func()) error { return nil }
func (none) Poll(Sink)          {}
func (none) Close()             {}

func (none) Rumble(input.GamepadID, float32, float32, time.Duration) error {
	return ErrNotConnected
}
