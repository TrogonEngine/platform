package input

import (
	"math"
	"sync/atomic"
	"time"
)

// GamepadButton is a button of a pad in the W3C Standard Gamepad layout.
// Buttons are numbered by position, not by what is printed on them: button 0
// is the bottom face button on every pad. [GamepadButton.Label] gives the
// printed name.
type GamepadButton uint8

// The buttons of the standard layout, with the W3C numbering.
const (
	GamepadButtonSouth         GamepadButton = iota // A on Xbox pads, Cross on PlayStation, B on Switch
	GamepadButtonEast                               // B, Circle, A
	GamepadButtonWest                               // X, Square, Y
	GamepadButtonNorth                              // Y, Triangle, X
	GamepadButtonLeftShoulder                       // LB, L1, L
	GamepadButtonRightShoulder                      // RB, R1, R
	GamepadButtonLeftTrigger                        // a trigger past its press threshold
	GamepadButtonRightTrigger
	GamepadButtonBack  // View, Create, Minus
	GamepadButtonStart // Menu, Options, Plus
	GamepadButtonLeftStick
	GamepadButtonRightStick
	GamepadButtonDPadUp
	GamepadButtonDPadDown
	GamepadButtonDPadLeft
	GamepadButtonDPadRight
	GamepadButtonGuide // the Xbox, PS or Home button
	GamepadButtonCount
)

// GamepadAxis is an analog control of a pad. Sticks go from -1 to 1, right
// and down positive; triggers from 0 to 1.
type GamepadAxis uint8

// The axes, the sticks in W3C order and then the triggers.
const (
	GamepadAxisLeftX GamepadAxis = iota
	GamepadAxisLeftY
	GamepadAxisRightX
	GamepadAxisRightY
	GamepadAxisLeftTrigger
	GamepadAxisRightTrigger
	GamepadAxisCount
)

// MaxGamepads is how many pads can be connected at once. A pad past it is
// not reported.
const MaxGamepads = 8

// DefaultGamepadDeadzone is a stick dead zone that hides the drift of a worn
// stick: a stick at 0.12 of its travel gives 0, one at 0.20 gives 0.09.
const DefaultGamepadDeadzone = 0.12

// Trigger thresholds: [GamepadButtonLeftTrigger] goes down when the trigger
// passes GamepadTriggerPress and comes up when it returns below
// GamepadTriggerRelease, so a finger resting near the threshold does not
// make it flutter.
const (
	GamepadTriggerPress   = 0.30
	GamepadTriggerRelease = 0.20
)

// GamepadID identifies a connected pad. IDs start at 1 and are never reused
// while the process runs: a pad that is unplugged and plugged again gets a
// new one. To recognize a model across runs, use [GamepadInfo.GUID].
type GamepadID uint32

// GamepadFamily tells whose symbols a pad's buttons carry.
type GamepadFamily uint8

// The families. A pad of no known family is taken to carry Xbox letters, as
// most do.
const (
	GamepadFamilyXbox GamepadFamily = iota
	GamepadFamilyPlayStation
	GamepadFamilySwitch
)

// String returns the family's name.
func (f GamepadFamily) String() string {
	switch f {
	case GamepadFamilyPlayStation:
		return "PlayStation"
	case GamepadFamilySwitch:
		return "Switch"
	}
	return "Xbox"
}

// Label returns what is printed on button b of a pad of family f. It is
// empty for a button the layout does not have. The PlayStation face buttons
// are the symbols themselves.
func (b GamepadButton) Label(f GamepadFamily) string {
	if f > GamepadFamilySwitch {
		f = GamepadFamilyXbox
	}
	switch b {
	case GamepadButtonDPadUp:
		return "D-pad ↑"
	case GamepadButtonDPadDown:
		return "D-pad ↓"
	case GamepadButtonDPadLeft:
		return "D-pad ←"
	case GamepadButtonDPadRight:
		return "D-pad →"
	case GamepadButtonGuide:
		return [...]string{"Xbox", "PS", "Home"}[f]
	}
	if b >= GamepadButtonDPadUp {
		return ""
	}
	return [...][GamepadButtonDPadUp]string{
		GamepadFamilyXbox:        {"A", "B", "X", "Y", "LB", "RB", "LT", "RT", "View", "Menu", "LS", "RS"},
		GamepadFamilyPlayStation: {"×", "○", "□", "△", "L1", "R1", "L2", "R2", "Create", "Options", "L3", "R3"},
		GamepadFamilySwitch:      {"B", "A", "Y", "X", "L", "R", "ZL", "ZR", "−", "+", "LS", "RS"},
	}[f][b]
}

// GamepadInfo describes a connected pad. It does not change while the pad
// stays connected.
type GamepadInfo struct {
	// Name is the name the system gives the pad.
	Name string
	// GUID is the pad's model in SDL's format: 32 hex digits, the same for
	// every pad of the model on one system. Use it to keep per-model
	// settings and to match SDL_GameControllerDB lines.
	GUID string
	// Vendor and Product are the USB IDs, 0 when the system does not say.
	Vendor, Product uint16
	Family          GamepadFamily
	// Mapped reports whether the layout is known, from a mapping or from the
	// system. An unmapped pad reports the kernel's documented gamepad layout,
	// which is right for most pads.
	Mapped bool
	// Rumble reports whether the pad can rumble (App.SetGamepadRumble).
	Rumble bool
}

