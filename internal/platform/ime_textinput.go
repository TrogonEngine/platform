//go:build linux && !android

package platform

import (
	"math"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/gogpu/gpucontext"
)

// textInputConn is the request side of a zwp_text_input_v3 object. The
// Wayland backend implements it with libwayland; tests record the calls.
// Every method runs on the thread that dispatches the Wayland queue.
type textInputConn interface {
	TextInputEnable()
	TextInputDisable()
	TextInputSetSurrounding(text string, cursor, anchor int32)
	TextInputSetChangeCause(cause uint32)
	TextInputSetContentType(hint, purpose uint32)
	TextInputSetCursorRectangle(x, y, width, height int32)
	TextInputCommit()
}

// textInputMaxSurrounding mirrors wayland.TextInputMaxSurrounding, the
// largest surrounding text set_surrounding_text carries.
const textInputMaxSurrounding = 4000

// text-input-v3 change causes.
const (
	textInputCauseInputMethod = 0
	textInputCauseOther       = 1
)

// textInputV3 is the platform-independent part of the Wayland text-input-v3
// IME (U7b). It turns the protocol's double-buffered events into the
// gpucontext IME lifecycle, and the IMEController calls into requests.
//
// IMEController methods may run on any goroutine. They record the wanted
// state under mu and ask for a sync; sync runs on the Wayland thread, sends
// what changed and commits it. Protocol events arrive on that same thread.
type textInputV3 struct {
	mu   sync.Mutex
	want textInputWant
	sent textInputWant // state the compositor last received
	// cancel asks sync to drop the active composition (CancelIME).
	cancel bool
	// dirty is set when sync has work; wake asks the event loop to run it
	// soon (nil in tests).
	dirty atomic.Bool
	wake  func()

	// Wayland thread only.
	conn    textInputConn
	emit    func(Event)
	surface uintptr // our wl_surface; enter/leave for others are ignored
	focused bool    // enter received for surface
	enabled bool    // enable sent since the last enter
	commits uint32  // commit requests sent, for done serials
	// imeEdited is set when a done delivered text changes, so the next
	// surrounding text is reported as caused by the input method.
	imeEdited bool

	pending textInputPending
	// composing and preedit are the composition the app has been told of.
	composing bool
	preedit   gpucontext.IMEState
}

type textInputWant struct {
	enabled     bool
	area        gpucontext.IMECursorArea
	areaSet     bool
	purpose     gpucontext.ContentPurpose
	hints       gpucontext.ContentHint
	contentSet  bool
	surrounding gpucontext.IMESurroundingText
	surrSet     bool
}

// textInputPending is the double-buffered state applied on done. Every field
// returns to its zero value after done, as the protocol requires.
type textInputPending struct {
	preedit       string
	cursorBegin   int32
	cursorEnd     int32
	commit        string
	before, after uint32
}

func newTextInputV3(conn textInputConn, surface uintptr, emit func(Event), wake func()) *textInputV3 {
	return &textInputV3{conn: conn, surface: surface, emit: emit, wake: wake}
}

func (t *textInputV3) requestSync() {
	t.dirty.Store(true)
	if t.wake != nil {
		t.wake()
	}
}

// --- gpucontext.IMEController side (any goroutine) ---

func (t *textInputV3) SetIMEEnabled(enabled bool) {
	t.mu.Lock()
	t.want.enabled = enabled
	if !enabled {
		// The contract drops surrounding text while IME is disabled.
		t.want.surrounding, t.want.surrSet = gpucontext.IMESurroundingText{}, false
	}
	t.mu.Unlock()
	t.requestSync()
}

func (t *textInputV3) SetIMECursorArea(area gpucontext.IMECursorArea) {
	t.mu.Lock()
	t.want.area, t.want.areaSet = area, true
	t.mu.Unlock()
	t.requestSync()
}

func (t *textInputV3) SetIMEContentType(purpose gpucontext.ContentPurpose, hints gpucontext.ContentHint) {
	t.mu.Lock()
	t.want.purpose, t.want.hints, t.want.contentSet = purpose, hints, true
	t.mu.Unlock()
	t.requestSync()
}

func (t *textInputV3) SetIMESurroundingText(text gpucontext.IMESurroundingText) {
	if !text.IsValid() {
		return
	}
	t.mu.Lock()
	if t.want.enabled {
		t.want.surrounding, t.want.surrSet = text, true
	}
	t.mu.Unlock()
	t.requestSync()
}

func (t *textInputV3) CancelIME() {
	t.mu.Lock()
	t.cancel = true
	t.mu.Unlock()
	t.requestSync()
}

func (t *textInputV3) IMECapabilities() gpucontext.IMECapabilities {
	return gpucontext.IMECapabilityCursorArea | gpucontext.IMECapabilityContentType | gpucontext.IMECapabilitySurroundingText
}

// --- Wayland thread ---

