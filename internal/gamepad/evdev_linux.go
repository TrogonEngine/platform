//go:build linux

package gamepad

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/trogonengine/platform/input"
)

const (
	// maxNodes bounds the event nodes one scan looks at.
	maxNodes = 1024
	// settle is how long a scan waits after a hot-plug notification: a pad
	// brings several nodes, and udev changes their permissions next.
	settle = 20 * time.Millisecond
	// retry is when a pad that could not be opened is tried again, and how
	// often devices are looked for when the kernel cannot notify.
	retry = 2 * time.Second
	// maxQueued bounds the events kept between two polls. A pad reports up
	// to 1000 times a second, so only a frame of seconds, such as a load
	// that blocks, reaches it.
	maxQueued = 1 << 14
)

func newSystemBackend(cfg Config) Backend {
	return newEvdev(cfg, "/dev/input", "/sys/class/input", openNode)
}

// node is an open event node.
type node interface {
	io.ReadCloser
	axis(code int) (AxisRange, error)
	// rumble uploads and plays, or stops, a rumble effect; ok is false for
	// a node opened read-only.
	rumble(effect *int16, strong, weak uint16, ms uint16) (ok bool, err error)
}

// kind is what a queued evdev event reports.
type kind uint8

const (
	kConnected    kind = iota + 1 // dev and axes are set
	kChanged                      // one kernel event: typ, code and value
	kReport                       // SYN_REPORT: the changes before it form one state
	kResynced                     // events were lost; axes holds the axes
	kDisconnected                 // gone, or no longer read
)

// event is what the reading goroutines hand to Poll.
type event struct {
	kind   kind
	id     input.GamepadID
	dev    *Device
	axes   map[uint16]AxisRange
	rumble bool
	typ    uint16
	code   uint16
	value  int32
	at     time.Time
}

// evdev reads pads from evdev. It decides what each device is from sysfs,
// which needs no permission, and opens only pads. A goroutine follows
// hot-plug and one per pad reads it; Poll applies what they queued.
type evdev struct {
	log  *slog.Logger
	db   *Mappings
	dev  string // /dev/input
	sys  string // /sys/class/input
	open func(path string) (node, error)

	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	queue    []event
	spare    []event
	overflow bool
	woken    bool // wake was called for the queued events
	wake     func()
	nodes    map[input.GamepadID]*openPad // the pads being read, for Rumble

	pads map[input.GamepadID]*pad // Poll's goroutine only
}

func newEvdev(cfg Config, dev, sys string, open func(string) (node, error)) *evdev {
	return &evdev{
		log: cfg.Logger, db: cfg.Mappings, dev: dev, sys: sys, open: open,
		nodes: map[input.GamepadID]*openPad{}, pads: map[input.GamepadID]*pad{},
	}
}

// openPad is a pad being read.
type openPad struct {
	id     input.GamepadID
	node   node
	dead   bool  // reading failed; wait for the node to go away (scan goroutine)
	rumble bool  // the device has the rumble effect and the node is writable
	effect int16 // the uploaded rumble effect, -1 for none (under evdev.mu)
}

// push queues e and wakes the app if the queue was empty.
func (b *evdev) push(e event) {
	b.mu.Lock()
	if len(b.queue) >= maxQueued && (e.kind == kChanged || e.kind == kReport) {
		b.overflow = true
		b.mu.Unlock()
		return
	}
	b.queue = append(b.queue, e)
	wake := !b.woken && b.wake != nil
	b.woken = true
	f := b.wake
	b.mu.Unlock()
	if wake {
		f()
	}
}

// Start implements [Backend].
func (b *evdev) Start(wake func()) error {
	if _, err := os.Stat(b.dev); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	b.mu.Lock()
	b.wake = wake
	b.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	b.cancel = cancel
	b.wg.Go(func() { b.run(ctx) })
	return nil
}

// Close implements [Backend].
func (b *evdev) Close() {
	if b.cancel != nil {
		b.cancel()
		b.wg.Wait()
		b.cancel = nil
	}
}