// GamepadEventKind is what a [GamepadEvent] reports.
type GamepadEventKind uint8

// The kinds of gamepad event.
const (
	GamepadConnected GamepadEventKind = iota + 1
	GamepadDisconnected
	GamepadButtonDown
	GamepadButtonUp
	GamepadAxisMotion
)

// String returns the kind's name.
func (k GamepadEventKind) String() string {
	switch k {
	case GamepadConnected:
		return "GamepadConnected"
	case GamepadDisconnected:
		return "GamepadDisconnected"
	case GamepadButtonDown:
		return "GamepadButtonDown"
	case GamepadButtonUp:
		return "GamepadButtonUp"
	case GamepadAxisMotion:
		return "GamepadAxisMotion"
	}
	return "GamepadEventKind(?)"
}

// GamepadEvent is a change of one pad. Button events come in the order the
// pad sent them, so a press and release within one frame are both reported.
// Axis motion is coalesced: at most one event per axis and frame, with the
// axis's latest value, before the dead zone.
type GamepadEvent struct {
	Kind   GamepadEventKind
	ID     GamepadID
	Button GamepadButton // GamepadButtonDown, GamepadButtonUp
	Axis   GamepadAxis   // GamepadAxisMotion
	Value  float32       // GamepadAxisMotion: the new value; buttons: 1 down, 0 up
	Time   time.Time     // when the platform read the change
}

// GamepadState is a pad's state at one moment, as [GamepadsState.State]
// returns it.
type GamepadState struct {
	ID       GamepadID
	buttons  uint32
	pressed  uint32
	released uint32
	axes     [GamepadAxisCount]float32
}

// Pressed reports whether b is down.
func (s GamepadState) Pressed(b GamepadButton) bool {
	return b < GamepadButtonCount && s.buttons&(1<<b) != 0
}

// JustPressed reports whether b went down this frame, even if it was
// released again before the frame read it.
func (s GamepadState) JustPressed(b GamepadButton) bool {
	return b < GamepadButtonCount && s.pressed&(1<<b) != 0
}

// JustReleased reports whether b went up this frame.
func (s GamepadState) JustReleased(b GamepadButton) bool {
	return b < GamepadButtonCount && s.released&(1<<b) != 0
}

// Buttons returns the buttons that are down, bit b for [GamepadButton] b.
func (s GamepadState) Buttons() uint32 { return s.buttons }

// Axis returns an axis's value, without a dead zone.
func (s GamepadState) Axis(a GamepadAxis) float32 {
	if a >= GamepadAxisCount {
		return 0
	}
	return s.axes[a]
}

// LeftStick returns the left stick with a radial dead zone of the given
// radius; see [StickDeadzone].
func (s GamepadState) LeftStick(deadzone float32) (x, y float32) {
	return StickDeadzone(s.axes[GamepadAxisLeftX], s.axes[GamepadAxisLeftY], deadzone)
}

// RightStick returns the right stick with a radial dead zone.
func (s GamepadState) RightStick(deadzone float32) (x, y float32) {
	return StickDeadzone(s.axes[GamepadAxisRightX], s.axes[GamepadAxisRightY], deadzone)
}

// maxDeadzone bounds a dead zone, so that some travel is always left.
const maxDeadzone = 0.9

// StickDeadzone applies a radial dead zone to a stick: inside radius the
// stick is centered, and outside it the travel that is left covers 0 to 1
// again, in the direction the stick points. The result is never longer than
// 1, diagonals included. The radius is clamped to 0 to 0.9; NaN gives 0.
func StickDeadzone(x, y, radius float32) (float32, float32) {
	r := min(max(float64(radius), 0), maxDeadzone)
	length := math.Hypot(float64(x), float64(y))
	if !(length > r) || math.IsInf(length, 0) {
		return 0, 0
	}
	// Float32 rounding may leave a length a hair above 1; scale it back.
	scale := (min(length, 1) - r) / (1 - r) / length
	fx, fy := float32(float64(x)*scale), float32(float64(y)*scale)
	if l := math.Hypot(float64(fx), float64(fy)); l > 1 {
		fx, fy = math.Nextafter32(fx, 0), math.Nextafter32(fy, 0)
	}
	return fx, fy
}

// AxisDeadzone applies a dead zone to one axis, a trigger or a stick axis
// read alone: within radius of 0 it gives 0, and the rest of the travel
// covers 0 to 1 again, keeping the sign.
func AxisDeadzone(v, radius float32) float32 {
	r := min(max(float64(radius), 0), maxDeadzone)
	a := math.Abs(float64(v))
	if !(a > r) || math.IsInf(a, 0) {
		return 0
	}
	out := float32((min(a, 1) - r) / (1 - r))
	if v < 0 {
		return -out
	}
	return out
}

