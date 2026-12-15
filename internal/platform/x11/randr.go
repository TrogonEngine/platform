//go:build linux

package x11

import (
	"errors"
	"fmt"
)

// RANDR minor opcodes.
const (
	randrQueryVersion              = 0
	randrGetOutputInfo             = 9
	randrGetCrtcInfo               = 20
	randrGetScreenResourcesCurrent = 25
	randrGetMonitors               = 42
)

// ErrNoRandr reports an X server without RANDR 1.5, which can't list monitors.
var ErrNoRandr = errors.New("x11: the server has no RANDR 1.5")

// Monitor is one RANDR monitor. Sizes and positions are in root window pixels.
type Monitor struct {
	Name          string
	X, Y          int16
	Width, Height uint16
	Primary       bool
	// RefreshRate is in hertz, 0 when the server does not report it.
	RefreshRate float64

	nameAtom Atom
	output   uint32
}

// Monitors asks the server for the connected monitors.
func (c *Connection) Monitors() ([]Monitor, error) {
	ext, err := c.QueryExtension("RANDR")
	if err != nil {
		return nil, err
	}
	if !ext.Present {
		return nil, ErrNoRandr
	}
	// The server answers with what it was told the client supports, so the
	// version must be announced before any 1.5 request.
	reply, err := c.randrRequest(ext, randrQueryVersion, 1, 5)
	if err != nil {
		return nil, fmt.Errorf("x11: RANDR version: %w", err)
	}
	d := NewDecoder(c.byteOrder, reply[8:])
	major, _ := d.Uint32()
	minor, _ := d.Uint32()
	if major < 1 || major == 1 && minor < 5 {
		return nil, ErrNoRandr
	}

	const activeOnly = 1 << 24 // get_active is a byte; see the byte order below
	active := uint32(activeOnly)
	if c.byteOrder != MSBFirst {
		active = 1
	}
	reply, err = c.randrRequest(ext, randrGetMonitors, uint32(c.RootWindow()), active)
	if err != nil {
		return nil, fmt.Errorf("x11: RANDR monitors: %w", err)
	}
	monitors, err := parseMonitors(c.byteOrder, reply)
	if err != nil {
		return nil, err
	}
	rates := c.refreshRates(ext, monitors)
	for i := range monitors {
		m := &monitors[i]
		m.RefreshRate = rates[m.output]
		if m.Name, err = c.GetAtomName(m.nameAtom); err != nil {
			return nil, err
		}
	}
	return monitors, nil
}

// randrRequest sends a RANDR request made of 32 bit words and returns its
// reply, which is at least a whole 32 byte header.
func (c *Connection) randrRequest(ext *ExtensionInfo, minor uint8, words ...uint32) ([]byte, error) {
	e := NewEncoder(c.byteOrder)
	e.PutUint8(ext.MajorOpcode)
	e.PutUint8(minor)
	e.PutUint16(uint16(1 + len(words))) //nolint:gosec // G115: a handful of words
	for _, w := range words {
		e.PutUint32(w)
	}
	reply, err := c.sendRequestWithReply(e.Bytes())
	if err != nil {
		return nil, err
	}
	if len(reply) < 32 {
		return nil, fmt.Errorf("x11: RANDR reply of %d bytes", len(reply))
	}
	return reply, nil
}

// parseMonitors reads a GetMonitors reply.
func parseMonitors(order ByteOrder, reply []byte) ([]Monitor, error) {
	if len(reply) < 32 {
		return nil, fmt.Errorf("x11: RANDR monitors reply of %d bytes", len(reply))
	}
	d := NewDecoder(order, reply[12:])
	count, _ := d.Uint32()
	d = NewDecoder(order, reply[32:])
	var monitors []Monitor
	for range count {
		// name, primary, automatic, outputs, x, y, width, height, mm, mm
		if d.Remaining() < 24 {
			return nil, errors.New("x11: RANDR monitors reply is cut short")
		}
		var m Monitor
		name, _ := d.Uint32()
		primary, _ := d.Uint8()
		_, _ = d.Uint8()
		outputs, _ := d.Uint16()
		m.X, _ = d.Int16()
		m.Y, _ = d.Int16()
		m.Width, _ = d.Uint16()
		m.Height, _ = d.Uint16()
		_ = d.Skip(8)
		m.nameAtom, m.Primary = Atom(name), primary != 0
		for i := range outputs {
			id, err := d.Uint32()
			if err != nil {
				return nil, errors.New("x11: RANDR monitors reply is cut short")
			}
			if i == 0 {
				m.output = id
			}
		}
		monitors = append(monitors, m)
	}
	return monitors, nil
}