// Poll implements [Backend].
func (b *evdev) Poll(sink Sink) {
	b.mu.Lock()
	q, overflow := b.queue, b.overflow
	b.queue, b.overflow, b.woken = b.spare[:0], false, false
	b.mu.Unlock()

	for i := range q {
		e := &q[i]
		p := b.pads[e.id]
		switch {
		case e.kind == kConnected && p == nil:
			m := b.db.Find(e.dev)
			b.pads[e.id] = newPad(e.dev, m, e.axes)
			inf := info(e.dev, m)
			inf.Rumble = e.rumble
			sink.Connected(e.id, inf)
			b.log.Info("gamepad: connected", "name", e.dev.Name, "node", e.dev.Node, "mapped", m != nil)
			sink.State(e.id, b.pads[e.id].state(), e.at)
		case p == nil:
		case e.kind == kChanged:
			p.change(e.typ, e.code, e.value)
		case e.kind == kReport:
			if p.dirty {
				sink.State(e.id, p.state(), e.at)
			}
		case e.kind == kResynced:
			if e.axes != nil {
				p.axes = e.axes
			}
			p.reset(e.axes)
			sink.State(e.id, p.state(), e.at)
		case e.kind == kDisconnected:
			delete(b.pads, e.id)
			sink.Disconnected(e.id)
			b.log.Info("gamepad: disconnected", "pad", e.id)
		}
	}
	if overflow {
		b.log.Warn("gamepad: events were dropped during a long frame")
		now := time.Now()
		for id, p := range b.pads {
			p.reset(nil)
			sink.State(id, p.state(), now)
		}
	}

	clear(q)
	b.mu.Lock()
	b.spare = q[:0]
	b.mu.Unlock()
}

// Rumble implements [Backend]. The kernel stops the effect after d by
// itself; d is capped at a minute.
func (b *evdev) Rumble(id input.GamepadID, low, high float32, d time.Duration) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.nodes[id]
	if p == nil {
		return ErrNotConnected
	}
	if !p.rumble {
		return ErrNoRumble
	}
	ms := uint16(min(max(d.Milliseconds(), 0), 60000))
	strong, weak := motor(low), motor(high)
	if ms == 0 {
		strong, weak = 0, 0
	}
	ok, err := p.node.rumble(&p.effect, strong, weak, ms)
	if !ok {
		return ErrNoRumble
	}
	return err
}

// hotplug is the state of run: the pads open, by Device.ID, and the ones
// that could not be opened.
type hotplug struct {
	b        *evdev
	ctx      context.Context
	readers  sync.WaitGroup
	failed   chan *openPad
	pads     map[string]*openPad
	denied   map[string]refusal
	watching bool
}

// refusal is a pad that could not be opened. udev gives the user access a
// moment after the node appears, so only a refusal that lasts is reported.
type refusal struct {
	since    time.Time
	reported bool
}

// run follows hot-plug until ctx ends.
func (b *evdev) run(ctx context.Context) {
	h := &hotplug{b: b, ctx: ctx, failed: make(chan *openPad), pads: map[string]*openPad{}, denied: map[string]refusal{}}
	defer h.closeAll()

	// Watch before the first scan, so that no device falls between them.
	notify := make(chan struct{}, 1)
	h.watching = true
	if err := b.watch(ctx, &h.readers, notify); err != nil {
		b.log.Info("gamepad: no hot-plug notification; looking for pads every 2 s", "err", err)
		h.watching = false
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-notify:
			timer.Reset(settle)
		case p := <-h.failed:
			if !p.dead {
				p.dead = true
				h.gone(p)
				timer.Reset(settle)
			}
		case <-timer.C:
			if h.rescan() {
				timer.Reset(retry)
			}
		}
	}
}

// closeAll closes every pad and waits for the readers.
func (h *hotplug) closeAll() {
	h.b.mu.Lock()
	for _, p := range h.pads {
		closeNode(p.node)
	}
	clear(h.b.nodes)
	h.b.mu.Unlock()
	h.readers.Wait()
}

// gone reports a pad no longer read.
func (h *hotplug) gone(p *openPad) {
	h.b.forget(p)
	h.b.push(event{kind: kDisconnected, id: p.id, at: time.Now()})
}

