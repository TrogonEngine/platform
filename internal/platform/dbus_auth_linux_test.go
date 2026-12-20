//go:build linux && !android

package platform

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dbusAuthPair returns a connected client UnixConn and a goroutine-driven
// fake bus that answers SASL with the given reply to NEGOTIATE_UNIX_FD and
// records every line it received.
func dbusAuthPair(t *testing.T, negotiateReply string) (*net.UnixConn, <-chan []string) {
	t.Helper()
	socketPath := filepath.Join(t.TempDir(), "bus.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: socketPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	client, err := net.DialUnix("unix", nil, &net.UnixAddr{Net: "unix", Name: socketPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	server, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })

	lines := make(chan []string, 1)
	go func() {
		var got []string
		r := bufio.NewReader(server)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				lines <- got
				return
			}
			line = strings.TrimRight(strings.TrimPrefix(line, "\x00"), "\r\n")
			got = append(got, line)
			switch {
			case strings.HasPrefix(line, "AUTH EXTERNAL"):
				_, _ = server.Write([]byte("OK 0123456789abcdef\r\n"))
			case line == "NEGOTIATE_UNIX_FD":
				_, _ = server.Write([]byte(negotiateReply + "\r\n"))
			case line == "BEGIN":
				lines <- got
				return
			}
		}
	}()
	return client, lines
}

func TestDBusAuthNegotiatesUnixFDsBeforeBegin(t *testing.T) {
	client, lines := dbusAuthPair(t, "AGREE_UNIX_FD")
	conn := &dbusConn{rw: client}
	if err := conn.auth(); err != nil {
		t.Fatal(err)
	}
	got := <-lines
	if len(got) != 3 || got[1] != "NEGOTIATE_UNIX_FD" || got[2] != "BEGIN" {
		t.Fatalf("SASL lines = %q, want AUTH, NEGOTIATE_UNIX_FD, BEGIN", got)
	}
	if !conn.unixFDs {
		t.Fatal("unixFDs = false after AGREE_UNIX_FD")
	}
}

func TestDBusAuthRefusedUnixFDsRejectsDescriptorCalls(t *testing.T) {
	client, lines := dbusAuthPair(t, "ERROR")
	conn := &dbusConn{rw: client}
	if err := conn.auth(); err != nil {
		t.Fatal(err)
	}
	<-lines
	if conn.unixFDs {
		t.Fatal("unixFDs = true after the bus refused")
	}
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := conn.sendCallWithFDs("dest", "/p", "i", "M", "h", []byte{0, 0, 0, 0}, []int{int(f.Fd())}); err == nil {
		t.Fatal("sendCallWithFDs succeeded on a connection without Unix FD passing")
	}
}
