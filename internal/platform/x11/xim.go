//go:build linux

package x11

import (
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/gogpu/gpucontext"
)

// The XIM client of one window: the input method of X11, which ibus, fcitx
// and the other input method frameworks serve through their XIM servers
// (ibus-x11, fcitx5's xim module). There is no Xlib: the protocol runs over
// the same pure-Go connection as everything else (ximTransport, xim_conn.go).
//
// The client asks for on-the-spot preedit (XIMPreeditCallbacks): the server
// sends the composition text, which goes to the app as the IME lifecycle
// events, and the app draws it. While the app has the IME enabled and the
// window has the keyboard focus, key events go to the server first
// (XIM_FORWARD_EVENT); the ones it does not use come back and are handled as
// usual, the others become preedit or committed text.
//
// IMEController calls may come from any goroutine. They record what the app
// wants under mu and wake the event loop; sync, on the event loop, does the
// rest. Everything else runs on the event loop.

// ximState is how far the connection to the server has come.
type ximState uint8

const (
	ximIdle        ximState = iota // not started, or the server went away
	ximConnecting                  // _XIM_XCONNECT sent
	ximOpening                     // XIM_CONNECT, then XIM_OPEN sent
	ximNegotiating                 // XIM_ENCODING_NEGOTIATION sent
	ximQuerying                    // XIM_GET_IM_VALUES sent
	ximCreating                    // XIM_CREATE_IC sent
	ximReady                       // the input context exists
	ximFailed                      // no server, or it refused
)

// ximWant is what the app asked for.
type ximWant struct {
	enabled bool
	area    gpucontext.IMECursorArea
	areaSet bool
	cancel  bool
}

// ximIO is how the client reaches the server: the X connection in
// production, a recorder in tests.
type ximIO interface {
	// start finds the server and opens the transport; the transport calls
	// transportReady when it is open.
	start() error
	// send delivers one packet to the server.
	send(packet []byte) error
	// stop closes the transport.
	stop()
}

type ximClient struct {
	mu    sync.Mutex
	want  ximWant
	retry bool // the app enabled the IME again since the last failure
	dirty atomic.Bool
	wake  func()

	// Event loop only.
	io     ximIO
	emit   func(PlatformEvent)
	key    func(ev *KeyEvent, press bool)
	scale  func() float64
	window ResourceID // the client and focus window

	state       ximState
	imID, icID  uint16
	imAttrs     map[string]uint16
	icAttrs     map[string]uint16
	utf8        bool // UTF-8 negotiated rather than COMPOUND_TEXT
	style       uint32
	forwardMask uint32
	syncMask    uint32

	windowFocused bool
	icFocused     bool
	spot          [2]int16
	spotSent      bool

	composing bool
	preedit   []rune
	feedback  []uint32
	caret     int
}

func newXIMClient(io ximIO, window ResourceID, emit func(PlatformEvent), key func(*KeyEvent, bool), scale func() float64) *ximClient {
	return &ximClient{
		io: io, window: window, emit: emit, key: key, scale: scale,
		forwardMask: xKeyPressMask | xKeyReleaseMask,
	}
}

func (c *ximClient) requestSync() {
	c.dirty.Store(true)
	c.mu.Lock()
	wake := c.wake
	c.mu.Unlock()
	if wake != nil {
		wake()
	}
}

// --- gpucontext.IMEController side (any goroutine) ---

func (c *ximClient) SetIMEEnabled(enabled bool) {
	c.mu.Lock()
	if enabled && !c.want.enabled {
		c.retry = true
	}
	c.want.enabled = enabled
	c.mu.Unlock()
	c.requestSync()
}

func (c *ximClient) SetIMECursorArea(area gpucontext.IMECursorArea) {
	c.mu.Lock()
	c.want.area, c.want.areaSet = area, true
	c.mu.Unlock()
	c.requestSync()
}

