package gamepad

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/trogonengine/platform/input"
)

// tree is a /dev/input and a /sys/class/input in a temporary directory. An
// event node is a pipe the test writes kernel records to.
type tree struct {
	t       *testing.T
	b       *evdev
	log     bytes.Buffer
	sink    recordSink
	wakes   atomic.Int32
	mu      sync.Mutex
	opened  []string
	writers map[string]*os.File
	nextID  int
	rumbles []string
	// writable says whether nodes open for writing (rumble).
	writable bool
	resynced AxisRange // what axis returns after the first reading
}

// pipeNode answers axis queries and rumble requests a pipe cannot.
type pipeNode struct {
	*os.File
	t     *tree
	seen  map[int]bool
	write bool
}

func (n *pipeNode) axis(code int) (AxisRange, error) {
	n.t.mu.Lock()
	defer n.t.mu.Unlock()
	if n.seen[code] {
		return n.t.resynced, nil
	}
	n.seen[code] = true
	if code == absZ || code == absRZ { // the triggers
		return AxisRange{0, 0, 100}, nil
	}
	return AxisRange{0, -100, 100}, nil
}

func (n *pipeNode) rumble(effect *int16, strong, weak, ms uint16) (bool, error) {
	if !n.write {
		return false, nil
	}
	if effect == nil {
		return true, nil
	}
	n.t.mu.Lock()
	n.t.rumbles = append(n.t.rumbles, fmt.Sprintf("%d %d %d %d", *effect, strong, weak, ms))
	n.t.mu.Unlock()
	if strong != 0 || weak != 0 {
		*effect = 7 // as the kernel gives it
	}
	return true, nil
}

func newTree(t *testing.T) *tree {
	t.Helper()
	dir := t.TempDir()
	tr := &tree{t: t, writers: map[string]*os.File{}}
	log := slog.New(slog.NewTextHandler(&tr.log, &slog.HandlerOptions{Level: slog.LevelWarn}))
	tr.b = newEvdev(Config{Logger: log, Mappings: BuiltinMappings()}, filepath.Join(dir, "dev"), filepath.Join(dir, "sys"),
		func(path string) (node, error) {
			tr.mu.Lock()
			tr.opened = append(tr.opened, filepath.Base(path))
			write := tr.writable
			tr.mu.Unlock()
			f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
			if err != nil {
				return nil, err
			}
			return &pipeNode{f, tr, map[int]bool{}, write}, nil
		})
	for _, d := range []string{tr.b.dev, tr.b.sys} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return tr
}

// run starts the backend; stop closes it, and is also called at the end of
// the test.
func (tr *tree) run() (stop func()) {
	if err := tr.b.Start(func() { tr.wakes.Add(1) }); err != nil {
		tr.t.Fatal(err)
	}
	stop = sync.OnceFunc(tr.b.Close)
	tr.t.Cleanup(stop)
	return stop
}