// rescan opens the pads that came and closes the ones that went. It reports
// whether to look again later without a notification.
func (h *hotplug) rescan() (again bool) {
	devs := h.b.scan()
	want := map[string]*Device{}
	selected := Select(devs, func(d *Device) bool { return h.b.db.Find(d) != nil })
	for i := range selected {
		want[selected[i].ID] = &selected[i]
	}
	for _, key := range slices.Sorted(maps.Keys(h.pads)) {
		p := h.pads[key]
		present := slices.ContainsFunc(devs, func(d Device) bool { return d.ID == key })
		if present && (want[key] != nil || p.dead) {
			continue // read, or failed and waiting for its node to go
		}
		if !p.dead {
			h.gone(p) // hidden, as Steam shows a virtual pad, or gone
		}
		p.dead = true
		closeNode(p.node)
		delete(h.pads, key)
	}
	maps.DeleteFunc(h.denied, func(key string, _ refusal) bool { return want[key] == nil })
	for i := range selected {
		if d := &selected[i]; h.pads[d.ID] == nil {
			h.open(d)
		}
	}
	again = !h.watching
	for _, r := range h.denied {
		again = again || !r.reported
	}
	return again
}

// open opens a pad, reports it connected and starts its reader.
func (h *hotplug) open(d *Device) {
	b := h.b
	n, err := b.open(filepath.Join(b.dev, d.Node))
	if err != nil {
		r, again := h.denied[d.ID]
		if !again {
			r.since = time.Now()
		} else if !r.reported && time.Since(r.since) >= retry {
			r.reported = true
			b.log.Warn("gamepad: a pad is connected but cannot be read; it needs the udev uaccess rule or the input group", "name", d.Name, "node", d.Node, "err", err)
		}
		h.denied[d.ID] = r
		return
	}
	delete(h.denied, d.ID)
	p := &openPad{id: newID(), node: n, effect: -1}
	h.pads[d.ID] = p
	axes := make(map[uint16]AxisRange)
	var codes []uint16
	for c := range uint16(absCount) {
		if !d.hasAbs(int(c)) {
			continue
		}
		if r, err := n.axis(int(c)); err == nil {
			axes[c] = r
			codes = append(codes, c)
		}
	}
	p.rumble = d.rumbles() && writable(n)
	b.mu.Lock()
	b.nodes[p.id] = p
	b.mu.Unlock()
	b.push(event{kind: kConnected, id: p.id, dev: d, axes: axes, rumble: p.rumble, at: time.Now()})
	h.readers.Go(func() {
		r := reader{pad: p.id, node: n, axes: codes, push: b.push}
		for {
			if err := r.next(); err != nil {
				break
			}
		}
		select {
		case h.failed <- p:
		case <-h.ctx.Done():
		}
	})
}

// closeNode closes a file that is no longer read. A failure leaves nothing
// to do: the descriptor is released either way.
func closeNode(c io.Closer) {
	_ = c.Close()
}

// forget stops Rumble from reaching p, which is no longer read.
func (b *evdev) forget(p *openPad) {
	b.mu.Lock()
	delete(b.nodes, p.id)
	b.mu.Unlock()
}

// writable reports whether n was opened for writing, which rumble needs.
func writable(n node) bool {
	ok, _ := n.rumble(nil, 0, 0, 0)
	return ok
}

// watch sends to notify whenever an event node appears, goes away or
// changes its permissions.
func (b *evdev) watch(ctx context.Context, wg *sync.WaitGroup, notify chan<- struct{}) error {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "inotify")
	if _, err := unix.InotifyAddWatch(fd, b.dev, unix.IN_CREATE|unix.IN_MOVED_TO|unix.IN_ATTRIB|unix.IN_DELETE|unix.IN_ONLYDIR); err != nil {
		closeNode(f)
		return err
	}
	wg.Go(func() {
		defer closeNode(f)
		defer context.AfterFunc(ctx, func() { closeNode(f) })()
		buf := make([]byte, 64*(unix.SizeofInotifyEvent+unix.NAME_MAX+1))
		for {
			n, err := f.Read(buf)
			if err != nil {
				if ctx.Err() == nil {
					b.log.Warn("gamepad: hot-plug notification stopped", "err", err)
				}
				return
			}
			if !eventNodeChanged(buf[:n]) {
				continue
			}
			select {
			case notify <- struct{}{}:
			default:
			}
		}
	})
	return nil
}