// syncIfDirty runs sync when an IMEController call asked for it.
func (t *textInputV3) syncIfDirty() {
	if t.dirty.Swap(false) {
		t.sync()
	}
}

// sync sends the wanted state to the compositor. text-input-v3 has no reset
// request, so a cancel disables and re-enables the text input, which makes
// the input method drop its preedit.
func (t *textInputV3) sync() {
	t.mu.Lock()
	want, cancel := t.want, t.cancel
	t.cancel = false
	t.mu.Unlock()

	active := want.enabled && t.focused
	logger().Debug("text input sync", "want", want.enabled, "focused", t.focused, "enabled", t.enabled, "cancel", cancel)
	if cancel && t.composing {
		t.endComposition(EventIMECanceled, "")
		if active && t.enabled {
			t.conn.TextInputDisable()
			t.commit()
			t.enabled = false
		}
	}
	switch {
	case active && !t.enabled:
		t.conn.TextInputEnable()
		t.sent = textInputWant{enabled: true}
		t.sendState(want, true)
		t.commit()
		t.enabled = true
	case !active && t.enabled:
		if t.composing {
			t.endComposition(EventIMECanceled, "")
		}
		t.conn.TextInputDisable()
		t.commit()
		t.enabled = false
		t.sent = textInputWant{}
	case active:
		if t.sendState(want, false) {
			t.commit()
		}
	}
}

// sendState sends the fields of want that differ from what was sent, or all
// set fields when all is true. It reports whether it sent anything.
func (t *textInputV3) sendState(want textInputWant, all bool) bool {
	changed := false
	if want.contentSet && (all || !t.sent.contentSet || want.purpose != t.sent.purpose || want.hints != t.sent.hints) {
		t.conn.TextInputSetContentType(textInputHint(want.hints), textInputPurpose(want.purpose))
		changed = true
	}
	if want.areaSet && (all || !t.sent.areaSet || want.area != t.sent.area) {
		x, y, w, h := textInputRect(want.area)
		logger().Debug("text input cursor rectangle", "x", x, "y", y, "width", w, "height", h)
		t.conn.TextInputSetCursorRectangle(x, y, w, h)
		changed = true
	}
	if want.surrSet && (all || !t.sent.surrSet || want.surrounding != t.sent.surrounding) {
		text, cursor, anchor := clipSurrounding(want.surrounding, textInputMaxSurrounding)
		t.conn.TextInputSetSurrounding(text, int32(cursor), int32(anchor))
		// The first surrounding text after a commit or delete from the
		// input method is the app applying it; anything else has another
		// cause.
		cause := uint32(textInputCauseOther)
		if t.imeEdited {
			cause = textInputCauseInputMethod
		}
		t.imeEdited = false
		t.conn.TextInputSetChangeCause(cause)
		changed = true
	}
	t.sent.contentSet, t.sent.purpose, t.sent.hints = want.contentSet, want.purpose, want.hints
	t.sent.areaSet, t.sent.area = want.areaSet, want.area
	t.sent.surrSet, t.sent.surrounding = want.surrSet, want.surrounding
	return changed
}

func (t *textInputV3) commit() {
	t.conn.TextInputCommit()
	t.commits++
}

func (t *textInputV3) TextInputEnter(surface uintptr) {
	logger().Debug("text input enter", "ours", surface == t.surface)
	if surface != t.surface {
		return
	}
	t.focused = true
	t.enabled = false
	// Requests are sent after the dispatch, not from inside its callback.
	t.dirty.Store(true)
}

func (t *textInputV3) TextInputLeave(surface uintptr) {
	logger().Debug("text input leave", "ours", surface == t.surface)
	if surface != t.surface {
		return
	}
	t.focused = false
	t.pending = textInputPending{}
	if t.composing {
		t.endComposition(EventIMECanceled, "")
	}
	if t.enabled {
		// The compositor disabled the text input with the focus; it is
		// enabled again after the next enter.
		t.enabled = false
		t.sent = textInputWant{}
		t.emit(Event{Type: EventIMEDisabled})
	}
}

func (t *textInputV3) TextInputPreedit(text string, cursorBegin, cursorEnd int32) {
	t.pending.preedit, t.pending.cursorBegin, t.pending.cursorEnd = text, cursorBegin, cursorEnd
}

func (t *textInputV3) TextInputCommit(text string) { t.pending.commit = text }

func (t *textInputV3) TextInputDeleteSurrounding(before, after uint32) {
	t.pending.before, t.pending.after = before, after
}

