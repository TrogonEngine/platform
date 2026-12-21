//go:build linux

package x11

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"github.com/gogpu/gpucontext"
)

// fakeXIMIO records what the client sends.
type fakeXIMIO struct {
	starts   int
	startErr error
	stops    int
	sent     []ximMessage
}

func (f *fakeXIMIO) start() error { f.starts++; return f.startErr }
func (f *fakeXIMIO) stop()        { f.stops++ }
func (f *fakeXIMIO) send(packet []byte) error {
	msgs, err := parseXIMPackets(packet)
	if err != nil || len(msgs) != 1 {
		return errors.New("bad packet")
	}
	f.sent = append(f.sent, msgs[0])
	return nil
}

// take returns the messages sent since the last take.
func (f *fakeXIMIO) take() []ximMessage {
	sent := f.sent
	f.sent = nil
	return sent
}

func majors(msgs []ximMessage) []uint8 {
	out := make([]uint8, len(msgs))
	for i, m := range msgs {
		out[i] = m.major
	}
	return out
}

type ximHarness struct {
	t      *testing.T
	io     *fakeXIMIO
	c      *ximClient
	events []PlatformEvent
	keys   []KeyEvent
}

func newXIMHarness(t *testing.T) *ximHarness {
	h := &ximHarness{t: t, io: &fakeXIMIO{}}
	h.c = newXIMClient(h.io, 0x400001,
		func(e PlatformEvent) { h.events = append(h.events, e) },
		func(ev *KeyEvent, _ bool) { h.keys = append(h.keys, *ev) },
		func() float64 { return 2 })
	return h
}

func (h *ximHarness) takeEvents() []PlatformEvent {
	e := h.events
	h.events = nil
	return e
}

// serve hands the client a message from the server.
func (h *ximHarness) serve(major uint8, data []byte) {
	h.t.Helper()
	msgs, err := parseXIMPackets(ximPacket(major, 0, data))
	if err != nil || len(msgs) != 1 {
		h.t.Fatalf("bad server packet %d", major)
	}
	h.c.handle(msgs[0])
}

func (h *ximHarness) expectSent(want ...uint8) []ximMessage {
	h.t.Helper()
	sent := h.io.take()
	if got := majors(sent); !reflect.DeepEqual(got, append([]uint8{}, want...)) {
		h.t.Fatalf("sent %v, want %v", got, want)
	}
	return sent
}

func le16(v ...uint16) []byte {
	var b []byte
	for _, x := range v {
		b = le.AppendUint16(b, x)
	}
	return b
}

func le32(v ...uint32) []byte {
	var b []byte
	for _, x := range v {
		b = le.AppendUint32(b, x)
	}
	return b
}

func cat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func attrList(names map[uint16]string) []byte {
	var w ximWriter
	for id := uint16(0); id < 16; id++ {
		name, ok := names[id]
		if !ok {
			continue
		}
		w.u16(id)
		w.u16(0) // type
		w.u16(uint16(len(name)))
		w.bytes([]byte(name))
		w.pad(2 + len(name))
	}
	return w.b
}

const (
	testIM = 3
	testIC = 9
)