// plug adds a fixture's device the way the kernel does: sysfs first, then
// the node, with the permissions mode.
func (tr *tree) plug(d Device, mode os.FileMode) {
	tr.t.Helper()
	must := func(err error) {
		tr.t.Helper()
		if err != nil {
			tr.t.Fatal(err)
		}
	}
	// Bitmaps in words of one kernel long, the most significant first.
	words := func(w ...uint64) string {
		var out []string
		for i := len(w) - 1; i >= 0; i-- {
			v := w[i]
			if strconv.IntSize == 32 {
				out = append(out, fmt.Sprintf("%x", v>>32))
				v &= 1<<32 - 1
			}
			out = append(out, fmt.Sprintf("%x", v))
		}
		return strings.Join(out, " ")
	}
	tr.nextID++
	dir := filepath.Join(filepath.Dir(tr.b.sys), "devices", fmt.Sprintf("input%d", tr.nextID))
	for name, v := range map[string]string{
		"name": d.Name, "phys": d.Phys,
		"id/bustype": fmt.Sprintf("%04x", d.Bus), "id/vendor": fmt.Sprintf("%04x", d.Vendor),
		"id/product": fmt.Sprintf("%04x", d.Product), "id/version": fmt.Sprintf("%04x", d.Version),
		"capabilities/key": words(d.Keys[:]...), "capabilities/abs": words(d.Abs),
		"capabilities/rel": words(d.Rel), "capabilities/ff": words(d.FF[:]...),
		"properties": words(d.Props),
	} {
		must(os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755))
		must(os.WriteFile(filepath.Join(dir, name), []byte(v+"\n"), 0o644))
	}
	must(os.MkdirAll(filepath.Join(tr.b.sys, d.Node), 0o755))
	must(os.Symlink(dir, filepath.Join(tr.b.sys, d.Node, "device")))
	node := filepath.Join(tr.b.dev, d.Node)
	// The writer opens first, so that a reader never sees the pipe without
	// one, and the node then appears complete.
	tmp := filepath.Join(filepath.Dir(tr.b.dev), d.Node)
	must(unix.Mkfifo(tmp, 0o600))
	w, err := os.OpenFile(tmp, os.O_RDWR, 0)
	must(err)
	tr.writers[d.Node] = w
	tr.t.Cleanup(func() { w.Close() })
	must(os.Chmod(tmp, mode))
	must(os.Rename(tmp, node))
}

// unplug removes a device: reads fail first, then the node goes.
func (tr *tree) unplug(node string) {
	tr.t.Helper()
	tr.writers[node].Close()
	if err := errors.Join(os.RemoveAll(filepath.Join(tr.b.sys, node)), os.Remove(filepath.Join(tr.b.dev, node))); err != nil {
		tr.t.Fatal(err)
	}
}

func record(typ, code uint16, value int32) []byte {
	b := make([]byte, timevalSize, recordSize)
	b = binary.NativeEndian.AppendUint16(b, typ)
	b = binary.NativeEndian.AppendUint16(b, code)
	return binary.NativeEndian.AppendUint32(b, uint32(value))
}

func (tr *tree) write(node string, b ...[]byte) {
	tr.t.Helper()
	if _, err := tr.writers[node].Write(bytes.Join(b, nil)); err != nil {
		tr.t.Fatal(err)
	}
}

// next polls until the backend reports a call of kind, and returns it.
// Calls of other kinds before it are dropped.
func (tr *tree) next(kind string) call {
	tr.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tr.b.Poll(&tr.sink)
		for len(tr.sink.calls) > 0 {
			c := tr.sink.calls[0]
			tr.sink.calls = tr.sink.calls[1:]
			if c.kind == kind {
				return c
			}
		}
		time.Sleep(time.Millisecond)
	}
	tr.t.Fatalf("no %s", kind)
	return call{}
}