// TextInputDone applies the pending state in the protocol's order: remove the
// preedit, delete the surrounding text, insert the commit string, then show
// the new preedit. The serial is not compared: the protocol asks clients to
// apply the text changes of an outdated done as well.
func (t *textInputV3) TextInputDone(_ uint32) {
	p := t.pending
	t.pending = textInputPending{}
	logger().Debug("text input done", "enabled", t.enabled, "preedit", len(p.preedit), "commit", len(p.commit), "delete", p.before+p.after)
	if !t.enabled {
		return
	}
	t.imeEdited = t.imeEdited || p.commit != "" || p.before != 0 || p.after != 0
	if p.before != 0 || p.after != 0 {
		if t.composing {
			t.endComposition(EventIMECanceled, "")
		}
		t.emit(Event{Type: EventIMEDeleteSurrounding, Payload: &EventPayload{IME: &IMEEvent{Delete: gpucontext.IMEDeleteSurroundingEvent{
			Before: clampInt(p.before), After: clampInt(p.after),
		}}}})
	}
	if p.commit != "" {
		t.startComposition()
		t.endComposition(EventIMECompositionEnd, p.commit)
	}
	if p.preedit == "" {
		if t.composing {
			// The input method emptied its preedit without committing.
			t.endComposition(EventIMECanceled, "")
		}
		return
	}
	state := preeditState(p.preedit, p.cursorBegin, p.cursorEnd)
	if t.composing && state == t.preedit {
		return
	}
	t.startComposition()
	t.preedit = state
	t.emit(Event{Type: EventIMECompositionUpdate, Payload: &EventPayload{IME: &IMEEvent{State: state}}})
}

func (t *textInputV3) startComposition() {
	if !t.composing {
		t.composing = true
		t.emit(Event{Type: EventIMECompositionStart})
	}
}

// endComposition closes the active composition with EventIMECompositionEnd
// (carrying committed) or EventIMECanceled.
func (t *textInputV3) endComposition(kind EventType, committed string) {
	t.composing = false
	t.preedit = gpucontext.IMEState{}
	if kind == EventIMECompositionEnd {
		t.emit(Event{Type: kind, Payload: &EventPayload{IME: &IMEEvent{Committed: committed}}})
		return
	}
	t.emit(Event{Type: kind})
}

// preeditState converts preedit_string arguments. Both cursor values -1 hide
// the cursor; a range the text cannot hold puts the cursor at its end.
func preeditState(text string, begin, end int32) gpucontext.IMEState {
	state := gpucontext.IMEState{Composing: true, CompositionText: text}
	switch {
	case begin == -1 && end == -1:
		state.Cursor = gpucontext.IMETextRange{Start: -1, End: -1}
	default:
		r := gpucontext.IMETextRange{Start: int(min(begin, end)), End: int(max(begin, end))}
		if !r.IsValid(text) {
			r = gpucontext.IMETextRange{Start: len(text), End: len(text)}
		}
		state.Cursor = r
		if !r.Empty() {
			state.Selection = r
		}
	}
	return state
}

// clipSurrounding cuts text to at most limit bytes around the cursor and
// anchor, on rune boundaries, and returns the offsets in the cut text.
func clipSurrounding(s gpucontext.IMESurroundingText, limit int) (text string, cursor, anchor int) {
	text, cursor, anchor = s.Text, s.Cursor, s.Anchor
	if len(text) <= limit {
		return text, cursor, anchor
	}
	lo, hi := min(cursor, anchor), max(cursor, anchor)
	if hi-lo > limit {
		// Keep the cursor end of a selection larger than the limit.
		if cursor < anchor {
			hi = lo + limit
		} else {
			lo = hi - limit
		}
	}
	// Spend the remaining room evenly before and after the range.
	room := limit - (hi - lo)
	start := max(0, lo-room/2)
	end := min(len(text), start+limit)
	start = max(0, end-limit)
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	for end > start && end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	clip := func(v int) int { return min(max(v, start), end) - start }
	return text[start:end], clip(cursor), clip(anchor)
}

// textInputRect converts a logical caret rectangle to the protocol's
// integer surface coordinates, covering at least one unit.
func textInputRect(a gpucontext.IMECursorArea) (x, y, w, h int32) {
	x0, y0 := math.Floor(a.X), math.Floor(a.Y)
	x1, y1 := math.Ceil(a.X+a.Width), math.Ceil(a.Y+a.Height)
	return clampInt32(x0), clampInt32(y0), max(1, clampInt32(x1-x0)), max(1, clampInt32(y1-y0))
}

// textInputPurpose maps a purpose to text-input-v3, whose values gpucontext
// shares. Chat and unknown values become normal.
func textInputPurpose(p gpucontext.ContentPurpose) uint32 {
	if p > gpucontext.ContentPurposeTerminal {
		return uint32(gpucontext.ContentPurposeNormal)
	}
	return uint32(p)
}

// textInputHint maps hints to text-input-v3, whose bits gpucontext shares.
func textInputHint(h gpucontext.ContentHint) uint32 {
	return uint32(h & (gpucontext.ContentHintMultiline<<1 - 1))
}

func clampInt(v uint32) int { return int(min(v, math.MaxInt32)) }

func clampInt32(v float64) int32 {
	return int32(max(math.MinInt32, min(math.MaxInt32, v)))
}