// ready brings the client to a focused input context, the server choosing
// COMPOUND_TEXT and offering on-the-spot preedit.
func (h *ximHarness) ready() {
	h.t.Helper()
	h.t.Setenv("LANG", "pt_BR.UTF-8")
	h.t.Setenv("LC_ALL", "")
	h.t.Setenv("LC_CTYPE", "")
	h.c.SetIMEEnabled(true)
	h.c.setWindowFocus(true)
	if h.io.starts != 1 || h.c.state != ximConnecting {
		h.t.Fatalf("enable did not start the transport: starts %d, state %d", h.io.starts, h.c.state)
	}
	h.c.transportReady()
	h.expectSent(ximConnect)

	h.serve(ximConnectReply, le16(1, 0))
	open := h.expectSent(ximOpen)
	if got := string(open[0].data[1 : 1+open[0].data[0]]); got != "pt_BR" {
		h.t.Errorf("XIM_OPEN locale %q, want pt_BR", got)
	}

	imAttrs := attrList(map[uint16]string{1: ximAttrQueryInputStyle})
	icAttrs := attrList(map[uint16]string{
		2: xicAttrInputStyle, 3: xicAttrClientWindow, 4: xicAttrFocusWindow,
		5: xicAttrPreeditAttributes, 6: xicAttrSpotLocation,
	})
	h.serve(ximOpenReply, cat(le16(testIM, uint16(len(imAttrs))), imAttrs, le16(uint16(len(icAttrs)), 0), icAttrs))
	neg := h.expectSent(ximEncodingNegotiation)
	if !bytes.Contains(neg[0].data, []byte("\x05UTF-8\x0dCOMPOUND_TEXT")) {
		h.t.Errorf("encoding negotiation offers %q", neg[0].data)
	}

	h.serve(ximEncodingNegotiationRepl, le16(testIM, 0, 1, 0))
	get := h.expectSent(ximGetIMValues)
	if !bytes.Equal(get[0].data[:6], le16(testIM, 2, 1)) {
		h.t.Errorf("XIM_GET_IM_VALUES = % x", get[0].data)
	}

	styles := cat(le16(2, 0), le32(ximPreeditPosition|ximStatusNothing, ximPreeditCallbacks|ximStatusNothing))
	h.serve(ximGetIMValuesReply, cat(le16(testIM, uint16(4+len(styles))), le16(1, uint16(len(styles))), styles))
	create := h.expectSent(ximCreateIC)
	want := cat(le16(testIM, 24),
		le16(2, 4), le32(ximPreeditCallbacks|ximStatusNothing),
		le16(3, 4), le32(0x400001),
		le16(4, 4), le32(0x400001))
	if !bytes.Equal(create[0].data, want) {
		h.t.Errorf("XIM_CREATE_IC = % x\nwant           % x", create[0].data, want)
	}

	h.serve(ximCreateICReply, le16(testIM, testIC))
	focus := h.expectSent(ximSetICFocus)
	if !bytes.Equal(focus[0].data, le16(testIM, testIC)) {
		h.t.Errorf("XIM_SET_IC_FOCUS = % x", focus[0].data)
	}
	if h.c.state != ximReady || h.c.utf8 {
		h.t.Fatalf("state %d utf8 %v after XIM_CREATE_IC_REPLY", h.c.state, h.c.utf8)
	}
}

func TestXIMHandshake(t *testing.T) {
	h := newXIMHarness(t)
	h.ready()
	if got := h.takeEvents(); len(got) != 0 {
		t.Errorf("events during the handshake: %+v", got)
	}
}

func TestXIMSpotLocation(t *testing.T) {
	h := newXIMHarness(t)
	h.ready()
	h.c.SetIMECursorArea(gpucontext.IMECursorArea{X: 10, Y: 20, Width: 2, Height: 16})
	h.c.syncIfDirty()
	sent := h.expectSent(ximSetICValues)
	// preeditAttributes (5) nesting spotLocation (6) = the caret's bottom
	// left at scale 2: (20, 72).
	want := cat(le16(testIM, testIC, 12, 0), le16(5, 8), le16(6, 4), le16(20, 72))
	if !bytes.Equal(sent[0].data, want) {
		t.Errorf("XIM_SET_IC_VALUES = % x, want % x", sent[0].data, want)
	}
	// The same area is not sent again.
	h.c.SetIMECursorArea(gpucontext.IMECursorArea{X: 10, Y: 20, Width: 2, Height: 16})
	h.c.syncIfDirty()
	h.expectSent()
}