func (c *ximClient) CancelIME() {
	c.mu.Lock()
	c.want.cancel = true
	c.mu.Unlock()
	c.requestSync()
}

// --- event loop ---

func (c *ximClient) syncIfDirty() {
	if c.dirty.Swap(false) {
		c.sync()
	}
}

// sync brings the server in line with what the app wants: it connects on the
// first enable, and focuses the input context while the IME is enabled and
// the window has the keyboard focus.
func (c *ximClient) sync() {
	c.mu.Lock()
	want, retry := c.want, c.retry
	c.want.cancel, c.retry = false, false
	c.mu.Unlock()

	if c.state == ximFailed && retry {
		c.state = ximIdle
	}
	if want.enabled && c.state == ximIdle {
		if err := c.io.start(); err != nil {
			logger().Info("no XIM input method", "err", err)
			c.state = ximFailed
			return
		}
		c.state = ximConnecting
	}
	if c.state != ximReady {
		return
	}

	active := want.enabled && c.windowFocused
	if want.cancel && c.composing {
		c.send(encodeXIMIC(ximResetIC, c.imID, c.icID))
		c.endComposition(EventTypeIMECanceled, "")
	}
	if active && want.areaSet {
		if spot := c.spotFor(want.area); !c.spotSent || spot != c.spot {
			c.sendSpot(spot)
		}
	}
	if active == c.icFocused {
		return
	}
	if active {
		c.send(encodeXIMIC(ximSetICFocus, c.imID, c.icID))
	} else {
		if c.composing {
			c.send(encodeXIMIC(ximResetIC, c.imID, c.icID))
			c.endComposition(EventTypeIMECanceled, "")
		}
		c.send(encodeXIMIC(ximUnsetICFocus, c.imID, c.icID))
	}
	c.icFocused = active
}

func (c *ximClient) send(packet []byte) {
	if err := c.io.send(packet); err != nil {
		logger().Debug("XIM send failed", "err", err)
	}
}

// spotFor converts the app's caret rectangle to the spot location: the
// bottom left of the caret in the window's pixels, where the server puts
// its candidate window.
func (c *ximClient) spotFor(a gpucontext.IMECursorArea) [2]int16 {
	scale := 1.0
	if c.scale != nil {
		if s := c.scale(); s > 0 {
			scale = s
		}
	}
	clamp := func(v float64) int16 {
		return int16(max(math.MinInt16, min(math.MaxInt16, math.Round(v*scale))))
	}
	return [2]int16{clamp(a.X), clamp(a.Y + a.Height)}
}

func (c *ximClient) sendSpot(spot [2]int16) {
	preedit, ok1 := c.icAttrs[xicAttrPreeditAttributes]
	spotID, ok2 := c.icAttrs[xicAttrSpotLocation]
	if !ok1 || !ok2 {
		return
	}
	nested := encodeXIMICAttributes([]ximICAttribute{{id: spotID, value: ximPoint(spot[0], spot[1])}})
	c.send(encodeXIMSetICValues(c.imID, c.icID, []ximICAttribute{{id: preedit, value: nested}}))
	c.spot, c.spotSent = spot, true
}

// setWindowFocus follows the window's keyboard focus.
func (c *ximClient) setWindowFocus(focused bool) {
	if c.windowFocused == focused {
		return
	}
	c.windowFocused = focused
	c.sync()
}

// filterKey forwards a key event to the server and reports whether it did;
// the server then decides what the key does.
func (c *ximClient) filterKey(ev *KeyEvent, press bool) bool {
	if c.state != ximReady || !c.icFocused {
		return false
	}
	mask := uint32(xKeyReleaseMask)
	if press {
		mask = xKeyPressMask
	}
	if c.forwardMask&mask == 0 {
		return false
	}
	var flag uint16
	if c.syncMask&mask != 0 {
		flag = ximFlagSynchronous
	}
	if err := c.io.send(encodeXIMForwardEvent(c.imID, c.icID, flag, ev, press)); err != nil {
		return false
	}
	return true
}

