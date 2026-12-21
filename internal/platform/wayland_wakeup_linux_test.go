//go:build linux && !android

package platform

import (
	"testing"

	"golang.org/x/sys/unix"
)

// WakeUp after Destroy must not write into descriptor 0 (or one that reused
// the closed pipe's number).
func TestWaylandWakeUpAfterDestroyWritesNothing(t *testing.T) {
	p := &waylandPlatform{}
	if err := unix.Pipe2(p.wakePipe[:], unix.O_NONBLOCK|unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	p.WakeUp()
	var buf [8]byte
	if n, _ := unix.Read(p.wakePipe[0], buf[:]); n != 1 {
		t.Fatalf("WakeUp wrote %d bytes, want 1", n)
	}

	p.closeWakePipe()
	if p.wakePipe != [2]int{} {
		t.Fatalf("wakePipe = %v after closing", p.wakePipe)
	}
	p.WakeUp() // must not panic or write anywhere
}