// TestEvdevHotPlug: pads that come and go are noticed, get new IDs, and no
// other device is ever opened.
func TestEvdevHotPlug(t *testing.T) {
	tr := newTree(t)
	xbox, dualsense := fixture(t, "xbox")[0], fixture(t, "dualsense")
	keyboards, mouse := fixture(t, "keyboard-with-axes"), fixture(t, "mouse")[0]
	for _, d := range append(keyboards, mouse) {
		tr.plug(d, 0o600)
	}
	tr.plug(xbox, 0o600)
	stop := tr.run()
	c := tr.next("connected")
	first := c.id
	if c.info.Name != xbox.Name || c.info.GUID != "030000005e040000ea02000008040000" || !c.info.Mapped || c.info.Family != Xbox || c.info.Rumble {
		t.Errorf("info %+v", c.info)
	}
	tr.next("state") // at rest
	tr.write("event5", record(evKey, btnSouth, 1), record(evSyn, synReport, 0))
	if c := tr.next("state"); c.id != first || c.state.Buttons != 1<<ButtonSouth {
		t.Fatalf("%+v", c)
	}

	// udev opens the node to the user a moment after it appears.
	dualsense[0].Phys, dualsense[1].Phys, dualsense[2].Phys = "x", "x", "x"
	for _, d := range dualsense {
		tr.plug(d, 0)
	}
	time.Sleep(3 * settle)
	if err := os.Chmod(filepath.Join(tr.b.dev, "event6"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := tr.next("connected"); c.info.Family != PlayStation || c.id == first {
		t.Errorf("%+v", c)
	}

	tr.unplug("event5")
	if c := tr.next("disconnected"); c.id != first {
		t.Errorf("%+v", c)
	}
	tr.plug(xbox, 0o600) // the same pad again, under the same name
	if c := tr.next("connected"); c.id == first || c.info.Name != xbox.Name {
		t.Errorf("a replugged pad has the old identity: %+v", c)
	}
	stop()
	for _, n := range tr.opened {
		if n != "event5" && n != "event6" {
			t.Errorf("opened %s, which is no pad", n)
		}
	}
	if tr.log.Len() != 0 {
		t.Errorf("warned about a normal hot-plug: %s", &tr.log)
	}
	if tr.wakes.Load() == 0 {
		t.Error("the app was never woken")
	}
}

// TestEvdevSteamTakesOver: when Steam's virtual pad appears, the physical
// one is reported gone, and it is read again when Steam quits.
func TestEvdevSteamTakesOver(t *testing.T) {
	tr := newTree(t)
	devs := fixture(t, "steam-virtual")
	physical, virtual := devs[0], devs[3]
	tr.plug(physical, 0o600)
	tr.run()
	pad := tr.next("connected").id
	tr.plug(virtual, 0o600)
	if c := tr.next("disconnected"); c.id != pad {
		t.Fatalf("%+v", c)
	}
	steam := tr.next("connected").id
	tr.next("state") // at rest
	tr.write("event5", record(evKey, btnSouth, 1), record(evSyn, synReport, 0))
	tr.write("event20", record(evKey, btnEast, 1), record(evSyn, synReport, 0))
	if c := tr.next("state"); c.id != steam || c.state.Buttons != 1<<ButtonEast {
		t.Fatalf("%+v", c)
	}
	tr.unplug("event20")
	if c := tr.next("disconnected"); c.id != steam {
		t.Fatalf("%+v", c)
	}
	if c := tr.next("connected"); c.id == pad || c.id == steam {
		t.Fatalf("%+v", c)
	}
}

// TestEvdevReports: changes reach the sink once per SYN_REPORT, so a tap
// that comes and goes between two polls is seen.
func TestEvdevReports(t *testing.T) {
	tr := newTree(t)
	tr.plug(fixture(t, "xbox")[0], 0o600)
	tr.run()
	pad := tr.next("connected").id
	tr.next("state") // at rest
	before := tr.wakes.Load()
	tr.write("event5",
		record(evKey, btnSouth, 1), record(evAbs, absX, 100), record(evSyn, synReport, 0),
		record(evKey, btnSouth, 0), record(evSyn, synReport, 0),
		record(evAbs, absHat0X, 0), record(evSyn, synReport, 0)) // no change: no state
	deadline := time.Now().Add(5 * time.Second)
	for tr.queued() < 7 {
		if time.Now().After(deadline) {
			t.Fatal("events never queued")
		}
		time.Sleep(time.Millisecond)
	}
	if n := tr.wakes.Load() - before; n != 1 {
		t.Errorf("woken %d times for one batch", n)
	}
	tr.b.Poll(&tr.sink)
	want := []call{
		{kind: "state", id: pad, state: State{Buttons: 1 << ButtonSouth, Axes: [6]float32{1}}},
		{kind: "state", id: pad, state: State{Axes: [6]float32{1}}},
	}
	if fmt.Sprint(tr.sink.calls) != fmt.Sprint(want) {
		t.Errorf("calls %+v, want %+v", tr.sink.calls, want)
	}
}

func (tr *tree) queued() int {
	tr.b.mu.Lock()
	defer tr.b.mu.Unlock()
	return len(tr.b.queue)
}

// TestEvdevDroppedEvents: after SYN_DROPPED, events up to the next report
// are not trusted, the axes are read again and the buttons count as
// released.
func TestEvdevDroppedEvents(t *testing.T) {
	tr := newTree(t)
	tr.plug(fixture(t, "xbox")[0], 0o600)
	tr.run()
	tr.next("connected")
	tr.next("state")
	tr.mu.Lock()
	tr.resynced = AxisRange{100, -100, 100}
	tr.mu.Unlock()
	split := record(evKey, btnEast, 1)
	tr.write("event5", record(evKey, btnSouth, 1), record(evSyn, synReport, 0),
		record(evSyn, synDropped, 0), record(evKey, btnSouth, 0), record(evSyn, synReport, 0), split[:5])
	tr.write("event5", split[5:], record(evSyn, synReport, 0)) // a record in two reads
	if c := tr.next("state"); c.state.Buttons != 1<<ButtonSouth {
		t.Fatalf("%+v", c)
	}
	// Every axis now reads 100: the left stick is right and down, the
	// triggers are full.
	if c := tr.next("state"); c.state.Buttons != 1<<ButtonLT|1<<ButtonRT|1<<ButtonDPadRight|1<<ButtonDPadDown || c.state.Axes != [6]float32{1, 1, 1, 1, 1, 1} {
		t.Fatalf("%+v", c)
	}
	if c := tr.next("state"); c.state.Buttons&(1<<ButtonEast) == 0 {
		t.Fatalf("%+v", c)
	}
}

// TestEvdevRumble: a writable pad that declares the rumble effect can
// rumble, and the effect is uploaded once and then updated; a read-only one
// cannot.
func TestEvdevRumble(t *testing.T) {
	tr := newTree(t)
	tr.writable = true
	tr.plug(fixture(t, "xbox")[0], 0o600)
	tr.run()
	c := tr.next("connected")
	if !c.info.Rumble {
		t.Fatal("no rumble")
	}
	for _, r := range []struct {
		low, high float32
		d         time.Duration
	}{{1, .5, 200 * time.Millisecond}, {.25, 0, time.Hour}, {1, 1, 0}} {
		if err := tr.b.Rumble(c.id, r.low, r.high, r.d); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"-1 65535 32768 200", "7 16384 0 60000", "7 0 0 0"}
	if fmt.Sprint(tr.rumbles) != fmt.Sprint(want) {
		t.Errorf("rumbles %q, want %q", tr.rumbles, want)
	}
	if err := tr.b.Rumble(c.id+100, 1, 1, time.Second); !errors.Is(err, ErrNotConnected) {
		t.Errorf("unknown pad: %v", err)
	}

	ro := newTree(t)
	ro.plug(fixture(t, "xbox")[0], 0o600)
	ro.run()
	c = ro.next("connected")
	if c.info.Rumble {
		t.Error("a read-only pad says it rumbles")
	}
	if err := ro.b.Rumble(c.id, 1, 1, time.Second); !errors.Is(err, ErrNoRumble) {
		t.Errorf("read-only pad: %v", err)
	}
}

// TestFFEffectLayout: the effect is laid out as struct ff_effect, and its
// size is the one the ioctl number carries.
func TestFFEffectLayout(t *testing.T) {
	if want := 48; strconv.IntSize == 64 && ffEffectSize != want {
		t.Errorf("struct ff_effect is %d bytes, want %d", ffEffectSize, want)
	}
	e := ffRumbleEffect(-1, 0x1234, 0x5678, 300)
	u16 := func(at int) uint16 { return binary.NativeEndian.Uint16(e[at:]) }
	if u16(0) != ffRumble || int16(u16(2)) != -1 || u16(10) != 300 || u16(16) != 0x1234 || u16(18) != 0x5678 {
		t.Errorf("effect % x", e)
	}
	if size := evIOCSFF >> 16 & 0x3fff; size != uintptr(ffEffectSize) || evIOCSFF>>30 != 1 {
		t.Errorf("EVIOCSFF %#x", evIOCSFF)
	}
	p := ffPlay(3, true)
	if binary.NativeEndian.Uint16(p[timevalSize:]) != evFF || binary.NativeEndian.Uint16(p[timevalSize+2:]) != 3 ||
		binary.NativeEndian.Uint32(p[timevalSize+4:]) != 1 || len(p) != recordSize {
		t.Errorf("play % x", p)
	}
}

func TestNoInputDirectory(t *testing.T) {
	b := newEvdev(Config{Logger: slog.New(slog.DiscardHandler), Mappings: BuiltinMappings()}, filepath.Join(t.TempDir(), "none"), "", nil)
	if err := b.Start(func() {}); err != nil {
		t.Fatal(err)
	}
	var sink recordSink
	b.Poll(&sink)
	b.Close()
	if len(sink.calls) != 0 {
		t.Errorf("%+v", sink.calls)
	}
}

// fakeNode plays recorded bytes and answers axis queries from ranges.
type fakeNode struct {
	io.Reader
	ranges map[uint16]AxisRange
}

func (fakeNode) Close() error { return nil }

func (n fakeNode) axis(code int) (AxisRange, error) {
	r, ok := n.ranges[uint16(code)]
	if !ok {
		return AxisRange{}, errors.New("no such axis")
	}
	return r, nil
}

func (fakeNode) rumble(*int16, uint16, uint16, uint16) (bool, error) { return false, nil }

// evtestLine is an event line of evtest(1)'s output.
var evtestLine = regexp.MustCompile(`type (\d+) \(\w+\), code (\d+) \(\w+\), value (-?\d+)`)

// recording reads a recorded event fixture: the kernel records, and the
// states the test expects after each report.
func recording(t *testing.T, name string) (records []byte, want []State) {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "events", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	first := true
	for sc.Scan() {
		line := sc.Text()
		if first && !strings.HasPrefix(line, "# Authored, not captured") && !strings.HasPrefix(line, "# Captured") {
			t.Fatalf("%s does not say whether it was captured or authored", name)
		}
		first = false
		switch {
		case strings.HasPrefix(line, "#"):
		case strings.Contains(line, "SYN_REPORT"):
			records = append(records, record(evSyn, synReport, 0)...)
		case strings.Contains(line, "SYN_DROPPED"):
			records = append(records, record(evSyn, synDropped, 0)...)
		case strings.HasPrefix(line, "want: "):
			buttons, axes, _ := strings.Cut(strings.TrimPrefix(line, "want: "), " / ")
			var s State
			for _, b := range strings.Fields(buttons) {
				if b != "-" {
					n, _ := strconv.Atoi(b)
					s.Buttons |= 1 << n
				}
			}
			for i, a := range strings.Fields(axes) {
				v, _ := strconv.ParseFloat(a, 32)
				s.Axes[i] = float32(v)
			}
			want = append(want, s)
		default:
			m := evtestLine.FindStringSubmatch(line)
			if m == nil {
				t.Fatalf("cannot read %q", line)
			}
			typ, _ := strconv.Atoi(m[1])
			code, _ := strconv.Atoi(m[2])
			value, _ := strconv.Atoi(m[3])
			records = append(records, record(uint16(typ), uint16(code), int32(value))...)
		}
	}
	return records, want
}

// TestEvdevRecording: a recorded session of a pad, read in pieces of every
// size, gives the states it says.
func TestEvdevRecording(t *testing.T) {
	d := fixture(t, "xbox")[0]
	stick, trigger, hat := AxisRange{0, -32768, 32767}, AxisRange{0, 0, 1023}, AxisRange{0, -1, 1}
	ranges := map[uint16]AxisRange{absX: stick, absY: stick, absRX: stick, absRY: stick, absZ: trigger, absRZ: trigger, absHat0X: hat, absHat0Y: hat}
	records, want := recording(t, "xbox")
	for _, chunk := range []int{1, 7, recordSize, 3 * recordSize, len(records)} {
		t.Run(fmt.Sprint(chunk), func(t *testing.T) {
			b := newEvdev(Config{Logger: slog.New(slog.DiscardHandler), Mappings: BuiltinMappings()}, "", "", nil)
			id := newID()
			b.push(event{kind: kConnected, id: id, dev: &d, axes: ranges})
			r := reader{pad: id, node: fakeNode{&chunked{records, chunk}, ranges}, axes: []uint16{absX, absY, absZ, absRX, absRY, absRZ, absHat0X, absHat0Y}, push: b.push}
			for {
				if err := r.next(); err != nil {
					break
				}
			}
			var sink recordSink
			b.Poll(&sink)
			got := make([]State, 0, len(sink.calls))
			for _, c := range sink.calls[2:] { // after the connect and its state at rest
				got = append(got, c.state)
			}
			if len(got) != len(want) {
				t.Fatalf("%d states, want %d: %+v", len(got), len(want), got)
			}
			for i := range want {
				if !near(got[i], want[i]) {
					t.Errorf("state %d: %+v, want %+v", i, got[i], want[i])
				}
			}
		})
	}
}

// chunked reads at most n bytes at a time.
type chunked struct {
	b []byte
	n int
}

func (c *chunked) Read(p []byte) (int, error) {
	if len(c.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p[:min(len(p), c.n)], c.b)
	c.b = c.b[n:]
	return n, nil
}

// TestEvdevPollAllocatesNothing: a poll that applies queued stick motion
// and reports allocates nothing once its buffers have grown.
func TestEvdevPollAllocatesNothing(t *testing.T) {
	d := fixture(t, "xbox")[0]
	b := newEvdev(Config{Logger: slog.New(slog.DiscardHandler), Mappings: BuiltinMappings()}, "", "", nil)
	id := newID()
	stick := AxisRange{0, -32768, 32767}
	b.push(event{kind: kConnected, id: id, dev: &d, axes: map[uint16]AxisRange{absX: stick, absY: stick}})
	sink := &Hub{Pads: &input.GamepadsState{}}
	v := int32(0)
	batch := func() {
		for range 32 {
			v = (v + 997) % 32767
			b.push(event{kind: kChanged, id: id, typ: evAbs, code: absX, value: v})
			b.push(event{kind: kChanged, id: id, typ: evKey, code: btnSouth, value: v & 1})
			b.push(event{kind: kReport, id: id})
		}
		b.Poll(sink)
		sink.Flush()
		sink.Events = sink.Events[:0]
	}
	batch()
	if n := testing.AllocsPerRun(100, batch); n != 0 {
		t.Errorf("%v allocations per poll", n)
	}
}

func TestEventNodeChanged(t *testing.T) {
	rec := func(mask uint32, name string) []byte {
		padded := (len(name) + 4) &^ 3
		b := make([]byte, unix.SizeofInotifyEvent+padded)
		binary.NativeEndian.PutUint32(b[4:], mask)
		binary.NativeEndian.PutUint32(b[12:], uint32(padded))
		copy(b[unix.SizeofInotifyEvent:], name)
		return b
	}
	for _, tc := range []struct {
		b    []byte
		want bool
	}{
		{rec(unix.IN_CREATE, "event12"), true},
		{rec(unix.IN_CREATE, "js0"), false},
		{append(rec(unix.IN_CREATE, "mouse0"), rec(unix.IN_DELETE, "event3")...), true},
		{rec(unix.IN_Q_OVERFLOW, ""), true},
		{rec(unix.IN_CREATE, "by-id")[:unix.SizeofInotifyEvent+2], true}, // cut short
	} {
		if got := eventNodeChanged(tc.b); got != tc.want {
			t.Errorf("% x: %v", tc.b, got)
		}
	}
}

// TestEvdevNodeOnAFifo drives the real node type on a file that is no
// device: it opens writable, and the device requests fail cleanly.
func TestEvdevNodeOnAFifo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "event0")
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := openNode(path)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if !writable(n) {
		t.Error("a node opened read-write says it cannot rumble")
	}
	if _, err := n.axis(absX); !errors.Is(err, unix.ENOTTY) {
		t.Errorf("axis of a fifo: %v", err)
	}
	effect := int16(-1)
	if ok, err := n.rumble(&effect, 0, 0, 0); !ok || err != nil {
		t.Errorf("stopping an effect never uploaded: %v %v", ok, err)
	}
	if ok, err := n.rumble(&effect, 1, 1, 10); !ok || !errors.Is(err, unix.ENOTTY) || effect != -1 {
		t.Errorf("rumble on a fifo: %v %v %d", ok, err, effect)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() != 0 {
		ro, err := openNode(path)
		if err != nil {
			t.Fatal(err)
		}
		defer ro.Close()
		if writable(ro) {
			t.Error("a read-only node says it can rumble")
		}
	}
	if New(Config{}) == nil {
		t.Error("no system backend")
	}
}

// TestUinput drives the real kernel path with a virtual pad made through
// /dev/uinput. It is opt-in, and it grabs the pad before sending anything,
// so the kernel delivers its events to this test alone and never to the
// desktop.
func TestUinput(t *testing.T) {
	if os.Getenv("GAMEPAD_UINPUT") == "" {
		t.Skip("set GAMEPAD_UINPUT=1 to create a virtual pad on this machine")
	}
	u, err := os.OpenFile("/dev/uinput", os.O_WRONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Skipf("this user cannot write /dev/uinput: %v", err)
	}
	defer u.Close()
	const (
		uiSetEvBit  = 0x40045564
		uiSetKeyBit = 0x40045565
		uiSetAbsBit = 0x40045567
		uiDevCreate = 0x5501
		eviocGrab   = 0x40044590
	)
	ioctl := func(f *os.File, req uint, v int) {
		t.Helper()
		c, err := f.SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		var ioErr error
		if err := c.Control(func(fd uintptr) { ioErr = unix.IoctlSetInt(int(fd), req, v) }); err != nil || ioErr != nil {
			t.Fatalf("ioctl %#x: %v %v", req, err, ioErr)
		}
	}
	name := fmt.Sprintf("gamepad test %d", os.Getpid())
	var dev struct { // struct uinput_user_dev
		Name                          [80]byte
		Bus, Vendor, Product, Version uint16
		Effects                       uint32
		Max, Min, Fuzz, Flat          [absCount]int32
	}
	copy(dev.Name[:], name)
	dev.Bus, dev.Vendor, dev.Product, dev.Version = 6, 0x1234, 0x0099, 1
	ioctl(u, uiSetEvBit, evKey)
	ioctl(u, uiSetEvBit, evAbs)
	ioctl(u, uiSetKeyBit, btnSouth)
	ioctl(u, uiSetKeyBit, btnEast)
	for _, a := range []int{absX, absY} {
		ioctl(u, uiSetAbsBit, a)
		dev.Min[a], dev.Max[a] = -500, 1500
	}
	if err := binary.Write(u, binary.NativeEndian, dev); err != nil {
		t.Fatal(err)
	}

	tr := &tree{t: t}
	tr.b = newSystemBackend(Config{Logger: slog.New(slog.DiscardHandler), Mappings: BuiltinMappings()}).(*evdev)
	tr.b.open = func(path string) (node, error) {
		// Only the pad this test made: a real one is left alone.
		d, err := describe(filepath.Join(tr.b.sys, filepath.Base(path), "device"))
		if err != nil || d.Name != name {
			return nil, errors.New("not the test's pad")
		}
		n, err := openNode(path)
		if err == nil {
			ioctl(n.(evdevNode).File, eviocGrab, 1)
		}
		return n, err
	}
	tr.run()
	ioctl(u, uiDevCreate, 0)
	if c := tr.next("connected"); c.info.Name != name {
		t.Fatalf("%+v", c)
	}
	tr.next("state")
	if _, err := u.Write(bytes.Join([][]byte{record(evKey, btnSouth, 1), record(evAbs, absX, 1500), record(evSyn, synReport, 0)}, nil)); err != nil {
		t.Fatal(err)
	}
	if c := tr.next("state"); c.state.Buttons != 1<<ButtonSouth || c.state.Axes[0] != 1 {
		t.Errorf("%+v", c)
	}
	u.Close() // destroys the pad
	tr.next("disconnected")
}