// transportReady starts the protocol once the transport is open.
func (c *ximClient) transportReady() {
	c.state = ximOpening
	c.send(encodeXIMConnect())
}

// serverGone forgets the server, which closed or crashed. The next sync
// connects again if the IME is still enabled.
func (c *ximClient) serverGone() {
	logger().Info("XIM server went away")
	if c.composing {
		c.endComposition(EventTypeIMECanceled, "")
	}
	c.io.stop()
	c.state = ximIdle
	c.icFocused, c.spotSent = false, false
	c.forwardMask, c.syncMask = xKeyPressMask|xKeyReleaseMask, 0
	c.dirty.Store(true)
}

// close disconnects from the server.
func (c *ximClient) close() {
	if c.state >= ximOpening && c.state <= ximReady {
		c.send(encodeXIMDisconnect())
	}
	c.io.stop()
	c.state = ximIdle
}

func (c *ximClient) fail(reason string) {
	logger().Info("XIM input method refused", "reason", reason)
	c.io.stop()
	c.state = ximFailed
}

func (c *ximClient) handleInputStyles(data []byte) {
	styles, err := parseXIMStyles(data, c.imAttrs[ximAttrQueryInputStyle])
	if err != nil {
		c.fail(err.Error())
		return
	}
	style := chooseXIMStyle(styles)
	if style == 0 {
		c.fail("no usable input style")
		return
	}
	c.createIC(style)
}

// handle processes one packet from the server.
func (c *ximClient) handle(m ximMessage) {
	logger().Debug("XIM message", "major", m.major, "bytes", len(m.data))
	switch m.major {
	case ximConnectReply:
		c.send(encodeXIMOpen(ximLocale()))

	case ximOpenReply:
		reply, err := parseXIMOpenReply(m.data)
		if err != nil {
			c.fail(err.Error())
			return
		}
		c.imID, c.imAttrs, c.icAttrs = reply.imID, reply.imAttrs, reply.icAttrs
		c.state = ximNegotiating
		c.send(encodeXIMEncodingNegotiation(c.imID, []string{"UTF-8", "COMPOUND_TEXT"}))

	case ximEncodingNegotiationRepl:
		index, err := parseXIMEncodingNegotiationReply(m.data)
		if err != nil {
			c.fail(err.Error())
			return
		}
		c.utf8 = index == 0
		if id, ok := c.imAttrs[ximAttrQueryInputStyle]; ok {
			c.state = ximQuerying
			c.send(encodeXIMGetIMValues(c.imID, id))
			return
		}
		c.createIC(ximPreeditCallbacks | ximStatusNothing)

	case ximGetIMValuesReply:
		c.handleInputStyles(m.data)

	case ximCreateICReply:
		_, c.icID = parseXIMIDs(m.data)
		c.state = ximReady
		logger().Info("XIM input context ready", "style", c.style, "utf8", c.utf8)
		c.sync()

	case ximSetEventMask:
		if forward, syncMask, err := parseXIMEventMask(m.data); err == nil {
			c.forwardMask, c.syncMask = forward, syncMask
		}

	case ximForwardEvent:
		f, err := parseXIMForwardEvent(m.data)
		if err != nil {
			return
		}
		if f.isKey && c.key != nil {
			c.key(&f.event, f.press)
		}
		if f.flag&ximFlagSynchronous != 0 {
			c.send(encodeXIMIC(ximSyncReply, c.imID, c.icID))
		}

	case ximCommit:
		commit, err := parseXIMCommit(m.data)
		if err != nil {
			return
		}
		c.commit(commit)
		if commit.flag&ximFlagSynchronous != 0 {
			c.send(encodeXIMIC(ximSyncReply, c.imID, c.icID))
		}

	case ximSync:
		c.send(encodeXIMIC(ximSyncReply, c.imID, c.icID))

	case ximPreeditStart:
		c.send(encodeXIMPreeditStartReply(c.imID, c.icID))

	case ximPreeditDraw:
		if d, err := parseXIMPreeditDraw(m.data); err == nil {
			c.preeditDraw(d)
		}

	case ximPreeditCaret:
		if caret, err := parseXIMPreeditCaret(m.data); err == nil {
			c.preeditCaret(caret)
			c.send(encodeXIMPreeditCaretReply(c.imID, c.icID, int32(c.caret)))
		}

	case ximPreeditDone:
		if c.composing {
			c.endComposition(EventTypeIMECanceled, "")
		}

	case ximError:
		code, detail := parseXIMError(m.data)
		logger().Info("XIM error", "code", code, "detail", detail, "state", c.state)
		if c.state != ximReady {
			c.fail(detail)
		}

	case ximRegisterTriggerKeys:
		// Dynamic event flow: the server lists keys that switch it on.
		// Forwarding every key, as the static flow does, works with it too.
		logger().Debug("XIM server registered trigger keys; forwarding all keys")
	}
}

