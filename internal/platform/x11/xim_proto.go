//go:build linux

package x11

import (
	"encoding/binary"
	"errors"
)

// The X Input Method protocol (XIM 1.0, "The Input Method Protocol",
// X Consortium Standard), client side: the messages a client sends to an
// input method server and parses from it. Every packet starts with a 4-byte
// header: major opcode, minor opcode and the length of the data that follows
// in 4-byte units. The client announces its byte order in XIM_CONNECT; this
// client always speaks little-endian.

// XIM major opcodes.
const (
	ximConnect                 = 1
	ximConnectReply            = 2
	ximDisconnect              = 3
	ximDisconnectReply         = 4
	ximError                   = 20
	ximOpen                    = 30
	ximOpenReply               = 31
	ximClose                   = 32
	ximCloseReply              = 33
	ximRegisterTriggerKeys     = 34
	ximTriggerNotify           = 35
	ximTriggerNotifyReply      = 36
	ximSetEventMask            = 37
	ximEncodingNegotiation     = 38
	ximEncodingNegotiationRepl = 39
	ximQueryExtension          = 40
	ximQueryExtensionReply     = 41
	ximGetIMValues             = 44
	ximGetIMValuesReply        = 45
	ximCreateIC                = 50
	ximCreateICReply           = 51
	ximDestroyIC               = 52
	ximDestroyICReply          = 53
	ximSetICValues             = 54
	ximSetICValuesReply        = 55
	ximGetICValues             = 56
	ximGetICValuesReply        = 57
	ximSetICFocus              = 58
	ximUnsetICFocus            = 59
	ximForwardEvent            = 60
	ximSync                    = 61
	ximSyncReply               = 62
	ximCommit                  = 63
	ximResetIC                 = 64
	ximResetICReply            = 65
	ximGeometry                = 70
	ximStrConversion           = 71
	ximPreeditStart            = 73
	ximPreeditStartReply       = 74
	ximPreeditDraw             = 75
	ximPreeditCaret            = 76
	ximPreeditCaretReply       = 77
	ximPreeditDone             = 78
	ximStatusStart             = 79
	ximStatusDraw              = 80
	ximStatusDone              = 81
	ximPreeditStateMsg         = 82
)

// Input styles (XIMStyle).
const (
	ximPreeditArea      = 0x0001
	ximPreeditCallbacks = 0x0002
	ximPreeditPosition  = 0x0004
	ximPreeditNothing   = 0x0008
	ximPreeditNone      = 0x0010
	ximStatusArea       = 0x0100
	ximStatusCallbacks  = 0x0200
	ximStatusNothing    = 0x0400
	ximStatusNone       = 0x0800
)

// Flags of XIM_FORWARD_EVENT and XIM_COMMIT.
const (
	ximFlagSynchronous = 0x0001
	ximLookupChars     = 0x0002
	ximLookupKeySym    = 0x0004
)

// XIM_PREEDIT_DRAW status bits.
const (
	ximPreeditNoString   = 0x1
	ximPreeditNoFeedback = 0x2
)

// XIMFeedback bits of the preedit text.
const (
	ximFeedbackReverse   = 0x001
	ximFeedbackUnderline = 0x002
	ximFeedbackHighlight = 0x004
)

// XIMCaretDirection values of XIM_PREEDIT_CARET.
const (
	ximForwardChar      = 0
	ximBackwardChar     = 1
	ximLineStart        = 8
	ximLineEnd          = 9
	ximAbsolutePosition = 10
	ximDontChange       = 11
)

// X core event masks an input method asks to be forwarded.
const (
	xKeyPressMask   = 0x1
	xKeyReleaseMask = 0x2
)

// Names of the IM and IC attributes this client uses.
const (
	ximAttrQueryInputStyle   = "queryInputStyle"
	xicAttrInputStyle        = "inputStyle"
	xicAttrClientWindow      = "clientWindow"
	xicAttrFocusWindow       = "focusWindow"
	xicAttrPreeditAttributes = "preeditAttributes"
	xicAttrSpotLocation      = "spotLocation"
)

