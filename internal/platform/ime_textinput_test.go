//go:build linux && !android

package platform

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/gogpu/gpucontext"
)

// fakeTextInput records zwp_text_input_v3 requests as strings.
type fakeTextInput struct{ calls []string }

func (f *fakeTextInput) TextInputEnable()  { f.calls = append(f.calls, "enable") }
func (f *fakeTextInput) TextInputDisable() { f.calls = append(f.calls, "disable") }
func (f *fakeTextInput) TextInputCommit()  { f.calls = append(f.calls, "commit") }
func (f *fakeTextInput) TextInputSetSurrounding(text string, cursor, anchor int32) {
	f.calls = append(f.calls, fmt.Sprintf("surrounding %q %d %d", text, cursor, anchor))
}
func (f *fakeTextInput) TextInputSetChangeCause(cause uint32) {
	f.calls = append(f.calls, fmt.Sprintf("cause %d", cause))
}
func (f *fakeTextInput) TextInputSetContentType(hint, purpose uint32) {
	f.calls = append(f.calls, fmt.Sprintf("content %#x %d", hint, purpose))
}
func (f *fakeTextInput) TextInputSetCursorRectangle(x, y, w, h int32) {
	f.calls = append(f.calls, fmt.Sprintf("rect %d %d %d %d", x, y, w, h))
}

func (f *fakeTextInput) take() []string {
	c := f.calls
	f.calls = nil
	return c
}

const testSurface = 0x1000

type textInputHarness struct {
	t      *testing.T
	ti     *textInputV3
	conn   *fakeTextInput
	events []string
	wakes  int
}

func newTextInputHarness(t *testing.T) *textInputHarness {
	h := &textInputHarness{t: t, conn: &fakeTextInput{}}
	h.ti = newTextInputV3(h.conn, testSurface, h.record, func() { h.wakes++ })
	return h
}

var textInputEventNames = map[EventType]string{
	EventIMECompositionStart:  "IMECompositionStart",
	EventIMECompositionUpdate: "IMECompositionUpdate",
	EventIMECompositionEnd:    "IMECompositionEnd",
	EventIMECanceled:          "IMECanceled",
	EventIMEDisabled:          "IMEDisabled",
	EventIMEDeleteSurrounding: "IMEDeleteSurrounding",
}

func (h *textInputHarness) record(e Event) {
	s, ok := textInputEventNames[e.Type]
	if !ok {
		s = fmt.Sprint("event ", e.Type)
	}
	switch e.Type {
	case EventIMECompositionUpdate:
		st := e.Payload.IME.State
		s += fmt.Sprintf(" %q %d-%d sel %d-%d", st.CompositionText, st.Cursor.Start, st.Cursor.End, st.Selection.Start, st.Selection.End)
	case EventIMECompositionEnd:
		s += fmt.Sprintf(" %q", e.Payload.IME.Committed)
	case EventIMEDeleteSurrounding:
		s += fmt.Sprintf(" %d %d", e.Payload.IME.Delete.Before, e.Payload.IME.Delete.After)
	}
	h.events = append(h.events, s)
}

func (h *textInputHarness) takeEvents() []string {
	e := h.events
	h.events = nil
	return e
}

func (h *textInputHarness) expect(what string, got, want []string) {
	h.t.Helper()
	if !reflect.DeepEqual(got, want) {
		h.t.Fatalf("%s:\n got %q\nwant %q", what, got, want)
	}
}

// focus enables IME, enters the surface and runs the sync the event loop
// would run after the dispatch.
func (h *textInputHarness) focus() {
	h.ti.SetIMEEnabled(true)
	h.ti.TextInputEnter(testSurface)
	h.ti.syncIfDirty()
	h.conn.take()
}

func (h *textInputHarness) done(preedit string, begin, end int32, commit string, before, after uint32) {
	if preedit != "" {
		h.ti.TextInputPreedit(preedit, begin, end)
	}
	if commit != "" {
		h.ti.TextInputCommit(commit)
	}
	if before != 0 || after != 0 {
		h.ti.TextInputDeleteSurrounding(before, after)
	}
	h.ti.TextInputDone(h.ti.commits)
}