func (c *ximClient) createIC(style uint32) {
	c.style = style
	var attrs []ximICAttribute
	add := func(name string, value []byte) {
		if id, ok := c.icAttrs[name]; ok {
			attrs = append(attrs, ximICAttribute{id: id, value: value})
		}
	}
	add(xicAttrInputStyle, ximCard32(style))
	add(xicAttrClientWindow, ximCard32(uint32(c.window)))
	add(xicAttrFocusWindow, ximCard32(uint32(c.window)))
	c.state = ximCreating
	c.send(encodeXIMCreateIC(c.imID, attrs))
}

// decodeText converts text in the negotiated encoding to UTF-8.
func (c *ximClient) decodeText(b []byte) string {
	if c.utf8 {
		return strings.ToValidUTF8(string(b), "\ufffd")
	}
	return DecodeCompoundText(b)
}

func (c *ximClient) commit(m ximCommitMsg) {
	text := ""
	switch {
	case m.flag&ximLookupChars != 0:
		text = c.decodeText(m.text)
	case m.flag&ximLookupKeySym != 0:
		if r, ok := KeysymToRune(m.keysym); ok && IsTextRune(r) {
			text = string(r)
		}
	}
	if text == "" {
		return
	}
	if !c.composing {
		c.emit(PlatformEvent{Type: EventTypeIMECompositionStart})
	}
	c.endComposition(EventTypeIMECompositionEnd, text)
}

// preeditDraw applies XIM_PREEDIT_DRAW: the characters chgLength from
// chgFirst on are replaced by the new text.
func (c *ximClient) preeditDraw(d ximPreeditDrawMsg) {
	var text []rune
	if d.status&ximPreeditNoString == 0 {
		text = []rune(c.decodeText(d.text))
	}
	first := clampIndex(int(d.chgFirst), len(c.preedit))
	end := first + clampIndex(int(d.chgLength), len(c.preedit)-first)

	preedit := make([]rune, 0, len(c.preedit)-(end-first)+len(text))
	preedit = append(preedit, c.preedit[:first]...)
	preedit = append(preedit, text...)
	preedit = append(preedit, c.preedit[end:]...)

	feedback := make([]uint32, 0, len(preedit))
	feedback = append(feedback, padFeedback(c.feedback, len(c.preedit))[:first]...)
	if d.status&ximPreeditNoFeedback == 0 {
		feedback = append(feedback, padFeedback(d.feedback, len(text))...)
	} else {
		feedback = append(feedback, make([]uint32, len(text))...)
	}
	feedback = append(feedback, padFeedback(c.feedback, len(c.preedit))[end:]...)

	c.preedit, c.feedback = preedit, feedback
	c.caret = clampIndex(int(d.caret), len(preedit))
	c.emitPreedit()
}

