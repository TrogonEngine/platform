package gamepad

import (
	"sync"
	"time"

	"github.com/trogonengine/platform/input"
	"github.com/trogonengine/platform/internal/platform/android"
)

// Android receives controller events from a NativeActivity input queue.
// Its zero value ignores all input until the app enables gamepads. There
// is no access to Linux device nodes. A pad appears on first input.
type Android struct {
	mu       sync.Mutex
	active   bool
	wake     func()
	devices  [input.MaxGamepads]androidDevice
	queue    []androidReport
	reset    bool
	reported [input.MaxGamepads]input.GamepadID
}

type androidDevice struct {
	number int32
	id     input.GamepadID
	keys   uint32
	analog State
	held   [2]bool
	state  State
}

type androidReport struct {
	id    input.GamepadID
	at    time.Time
	state State
}

func (a *Android) Start(wake func()) error {
	a.mu.Lock()
	a.active, a.wake = true, wake
	a.mu.Unlock()
	return nil
}

func (a *Android) Close() {
	a.mu.Lock()
	a.active, a.wake = false, nil
	a.reset = false
	clear(a.devices[:])
	clear(a.reported[:])
	a.queue = nil
	a.mu.Unlock()
}

func (a *Android) Rumble(id input.GamepadID, _, _ float32, _ time.Duration) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, d := range &a.devices {
		if id != 0 && d.id == id {
			return ErrNoRumble
		}
	}
	return ErrNotConnected
}

// Reset abandons input from a previous focus or queue. Even after a quick
// return before the next poll, the hub releases all old buttons first.
func (a *Android) Reset() {
	a.mu.Lock()
	clear(a.devices[:])
	a.queue = a.queue[:0]
	a.reset = true
	wake := a.wake
	a.mu.Unlock()
	if wake != nil {
		wake()
	}
}

// Poll runs on the app goroutine. Reports arrive in their original order,
// preserving a button that was both pressed and released between frames.
func (a *Android) Poll(sink Sink) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.reset {
		for i, id := range a.reported {
			if id != 0 {
				sink.Disconnected(id)
				a.reported[i] = 0
			}
		}
		a.reset = false
	}
	for _, report := range a.queue {
		for i, id := range a.reported {
			if id == report.id {
				break
			}
			if id == 0 {
				a.reported[i] = report.id
				sink.Connected(report.id, input.GamepadInfo{Name: "Android controller", Mapped: true})
				break
			}
		}
		sink.State(report.id, report.state, report.at)
	}
	a.queue = a.queue[:0]
}

// Cancel neutralizes a single joystick on ACTION_CANCEL without disturbing
// other players or treating cancellation as a physical unplug.
func (a *Android) Cancel(device int32) bool {
	return a.update(device, false, func(p *androidDevice) {
		*p = androidDevice{number: p.number, id: p.id, state: p.state}
	})
}

// AndroidAxes samples both sticks, analog triggers and the D-pad. Neutral is
// zero for every field. Right and down are positive.
type AndroidAxes struct {
	X, Y, Z, RZ float32
	Left, Right float32
	HatX, HatY  float32
}

func (a *Android) Axes(device int32, axes AndroidAxes) bool {
	return a.update(device, true, func(p *androidDevice) {
		s := State{}
		s.Axes = [input.GamepadAxisCount]float32{unit(axes.X), unit(axes.Y), unit(axes.Z), unit(axes.RZ), max(0, unit(axes.Left)), max(0, unit(axes.Right))}
		triggerButtons(&s, &p.held)
		if axes.HatX <= -.5 {
			s.Buttons |= 1 << ButtonDPadLeft
		}
		if axes.HatX >= .5 {
			s.Buttons |= 1 << ButtonDPadRight
		}
		if axes.HatY <= -.5 {
			s.Buttons |= 1 << ButtonDPadUp
		}
		if axes.HatY >= .5 {
			s.Buttons |= 1 << ButtonDPadDown
		}
		p.analog = s
	})
}

// Key handles only gamepad sources. The same directional keys on a keyboard
// still navigate using the ordinary key path.
func (a *Android) Key(device int32, key android.KeyEvent) bool {
	if (key.Source&android.SourceGamepad != android.SourceGamepad && key.Source&android.SourceJoystick != android.SourceJoystick) ||
		(key.Action != android.KeyActionDown && key.Action != android.KeyActionUp) {
		return false
	}
	button, ok := androidButtons[key.KeyCode]
	if !ok {
		return false
	}
	down := key.Action == android.KeyActionDown && key.Flags&android.KeyFlagCanceled == 0
	return a.update(device, down, func(p *androidDevice) {
		if down {
			p.keys |= 1 << button
		} else {
			p.keys &^= 1 << button
		}
	})
}

// AKEYCODE_BUTTON_* values from android/keycodes.h.
var androidButtons = map[int32]uint8{
	96: ButtonSouth, 97: ButtonEast, 99: ButtonWest, 100: ButtonNorth,
	102: ButtonLB, 103: ButtonRB, 104: ButtonLT, 105: ButtonRT,
	106: ButtonLeftStick, 107: ButtonRightStick, 108: ButtonStart, 109: ButtonBack, 110: ButtonGuide,
	android.KeycodeDpadLeft: ButtonDPadLeft, android.KeycodeDpadRight: ButtonDPadRight,
	android.KeycodeDpadUp: ButtonDPadUp, android.KeycodeDpadDown: ButtonDPadDown,
}

func (a *Android) update(device int32, join bool, change func(*androidDevice)) bool {
	a.mu.Lock()
	if !a.active {
		a.mu.Unlock()
		return false
	}
	for i := range a.devices {
		p := &a.devices[i]
		if p.id != 0 && p.number != device {
			continue
		}
		fresh := p.id == 0
		if fresh && !join {
			a.mu.Unlock()
			return false
		}
		if fresh {
			*p = androidDevice{number: device, id: newID()}
		}
		change(p)
		next := p.analog
		next.Buttons |= p.keys
		for j := range 2 {
			if p.keys&(1<<(ButtonLT+j)) != 0 {
				next.Axes[int(input.GamepadAxisLeftTrigger)+j] = 1
			}
		}
		if !fresh && next == p.state {
			a.mu.Unlock()
			return true
		}
		p.state = next
		now := time.Now()
		if len(a.queue) >= 2048 {
			// A stalled app must never accumulate unbounded input or miss a
			// release. Preserve the latest snapshot for every device.
			a.queue = a.queue[:0]
			for _, d := range &a.devices {
				if d.id != 0 {
					a.queue = append(a.queue, androidReport{d.id, now, d.state})
				}
			}
		} else {
			a.queue = append(a.queue, androidReport{p.id, now, next})
		}
		wake := a.wake
		a.mu.Unlock()
		if wake != nil {
			wake()
		}
		return true
	}
	a.mu.Unlock()
	return false
}