func TestXIMForwardsKeysWhileFocused(t *testing.T) {
	h := newXIMHarness(t)
	ev := &KeyEvent{Detail: 38, Sequence: 77, Time: 1234, Root: 0x100, Event: 0x400001, RootX: 5, RootY: 6, EventX: 1, EventY: 2, State: 1, SameScreen: true}
	if h.c.filterKey(ev, true) {
		t.Fatal("a key was taken before the input context exists")
	}
	h.ready()
	h.serve(ximSetEventMask, le16(testIM, testIC, 0, 0)[:4])
	h.serve(ximSetEventMask, cat(le16(testIM, testIC), le32(xKeyPressMask, 0)))

	if !h.c.filterKey(ev, true) {
		t.Fatal("key press not forwarded")
	}
	if h.c.filterKey(ev, false) {
		t.Fatal("key release forwarded though the server's mask has only presses")
	}
	fwd := h.expectSent(ximForwardEvent)
	f, err := parseXIMForwardEvent(fwd[0].data)
	if err != nil || !f.isKey || !f.press || f.event != *ev || f.flag != 0 {
		t.Fatalf("forwarded %+v (%v), want press %+v", f, err, *ev)
	}

	// The server hands back what it did not use, synchronously here.
	back := cat(le16(testIM, testIC, ximFlagSynchronous, 0), encodeKeyEventWire(ev, true))
	h.serve(ximForwardEvent, back)
	if len(h.keys) != 1 || h.keys[0] != *ev {
		t.Fatalf("key handed back = %+v", h.keys)
	}
	h.expectSent(ximSyncReply)

	// Without the window focus nothing is forwarded.
	h.c.setWindowFocus(false)
	h.expectSent(ximUnsetICFocus)
	if h.c.filterKey(ev, true) {
		t.Fatal("key forwarded without focus")
	}
}

// ctGB is 你 in compound text, GB 2312 in GL.
const ctGB = "\x1b$(ADc"

func preeditDraw(caret, first, length int32, status uint32, text string, feedback ...uint32) []byte {
	var w ximWriter
	w.u16(testIM)
	w.u16(testIC)
	w.u32(uint32(caret))
	w.u32(uint32(first))
	w.u32(uint32(length))
	w.u32(status)
	w.u16(uint16(len(text)))
	w.bytes([]byte(text))
	w.pad(2 + len(text))
	w.u16(uint16(4 * len(feedback)))
	w.u16(0)
	for _, f := range feedback {
		w.u32(f)
	}
	return w.b
}

func commitChars(text string, flag uint16) []byte {
	return cat(le16(testIM, testIC, flag|ximLookupChars, uint16(len(text))), []byte(text))
}

func TestXIMOnTheSpotComposition(t *testing.T) {
	h := newXIMHarness(t)
	h.ready()

	h.serve(ximPreeditStart, le16(testIM, testIC))
	reply := h.expectSent(ximPreeditStartReply)
	if !bytes.Equal(reply[0].data, cat(le16(testIM, testIC), le32(0xffffffff))) {
		t.Errorf("XIM_PREEDIT_START_REPLY = % x", reply[0].data)
	}

	h.serve(ximPreeditDraw, preeditDraw(2, 0, 0, 0, "ni", ximFeedbackUnderline, ximFeedbackUnderline))
	got := h.takeEvents()
	if len(got) != 2 || got[0].Type != EventTypeIMECompositionStart || got[1].Type != EventTypeIMECompositionUpdate {
		t.Fatalf("first draw: %+v", got)
	}
	want := gpucontext.IMEState{Composing: true, CompositionText: "ni", Cursor: gpucontext.IMETextRange{Start: 2, End: 2}}
	if got[1].IME.State != want {
		t.Errorf("state %+v, want %+v", got[1].IME.State, want)
	}

	// Replace both letters with 你, reversed as the converted segment.
	h.serve(ximPreeditDraw, preeditDraw(1, 0, 2, 0, ctGB, ximFeedbackReverse))
	got = h.takeEvents()
	want = gpucontext.IMEState{Composing: true, CompositionText: "你",
		Cursor: gpucontext.IMETextRange{Start: 3, End: 3}, Selection: gpucontext.IMETextRange{Start: 0, End: 3}}
	if len(got) != 1 || got[0].Type != EventTypeIMECompositionUpdate || got[0].IME.State != want {
		t.Fatalf("second draw: %+v, want %+v", got, want)
	}

	// Insert "a" after it, then move the caret to the start.
	h.serve(ximPreeditDraw, preeditDraw(2, 1, 0, 0, "a"))
	h.serve(ximPreeditCaret, cat(le16(testIM, testIC), le32(0, ximAbsolutePosition, 0)))
	caret := h.expectSent(ximPreeditCaretReply)
	if !bytes.Equal(caret[0].data, cat(le16(testIM, testIC), le32(0))) {
		t.Errorf("XIM_PREEDIT_CARET_REPLY = % x", caret[0].data)
	}
	got = h.takeEvents()
	if len(got) != 2 || got[1].IME.State.CompositionText != "你a" || got[1].IME.State.Cursor != (gpucontext.IMETextRange{}) {
		t.Fatalf("after insert and caret: %+v", got)
	}

	// The commit ends the composition with the text; the server then
	// empties its preedit, which changes nothing more.
	h.serve(ximCommit, commitChars(ctGB+"\x1b(Ba", ximFlagSynchronous))
	h.expectSent(ximSyncReply)
	got = h.takeEvents()
	if len(got) != 1 || got[0].Type != EventTypeIMECompositionEnd || got[0].IME.Committed != "你a" {
		t.Fatalf("commit: %+v", got)
	}
	h.serve(ximPreeditDraw, preeditDraw(0, 0, 2, ximPreeditNoString|ximPreeditNoFeedback, ""))
	h.serve(ximPreeditDone, le16(testIM, testIC))
	if got := h.takeEvents(); len(got) != 0 {
		t.Fatalf("after the commit: %+v", got)
	}

	// A commit without preedit, as for a key the engine converts at once.
	h.serve(ximCommit, commitChars("\x1b-A\xe9", 0))
	got = h.takeEvents()
	if len(got) != 2 || got[0].Type != EventTypeIMECompositionStart || got[1].Type != EventTypeIMECompositionEnd || got[1].IME.Committed != "é" {
		t.Fatalf("bare commit: %+v", got)
	}
}