func (c *ximClient) preeditCaret(m ximPreeditCaretMsg) {
	switch m.direction {
	case ximAbsolutePosition:
		c.caret = int(m.position)
	case ximForwardChar:
		c.caret++
	case ximBackwardChar:
		c.caret--
	case ximLineStart:
		c.caret = 0
	case ximLineEnd:
		c.caret = len(c.preedit)
	default:
		return
	}
	c.caret = clampIndex(c.caret, len(c.preedit))
	if c.composing {
		c.emitPreedit()
	}
}

// emitPreedit reports the preedit. An emptied preedit ends the composition
// without a commit, as text-input-v3 treats it.
func (c *ximClient) emitPreedit() {
	if len(c.preedit) == 0 {
		if c.composing {
			c.endComposition(EventTypeIMECanceled, "")
		}
		return
	}
	state := ximPreeditState(c.preedit, c.feedback, c.caret)
	if !c.composing {
		c.composing = true
		c.emit(PlatformEvent{Type: EventTypeIMECompositionStart})
	}
	c.emit(PlatformEvent{Type: EventTypeIMECompositionUpdate, IME: &IMEPayload{State: state}})
}

// endComposition closes the composition with EventTypeIMECompositionEnd,
// carrying committed, or EventTypeIMECanceled.
func (c *ximClient) endComposition(kind EventType, committed string) {
	c.composing = false
	c.preedit, c.feedback, c.caret = nil, nil, 0
	if kind == EventTypeIMECompositionEnd {
		c.emit(PlatformEvent{Type: kind, IME: &IMEPayload{Committed: committed}})
		return
	}
	c.emit(PlatformEvent{Type: kind})
}

// ximPreeditState converts the preedit to the gpucontext form, with byte
// offsets: the cursor at the caret, and the selection the first run of
// reversed or highlighted characters, the segment being converted.
func ximPreeditState(preedit []rune, feedback []uint32, caret int) gpucontext.IMEState {
	text := string(preedit)
	offset := func(i int) int { return len(string(preedit[:i])) }
	at := offset(caret)
	state := gpucontext.IMEState{
		Composing:       true,
		CompositionText: text,
		Cursor:          gpucontext.IMETextRange{Start: at, End: at},
	}
	start := -1
	for i := 0; i <= len(preedit); i++ {
		marked := i < len(preedit) && i < len(feedback) && feedback[i]&(ximFeedbackReverse|ximFeedbackHighlight) != 0
		if marked && start < 0 {
			start = i
		}
		if !marked && start >= 0 {
			state.Selection = gpucontext.IMETextRange{Start: offset(start), End: offset(i)}
			break
		}
	}
	return state
}

func padFeedback(f []uint32, n int) []uint32 {
	if len(f) >= n {
		return f[:n]
	}
	return append(append([]uint32(nil), f...), make([]uint32, n-len(f))...)
}

func clampIndex(v, n int) int { return max(0, min(v, n)) }

// ximLocale is the locale name XIM_OPEN carries: the language and territory
// of LC_ALL, LC_CTYPE or LANG, without codeset and modifier.
func ximLocale() string {
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := os.Getenv(name); v != "" {
			return localeName(v)
		}
	}
	return "C"
}

func localeName(v string) string {
	if i := strings.IndexAny(v, ".@"); i >= 0 {
		v = v[:i]
	}
	if v == "" || v == "POSIX" || !utf8.ValidString(v) {
		return "C"
	}
	return v
}

// ximServerName is the input method XMODIFIERS names ("@im=ibus" names
// ibus), "" for any, and none is false when it says @im=none.
func ximServerName(modifiers string) (name string, ok bool) {
	for _, part := range strings.Split(modifiers, "@") {
		if v, found := strings.CutPrefix(part, "im="); found {
			if v == "none" {
				return "", false
			}
			return v, true
		}
	}
	return "", true
}