func TestTextInputEnableNeedsFocusAndRequest(t *testing.T) {
	h := newTextInputHarness(t)
	h.ti.SetIMEContentType(gpucontext.ContentPurposeName, gpucontext.ContentHintSpellcheck|gpucontext.ContentHintLatin)
	h.ti.SetIMECursorArea(gpucontext.IMECursorArea{X: 10.5, Y: 20, Width: 2, Height: 17.2})
	h.ti.syncIfDirty()
	h.expect("requests before focus and enable", h.conn.take(), nil)
	if h.wakes != 2 {
		t.Fatalf("wakes %d, want 2", h.wakes)
	}

	h.ti.TextInputEnter(0x2000) // another surface
	h.ti.TextInputEnter(testSurface)
	h.ti.syncIfDirty()
	h.expect("requests with focus but no enable", h.conn.take(), nil)

	h.ti.SetIMEEnabled(true)
	h.ti.SetIMESurroundingText(gpucontext.IMESurroundingText{Text: "bomba", Cursor: 5, Anchor: 2})
	h.ti.syncIfDirty()
	h.expect("enable", h.conn.take(), []string{
		"enable", "content 0x102 7", "rect 10 20 3 18", `surrounding "bomba" 5 2`, "cause 1", "commit",
	})
	h.ti.syncIfDirty()
	h.expect("sync without changes", h.conn.take(), nil)

	// Only what changed is sent again.
	h.ti.SetIMECursorArea(gpucontext.IMECursorArea{X: 30, Y: 20, Width: 0, Height: 0})
	h.ti.SetIMEContentType(gpucontext.ContentPurposeName, gpucontext.ContentHintSpellcheck|gpucontext.ContentHintLatin)
	h.ti.syncIfDirty()
	h.expect("update", h.conn.take(), []string{"rect 30 20 1 1", "commit"})
	if h.ti.commits != 2 {
		t.Fatalf("commits %d, want 2", h.ti.commits)
	}

	h.ti.SetIMEEnabled(false)
	h.ti.SetIMESurroundingText(gpucontext.IMESurroundingText{Text: "x", Cursor: 1, Anchor: 1})
	h.ti.syncIfDirty()
	h.expect("disable", h.conn.take(), []string{"disable", "commit"})
	h.expect("events", h.takeEvents(), nil)

	// Enabling again resends the whole state, without the surrounding text
	// that disabling dropped.
	h.ti.SetIMEEnabled(true)
	h.ti.syncIfDirty()
	h.expect("re-enable", h.conn.take(), []string{"enable", "content 0x102 7", "rect 30 20 1 1", "commit"})
}

func TestTextInputComposition(t *testing.T) {
	h := newTextInputHarness(t)
	h.focus()

	h.done("きゅう", 9, 9, "", 0, 0)
	h.expect("preedit", h.takeEvents(), []string{
		"IMECompositionStart", `IMECompositionUpdate "きゅう" 9-9 sel 0-0`,
	})
	h.done("きゅう", 9, 9, "", 0, 0)
	h.expect("repeated preedit", h.takeEvents(), nil)
	h.done("給水", 0, 6, "", 0, 0)
	h.expect("converted clause", h.takeEvents(), []string{`IMECompositionUpdate "給水" 0-6 sel 0-6`})

	// Committing one clause while the next is still composed.
	h.done("ぽんぷ", -1, -1, "給水", 0, 0)
	h.expect("commit with preedit", h.takeEvents(), []string{
		`IMECompositionEnd "給水"`, "IMECompositionStart", `IMECompositionUpdate "ぽんぷ" -1--1 sel 0-0`,
	})
	h.done("", 0, 0, "ポンプ", 0, 0)
	h.expect("final commit", h.takeEvents(), []string{`IMECompositionEnd "ポンプ"`})

	// A commit without any preedit still arrives as one composition.
	h.done("", 0, 0, "。", 0, 0)
	h.expect("direct commit", h.takeEvents(), []string{"IMECompositionStart", `IMECompositionEnd "。"`})

	// Emptying the preedit without a commit cancels it.
	h.done("a", 1, 1, "", 0, 0)
	h.takeEvents()
	h.done("", 0, 0, "", 0, 0)
	h.expect("emptied preedit", h.takeEvents(), []string{"IMECanceled"})

	// Delete-surrounding ends the composition first, then deletes, then
	// commits, then shows the new preedit.
	h.done("ka", 2, 2, "", 0, 0)
	h.takeEvents()
	h.done("ki", 2, 2, "か", 3, 1)
	h.expect("delete and commit", h.takeEvents(), []string{
		"IMECanceled", "IMEDeleteSurrounding 3 1", "IMECompositionStart", `IMECompositionEnd "か"`,
		"IMECompositionStart", `IMECompositionUpdate "ki" 2-2 sel 0-0`,
	})

	// The next surrounding text reports the input method as its cause.
	h.ti.SetIMESurroundingText(gpucontext.IMESurroundingText{Text: "か", Cursor: 3, Anchor: 3})
	h.ti.syncIfDirty()
	h.expect("surrounding after commit", h.conn.take(), []string{`surrounding "か" 3 3`, "cause 0", "commit"})
	h.ti.SetIMESurroundingText(gpucontext.IMESurroundingText{Text: "かb", Cursor: 4, Anchor: 4})
	h.ti.syncIfDirty()
	h.expect("surrounding after app edit", h.conn.take(), []string{`surrounding "かb" 4 4`, "cause 1", "commit"})
}

