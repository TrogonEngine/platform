//go:build linux

package x11

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/gogpu/gpucontext"
)

// IME lifecycle events of the XIM client (xim.go).
const (
	EventTypeIMECompositionStart EventType = EventTypeDragLeave + 1 + iota
	EventTypeIMECompositionUpdate
	EventTypeIMECompositionEnd // IME.Committed carries the text
	EventTypeIMECanceled
)

// IMEPayload is the composition of an IME lifecycle event. Text positions
// are UTF-8 byte offsets.
type IMEPayload struct {
	State     gpucontext.IMEState
	Committed string
}

// --- Platform side ---

// XIM returns the window's XIM client, created on first use. wake makes the
// event loop run soon; the client calls it when the app changes what it
// wants, from any goroutine.
func (p *Platform) XIM(wake func()) *XIMController {
	if c := p.xim.Load(); c != nil {
		return (*XIMController)(c)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if c := p.xim.Load(); c != nil {
		return (*XIMController)(c)
	}
	if p.conn == nil || p.primary == nil {
		return nil
	}
	w := p.primary
	t := &ximTransport{conn: p.conn}
	c := newXIMClient(t, w.window,
		func(e PlatformEvent) { w.queueEvent(e) },
		func(ev *KeyEvent, press bool) {
			p.noteEventTime(keyEventOf(ev, press))
			p.handleKeyEvent(w, ev.Detail, ev.State, press)
		},
		p.ScaleFactor,
	)
	c.wake = wake
	// The window may have the focus already; later FocusIn and FocusOut
	// events keep this up to date.
	c.windowFocused = p.conn.inputFocus() == w.window
	t.client = c
	p.xim.Store(c)
	return (*XIMController)(c)
}

func keyEventOf(ev *KeyEvent, press bool) Event {
	if press {
		return &KeyPressEvent{KeyEvent: *ev}
	}
	return &KeyReleaseEvent{KeyEvent: *ev}
}

// XIMController is the gpucontext.IMEController face of the XIM client. Its
// methods are safe from any goroutine.
type XIMController ximClient

func (x *XIMController) client() *ximClient { return (*ximClient)(x) }

func (x *XIMController) SetIMEEnabled(enabled bool) { x.client().SetIMEEnabled(enabled) }

func (x *XIMController) SetIMECursorArea(area gpucontext.IMECursorArea) {
	x.client().SetIMECursorArea(area)
}

func (x *XIMController) CancelIME() { x.client().CancelIME() }

// filterXIMEvent gives the XIM client the events it needs, before the
// platform handles them, and reports whether the client took the event:
// the transport's own messages, and the key events it forwards to the
// server. Focus changes are watched and passed on.
func (p *Platform) filterXIMEvent(event Event) bool {
	c := p.xim.Load()
	if c == nil {
		return false
	}
	t := c.io.(*ximTransport)
	switch e := event.(type) {
	case *ClientMessageEvent:
		return t.handleClientMessage(e)
	case *DestroyNotifyEvent:
		if t.serverComm != 0 && e.Window == t.serverComm {
			c.serverGone()
			return true
		}
	case *KeyPressEvent:
		return c.filterKey(&e.KeyEvent, true)
	case *KeyReleaseEvent:
		return c.filterKey(&e.KeyEvent, false)
	case *FocusInEvent:
		if e.Detail != 5 && e.Detail != 6 && focusModeIsChange(e.Mode) {
			c.setWindowFocus(true)
		}
	case *FocusOutEvent:
		if e.Detail != 5 && e.Detail != 6 && focusModeIsChange(e.Mode) {
			c.setWindowFocus(false)
		}
	}
	return false
}

// syncXIM applies IMEController calls made since the last event loop turn.
func (p *Platform) syncXIM() {
	if c := p.xim.Load(); c != nil {
		c.syncIfDirty()
	}
}

// closeXIM disconnects from the input method server.
func (p *Platform) closeXIM() {
	if c := p.xim.Load(); c != nil {
		c.close()
	}
}

// inputFocus returns the window that has the keyboard focus, 0 on error.
func (c *Connection) inputFocus() ResourceID {
	e := NewEncoder(c.byteOrder)
	e.PutUint8(OpcodeGetInputFocus)
	e.PutUint8(0)
	e.PutUint16(1)
	reply, err := c.sendRequestWithReply(e.Bytes())
	if err != nil || len(reply) < 12 {
		return 0
	}
	d := NewDecoder(c.byteOrder, reply[8:12])
	focus, _ := d.Uint32()
	return ResourceID(focus)
}

// --- X transport ---

// The "X Transport Specification" of XIM: the client creates a window for
// the server to talk to and announces it with an _XIM_XCONNECT client
// message to the window that owns the server's selection ("@server=ibus");
// the server answers with its own window and the transport version. Up to
// 20 bytes travel in one _XIM_PROTOCOL client message; more travel in a
// property whose name a format-32 _XIM_PROTOCOL message gives, or as
// _XIM_MOREDATA pieces with the last in _XIM_PROTOCOL.

// ximCMDataSize is the data a format-8 client message carries.
const ximCMDataSize = 20

// ximPropertyAtoms is how many property names large messages rotate
// through, so one the server has not read yet is not overwritten.
const ximPropertyAtoms = 16

type ximTransport struct {
	conn   *Connection
	client *ximClient

	server     ResourceID // owner of the server's selection
	serverComm ResourceID // the server's communication window
	comm       ResourceID // ours
	major      uint32     // transport version the server chose
	minor      uint32

	xconnect, protocol, moredata Atom
	props                        [ximPropertyAtoms]Atom
	nextProp                     int

	recv []byte // _XIM_MOREDATA pieces of a message
}

var errNoXIMServer = errors.New("x11: no XIM server")

// start finds the server XMODIFIERS names and opens the transport.
func (t *ximTransport) start() error {
	name, ok := ximServerName(os.Getenv("XMODIFIERS"))
	if !ok {
		return fmt.Errorf("%w: XMODIFIERS says @im=none", errNoXIMServer)
	}
	server, err := t.findServer(name)
	if err != nil {
		return err
	}
	atoms, err := t.conn.InternAtoms(ximAtomNames())
	if err != nil {
		return err
	}
	t.xconnect, t.protocol, t.moredata = atoms["_XIM_XCONNECT"], atoms["_XIM_PROTOCOL"], atoms["_XIM_MOREDATA"]
	for i := range t.props {
		t.props[i] = atoms[ximPropertyName(i)]
	}

	t.comm = t.conn.GenerateID()
	if _, err := t.conn.sendRequest(createInputOnlyWindowRequest(t.conn.byteOrder, t.comm, t.conn.RootWindow())); err != nil {
		t.comm = 0
		return err
	}
	t.server = server
	return t.conn.SendClientMessageDirect(server, server, t.xconnect, uint32(t.comm), 0, 0, 0, 0)
}

func ximAtomNames() []string {
	names := make([]string, 0, 3+ximPropertyAtoms)
	names = append(names, "_XIM_XCONNECT", "_XIM_PROTOCOL", "_XIM_MOREDATA")
	for i := range ximPropertyAtoms {
		names = append(names, ximPropertyName(i))
	}
	return names
}

func ximPropertyName(i int) string { return fmt.Sprintf("_TROGON_XIM_DATA_%d", i) }

// findServer returns the window that owns the selection of the named
// server, or of the first one registered when name is "".
func (t *ximTransport) findServer(name string) (ResourceID, error) {
	serversAtom, err := t.conn.InternAtom("XIM_SERVERS", true)
	if err != nil || serversAtom == AtomNone {
		return 0, errNoXIMServer
	}
	data, _, _, err := t.conn.GetProperty(t.conn.RootWindow(), serversAtom, AtomAtom, 0, 1024, false)
	if err != nil {
		return 0, err
	}
	d := NewDecoder(t.conn.byteOrder, data)
	for range len(data) / 4 {
		v, _ := d.Uint32()
		atomName, err := t.conn.GetAtomName(Atom(v))
		if err != nil {
			continue
		}
		server, ok := strings.CutPrefix(atomName, "@server=")
		if !ok || (name != "" && server != name) {
			continue
		}
		owner, err := t.conn.GetSelectionOwner(Atom(v))
		if err == nil && owner != 0 {
			return owner, nil
		}
	}
	if name == "" {
		return 0, errNoXIMServer
	}
	return 0, fmt.Errorf("%w named %q", errNoXIMServer, name)
}

// createInputOnlyWindowRequest encodes a CreateWindow of an unmapped 1x1
// InputOnly window, which only receives client messages.
func createInputOnlyWindowRequest(bo ByteOrder, id, parent ResourceID) []byte {
	e := NewEncoder(bo)
	e.PutUint8(OpcodeCreateWindow)
	e.PutUint8(0)  // depth: CopyFromParent
	e.PutUint16(8) // request length
	e.PutUint32(uint32(id))
	e.PutUint32(uint32(parent))
	e.PutInt16(0)  // x
	e.PutInt16(0)  // y
	e.PutUint16(1) // width
	e.PutUint16(1) // height
	e.PutUint16(0) // border width
	e.PutUint16(2) // class: InputOnly
	e.PutUint32(0) // visual: CopyFromParent
	e.PutUint32(0) // value mask
	return e.Bytes()
}

// selectInputRequest encodes a ChangeWindowAttributes that sets this
// client's event mask on a window, another client's too.
func selectInputRequest(bo ByteOrder, window ResourceID, mask uint32) []byte {
	e := NewEncoder(bo)
	e.PutUint8(OpcodeChangeWindowAttrs)
	e.PutUint8(0)
	e.PutUint16(4)
	e.PutUint32(uint32(window))
	e.PutUint32(CWEventMask)
	e.PutUint32(mask)
	return e.Bytes()
}

// format8ClientMessageRequest encodes a SendEvent of a format-8 client
// message with up to 20 bytes of data.
func format8ClientMessageRequest(bo ByteOrder, window, target ResourceID, msgType Atom, data []byte) []byte {
	ev := make([]byte, 32)
	ev[0] = EventClientMessage
	ev[1] = 8
	putUint32LE(ev[4:8], uint32(window))
	putUint32LE(ev[8:12], uint32(msgType))
	copy(ev[12:32], data)

	e := NewEncoder(bo)
	e.PutUint8(OpcodeSendEvent)
	e.PutUint8(0)
	e.PutUint16(11)
	e.PutUint32(uint32(target))
	e.PutUint32(0) // event mask: the client that created target
	e.PutBytes(ev)
	return e.Bytes()
}

// send delivers a packet to the server's window.
func (t *ximTransport) send(packet []byte) error {
	if t.serverComm == 0 {
		return errNoXIMServer
	}
	if len(packet) <= ximCMDataSize {
		_, err := t.conn.sendRequest(format8ClientMessageRequest(t.conn.byteOrder, t.serverComm, t.serverComm, t.protocol, packet))
		return err
	}
	if t.major == 0 && t.minor == 1 {
		// only-CM & multi-CM: 20-byte pieces, the last as _XIM_PROTOCOL.
		for len(packet) > ximCMDataSize {
			if _, err := t.conn.sendRequest(format8ClientMessageRequest(t.conn.byteOrder, t.serverComm, t.serverComm, t.moredata, packet[:ximCMDataSize])); err != nil {
				return err
			}
			packet = packet[ximCMDataSize:]
		}
		_, err := t.conn.sendRequest(format8ClientMessageRequest(t.conn.byteOrder, t.serverComm, t.serverComm, t.protocol, packet))
		return err
	}
	// Property-with-CM.
	prop := t.props[t.nextProp]
	t.nextProp = (t.nextProp + 1) % len(t.props)
	if err := t.conn.ChangeProperty(t.serverComm, prop, AtomString, 8, PropModeReplace, packet); err != nil {
		return err
	}
	return t.conn.SendClientMessageDirect(t.serverComm, t.serverComm, t.protocol, uint32(len(packet)), uint32(prop), 0, 0, 0)
}

// stop destroys our window; the server notices the client is gone.
func (t *ximTransport) stop() {
	if t.comm != 0 {
		_ = t.conn.DestroyWindow(t.comm)
	}
	t.comm, t.server, t.serverComm, t.recv = 0, 0, 0, nil
}

// handleClientMessage takes the client messages sent to our window.
func (t *ximTransport) handleClientMessage(e *ClientMessageEvent) bool {
	if t.comm == 0 || e.Window != t.comm {
		return false
	}
	switch {
	case e.Type == t.xconnect && e.Format == 32:
		d := e.Data32()
		t.serverComm, t.major, t.minor = ResourceID(d[0]), d[1], d[2]
		// Learn when the server goes away.
		_, _ = t.conn.sendRequest(selectInputRequest(t.conn.byteOrder, t.serverComm, EventMaskStructureNotify))
		t.client.transportReady()
	case e.Type == t.moredata && e.Format == 8:
		t.recv = append(t.recv, e.Data[:]...)
	case e.Type == t.protocol && e.Format == 8:
		t.recv = append(t.recv, e.Data[:]...)
		data := t.recv
		t.recv = nil
		t.deliver(data)
	case e.Type == t.protocol && e.Format == 32:
		d := e.Data32()
		length, prop := d[0], Atom(d[1])
		data, _, _, err := t.conn.GetProperty(t.comm, prop, AtomNone, 0, (length+3)/4, true)
		if err != nil {
			logger().Debug("XIM property read failed", "err", err)
			return true
		}
		t.deliver(data[:min(len(data), int(length))])
	}
	return true
}

func (t *ximTransport) deliver(data []byte) {
	msgs, err := parseXIMPackets(data)
	if err != nil {
		logger().Debug("XIM packet truncated", "err", err)
	}
	for _, m := range msgs {
		t.client.handle(m)
	}
}