var errXIMShort = errors.New("x11: XIM message too short")

var le = binary.LittleEndian

// ximPad is Pad(n) of the protocol: the bytes that round n up to 4.
func ximPad(n int) int { return (4 - n%4) % 4 }

// ximPacket frames a message: header plus data padded to 4 bytes.
func ximPacket(major, minor uint8, data []byte) []byte {
	n := len(data) + ximPad(len(data))
	buf := make([]byte, 4+n)
	buf[0], buf[1] = major, minor
	le.PutUint16(buf[2:], uint16(n/4))
	copy(buf[4:], data)
	return buf
}

// ximMessage is one received packet.
type ximMessage struct {
	major, minor uint8
	data         []byte
}

// parseXIMPackets splits received bytes into packets. Trailing zero padding,
// which a ClientMessage carries after a short packet, is ignored.
func parseXIMPackets(buf []byte) ([]ximMessage, error) {
	var msgs []ximMessage
	for len(buf) >= 4 {
		if buf[0] == 0 {
			break // padding
		}
		n := 4 * int(le.Uint16(buf[2:]))
		if len(buf) < 4+n {
			return msgs, errXIMShort
		}
		msgs = append(msgs, ximMessage{major: buf[0], minor: buf[1], data: buf[4 : 4+n]})
		buf = buf[4+n:]
	}
	return msgs, nil
}

// ximWriter builds message data.
type ximWriter struct{ b []byte }

func (w *ximWriter) u8(v uint8)   { w.b = append(w.b, v) }
func (w *ximWriter) u16(v uint16) { w.b = le.AppendUint16(w.b, v) }
func (w *ximWriter) u32(v uint32) { w.b = le.AppendUint32(w.b, v) }
func (w *ximWriter) bytes(v []byte) {
	w.b = append(w.b, v...)
}
func (w *ximWriter) pad(n int) { w.b = append(w.b, make([]byte, ximPad(n))...) }

// ximReader reads message data; reads past the end yield zero and set err.
type ximReader struct {
	b   []byte
	err error
}

