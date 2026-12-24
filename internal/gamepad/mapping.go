package gamepad

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// The mapping format is SDL's game controller database line:
//
//	GUID,name,control:source,...,platform:Linux,
//
// Sources are b3 (the device's fourth button), a1 (its second axis), +a1 or
// -a1 (one half of it), a1~ (inverted) and h0.4 (a direction of its first
// hat). A control may carry a + or - too, for a button that pushes a stick
// one way.

// Limits on a mapping database, checked before anything is allocated for
// what they bound.
const (
	maxDatabase = 8 << 20 // bytes; the community database is about 1 MiB
	maxLine     = 2048
	maxMappings = 20000
	maxSources  = 64 // per line
	maxErrors   = 16 // reported per database
)

//go:embed mappings.txt
var builtin []byte

// output is a control of the standard pad a source drives.
type output struct {
	kind uint8
	code uint8 // button, or axis
	sign int8  // for an axis: the half a one-way source pushes, 0 for the whole
}

const (
	outButton  uint8 = iota
	outAxis          // stick axis 0 to 3
	outTrigger       // 0 left, 1 right: analog, turned into a button later
)

// source is where a control's value comes from, by SDL's numbering.
type source struct {
	kind   byte // 'b', 'a' or 'h'
	index  int  // button, axis or hat
	half   int8 // of an axis: -1, +1, or 0 for all of it
	mask   uint8
	invert bool
	out    output
}

// Mapping says how one model of pad maps to the standard layout.
type Mapping struct {
	GUID    [16]byte
	Name    string
	Family  Family
	typed   bool // the line names its family
	sources []source
}

// Mappings is a mapping database.
type Mappings struct {
	exact map[[16]byte]*Mapping
	model map[[16]byte]*Mapping // by GUID without its version
}

// Len returns the number of mappings.
func (db *Mappings) Len() int { return len(db.exact) }

// controls names the standard pad's controls as SDL does.
var controls = map[string]output{
	"a": {code: ButtonSouth}, "b": {code: ButtonEast}, "x": {code: ButtonWest}, "y": {code: ButtonNorth},
	"leftshoulder": {code: ButtonLB}, "rightshoulder": {code: ButtonRB},
	"back": {code: ButtonBack}, "start": {code: ButtonStart}, "guide": {code: ButtonGuide},
	"leftstick": {code: ButtonLeftStick}, "rightstick": {code: ButtonRightStick},
	"dpup": {code: ButtonDPadUp}, "dpdown": {code: ButtonDPadDown},
	"dpleft": {code: ButtonDPadLeft}, "dpright": {code: ButtonDPadRight},
	"leftx": {kind: outAxis, code: AxisLeftX}, "lefty": {kind: outAxis, code: AxisLeftY},
	"rightx": {kind: outAxis, code: AxisRightX}, "righty": {kind: outAxis, code: AxisRightY},
	"lefttrigger": {kind: outTrigger, code: 0}, "righttrigger": {kind: outTrigger, code: 1},
}

// BuiltinMappings returns the mappings that ship with the package.
func BuiltinMappings() *Mappings {
	db := &Mappings{}
	if err := db.Add(builtin); err != nil {
		panic(err) // a test reads the file too
	}
	return db
}

// Add reads a database into db; a later line for the same pad replaces an
// earlier one. It keeps every valid line and returns the errors of the
// first few bad ones. Lines for other platforms, and controls the standard
// pad does not have, are skipped without an error.
func (db *Mappings) Add(data []byte) error {
	if len(data) > maxDatabase {
		return fmt.Errorf("gamepad: mapping database of %d bytes; the limit is %d", len(data), maxDatabase)
	}
	if db.exact == nil {
		db.exact, db.model = map[[16]byte]*Mapping{}, map[[16]byte]*Mapping{}
	}
	var errs []error
	n := 0
	for line := range bytes.Lines(data) {
		n++
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		m, err := parseLine(line)
		if errors.Is(err, errOtherPlatform) {
			continue
		}
		if err == nil && len(db.exact) >= maxMappings && db.exact[m.GUID] == nil {
			return errors.Join(append(errs, fmt.Errorf("gamepad: line %d: more than %d mappings", n, maxMappings))...)
		}
		if err != nil {
			if len(errs) < maxErrors {
				errs = append(errs, fmt.Errorf("gamepad: line %d: %w", n, err))
			}
			continue
		}
		db.exact[m.GUID] = m
		db.model[withoutVersion(m.GUID)] = m
	}
	return errors.Join(errs...)
}

// errOtherPlatform is parseLine's answer for a line that does not apply
// here: another platform's, or one that maps by printed labels.
var errOtherPlatform = errors.New("not a line for this package")