func TestXIMPreeditEmptiedCancels(t *testing.T) {
	h := newXIMHarness(t)
	h.ready()
	h.serve(ximPreeditDraw, preeditDraw(1, 0, 0, 0, "k"))
	h.takeEvents()
	h.serve(ximPreeditDraw, preeditDraw(0, 0, 1, ximPreeditNoString, ""))
	if got := h.takeEvents(); len(got) != 1 || got[0].Type != EventTypeIMECanceled {
		t.Fatalf("emptied preedit: %+v", got)
	}
	h.serve(ximPreeditDraw, preeditDraw(1, 0, 0, 0, "k"))
	h.takeEvents()
	h.serve(ximPreeditDone, le16(testIM, testIC))
	if got := h.takeEvents(); len(got) != 1 || got[0].Type != EventTypeIMECanceled {
		t.Fatalf("preedit done: %+v", got)
	}
}

func TestXIMCancelAndFocusLossResetTheComposition(t *testing.T) {
	h := newXIMHarness(t)
	h.ready()
	h.serve(ximPreeditDraw, preeditDraw(1, 0, 0, 0, "k"))
	h.takeEvents()

	h.c.CancelIME()
	h.c.syncIfDirty()
	h.expectSent(ximResetIC)
	if got := h.takeEvents(); len(got) != 1 || got[0].Type != EventTypeIMECanceled {
		t.Fatalf("cancel: %+v", got)
	}

	h.serve(ximPreeditDraw, preeditDraw(1, 0, 0, 0, "k"))
	h.takeEvents()
	h.c.SetIMEEnabled(false)
	h.c.syncIfDirty()
	h.expectSent(ximResetIC, ximUnsetICFocus)
	if got := h.takeEvents(); len(got) != 1 || got[0].Type != EventTypeIMECanceled {
		t.Fatalf("disable: %+v", got)
	}

	h.c.SetIMEEnabled(true)
	h.c.syncIfDirty()
	h.expectSent(ximSetICFocus)
}

