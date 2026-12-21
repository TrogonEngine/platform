//go:build linux

package x11

import (
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gogpu/gpucontext"
)

// TestXIMWithRunningServer drives a real XIM server through a real window:
// the handshake, key forwarding and the preedit and commit it sends back.
// It runs only when TROGON_XIM_TEST names the keys to type and the text they
// commit, as "keys=commit", with an XIM server running on $DISPLAY and its
// engine already active, for example under Xvfb:
//
//	ibus-daemon --xim & ibus engine libpinyin
//	TROGON_XIM_TEST='ni =你' XMODIFIERS=@im=ibus go test -run XIMWithRunningServer
//
// A space in keys is the space key, a newline the Return key.
func TestXIMWithRunningServer(t *testing.T) {
	spec := os.Getenv("TROGON_XIM_TEST")
	keys, wantCommit, ok := strings.Cut(spec, "=")
	if !ok {
		t.Skip("TROGON_XIM_TEST is not set")
	}

	if os.Getenv("TROGON_XIM_DEBUG") != "" {
		SetLogger(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))
		defer SetLogger(nil)
	}

	p := NewPlatform()
	if err := p.Init(Config{Title: "xim", Width: 64, Height: 64}); err != nil {
		t.Skipf("no X server: %v", err)
	}
	defer p.Destroy()
	w := p.primary
	if err := p.MapWindow(); err != nil {
		t.Fatal(err)
	}
	if err := p.conn.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := p.conn.SetInputFocus(w.window, 1, CurrentTime); err != nil {
		t.Fatal(err)
	}

	x := p.XIM(func() {})
	if x == nil {
		t.Fatal("no XIM client")
	}
	c := x.client()
	x.SetIMEEnabled(true)

	var events []PlatformEvent
	pump := func(until func() bool, timeout time.Duration) bool {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			for {
				e := p.PollEvents()
				if e.Type == EventTypeNone {
					break
				}
				events = append(events, e)
			}
			if until() {
				return true
			}
			time.Sleep(5 * time.Millisecond)
		}
		return false
	}
	if !pump(func() bool { return c.state == ximReady && c.icFocused }, 5*time.Second) {
		t.Fatalf("input context not ready: state %d, focused %v (window focus %v)", c.state, c.icFocused, c.windowFocused)
	}
	t.Logf("XIM ready: style %#x, UTF-8 %v, forward mask %#x, sync mask %#x", c.style, c.utf8, c.forwardMask, c.syncMask)

	// The caret area becomes the spot location; a server that refuses it
	// answers XIM_ERROR, which the debug log shows.
	x.SetIMECursorArea(gpucontext.IMECursorArea{X: 10, Y: 12, Width: 1, Height: 14})
	pump(func() bool { return false }, 100*time.Millisecond)
	if !c.spotSent {
		t.Error("spot location not sent")
	}

	keymap, err := p.conn.GetKeyboardMapping()
	if err != nil {
		t.Fatal(err)
	}
	keycode := func(r rune) uint8 {
		sym := Keysym(r)
		if r == '\n' {
			sym = 0xff0d // Return
		}
		for k := int(keymap.MinKeycode); k <= int(keymap.MaxKeycode); k++ {
			if keymap.KeycodeToKeysym(uint8(k), false, false) == sym {
				return uint8(k)
			}
		}
		t.Fatalf("no keycode for %q", r)
		return 0
	}
	for i, r := range keys {
		ev := &KeyEvent{
			Detail: keycode(r), Time: Timestamp(1000 + 10*i), Root: p.conn.RootWindow(),
			Event: w.window, EventX: 5, EventY: 5, SameScreen: true,
		}
		if !c.filterKey(ev, true) {
			t.Fatalf("key %q not forwarded", r)
		}
		pump(func() bool { return false }, 100*time.Millisecond)
		ev.Time += 5
		c.filterKey(ev, false)
		pump(func() bool { return false }, 100*time.Millisecond)
	}
	pump(func() bool { return false }, 300*time.Millisecond)

	var commit string
	for _, e := range events {
		switch e.Type {
		case EventTypeIMECompositionStart:
			t.Log("CompositionStart")
		case EventTypeIMECompositionUpdate:
			t.Logf("CompositionUpdate %q cursor %v selection %v", e.IME.State.CompositionText, e.IME.State.Cursor, e.IME.State.Selection)
		case EventTypeIMECompositionEnd:
			t.Logf("CompositionEnd %q", e.IME.Committed)
			commit += e.IME.Committed
		case EventTypeIMECanceled:
			t.Log("Canceled")
		case EventTypeChar:
			t.Logf("Char %q", e.Char)
		case EventTypeKeyDown, EventTypeKeyUp:
			t.Logf("key event %d", e.Type)
		}
	}
	if commit != wantCommit {
		t.Errorf("committed %q, want %q", commit, wantCommit)
	}
}