func TestTextInputCancelAndFocusLoss(t *testing.T) {
	h := newTextInputHarness(t)
	h.focus()

	h.ti.CancelIME()
	h.ti.syncIfDirty()
	h.expect("cancel with no composition", h.conn.take(), nil)

	h.done("にほん", 9, 9, "", 0, 0)
	h.takeEvents()
	h.ti.CancelIME()
	h.ti.syncIfDirty()
	h.expect("cancel events", h.takeEvents(), []string{"IMECanceled"})
	h.expect("cancel resets the input method", h.conn.take(), []string{"disable", "commit", "enable", "commit"})

	// Disabling during a composition cancels it first.
	h.done("に", 3, 3, "", 0, 0)
	h.takeEvents()
	h.ti.SetIMEEnabled(false)
	h.ti.syncIfDirty()
	h.expect("disable events", h.takeEvents(), []string{"IMECanceled"})
	h.expect("disable requests", h.conn.take(), []string{"disable", "commit"})

	// Events while disabled are dropped.
	h.done("x", 1, 1, "y", 0, 0)
	h.expect("events while disabled", h.takeEvents(), nil)

	// Focus loss cancels and reports the disable once.
	h.focus()
	h.done("ほ", 3, 3, "", 0, 0)
	h.takeEvents()
	h.ti.TextInputPreedit("stale", 0, 0)
	h.ti.TextInputLeave(0x2000)
	h.ti.TextInputLeave(testSurface)
	h.expect("leave", h.takeEvents(), []string{"IMECanceled", "IMEDisabled"})
	h.ti.TextInputLeave(testSurface)
	h.expect("second leave", h.takeEvents(), nil)
	h.ti.TextInputDone(0)
	h.expect("done after leave", h.takeEvents(), nil)

	// The next enter enables again with the retained state.
	h.ti.TextInputEnter(testSurface)
	h.ti.syncIfDirty()
	h.expect("enter", h.conn.take(), []string{"enable", "commit"})
	h.ti.TextInputLeave(testSurface)
	h.ti.syncIfDirty()
	h.expect("sync after leave", h.conn.take(), nil)
}

func TestTextInputCapabilitiesAndInvalidSurrounding(t *testing.T) {
	h := newTextInputHarness(t)
	want := gpucontext.IMECapabilityCursorArea | gpucontext.IMECapabilityContentType | gpucontext.IMECapabilitySurroundingText
	if got := h.ti.IMECapabilities(); got != want {
		t.Fatalf("capabilities %v, want %v", got, want)
	}
	h.focus()
	h.ti.SetIMESurroundingText(gpucontext.IMESurroundingText{Text: "é", Cursor: 1, Anchor: 0})
	h.ti.syncIfDirty()
	h.expect("mid-rune cursor", h.conn.take(), nil)
}