func (r *ximReader) take(n int) []byte {
	if n < 0 || len(r.b) < n {
		r.err = errXIMShort
		r.b = nil
		return make([]byte, max(n, 0))
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}
func (r *ximReader) u16() uint16 { return le.Uint16(r.take(2)) }
func (r *ximReader) u32() uint32 { return le.Uint32(r.take(4)) }
func (r *ximReader) skip(n int)  { r.take(n) }

// encodeXIMConnect is XIM_CONNECT: little-endian, protocol 1.0, no
// authentication.
func encodeXIMConnect() []byte {
	var w ximWriter
	w.u8('l')
	w.u8(0)
	w.u16(1) // major protocol version
	w.u16(0) // minor protocol version
	w.u16(0) // authentication protocol names
	return ximPacket(ximConnect, 0, w.b)
}

// encodeXIMOpen is XIM_OPEN with a locale name (STR: length byte, text).
func encodeXIMOpen(locale string) []byte {
	if len(locale) > 255 {
		locale = locale[:255]
	}
	var w ximWriter
	w.u8(uint8(len(locale)))
	w.bytes([]byte(locale))
	return ximPacket(ximOpen, 0, w.b)
}

// ximOpenResult is the attribute dictionary of XIM_OPEN_REPLY: names to IDs.
type ximOpenResult struct {
	imID    uint16
	imAttrs map[string]uint16
	icAttrs map[string]uint16
}

func parseXIMOpenReply(data []byte) (ximOpenResult, error) {
	r := ximReader{b: data}
	reply := ximOpenResult{imID: r.u16()}
	n := int(r.u16())
	reply.imAttrs = parseXIMAttrList(r.take(n))
	m := int(r.u16())
	r.skip(2)
	reply.icAttrs = parseXIMAttrList(r.take(m))
	return reply, r.err
}

// parseXIMAttrList reads a LISTofXIMATTR (or XICATTR): ID, type, name.
func parseXIMAttrList(data []byte) map[string]uint16 {
	attrs := map[string]uint16{}
	r := ximReader{b: data}
	for len(r.b) >= 6 && r.err == nil {
		id := r.u16()
		r.skip(2) // value type
		n := int(r.u16())
		name := string(r.take(n))
		r.skip(ximPad(2 + n))
		if r.err == nil {
			attrs[name] = id
		}
	}
	return attrs
}

// encodeXIMEncodingNegotiation offers the encodings by name, the first the
// preferred one.
func encodeXIMEncodingNegotiation(imID uint16, encodings []string) []byte {
	var list ximWriter
	for _, e := range encodings {
		list.u8(uint8(len(e)))
		list.bytes([]byte(e))
	}
	var w ximWriter
	w.u16(imID)
	w.u16(uint16(len(list.b)))
	w.bytes(list.b)
	w.pad(len(list.b))
	w.u16(0) // no encodings by detailed data
	w.u16(0)
	return ximPacket(ximEncodingNegotiation, 0, w.b)
}

// parseXIMEncodingNegotiationReply returns the index of the chosen encoding,
// -1 for the default COMPOUND_TEXT.
func parseXIMEncodingNegotiationReply(data []byte) (int, error) {
	r := ximReader{b: data}
	r.skip(2) // input-method-ID
	r.skip(2) // category
	index := int16(r.u16())
	return int(index), r.err
}

// encodeXIMGetIMValues asks for IM attribute values by ID.
func encodeXIMGetIMValues(imID uint16, ids ...uint16) []byte {
	var w ximWriter
	w.u16(imID)
	w.u16(uint16(2 * len(ids)))
	for _, id := range ids {
		w.u16(id)
	}
	w.pad(2 * len(ids))
	return ximPacket(ximGetIMValues, 0, w.b)
}

// parseXIMStyles finds the XIMStyles value of an attribute in an
// XIM_GET_IM_VALUES_REPLY.
func parseXIMStyles(data []byte, id uint16) ([]uint32, error) {
	r := ximReader{b: data}
	r.skip(2) // input-method-ID
	n := int(r.u16())
	list := ximReader{b: r.take(n)}
	if r.err != nil {
		return nil, r.err
	}
	for len(list.b) >= 4 && list.err == nil {
		attr := list.u16()
		size := int(list.u16())
		value := ximReader{b: list.take(size)}
		list.skip(ximPad(size))
		if attr != id {
			continue
		}
		count := int(value.u16())
		value.skip(2)
		styles := make([]uint32, 0, count)
		for range count {
			styles = append(styles, value.u32())
		}
		return styles, value.err
	}
	return nil, errors.New("x11: XIM server did not report its input styles")
}

// chooseXIMStyle picks the input style: on-the-spot preedit through
// callbacks, which the app draws, before over-the-spot, where the server
// draws it, before root window or none. 0 means none of them is offered.
func chooseXIMStyle(offered []uint32) uint32 {
	preferred := []uint32{
		ximPreeditCallbacks | ximStatusNothing,
		ximPreeditCallbacks | ximStatusNone,
		ximPreeditPosition | ximStatusNothing,
		ximPreeditPosition | ximStatusNone,
		ximPreeditNothing | ximStatusNothing,
		ximPreeditNothing | ximStatusNone,
		ximPreeditNone | ximStatusNone,
	}
	for _, want := range preferred {
		for _, s := range offered {
			if s == want {
				return s
			}
		}
	}
	return 0
}

// ximICAttribute is one XICATTRIBUTE: an attribute ID and its value.
type ximICAttribute struct {
	id    uint16
	value []byte
}

func encodeXIMICAttributes(attrs []ximICAttribute) []byte {
	var w ximWriter
	for _, a := range attrs {
		w.u16(a.id)
		w.u16(uint16(len(a.value)))
		w.bytes(a.value)
		w.pad(len(a.value))
	}
	return w.b
}

func ximCard32(v uint32) []byte { return le.AppendUint32(nil, v) }

// ximPoint is an XPoint value: two INT16.
func ximPoint(x, y int16) []byte {
	b := le.AppendUint16(nil, uint16(x))
	return le.AppendUint16(b, uint16(y))
}

func encodeXIMCreateIC(imID uint16, attrs []ximICAttribute) []byte {
	list := encodeXIMICAttributes(attrs)
	var w ximWriter
	w.u16(imID)
	w.u16(uint16(len(list)))
	w.bytes(list)
	return ximPacket(ximCreateIC, 0, w.b)
}

func encodeXIMSetICValues(imID, icID uint16, attrs []ximICAttribute) []byte {
	list := encodeXIMICAttributes(attrs)
	var w ximWriter
	w.u16(imID)
	w.u16(icID)
	w.u16(uint16(len(list)))
	w.u16(0)
	w.bytes(list)
	return ximPacket(ximSetICValues, 0, w.b)
}

// encodeXIMIC is a message that carries only the IM and IC IDs:
// XIM_SET_IC_FOCUS, XIM_UNSET_IC_FOCUS, XIM_RESET_IC, XIM_SYNC_REPLY,
// XIM_PREEDIT_START_REPLY without its value, XIM_DESTROY_IC.
func encodeXIMIC(major uint8, imID, icID uint16) []byte {
	var w ximWriter
	w.u16(imID)
	w.u16(icID)
	return ximPacket(major, 0, w.b)
}

// encodeXIMPreeditStartReply answers XIM_PREEDIT_START: no length limit.
func encodeXIMPreeditStartReply(imID, icID uint16) []byte {
	var w ximWriter
	w.u16(imID)
	w.u16(icID)
	w.u32(0xffffffff) // -1: unlimited
	return ximPacket(ximPreeditStartReply, 0, w.b)
}

func encodeXIMPreeditCaretReply(imID, icID uint16, position int32) []byte {
	var w ximWriter
	w.u16(imID)
	w.u16(icID)
	w.u32(uint32(position))
	return ximPacket(ximPreeditCaretReply, 0, w.b)
}

func encodeXIMDisconnect() []byte { return ximPacket(ximDisconnect, 0, nil) }

// encodeXIMForwardEvent forwards a key event, in the core protocol's 32-byte
// wire form, to the server.
func encodeXIMForwardEvent(imID, icID, flag uint16, ev *KeyEvent, press bool) []byte {
	var w ximWriter
	w.u16(imID)
	w.u16(icID)
	w.u16(flag)
	w.u16(0) // serial number, high 16 bits of the event's sequence
	w.bytes(encodeKeyEventWire(ev, press))
	return ximPacket(ximForwardEvent, 0, w.b)
}

// encodeKeyEventWire writes a KeyPress or KeyRelease in core wire form,
// little-endian.
func encodeKeyEventWire(ev *KeyEvent, press bool) []byte {
	b := make([]byte, 32)
	b[0] = EventKeyRelease
	if press {
		b[0] = EventKeyPress
	}
	b[1] = ev.Detail
	le.PutUint16(b[2:], ev.Sequence)
	le.PutUint32(b[4:], uint32(ev.Time))
	le.PutUint32(b[8:], uint32(ev.Root))
	le.PutUint32(b[12:], uint32(ev.Event))
	le.PutUint32(b[16:], uint32(ev.Child))
	le.PutUint16(b[20:], uint16(ev.RootX))
	le.PutUint16(b[22:], uint16(ev.RootY))
	le.PutUint16(b[24:], uint16(ev.EventX))
	le.PutUint16(b[26:], uint16(ev.EventY))
	le.PutUint16(b[28:], ev.State)
	if ev.SameScreen {
		b[30] = 1
	}
	return b
}

// decodeKeyEventWire reads a KeyPress or KeyRelease in core wire form. ok is
// false for another event.
func decodeKeyEventWire(b []byte) (ev KeyEvent, press, ok bool) {
	if len(b) < 32 {
		return KeyEvent{}, false, false
	}
	switch b[0] &^ 0x80 {
	case EventKeyPress:
		press = true
	case EventKeyRelease:
	default:
		return KeyEvent{}, false, false
	}
	return KeyEvent{
		Detail:     b[1],
		Sequence:   le.Uint16(b[2:]),
		Time:       Timestamp(le.Uint32(b[4:])),
		Root:       ResourceID(le.Uint32(b[8:])),
		Event:      ResourceID(le.Uint32(b[12:])),
		Child:      ResourceID(le.Uint32(b[16:])),
		RootX:      int16(le.Uint16(b[20:])),
		RootY:      int16(le.Uint16(b[22:])),
		EventX:     int16(le.Uint16(b[24:])),
		EventY:     int16(le.Uint16(b[26:])),
		State:      le.Uint16(b[28:]),
		SameScreen: b[30] != 0,
	}, press, true
}

// ximForward is a received XIM_FORWARD_EVENT.
type ximForward struct {
	flag  uint16
	event KeyEvent
	press bool
	isKey bool
}

func parseXIMForwardEvent(data []byte) (ximForward, error) {
	r := ximReader{b: data}
	r.skip(4) // IM and IC IDs
	f := ximForward{flag: r.u16()}
	r.skip(2) // serial number
	f.event, f.press, f.isKey = decodeKeyEventWire(r.take(32))
	return f, r.err
}

// ximCommitMsg is a received XIM_COMMIT.
type ximCommitMsg struct {
	flag   uint16
	keysym Keysym
	text   []byte // in the negotiated encoding
}

func parseXIMCommit(data []byte) (ximCommitMsg, error) {
	r := ximReader{b: data}
	r.skip(4) // IM and IC IDs
	c := ximCommitMsg{flag: r.u16()}
	if c.flag&ximLookupKeySym != 0 {
		r.skip(2)
		c.keysym = Keysym(r.u32())
	}
	if c.flag&ximLookupChars != 0 {
		n := int(r.u16())
		c.text = r.take(n)
	}
	return c, r.err
}

// ximPreeditDrawMsg is a received XIM_PREEDIT_DRAW. Positions count
// characters.
type ximPreeditDrawMsg struct {
	caret, chgFirst, chgLength int32
	status                     uint32
	text                       []byte // in the negotiated encoding
	feedback                   []uint32
}

func parseXIMPreeditDraw(data []byte) (ximPreeditDrawMsg, error) {
	r := ximReader{b: data}
	r.skip(4) // IM and IC IDs
	d := ximPreeditDrawMsg{
		caret:     int32(r.u32()),
		chgFirst:  int32(r.u32()),
		chgLength: int32(r.u32()),
		status:    r.u32(),
	}
	n := int(r.u16())
	d.text = r.take(n)
	r.skip(ximPad(2 + n))
	m := int(r.u16())
	r.skip(2)
	fb := ximReader{b: r.take(m)}
	for len(fb.b) >= 4 {
		d.feedback = append(d.feedback, fb.u32())
	}
	return d, r.err
}

// ximPreeditCaretMsg is a received XIM_PREEDIT_CARET.
type ximPreeditCaretMsg struct {
	position  int32
	direction uint32
}

func parseXIMPreeditCaret(data []byte) (ximPreeditCaretMsg, error) {
	r := ximReader{b: data}
	r.skip(4) // IM and IC IDs
	c := ximPreeditCaretMsg{position: int32(r.u32()), direction: r.u32()}
	r.skip(4) // style
	return c, r.err
}

// parseXIMEventMask reads XIM_SET_EVENT_MASK: forward and synchronous masks.
func parseXIMEventMask(data []byte) (forward, sync uint32, err error) {
	r := ximReader{b: data}
	r.skip(4) // IM and IC IDs
	forward, sync = r.u32(), r.u32()
	return forward, sync, r.err
}

// parseXIMError reads XIM_ERROR: the error code and its detail text.
func parseXIMError(data []byte) (code uint16, detail string) {
	r := ximReader{b: data}
	r.skip(6) // IM and IC IDs, flag
	code = r.u16()
	n := int(r.u16())
	r.skip(2) // detail type
	return code, string(r.take(n))
}

// parseXIMIDs reads the IM and IC IDs that start most messages.
func parseXIMIDs(data []byte) (imID, icID uint16) {
	r := ximReader{b: data}
	return r.u16(), r.u16()
}
