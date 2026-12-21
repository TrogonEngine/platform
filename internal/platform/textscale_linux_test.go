//go:build linux && !android

package platform

import (
	"bufio"
	"encoding/binary"
	"math"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// variantF64 appends a variant with a number, in as many variants as asked for.
func (b *msgBuf) variantF64(v float64, nested int) {
	for range nested {
		b.sig("v")
	}
	b.sig("d")
	b.padTo(8)
	b.data = binary.LittleEndian.AppendUint64(b.data, math.Float64bits(v))
	b.pos += 8
}

func settingChanged(group, key string, factor float64) []byte {
	b := newMsgBuf(0)
	b.str(group)
	b.str(key)
	b.variantF64(factor, 0)
	return b.data
}

func TestReadVariantF64(t *testing.T) {
	for nested := range 3 {
		b := newMsgBuf(0)
		b.variantF64(1.25, nested)
		if got, err := newMsgDecoder(b.data, 0).readVariantF64(); err != nil || got != 1.25 {
			t.Errorf("%d variants around the number: %v, %v", nested, got, err)
		}
		for n := range b.data {
			if _, err := newMsgDecoder(b.data[:n], 0).readVariantF64(); err == nil {
				t.Errorf("%d bytes of %d are a number", n, len(b.data))
			}
		}
	}
	deep, text := newMsgBuf(0), newMsgBuf(0)
	deep.variantF64(1, 9)
	text.variantStr("1.25")
	for _, b := range []*msgBuf{deep, text} {
		if _, err := newMsgDecoder(b.data, 0).readVariantF64(); err == nil {
			t.Errorf("%q is a number", b.data)
		}
	}
}

func TestDecodeTextScaleChange(t *testing.T) {
	if got, ok, err := decodeTextScaleChange(settingChanged(portalTextSizeGroup, portalTextSizeKey, 1.5)); got != 1.5 || !ok || err != nil {
		t.Errorf("the change is %v, %v, %v", got, ok, err)
	}
	for _, other := range [][2]string{{portalTextSizeGroup, "cursor-size"}, {"org.gnome.other", portalTextSizeKey}} {
		if _, ok, err := decodeTextScaleChange(settingChanged(other[0], other[1], 1.5)); ok || err != nil {
			t.Errorf("%v: %v, %v, want another setting", other, ok, err)
		}
	}
	if _, ok, err := decodeTextScaleChange(nil); ok || err == nil {
		t.Error("nothing is a change")
	}
}

func TestFontScaleX11(t *testing.T) {
	for _, tt := range []struct {
		name              string
		now, atStart, xft float64
		want              float64
	}{
		{"normal", 1, 1, 1, 1},
		{"no Xft.dpi", 1.5, 1.5, 0, 1.5},
		{"GNOME: in the scale already", 1.5, 1.5, 1.5, 1},
		{"GNOME: windows of double size", 1.25, 1.25, 2.5, 1},
		{"GNOME: changed since the start", 1.5, 1.25, 1.25, 1.2},
		{"GNOME: back to normal", 1, 1.25, 1.25, .8},
		{"GNOME: small text", .75, .75, .75, 1},
		{"KDE: the scale is the display's", 1, 1, 1.25, 1},
		{"a portal without GNOME's daemon", 1.5, 1.5, 1, 1.5},
		{"the same on a large display", 1.5, 1.5, 2, 1.5},
	} {
		if got := fontScaleX11(tt.now, tt.atStart, tt.xft); math.Abs(got-tt.want) > 1e-9 {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestTextScaleNil(t *testing.T) {
	var s *textScale
	if s.factor() != 1 || s.atStart() != 1 || s.takeChange() {
		t.Error("without a watcher the text has the normal size and stays so")
	}
	s.close()
}

// fakePortal answers for the settings of the desktop on a private bus.
type fakePortal struct {
	t      *testing.T
	conn   *dbusConn
	mu     sync.Mutex
	serial uint32
	factor float64 // 0 has no such setting
	asked  chan struct{}
}

// privateBus starts a session bus of its own and makes it that of the test.
func privateBus(t *testing.T) {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	socket := filepath.Join(t.TempDir(), "bus")
	cmd := exec.Command(daemon, "--session", "--nofork", "--nopidfile", "--print-address", "--address=unix:path="+socket)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skipf("dbus-daemon: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Skipf("dbus-daemon has no address: %v", err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
}

func newFakePortal(t *testing.T, factor float64) *fakePortal {
	t.Helper()
	conn, err := dbusConnect()
	if err != nil {
		t.Fatal(err)
	}
	p := &fakePortal{t: t, conn: conn, factor: factor, serial: 100, asked: make(chan struct{}, 8)}
	b := newMsgBuf(0)
	b.str(portalDest)
	b.u32(0)
	serial, err := conn.sendCall(dbusDest, dbusPath, dbusDest, "RequestName", "su", b.data)
	if err != nil {
		t.Fatal(err)
	}
	for {
		msg, err := conn.readMsg()
		if err != nil {
			t.Fatal(err)
		}
		if msg.ReplyTo == serial {
			break
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			msg, err := conn.readMsg()
			if err != nil {
				return
			}
			if msg.Type == dbusMsgCall && msg.Member == "Read" {
				p.answer(msg)
				p.asked <- struct{}{}
			}
		}
	}()
	t.Cleanup(func() {
		_ = conn.rw.Close()
		<-done
	})
	return p
}

func (p *fakePortal) answer(msg *dbusMsg) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.serial++
	b := newMsgBuf(0)
	if p.factor == 0 {
		hdr := newMsgBuf(16)
		dbusWriteHdrField(hdr, dbusFieldReplySerial, "u", func() { hdr.u32(msg.Serial) })
		dbusWriteHdrField(hdr, dbusFieldErrorName, "s", func() { hdr.str("org.freedesktop.portal.Error.NotFound") })
		dbusWriteHdrField(hdr, dbusFieldDest, "s", func() { hdr.str(msg.Sender) })
		_, _ = p.conn.rw.Write(dbusAssembleMsg(dbusMsgError, 0, p.serial, hdr.data, nil))
		return
	}
	b.variantF64(p.factor, 1)
	_, _ = p.conn.rw.Write(menuEncodeReturn(p.serial, msg.Serial, msg.Sender, "v", b.data))
}

func (p *fakePortal) change(key string, factor float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.serial++
	if _, err := p.conn.rw.Write(menuEncodeSignal(p.serial, portalPath, portalSettings, "SettingChanged", "ssv",
		settingChanged(portalTextSizeGroup, key, factor))); err != nil {
		p.t.Error(err)
	}
}

func wait(t *testing.T, what string, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(10 * time.Second):
		t.Fatalf("waited in vain for %s", what)
	}
}

// The size of the start and every change of it arrive, and only those wake the
// program.
func TestTextScaleFollowsPortal(t *testing.T) {
	privateBus(t)
	portal := newFakePortal(t, 1.25)
	woken := make(chan struct{}, 8)
	s := watchTextScale(func() { woken <- struct{}{} })
	defer s.close()
	wait(t, "the size", woken)
	if s.factor() != 1.25 || s.atStart() != 1.25 || !s.takeChange() || s.takeChange() {
		t.Fatalf("the size is %v, %v at the start, want 1.25 once", s.factor(), s.atStart())
	}
	portal.change("cursor-size", 3)
	portal.change(portalTextSizeKey, 1.25)
	portal.change(portalTextSizeKey, math.NaN())
	portal.change(portalTextSizeKey, -1)
	portal.change(portalTextSizeKey, 1.5)
	wait(t, "the change", woken)
	if s.factor() != 1.5 || s.atStart() != 1.25 || !s.takeChange() {
		t.Errorf("the size is %v, %v at the start, want 1.5 and 1.25", s.factor(), s.atStart())
	}
	portal.change(portalTextSizeKey, 50)
	wait(t, "the next change", woken)
	if s.factor() != maxTextScale {
		t.Errorf("the size is %v, want at most %v", s.factor(), maxTextScale)
	}
	if len(woken) != 0 {
		t.Error("woken for something else")
	}
}

// A portal that does not know the setting leaves the normal size, and may
// still tell of one.
func TestTextScaleUnknown(t *testing.T) {
	privateBus(t)
	portal := newFakePortal(t, 0)
	woken := make(chan struct{}, 8)
	s := watchTextScale(func() { woken <- struct{}{} })
	defer s.close()
	wait(t, "the question", portal.asked)
	if s.factor() != 1 {
		t.Errorf("the size is %v", s.factor())
	}
	portal.change(portalTextSizeKey, 2)
	wait(t, "the change", woken)
	if s.factor() != 2 {
		t.Errorf("the size is %v, want 2", s.factor())
	}
}

// Nothing waits for a bus that is missing or a portal that does not answer.
func TestTextScaleDoesNotWait(t *testing.T) {
	stop := func(name string) {
		begin := time.Now()
		s := watchTextScale(func() { t.Errorf("%s: woken", name) })
		if s.factor() != 1 {
			t.Errorf("%s: the size is %v", name, s.factor())
		}
		s.close()
		if took := time.Since(begin); took > 2*time.Second {
			t.Errorf("%s: took %v", name, took)
		}
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	stop("no bus")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/bus")
	stop("no socket")
	privateBus(t)
	stop("no portal")
}

// The platforms pass the size on, and GDK_DPI_SCALE comes before it.
func TestFontScaleLinux(t *testing.T) {
	t.Setenv("GDK_DPI_SCALE", "")
	s := &textScale{stop: func() {}, done: make(chan struct{})}
	close(s.done)
	s.set(1.5)
	x, w := &x11Platform{text: s}, &waylandPlatform{text: s}
	if x.FontScale() != 1.5 || w.FontScale() != 1.5 {
		t.Errorf("X11 says %v and Wayland %v, want 1.5", x.FontScale(), w.FontScale())
	}
	if e := x.PollEvents(); e.Type != EventFontScaleChanged {
		t.Errorf("event %v, want EventFontScaleChanged", e.Type)
	}
	t.Setenv("GDK_DPI_SCALE", "2")
	if x.FontScale() != 2 || w.FontScale() != 2 {
		t.Errorf("X11 says %v and Wayland %v, want 2", x.FontScale(), w.FontScale())
	}
}
