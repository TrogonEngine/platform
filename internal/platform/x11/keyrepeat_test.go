//go:build linux

package x11

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"slices"
	"testing"
	"time"
)

// keyWire returns a key event as the server sends it.
func keyWire(kind, keycode uint8, t uint32) []byte {
	buf := make([]byte, 32)
	buf[0], buf[1] = kind, keycode
	binary.LittleEndian.PutUint32(buf[4:], t)
	binary.LittleEndian.PutUint32(buf[12:], 7) // the window
	return buf
}

// keyNames returns the key events that c gets until none came for a while,
// such as "+38" for a press of keycode 38 and "-38" for its release.
func keyNames(t *testing.T, c *Connection, quiet time.Duration) []string {
	t.Helper()
	var names []string
	for {
		event, err := c.PollEventTimeout(quiet)
		if err != nil {
			t.Fatal(err)
		}
		switch e := event.(type) {
		case nil:
			return names
		case *KeyPressEvent:
			names = append(names, fmt.Sprintf("+%d", e.Detail))
		case *KeyReleaseEvent:
			names = append(names, fmt.Sprintf("-%d", e.Detail))
		}
	}
}

func TestKeyRepeatPairs(t *testing.T) {
	const press, release = EventKeyPress, EventKeyRelease
	otherWindow := keyWire(press, 38, 600)
	binary.LittleEndian.PutUint32(otherWindow[12:], 8)
	motion := make([]byte, 32)
	motion[0] = EventMotionNotify
	for _, tc := range []struct {
		name       string
		detectable bool
		writes     [][]byte // one write each
		want       []string
	}{
		{"a held key", false, [][]byte{
			keyWire(press, 38, 100),
			slices.Concat(keyWire(release, 38, 600), keyWire(press, 38, 600), keyWire(release, 38, 630), keyWire(press, 38, 631)),
			keyWire(release, 38, 650),
		}, []string{"+38", "+38", "+38", "-38"}},
		{"a pair in two reads", false, [][]byte{
			keyWire(press, 38, 100), keyWire(release, 38, 600), keyWire(press, 38, 600)[:10], keyWire(press, 38, 600)[10:],
		}, []string{"+38", "+38"}},
		{"another window", false, [][]byte{
			slices.Concat(keyWire(press, 38, 100), keyWire(release, 38, 600), otherWindow),
		}, []string{"+38", "-38", "+38"}},
		{"last millisecond of a repeat", false, [][]byte{
			slices.Concat(keyWire(release, 38, 600), keyWire(press, 38, 620)),
		}, []string{"+38"}},
		{"first millisecond of a new press", false, [][]byte{
			slices.Concat(keyWire(release, 38, 600), keyWire(press, 38, 621)),
		}, []string{"-38", "+38"}},
		{"another key", false, [][]byte{
			slices.Concat(keyWire(press, 38, 100), keyWire(release, 38, 600), keyWire(press, 39, 600)),
		}, []string{"+38", "-38", "+39"}},
		{"pressed again", false, [][]byte{
			slices.Concat(keyWire(press, 38, 100), keyWire(release, 38, 200), keyWire(press, 38, 260)),
		}, []string{"+38", "-38", "+38"}},
		{"another event after the release", false, [][]byte{
			slices.Concat(keyWire(press, 38, 100), keyWire(release, 38, 200), motion),
		}, []string{"+38", "-38"}},
		{"the clock wraps", false, [][]byte{
			slices.Concat(keyWire(press, 38, 1<<32-500), keyWire(release, 38, 1<<32-1), keyWire(press, 38, 1)),
		}, []string{"+38", "+38"}},
		{"the server marks repeats", true, [][]byte{
			slices.Concat(keyWire(press, 38, 100), keyWire(release, 38, 200), keyWire(press, 38, 200)),
		}, []string{"+38", "-38", "+38"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, server := newPipeConnection(t)
			c.reader, c.eventQ = bufio.NewReader(c.conn), newEventQueue()
			c.detectableRepeat.Store(tc.detectable)
			go c.readerLoop()
			go writeAll(server, tc.writes)
			if got := keyNames(t, c, 200*time.Millisecond); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func writeAll(server net.Conn, writes [][]byte) {
	for _, data := range writes {
		if _, err := server.Write(data); err != nil {
			return
		}
	}
}

// TestKeyRepeatServer holds a key of the X server with the XTEST extension,
// with and without detectable auto-repeat. It types into the display, so set
// GOGPU_TEST_KEY_REPEAT only on a private one (Xvfb).
func TestKeyRepeatServer(t *testing.T) {
	if os.Getenv("GOGPU_TEST_KEY_REPEAT") == "" {
		t.Skip("GOGPU_TEST_KEY_REPEAT is not set")
	}
	const keycode = 38 // A
	for _, detectable := range []bool{true, false} {
		t.Run(fmt.Sprintf("detectable=%v", detectable), func(t *testing.T) {
			c, err := Connect()
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if detectable {
				if _, err := c.InitXkb(); err != nil {
					t.Fatal(err)
				}
			}
			if got := c.detectableRepeat.Load(); got != detectable {
				t.Fatalf("detectable auto-repeat = %v", got)
			}
			window, _, err := c.CreateWindow(WindowConfig{Width: 100, Height: 100})
			if err != nil {
				t.Fatal(err)
			}
			if err := c.MapWindow(window); err != nil {
				t.Fatal(err)
			}
			keyNames(t, c, 200*time.Millisecond) // until the window is there
			request := func(words ...any) {
				t.Helper()
				var buf []byte
				for _, w := range words {
					buf, _ = binary.Append(buf, binary.LittleEndian, w)
				}
				if _, err := c.sendRequest(buf); err != nil {
					t.Fatal(err)
				}
			}
			xtest, err := c.QueryExtension("XTEST")
			if err != nil || !xtest.Present {
				t.Fatalf("no XTEST: %v", err)
			}
			request(uint8(42), uint8(0), uint16(3), uint32(window), uint32(0)) // SetInputFocus
			fake := func(kind uint8) {                                         // XTestFakeInput
				t.Helper()
				request(xtest.MajorOpcode, uint8(2), uint16(9), kind, uint8(keycode), uint16(0), uint32(0), [24]byte{})
			}
			fake(EventKeyPress)
			time.Sleep(1200 * time.Millisecond)
			fake(EventKeyRelease)
			got := keyNames(t, c, 200*time.Millisecond)
			t.Log(got)
			if len(got) < 4 || got[len(got)-1] != "-38" || slices.Contains(got[:len(got)-1], "-38") {
				t.Errorf("got %v, want several presses and one release at the end", got)
			}
		})
	}
}