// parseLine reads one line. It returns errOtherPlatform for a line that does
// not apply.
func parseLine(line []byte) (*Mapping, error) {
	if len(line) > maxLine {
		return nil, fmt.Errorf("%d bytes; the limit is %d", len(line), maxLine)
	}
	if n := bytes.Count(line, []byte{','}); n > maxSources+2 {
		return nil, fmt.Errorf("%d fields; the limit is %d", n, maxSources+2)
	}
	fields := strings.Split(string(line), ",")
	if len(fields) < 3 {
		return nil, errors.New("want GUID,name,controls")
	}
	m := &Mapping{Name: fields[1]}
	for _, f := range fields[2:] {
		k, v, ok := strings.Cut(f, ":")
		switch {
		case f == "":
		case !ok:
			return nil, fmt.Errorf("field %q has no value", f)
		case k == "platform":
			if v != "Linux" {
				return nil, errOtherPlatform
			}
		case k == "hint":
			// Such a line maps by the printed letter, for pads whose A is
			// on the right. This package maps by position.
			if v == "SDL_GAMECONTROLLER_USE_BUTTON_LABELS:=1" {
				return nil, errOtherPlatform
			}
		case k == "type":
			m.typed = true
			switch {
			case strings.HasPrefix(v, "ps"):
				m.Family = PlayStation
			case strings.HasPrefix(v, "switch"), strings.HasPrefix(v, "joycon"):
				m.Family = Switch
			}
		default:
			s, err := parseSource(k, v)
			if err != nil {
				return nil, err
			}
			if s.kind != 0 {
				m.sources = append(m.sources, s)
			}
		}
	}
	if len(fields[0]) != 32 {
		return nil, fmt.Errorf("GUID %q is not 32 hex digits", fields[0])
	}
	if _, err := hex.Decode(m.GUID[:], []byte(fields[0])); err != nil {
		return nil, fmt.Errorf("GUID %q: %w", fields[0], err)
	}
	m.GUID[2], m.GUID[3] = 0, 0 // a checksum of the name, in newer lines
	return m, nil
}

// parseSource reads control:source. The kind is 0 for a control the
// standard pad does not have.
func parseSource(control, value string) (source, error) { //nolint:gocyclo,cyclop // one branch per form of source in SDL's format
	s := source{}
	bad := fmt.Errorf("%s:%s is not a button, axis or hat", control, value)
	sign := int8(0)
	if control != "" && (control[0] == '+' || control[0] == '-') {
		sign = half(control[0])
		control = control[1:]
	}
	out, known := controls[control]
	if sign != 0 && known && out.kind != outAxis {
		return s, bad
	}
	out.sign = sign
	if value != "" && (value[0] == '+' || value[0] == '-') {
		s.half = half(value[0])
		value = value[1:]
	}
	value, s.invert = strings.CutSuffix(value, "~")
	if len(value) < 2 {
		return s, bad
	}
	s.kind = value[0]
	index := value[1:]
	limit := keyCount
	switch s.kind {
	case 'b':
	case 'a':
		limit = absCount
	case 'h':
		hat, mask, ok := strings.Cut(index, ".")
		v, err := strconv.ParseUint(mask, 10, 4)
		if !ok || err != nil || v != 1 && v != 2 && v != 4 && v != 8 {
			return source{}, bad
		}
		index, s.mask, limit = hat, uint8(v), 4
	default:
		return source{}, bad
	}
	if s.kind != 'a' && (s.half != 0 || s.invert) {
		return source{}, bad
	}
	v, err := strconv.ParseUint(index, 10, 16)
	if err != nil || int(v) >= limit {
		return source{}, bad
	}
	s.index, s.out = int(v), out
	if !known {
		return source{}, nil
	}
	return s, nil
}

func half(c byte) int8 {
	if c == '-' {
		return -1
	}
	return 1
}

func withoutVersion(g [16]byte) [16]byte {
	g[12], g[13] = 0, 0
	return g
}

// guid returns the device's SDL GUID: bus, vendor, product and version,
// each a little-endian 16-bit word followed by a zero one. A device with no
// IDs has its name there instead.
func (d *Device) guid() (g [16]byte) {
	binary.LittleEndian.PutUint16(g[0:], d.Bus)
	if d.Vendor == 0 && d.Product == 0 {
		copy(g[4:15], d.Name)
		return g
	}
	binary.LittleEndian.PutUint16(g[4:], d.Vendor)
	binary.LittleEndian.PutUint16(g[8:], d.Product)
	binary.LittleEndian.PutUint16(g[12:], d.Version)
	return g
}

// driverLayout is the version bit the kernel's own pad drivers set to say
// that they report the documented layout instead of the pad's raw one.
const driverLayout = 0x8000

// Find returns the mapping for a device, or nil. A mapping for another
// version of the same model fits too, unless only one of the two has the
// kernel driver's layout.
func (db *Mappings) Find(d *Device) *Mapping {
	if db == nil {
		return nil
	}
	g := d.guid()
	if m := db.exact[g]; m != nil {
		return m
	}
	if d.Vendor == 0 && d.Product == 0 {
		return nil
	}
	m := db.model[withoutVersion(g)]
	if m != nil {
		if v := binary.LittleEndian.Uint16(m.GUID[12:]); v != 0 && (v^d.Version)&driverLayout != 0 {
			return nil
		}
	}
	return m
}