// refreshRates returns the rate of each monitor's output. It is best effort:
// nested and virtual servers often report no usable mode.
func (c *Connection) refreshRates(ext *ExtensionInfo, monitors []Monitor) map[uint32]float64 {
	rates := map[uint32]float64{}
	reply, err := c.randrRequest(ext, randrGetScreenResourcesCurrent, uint32(c.RootWindow()))
	if err != nil {
		return rates
	}
	stamp, modes, err := parseModes(c.byteOrder, reply)
	if err != nil {
		return rates
	}
	for _, m := range monitors {
		if m.output == 0 {
			continue
		}
		out, err := c.randrRequest(ext, randrGetOutputInfo, m.output, stamp)
		if err != nil {
			continue
		}
		crtc, _ := NewDecoder(c.byteOrder, out[12:]).Uint32()
		if crtc == 0 {
			continue
		}
		info, err := c.randrRequest(ext, randrGetCrtcInfo, crtc, stamp)
		if err != nil {
			continue
		}
		mode, _ := NewDecoder(c.byteOrder, info[20:]).Uint32()
		rates[m.output] = modes[mode]
	}
	return rates
}

// parseModes reads the config timestamp and the refresh rate of every mode
// from a GetScreenResourcesCurrent reply.
func parseModes(order ByteOrder, reply []byte) (stamp uint32, rates map[uint32]float64, err error) {
	if len(reply) < 32 {
		return 0, nil, fmt.Errorf("x11: RANDR resources reply of %d bytes", len(reply))
	}
	d := NewDecoder(order, reply[12:])
	stamp, _ = d.Uint32()
	crtcs, _ := d.Uint16()
	outputs, _ := d.Uint16()
	modes, _ := d.Uint16()

	d = NewDecoder(order, reply[32:])
	if err := d.Skip(4 * (int(crtcs) + int(outputs))); err != nil {
		return 0, nil, err
	}
	const (
		modeSize   = 32
		interlace  = 1 << 4
		doubleScan = 1 << 5
	)
	rates = make(map[uint32]float64, modes)
	for range modes {
		if d.Remaining() < modeSize {
			return 0, nil, errors.New("x11: RANDR resources reply is cut short")
		}
		id, _ := d.Uint32()
		_ = d.Skip(4) // width, height
		clock, _ := d.Uint32()
		_ = d.Skip(4) // hsync start and end
		htotal, _ := d.Uint16()
		_ = d.Skip(6) // hskew, vsync start and end
		vtotal, _ := d.Uint16()
		_ = d.Skip(2) // name length
		flags, _ := d.Uint32()
		if htotal == 0 || vtotal == 0 {
			continue
		}
		rate := float64(clock) / (float64(htotal) * float64(vtotal))
		if flags&interlace != 0 {
			rate *= 2
		}
		if flags&doubleScan != 0 {
			rate /= 2
		}
		rates[id] = rate
	}
	return stamp, rates, nil
}

// Monitors lists the connected monitors.
func (p *Platform) Monitors() ([]Monitor, error) {
	if p.conn == nil {
		return nil, ErrNotConnected
	}
	return p.conn.Monitors()
}

// SetFullscreenOn enters fullscreen on the named monitor. Window managers put
// a fullscreen window on the monitor it is on, so it is moved there first.
func (p *Platform) SetFullscreenOn(name string) error {
	if p.conn == nil || p.primary == nil {
		return ErrNotConnected
	}
	monitors, err := p.conn.Monitors()
	if err != nil {
		return err
	}
	for _, m := range monitors {
		if m.Name != name {
			continue
		}
		if p.IsFullscreen() {
			p.SetFullscreen(false)
		}
		if err := p.conn.MoveWindow(p.primary.window, m.X, m.Y); err != nil {
			return err
		}
		p.SetFullscreen(true)
		return nil
	}
	return fmt.Errorf("x11: no monitor %q", name)
}

// KeyLabel returns the character a key types without modifiers on the active
// layout, or "" for keys that type none.
func (p *Platform) KeyLabel(evdev uint8) string {
	p.mu.Lock()
	keymap, group := p.keymap, p.xkbGroup
	p.mu.Unlock()
	const offset = 8 // X11 keycodes are evdev keycodes plus 8
	if keymap == nil || evdev > 255-offset {
		return ""
	}
	return KeysymLabel(keymap.KeycodeToKeysymGroup(evdev+offset, false, false, int(group)))
}