// eventNodeChanged reports whether inotify records in b name an event node,
// or say that records were lost.
func eventNodeChanged(b []byte) bool {
	for len(b) >= unix.SizeofInotifyEvent {
		mask := binary.NativeEndian.Uint32(b[4:])
		size := int(binary.NativeEndian.Uint32(b[12:]))
		b = b[unix.SizeofInotifyEvent:]
		if mask&unix.IN_Q_OVERFLOW != 0 {
			return true
		}
		if size < 0 || size > len(b) {
			return true
		}
		if _, ok := nodeNumber(strings.TrimRight(string(b[:size]), "\x00")); ok {
			return true
		}
		b = b[size:]
	}
	return false
}

func nodeNumber(name string) (int, bool) {
	s, ok := strings.CutPrefix(name, "event")
	n, err := strconv.ParseUint(s, 10, 31)
	return int(n), ok && err == nil
}

// scan describes every event node, in node order.
func (b *evdev) scan() []Device {
	d, err := os.Open(b.dev)
	if err != nil {
		return nil
	}
	defer closeNode(d)
	names, _ := d.Readdirnames(maxNodes)
	names = slices.DeleteFunc(names, func(n string) bool { _, ok := nodeNumber(n); return !ok })
	slices.SortFunc(names, func(x, y string) int {
		i, _ := nodeNumber(x)
		j, _ := nodeNumber(y)
		return i - j
	})
	var out []Device
	for _, n := range names {
		dev, err := describe(filepath.Join(b.sys, n, "device"))
		if err != nil {
			// Normal for a device that goes away during the scan.
			b.log.Debug("gamepad: skipped a device", "node", n, "err", err)
			continue
		}
		dev.Node = n
		out = append(out, dev)
	}
	return out
}

// describe reads an input device's directory in sysfs.
func describe(dir string) (Device, error) {
	id, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return Device{}, err
	}
	d := Device{ID: id}
	attr := func(name string) string {
		f, err := os.Open(filepath.Join(id, name)) //nolint:gosec // G304: a sysfs attribute of an input device
		if err != nil {
			return ""
		}
		defer closeNode(f)
		b, _ := io.ReadAll(io.LimitReader(f, 1024))
		return strings.TrimSpace(string(b))
	}
	d.Name, d.Phys = attr("name"), attr("phys")
	for name, v := range map[string]*uint16{"bustype": &d.Bus, "vendor": &d.Vendor, "product": &d.Product, "version": &d.Version} {
		n, err := strconv.ParseUint(attr("id/"+name), 16, 16)
		if err != nil {
			return Device{}, fmt.Errorf("gamepad: %s/id/%s: %w", id, name, err)
		}
		*v = uint16(n)
	}
	var abs, rel, props [1]uint64
	for name, out := range map[string][]uint64{"capabilities/key": d.Keys[:], "capabilities/abs": abs[:], "capabilities/rel": rel[:], "capabilities/ff": d.FF[:], "properties": props[:]} {
		if err := parseBits(attr(name), strconv.IntSize, out); err != nil {
			return Device{}, err
		}
	}
	d.Abs, d.Rel, d.Props = abs[0], rel[0], props[0]
	return d, nil
}

// evdevNode is a device file.
type evdevNode struct {
	*os.File
	write bool
}

func openNode(path string) (node, error) {
	// Non-blocking, so that Close ends a pending read. Writable if the user
	// may, for rumble: udev's uaccess rule grants both.
	f, err := os.OpenFile(path, os.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0) //nolint:gosec // G304: an event node of /dev/input
	if err == nil {
		return evdevNode{f, true}, nil
	}
	f, err = os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0) //nolint:gosec // G304: an event node of /dev/input
	if err != nil {
		return nil, err
	}
	return evdevNode{f, false}, nil
}