func TestPreeditState(t *testing.T) {
	for _, tc := range []struct {
		text       string
		begin, end int32
		cursor     gpucontext.IMETextRange
		selection  gpucontext.IMETextRange
	}{
		{"ab", 1, 1, gpucontext.IMETextRange{Start: 1, End: 1}, gpucontext.IMETextRange{}},
		{"ab", 2, 0, gpucontext.IMETextRange{Start: 0, End: 2}, gpucontext.IMETextRange{Start: 0, End: 2}},
		{"ab", -1, -1, gpucontext.IMETextRange{Start: -1, End: -1}, gpucontext.IMETextRange{}},
		{"給", 1, 1, gpucontext.IMETextRange{Start: 3, End: 3}, gpucontext.IMETextRange{}},
		{"ab", 0, 9, gpucontext.IMETextRange{Start: 2, End: 2}, gpucontext.IMETextRange{}},
	} {
		got := preeditState(tc.text, tc.begin, tc.end)
		if !got.Composing || got.CompositionText != tc.text || got.Cursor != tc.cursor || got.Selection != tc.selection {
			t.Errorf("preeditState(%q, %d, %d) = %+v", tc.text, tc.begin, tc.end, got)
		}
		if !got.IsValid() {
			t.Errorf("preeditState(%q, %d, %d) is invalid", tc.text, tc.begin, tc.end)
		}
	}
}

func TestClipSurrounding(t *testing.T) {
	short := gpucontext.IMESurroundingText{Text: "abc", Cursor: 1, Anchor: 2}
	if text, c, a := clipSurrounding(short, 10); text != "abc" || c != 1 || a != 2 {
		t.Fatalf("short text clipped: %q %d %d", text, c, a)
	}
	// Unique tokens, so a clipped piece is found at one place.
	var b strings.Builder
	for i := 0; b.Len() < 9000; i++ {
		fmt.Fprintf(&b, "水%d", i)
	}
	long := b.String()
	n := len(long)
	for _, s := range []gpucontext.IMESurroundingText{
		{Text: long, Cursor: n / 2, Anchor: n / 2},
		{Text: long, Cursor: 0, Anchor: 0},
		{Text: long, Cursor: n, Anchor: n},
		{Text: long, Cursor: 0, Anchor: n}, // selection longer than the limit
		{Text: long, Cursor: n, Anchor: 0}, // the other direction
	} {
		text, c, a := clipSurrounding(s, textInputMaxSurrounding)
		clipped := gpucontext.IMESurroundingText{Text: text, Cursor: c, Anchor: a}
		start := strings.Index(long, text)
		if len(text) > textInputMaxSurrounding || len(text) < textInputMaxSurrounding-3 || !clipped.IsValid() || start < 0 {
			t.Fatalf("clip of %d..%d: %d bytes at %d, cursor %d anchor %d", s.Cursor, s.Anchor, len(text), start, c, a)
		}
		// The cursor keeps its place in the text.
		if start+c != s.Cursor {
			t.Fatalf("clip of %d..%d: cursor at %d, want %d", s.Cursor, s.Anchor, start+c, s.Cursor)
		}
	}
}

func TestTextInputMappings(t *testing.T) {
	if got := textInputPurpose(gpucontext.ContentPurposeTerminal); got != 13 {
		t.Fatalf("terminal purpose %d", got)
	}
	if got := textInputPurpose(gpucontext.ContentPurposeChat); got != 0 {
		t.Fatalf("chat purpose %d, want normal", got)
	}
	if got := textInputHint(gpucontext.ContentHintMultiline | gpucontext.ContentHintHiddenText | 1<<12); got != 0x240 {
		t.Fatalf("hints %#x", got)
	}
	if x, y, w, h := textInputRect(gpucontext.IMECursorArea{X: -1.5, Y: 3e10, Width: 0.2, Height: 1}); x != -2 || y != 2147483647 || w != 1 || h != 1 {
		t.Fatalf("rect %d %d %d %d", x, y, w, h)
	}
	if clampInt(1<<31+5) != 1<<31-1 {
		t.Fatal("clampInt")
	}
}