func TestXIMReconnectsAfterTheServerGoes(t *testing.T) {
	h := newXIMHarness(t)
	h.ready()
	h.serve(ximPreeditDraw, preeditDraw(1, 0, 0, 0, "k"))
	h.takeEvents()

	h.c.serverGone()
	if got := h.takeEvents(); len(got) != 1 || got[0].Type != EventTypeIMECanceled {
		t.Fatalf("server gone: %+v", got)
	}
	if h.c.filterKey(&KeyEvent{Detail: 38}, true) {
		t.Fatal("key forwarded to a server that is gone")
	}
	h.c.syncIfDirty()
	if h.io.starts != 2 || h.c.state != ximConnecting {
		t.Fatalf("no reconnect: starts %d, state %d", h.io.starts, h.c.state)
	}
}

func TestXIMFailureWaitsForTheNextEnable(t *testing.T) {
	h := newXIMHarness(t)
	h.io.startErr = errNoXIMServer
	h.c.SetIMEEnabled(true)
	h.c.syncIfDirty()
	h.c.SetIMECursorArea(gpucontext.IMECursorArea{X: 1})
	h.c.syncIfDirty()
	if h.io.starts != 1 || h.c.state != ximFailed {
		t.Fatalf("starts %d, state %d after a failed start", h.io.starts, h.c.state)
	}
	h.c.SetIMEEnabled(false)
	h.c.SetIMEEnabled(true)
	h.c.syncIfDirty()
	if h.io.starts != 2 {
		t.Fatalf("enabling again did not retry: starts %d", h.io.starts)
	}

	// A server refusing the open fails the same way.
	h = newXIMHarness(t)
	h.c.SetIMEEnabled(true)
	h.c.syncIfDirty()
	h.c.transportReady()
	h.serve(ximError, cat(le16(0, 0, 0, 1, 3, 0), []byte("bad")))
	if h.c.state != ximFailed || h.io.stops != 1 {
		t.Fatalf("state %d, stops %d after XIM_ERROR", h.c.state, h.io.stops)
	}
}

func TestChooseXIMStyle(t *testing.T) {
	for _, c := range []struct {
		offered []uint32
		want    uint32
	}{
		{[]uint32{ximPreeditPosition | ximStatusNothing, ximPreeditCallbacks | ximStatusNothing}, ximPreeditCallbacks | ximStatusNothing},
		{[]uint32{ximPreeditCallbacks | ximStatusCallbacks, ximPreeditPosition | ximStatusNothing}, ximPreeditPosition | ximStatusNothing},
		{[]uint32{ximPreeditArea | ximStatusArea}, 0},
	} {
		if got := chooseXIMStyle(c.offered); got != c.want {
			t.Errorf("chooseXIMStyle(%#x) = %#x, want %#x", c.offered, got, c.want)
		}
	}
}

func TestXIMServerName(t *testing.T) {
	for _, c := range []struct {
		modifiers, name string
		ok              bool
	}{
		{"@im=ibus", "ibus", true},
		{"@im=fcitx@foo=bar", "fcitx", true},
		{"", "", true},
		{"@im=none", "", false},
	} {
		if name, ok := ximServerName(c.modifiers); name != c.name || ok != c.ok {
			t.Errorf("ximServerName(%q) = %q, %v", c.modifiers, name, ok)
		}
	}
	for in, want := range map[string]string{"pt_BR.UTF-8": "pt_BR", "ja_JP.eucJP@x": "ja_JP", "C.UTF-8": "C", "POSIX": "C", "": "C"} {
		if got := localeName(in); got != want {
			t.Errorf("localeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestXIMPacketsAcrossClientMessages(t *testing.T) {
	// Two short packets in one client message, zero padded.
	data := cat(ximPacket(ximSync, 0, le16(1, 2)), ximPacket(ximPreeditDone, 0, le16(1, 2)))
	data = append(data, make([]byte, 20-len(data))...)
	msgs, err := parseXIMPackets(data)
	if err != nil || len(msgs) != 2 || msgs[0].major != ximSync || msgs[1].major != ximPreeditDone {
		t.Fatalf("parsed %+v, %v", msgs, err)
	}
	if _, err := parseXIMPackets(ximPacket(ximCommit, 0, make([]byte, 40))[:20]); err == nil {
		t.Error("a truncated packet parsed")
	}
}
