package gamepad

import (
	"errors"
	"log/slog"
	"testing"
	"time"
	"unsafe"
)

// TestXInputStructs: the structs have the sizes XInput writes.
func TestXInputStructs(t *testing.T) {
	if s := unsafe.Sizeof(xinputState{}); s != 16 {
		t.Errorf("XINPUT_STATE is %d bytes", s)
	}
	if s := unsafe.Sizeof(xinputCapabilities{}); s != 20 {
		t.Errorf("XINPUT_CAPABILITIES is %d bytes", s)
	}
	if s := unsafe.Sizeof(xinputVibration{}); s != 4 {
		t.Errorf("XINPUT_VIBRATION is %d bytes", s)
	}
}

// TestXInputBackend polls the real XInput: it must load, ask the empty
// slots without failing, and know no pad it did not report.
func TestXInputBackend(t *testing.T) {
	x := newSystemBackend(Config{Logger: slog.New(slog.DiscardHandler)}).(*xinput)
	if err := x.Start(nil); err != nil {
		t.Fatal(err)
	}
	if !x.ok {
		t.Skip("no XInput DLL here")
	}
	var sink recordSink
	for range 8 {
		x.Poll(&sink)
		for i := range x.users {
			x.users[i].nextProbe = time.Time{}
		}
	}
	for _, c := range sink.calls {
		t.Logf("a pad is connected: %+v", c)
	}
	if err := x.Rumble(9999, 1, 1, time.Second); !errors.Is(err, ErrNotConnected) {
		t.Errorf("rumble of no pad: %v", err)
	}
	x.Close()
}
