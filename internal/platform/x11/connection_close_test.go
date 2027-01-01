//go:build linux

package x11

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

// newPipeConnection returns a Connection whose requests are written to the
// returned server end of an in-memory pipe.
func newPipeConnection(t testing.TB) (*Connection, net.Conn) {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { client.Close(); server.Close() })
	return &Connection{
		conn:           client,
		byteOrder:      LSBFirst,
		pendingReplies: make(map[uint16]chan []byte),
		done:           make(chan struct{}),
	}, server
}

func TestSendRequestWithReplyReturnsErrorWhenClosedWhileWaiting(t *testing.T) {
	c, server := newPipeConnection(t)
	go func() { _, _ = io.Copy(io.Discard, server) }()

	result := make(chan error, 1)
	go func() {
		_, _, _, _, err := c.GetGeometry(1)
		result <- err
	}()
	// Wait until the request is pending, then close as the reader loop does
	// when the server goes away.
	for deadline := time.Now().Add(time.Second); ; {
		c.replyMu.Lock()
		n := len(c.pendingReplies)
		c.replyMu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("request never became pending")
		}
		time.Sleep(time.Millisecond)
	}
	_ = c.Close()

	select {
	case err := <-result:
		if !errors.Is(err, ErrConnectionClosed) {
			t.Fatalf("GetGeometry error = %v, want ErrConnectionClosed", err)
		}
	case <-time.After(time.Second):
		t.Fatal("GetGeometry did not return after Close")
	}

	// A request racing the close must fail cleanly, not write to a nil map.
	c.mu.Lock()
	c.closed = false // simulate passing the closed check just before Close
	c.mu.Unlock()
	if _, _, _, _, err := c.GetGeometry(1); !errors.Is(err, ErrConnectionClosed) {
		t.Fatalf("GetGeometry after Close error = %v, want ErrConnectionClosed", err)
	}
}

func TestChangePropertySplitsDataLargerThanOneRequest(t *testing.T) {
	c, server := newPipeConnection(t)
	c.setup = &SetupInfo{MaxRequestLength: 16} // 10 units of data per request

	type request struct {
		mode  uint8
		count uint32
		data  []byte
	}
	requests := make(chan []request, 1)
	go func() {
		var got []request
		for {
			var hdr [24]byte
			if _, err := io.ReadFull(server, hdr[:]); err != nil {
				requests <- got
				return
			}
			units := int(binary.LittleEndian.Uint16(hdr[2:4]))
			body := make([]byte, units*4-24)
			if _, err := io.ReadFull(server, body); err != nil {
				requests <- got
				return
			}
			count := binary.LittleEndian.Uint32(hdr[20:24])
			got = append(got, request{mode: hdr[1], count: count, data: body[:count*4]})
		}
	}()

	data := make([]byte, 100) // 25 CARD32s: 10 + 10 + 5
	for i := range data {
		data[i] = byte(i)
	}
	if err := c.ChangeProperty(1, 2, AtomCardinal, 32, PropModeReplace, data); err != nil {
		t.Fatal(err)
	}
	c.conn.Close()
	got := <-requests

	if len(got) != 3 {
		t.Fatalf("requests = %d, want 3", len(got))
	}
	wantModes := []uint8{PropModeReplace, PropModeAppend, PropModeAppend}
	wantCounts := []uint32{10, 10, 5}
	var joined []byte
	for i, r := range got {
		if r.mode != wantModes[i] || r.count != wantCounts[i] {
			t.Errorf("request %d: mode %d count %d, want mode %d count %d", i, r.mode, r.count, wantModes[i], wantCounts[i])
		}
		joined = append(joined, r.data...)
	}
	if !bytes.Equal(joined, data) {
		t.Error("chunks do not reassemble the property data")
	}
}

// A window manager does not focus a new window whose user time is zero.
func TestSetNoUserTime(t *testing.T) {
	c, server := newPipeConnection(t)
	c.setup = &SetupInfo{MaxRequestLength: 64}
	c.atomCache = map[string]Atom{AtomNameNetWMUserTime: 77}
	got := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(server)
		got <- b
	}()
	if err := c.SetNoUserTime(9); err != nil {
		t.Fatal(err)
	}
	c.conn.Close()
	b := <-got
	if len(b) != 28 || b[0] != OpcodeChangeProperty || binary.LittleEndian.Uint32(b[4:]) != 9 ||
		binary.LittleEndian.Uint32(b[8:]) != 77 || binary.LittleEndian.Uint32(b[20:]) != 1 || binary.LittleEndian.Uint32(b[24:]) != 0 {
		t.Fatalf("request % x", b)
	}
}