// axis asks the kernel for an axis's value and range: EVIOCGABS, which
// fills a struct input_absinfo of six 32-bit integers (value, minimum,
// maximum, fuzz, flat, resolution).
func (n evdevNode) axis(code int) (AxisRange, error) {
	var info [6]int32
	const evIOCGABS = 2<<30 | 24<<16 | 'E'<<8 | 0x40
	if err := n.ioctl(evIOCGABS+uintptr(code), unsafe.Pointer(&info)); err != nil { //nolint:gosec // G103: the kernel fills 24 bytes, the request says so
		return AxisRange{}, err
	}
	return AxisRange{Value: info[0], Min: info[1], Max: info[2]}, nil
}

func (n evdevNode) ioctl(req uintptr, arg unsafe.Pointer) error {
	raw, err := n.SyscallConn()
	if err != nil {
		return err
	}
	var errno unix.Errno
	if err := raw.Control(func(fd uintptr) {
		_, _, errno = unix.Syscall(unix.SYS_IOCTL, fd, req, uintptr(arg))
	}); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

// rumble implements [node]. A nil effect only asks whether the node is
// writable.
func (n evdevNode) rumble(effect *int16, strong, weak uint16, ms uint16) (bool, error) {
	if !n.write {
		return false, nil
	}
	if effect == nil {
		return true, nil
	}
	if strong == 0 && weak == 0 {
		if *effect < 0 {
			return true, nil
		}
		play := ffPlay(*effect, false)
		_, err := n.Write(play[:])
		return true, err
	}
	e := ffRumbleEffect(*effect, strong, weak, ms)
	if err := n.ioctl(evIOCSFF, unsafe.Pointer(&e)); err != nil { //nolint:gosec // G103: struct ff_effect, sized by the request
		return true, fmt.Errorf("gamepad: upload rumble: %w", err)
	}
	*effect = int16(binary.NativeEndian.Uint16(e[2:])) //nolint:gosec // G115: the kernel's s16 id, bit for bit
	play := ffPlay(*effect, true)
	_, err := n.Write(play[:])
	return true, err
}

// reader decodes a pad's struct input_event records: a timeval of two
// longs, then the type and code (16 bits each) and the value (32).
type reader struct {
	pad  input.GamepadID
	node node
	axes []uint16
	push func(event)
	buf  [64 * recordSize]byte
	have int
	lost bool // the kernel's buffer overflowed; skip to the next report
}

const (
	timevalSize = strconv.IntSize / 8 * 2
	recordSize  = timevalSize + 8
)

// next waits for events and queues them. It allocates nothing but the
// axes of a resync.
func (r *reader) next() error {
	n, err := r.node.Read(r.buf[r.have:])
	if err != nil {
		return err
	}
	now := time.Now()
	b := r.buf[:r.have+n]
	for ; len(b) >= recordSize; b = b[recordSize:] {
		typ := binary.NativeEndian.Uint16(b[timevalSize:])
		code := binary.NativeEndian.Uint16(b[timevalSize+2:])
		value := int32(binary.NativeEndian.Uint32(b[timevalSize+4:])) //nolint:gosec // G115: the kernel's s32 value, bit for bit
		switch {
		case typ == evSyn && code == synDropped:
			r.lost = true
		case typ == evSyn && code == synReport && r.lost:
			r.lost = false
			axes := map[uint16]AxisRange{}
			for _, c := range r.axes {
				if a, err := r.node.axis(int(c)); err == nil {
					axes[c] = a
				}
			}
			r.push(event{kind: kResynced, id: r.pad, axes: axes, at: now})
		case r.lost:
		case typ == evSyn && code == synReport:
			r.push(event{kind: kReport, id: r.pad, at: now})
		case typ == evKey || typ == evAbs:
			r.push(event{kind: kChanged, id: r.pad, typ: typ, code: code, value: value, at: now})
		}
	}
	r.have = copy(r.buf[:], b)
	return nil
}