// binding is a source resolved to the kernel's codes on one device.
type binding struct {
	typ, code uint16
	half      int8
	invert    bool
	out       output
}

// bind returns how d's events drive the standard pad: by m, or by the
// kernel's documented gamepad layout if m is nil. Sources the device does
// not have are left out.
func bind(d *Device, m *Mapping) []binding {
	if m == nil {
		return defaultBindings(d)
	}
	// SDL numbers buttons from BTN_JOYSTICK up, then the ones below it,
	// and axes in code order without the hats.
	var buttons, axes, hats []uint16
	for i := range keyCount {
		if c := (btnJoystick + i) % keyCount; d.Keys.Has(c) {
			buttons = append(buttons, uint16(c))
		}
	}
	for c := range absCount {
		if d.hasAbs(c) && (c < absHat0X || c > absHat3Y) {
			axes = append(axes, uint16(c))
		}
	}
	for c := absHat0X; c < absHat3Y; c += 2 {
		if d.hasAbs(c) || d.hasAbs(c+1) {
			hats = append(hats, uint16(c))
		}
	}
	var out []binding
	for _, s := range m.sources {
		b := binding{typ: evKey, half: s.half, invert: s.invert, out: s.out}
		list := buttons
		switch s.kind {
		case 'a':
			b.typ, list = evAbs, axes
		case 'h':
			b.typ, list = evAbs, hats
		}
		if s.index >= len(list) {
			continue
		}
		b.code = list[s.index]
		if s.kind == 'h' {
			b.half = 1
			if s.mask == 1 || s.mask == 8 { // up, left
				b.half = -1
			}
			if s.mask == 1 || s.mask == 4 {
				b.code++ // the Y axis
			}
		}
		out = append(out, b)
	}
	return out
}

// defaultBindings is the layout of the kernel's Documentation/input/
// gamepad.rst.
func defaultBindings(d *Device) []binding {
	var out []binding
	button := func(code int, o output) {
		if d.Keys.Has(code) {
			out = append(out, binding{typ: evKey, code: uint16(code), out: o}) //nolint:gosec // G115: a key code, below keyCount
		}
	}
	// The document gives 0x133 and 0x134 by position, north and west. Only
	// the Sony and Nintendo drivers follow it. Everywhere else 0x133 is the
	// button with an X on it, which is the left one.
	west, north := btnNorth, btnWest
	if d.family() != Xbox {
		west, north = btnWest, btnNorth
	}
	for _, b := range [...]struct {
		code   int
		button uint8
	}{
		{btnSouth, ButtonSouth}, {btnEast, ButtonEast}, {west, ButtonWest}, {north, ButtonNorth},
		{btnTL, ButtonLB}, {btnTR, ButtonRB}, {btnSelect, ButtonBack}, {btnStart, ButtonStart}, {btnMode, ButtonGuide},
		{btnThumbL, ButtonLeftStick}, {btnThumbR, ButtonRightStick},
		{btnDPadUp, ButtonDPadUp}, {btnDPadUp + 1, ButtonDPadDown}, {btnDPadUp + 2, ButtonDPadLeft}, {btnDPadRight, ButtonDPadRight},
	} {
		button(b.code, output{code: b.button})
	}
	for i := range uint16(2) {
		if d.hasAbs(absHat0X + int(i)) {
			first := uint8(ButtonDPadLeft)
			if i == 1 {
				first = ButtonDPadUp
			}
			out = append(out, binding{typ: evAbs, code: absHat0X + i, half: -1, out: output{code: first}},
				binding{typ: evAbs, code: absHat0X + i, half: 1, out: output{code: first + 1}})
		}
	}
	axis := func(code int, o output) bool {
		if !d.hasAbs(code) {
			return false
		}
		out = append(out, binding{typ: evAbs, code: uint16(code), out: o}) //nolint:gosec // G115: an axis code, below absCount
		return true
	}
	axis(absX, output{kind: outAxis, code: AxisLeftX})
	axis(absY, output{kind: outAxis, code: AxisLeftY})
	// Z and RZ are the triggers if there is a right stick on RX and RY, and
	// the right stick itself if not.
	left, right := absBrake, absGas
	if d.hasAbs(absRX) && d.hasAbs(absRY) {
		axis(absRX, output{kind: outAxis, code: AxisRightX})
		axis(absRY, output{kind: outAxis, code: AxisRightY})
		left, right = absZ, absRZ
	} else {
		axis(absZ, output{kind: outAxis, code: AxisRightX})
		axis(absRZ, output{kind: outAxis, code: AxisRightY})
	}
	// A pad with analog triggers may also report them as buttons, which go
	// down at the first touch. The threshold is the game's, so those are
	// used only when there is no axis.
	if o := (output{kind: outTrigger, code: 0}); !axis(left, o) {
		button(btnTL2, o)
	}
	if o := (output{kind: outTrigger, code: 1}); !axis(right, o) {
		button(btnTR2, o)
	}
	return out
}