// gamepadSlot is the state of one connected pad. The platform thread writes
// it while the game loop polls; neither waits for the other. id is 0 while
// the slot is free. A reader that sees the same id before and after reading
// the other fields read one pad's state.
type gamepadSlot struct {
	id       atomic.Uint32
	info     atomic.Pointer[GamepadInfo]
	buttons  atomic.Uint32
	pressed  atomic.Uint32
	released atomic.Uint32
	axes     [GamepadAxisCount]atomic.Uint32 // float32 bits
}

// GamepadsState holds the state of the connected pads. All methods are
// thread-safe and lock-free. The setters (Connect, Disconnect, SetButton,
// SetAxis) belong to the platform layer, which calls them from one goroutine
// at a time; any goroutine may read.
type GamepadsState struct {
	slots [MaxGamepads]gamepadSlot
}

func (g *GamepadsState) slot(id GamepadID) *gamepadSlot {
	if id == 0 {
		return nil
	}
	for i := range g.slots {
		if s := &g.slots[i]; s.id.Load() == uint32(id) {
			return s
		}
	}
	return nil
}

// IDs appends the IDs of the connected pads to dst, in slot order, and
// returns it. It allocates nothing when dst has room for MaxGamepads.
func (g *GamepadsState) IDs(dst []GamepadID) []GamepadID {
	for i := range g.slots {
		if id := g.slots[i].id.Load(); id != 0 {
			dst = append(dst, GamepadID(id))
		}
	}
	return dst
}

// Count returns the number of connected pads.
func (g *GamepadsState) Count() int {
	n := 0
	for i := range g.slots {
		if g.slots[i].id.Load() != 0 {
			n++
		}
	}
	return n
}

// First returns the connected pad in the lowest slot, for a game that reads
// one pad. Slots are filled in connection order and freed on disconnect.
func (g *GamepadsState) First() (GamepadID, bool) {
	for i := range g.slots {
		if id := g.slots[i].id.Load(); id != 0 {
			return GamepadID(id), true
		}
	}
	return 0, false
}

// Info returns what is known about a connected pad.
func (g *GamepadsState) Info(id GamepadID) (GamepadInfo, bool) {
	s := g.slot(id)
	if s == nil {
		return GamepadInfo{}, false
	}
	info := s.info.Load()
	if info == nil || s.id.Load() != uint32(id) {
		return GamepadInfo{}, false
	}
	return *info, true
}

// State returns a connected pad's state. ok is false once the pad is gone.
func (g *GamepadsState) State(id GamepadID) (st GamepadState, ok bool) {
	s := g.slot(id)
	if s == nil {
		return GamepadState{}, false
	}
	st.ID = id
	st.buttons = s.buttons.Load()
	st.pressed = s.pressed.Load()
	st.released = s.released.Load()
	for i := range st.axes {
		st.axes[i] = math.Float32frombits(s.axes[i].Load())
	}
	if s.id.Load() != uint32(id) {
		return GamepadState{}, false
	}
	return st, true
}

// Connect makes a pad known (called by the platform layer). It returns false
// when every slot is taken or id is 0 or already connected.
// Thread-safe.
func (g *GamepadsState) Connect(id GamepadID, info GamepadInfo) bool {
	if id == 0 || g.slot(id) != nil {
		return false
	}
	for i := range g.slots {
		s := &g.slots[i]
		if s.id.Load() != 0 {
			continue
		}
		s.info.Store(&info)
		s.buttons.Store(0)
		s.pressed.Store(0)
		s.released.Store(0)
		for j := range s.axes {
			s.axes[j].Store(0)
		}
		s.id.Store(uint32(id))
		return true
	}
	return false
}

// Disconnect forgets a pad (called by the platform layer).
// Thread-safe.
func (g *GamepadsState) Disconnect(id GamepadID) {
	if s := g.slot(id); s != nil {
		s.id.Store(0)
		s.info.Store(nil)
	}
}

// SetButton sets a button of a connected pad (called by the platform layer).
// Thread-safe.
func (g *GamepadsState) SetButton(id GamepadID, b GamepadButton, down bool) {
	s := g.slot(id)
	if s == nil || b >= GamepadButtonCount {
		return
	}
	bit := uint32(1) << b
	if down {
		if s.buttons.Or(bit)&bit == 0 {
			s.pressed.Or(bit)
		}
	} else if s.buttons.And(^bit)&bit != 0 {
		s.released.Or(bit)
	}
}

// SetAxis sets an axis of a connected pad (called by the platform layer).
// Thread-safe.
func (g *GamepadsState) SetAxis(id GamepadID, a GamepadAxis, v float32) {
	if s := g.slot(id); s != nil && a < GamepadAxisCount {
		s.axes[a].Store(math.Float32bits(v))
	}
}

// UpdateFrame advances the pads to the next frame: it clears the
// just-pressed and just-released edges.
// Thread-safe.
func (g *GamepadsState) UpdateFrame() {
	for i := range g.slots {
		s := &g.slots[i]
		s.pressed.Store(0)
		s.released.Store(0)
	}
}
