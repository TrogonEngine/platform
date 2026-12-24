//go:build android

package platform

import (
	"bufio"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/trogonengine/platform/internal/gamepad"
	"github.com/trogonengine/platform/internal/platform/android"
	"golang.org/x/sys/unix"
)

// ANativeActivity field offsets on LP64 (android/native_activity.h).
const (
	activityCallbacksOff        = 0
	activityInternalDataPathOff = 32
	activityAssetManagerOff     = 64
)

// The slots of ANativeActivityCallbacks, in declaration order.
const (
	cbStart = iota
	cbResume
	cbSaveInstanceState
	cbPause
	cbStop
	cbDestroy
	cbWindowFocusChanged
	cbNativeWindowCreated
	cbNativeWindowResized
	cbNativeWindowRedrawNeeded
	cbNativeWindowDestroyed
	cbInputQueueCreated
	cbInputQueueDestroyed
	cbContentRectChanged
	cbConfigurationChanged
	cbLowMemory
	cbCount
)

// logTag is the logcat tag of the app's stdout, stderr and backend logs.
const logTag = "trogon"

var (
	setupOnce   sync.Once
	setupErr    error
	callbacks   [cbCount]uintptr
	mainStarted atomic.Bool
)

// androidOnCreate is ANativeActivity_onCreate: it binds the backend to the
// new activity and, the first time, starts the app's main. Later activities
// of the same process (after a configuration change the manifest does not
// handle) join the running app.
func androidOnCreate(activity, _, _ uintptr, mainFn func()) {
	setupOnce.Do(func() { setupErr = setupProcess(activity) })
	if setupErr != nil {
		// stderr reaches logcat through the Go runtime's own writer.
		println("trogon: Android setup failed:", setupErr.Error())
		return
	}
	cbs := peekPtr(activity + activityCallbacksOff)
	for i, fn := range callbacks {
		pokePtr(cbs+uintptr(i)*unsafe.Sizeof(uintptr(0)), fn)
	}

	theAndroid.create(activity, peekPtr(activity+activityAssetManagerOff))

	if mainStarted.CompareAndSwap(false, true) {
		go runMain(mainFn)
	}
}

// runMain runs the app's main. When it returns the program is over, as on
// the desktop: the activity is finished and the process exits.
func runMain(mainFn func()) {
	mainFn()
	theAndroid.finish()
	theAndroid.waitDestroyed(2 * time.Second)
	flushStdio()
	os.Exit(0)
}

// setupProcess loads the NDK, sends stdout and stderr to logcat, sets the
// directories Go's os package looks for and makes the activity callbacks.
func setupProcess(activity uintptr) error {
	if err := loadNDK(); err != nil {
		return err
	}
	redirectStdio()
	if dir := goString(peekPtr(activity + activityInternalDataPathOff)); dir != "" {
		setEnvDefault("HOME", dir)
		setEnvDefault("FILESDIR", dir)
		tmp := filepath.Join(dir, "tmp")
		if err := os.MkdirAll(tmp, 0o700); err == nil {
			setEnvDefault("TMPDIR", tmp)
		}
	}
	return makeCallbacks()
}

func setEnvDefault(key, value string) {
	if os.Getenv(key) == "" {
		_ = os.Setenv(key, value)
	}
}

// makeCallbacks creates the C entry points of the activity callbacks.
func makeCallbacks() error {
	s := theAndroid
	cmd := func(c android.Command) func(activity uintptr) {
		return func(uintptr) { s.callback(c, 0) }
	}
	win := func(c android.Command) func(activity, window uintptr) {
		return func(_, window uintptr) { s.callback(c, window) }
	}
	fns := [cbCount]any{
		cbStart:  cmd(android.CmdStart),
		cbResume: cmd(android.CmdResume),
		// No saved state: the app keeps its state in memory or saves it
		// itself on EventSuspended.
		cbSaveInstanceState: func(_, _ uintptr) uintptr { return 0 },
		cbPause:             cmd(android.CmdPause),
		cbStop:              cmd(android.CmdStop),
		cbDestroy:           cmd(android.CmdDestroy),
		cbWindowFocusChanged: func(_, hasFocus uintptr) {
			if uint32(hasFocus) != 0 { // a C int: the upper half is undefined
				s.callback(android.CmdFocusGained, 0)
			} else {
				s.callback(android.CmdFocusLost, 0)
			}
		},
		cbNativeWindowCreated:      win(android.CmdWindowCreated),
		cbNativeWindowResized:      win(android.CmdWindowResized),
		cbNativeWindowRedrawNeeded: win(android.CmdWindowRedrawNeeded),
		cbNativeWindowDestroyed:    win(android.CmdWindowDestroyed),
		cbInputQueueCreated:        func(_, queue uintptr) { s.startInput(queue) },
		cbInputQueueDestroyed:      func(_, queue uintptr) { s.stopInput(queue) },
		cbContentRectChanged: func(_, rect uintptr) {
			r := android.Rect{Left: peekI32(rect), Top: peekI32(rect + 4), Right: peekI32(rect + 8), Bottom: peekI32(rect + 12)}
			s.mu.Lock()
			s.content = r
			s.mu.Unlock()
			s.callback(android.CmdContentRectChanged, 0)
		},
		cbConfigurationChanged: cmd(android.CmdConfigChanged),
		cbLowMemory:            cmd(android.CmdLowMemory),
	}
	for i, fn := range fns {
		cb, err := newActivityCallback(fn)
		if err != nil {
			return err
		}
		callbacks[i] = cb
	}
	return nil
}

// Stdout and stderr go to logcat, a line per entry: an app process has
// them on /dev/null otherwise.
var stdioWriters []*android.LineWriter

func redirectStdio() {
	for _, r := range []struct {
		fd       int
		priority int32
	}{{1, android.LogInfo}, {2, android.LogWarn}} {
		var p [2]int
		if err := unix.Pipe2(p[:], unix.O_CLOEXEC); err != nil {
			continue
		}
		if err := unix.Dup3(p[1], r.fd, 0); err != nil {
			_ = unix.Close(p[0])
			_ = unix.Close(p[1])
			continue
		}
		_ = unix.Close(p[1])
		w := &android.LineWriter{Priority: r.priority, Emit: func(priority int32, line string) {
			logcatWrite(priority, logTag, line)
		}}
		stdioWriters = append(stdioWriters, w)
		go pumpLog(os.NewFile(uintptr(p[0]), "logcat"), w) //nolint:gosec // a pipe descriptor
	}
}

func pumpLog(r io.Reader, w *android.LineWriter) {
	br := bufio.NewReader(r)
	buf := make([]byte, 4096)
	for {
		n, err := br.Read(buf)
		if n > 0 {
			_, _ = w.Write(buf[:n])
		}
		if err != nil {
			w.Flush()
			return
		}
	}
}

func flushStdio() {
	_ = os.Stdout.Sync()
	_ = os.Stderr.Sync()
	time.Sleep(20 * time.Millisecond) // let the pumps read what is in the pipes
	for _, w := range stdioWriters {
		w.Flush()
	}
}

// Input runs on a thread of its own: the input queue is attached to that
// thread's looper, so the thread sleeps until input arrives and then reads
// it, while the app's loop waits on its event queue.

const looperIdentInput = 1

type inputThread struct {
	queue  uintptr
	looper atomic.Uintptr
	stop   atomic.Bool
	done   chan struct{}
}

var currentInput struct {
	sync.Mutex
	t *inputThread
}

// startInput attaches a new input queue to a new input thread.
func (s *androidState) startInput(queue uintptr) {
	currentInput.Lock()
	defer currentInput.Unlock()
	if currentInput.t != nil {
		currentInput.t.halt()
		s.inputDetached()
	}
	t := &inputThread{queue: queue, done: make(chan struct{})}
	ready := make(chan struct{})
	go t.run(s, ready)
	<-ready
	currentInput.t = t
}

// stopInput detaches the queue: Android destroys it when the callback
// returns.
func (s *androidState) stopInput(queue uintptr) {
	currentInput.Lock()
	defer currentInput.Unlock()
	if t := currentInput.t; t != nil && t.queue == queue {
		t.halt()
		s.inputDetached()
		currentInput.t = nil
	}
}

func (t *inputThread) halt() {
	t.stop.Store(true)
	if l := t.looper.Load(); l != 0 {
		ndk.looperWake.call(l)
	}
	<-t.done
}

func (t *inputThread) run(s *androidState, ready chan<- struct{}) {
	// The looper belongs to this OS thread; the goroutine ends the thread
	// when it returns locked.
	runtime.LockOSThread()
	defer close(t.done)
	looper := ndk.looperPrepare.ptr(android.LooperPrepareAllowNonCallbacks)
	ndk.queueAttach.call(t.queue, looper, looperIdentInput, 0, 0)
	t.looper.Store(looper)
	close(ready)

	evp := new(uintptr) // AInputEvent* out-parameter, pinned for the thread
	var pin runtime.Pinner
	pin.Pin(evp)
	defer pin.Unpin()
	out := uintptr(unsafe.Pointer(evp))

	forever := int32(-1)
	for !t.stop.Load() {
		ident := ndk.looperPollOnce.i32(uintptr(forever), 0, 0, 0) //nolint:gosec // -1: wait without timeout
		if ident != looperIdentInput || t.stop.Load() {
			continue
		}
		for ndk.queueGetEvent.i32(t.queue, out) >= 0 {
			ev := *evp
			if ndk.queuePreDispatch.i32(t.queue, ev) != 0 {
				continue // the IME takes it first; it comes back if unused
			}
			handled := s.handleInput(ev)
			h := uintptr(0)
			if handled {
				h = 1
			}
			ndk.queueFinish.call(t.queue, ev, h)
		}
	}
	ndk.queueDetach.call(t.queue)
}

// handleInput reads one input event, queues what it becomes and reports
// whether the app took it.
func (s *androidState) handleInput(ev uintptr) bool {
	switch ndk.eventType.i32(ev) {
	case android.InputEventTypeKey:
		key := readKeyEvent(ev)
		if s.controllerKey(ndk.eventDevice.i32(ev), key) {
			return true
		}
		return s.keyInput(key)
	case android.InputEventTypeMotion:
		if ndk.eventSource.i32(ev)&android.SourceJoystick == android.SourceJoystick {
			if ndk.motionAction.i32(ev)&android.MotionActionMask == android.MotionActionCancel {
				return s.pads.Cancel(ndk.eventDevice.i32(ev))
			}
			if ndk.motionCount.ptr(ev) == 0 {
				return false
			}
			axis := func(code uintptr) float32 { return ndk.motionAxis.f32(ev, code, 0) }
			return s.controllerAxes(ndk.eventDevice.i32(ev), gamepad.AndroidAxes{
				X: axis(android.AxisX), Y: axis(android.AxisY), Z: axis(android.AxisZ), RZ: axis(android.AxisRZ),
				Left:  max(axis(android.AxisLTrigger), axis(android.AxisBrake)),
				Right: max(axis(android.AxisRTrigger), axis(android.AxisGas)),
				HatX:  axis(android.AxisHatX), HatY: axis(android.AxisHatY),
			})
		}
		me := readMotionEvent(ev)
		return s.motionInput(&me)
	}
	return false
}

func readKeyEvent(ev uintptr) android.KeyEvent {
	return android.KeyEvent{
		Action:      ndk.keyAction.i32(ev),
		KeyCode:     ndk.keyCode.i32(ev),
		MetaState:   ndk.keyMeta.i32(ev),
		Flags:       ndk.keyFlags.i32(ev),
		RepeatCount: ndk.keyRepeat.i32(ev),
		Source:      ndk.eventSource.i32(ev),
		EventTime:   int64(ndk.keyTime.call(ev)), //nolint:gosec // nanoseconds since boot
	}
}

// maxPointers bounds the pointers read from one event (Android allows 16).
const maxPointers = 16

func readMotionEvent(ev uintptr) android.MotionEvent {
	me := android.MotionEvent{
		Action:      ndk.motionAction.i32(ev),
		Source:      ndk.eventSource.i32(ev),
		ButtonState: ndk.motionButtons.i32(ev),
		MetaState:   ndk.motionMeta.i32(ev),
		EventTime:   int64(ndk.motionTime.call(ev)), //nolint:gosec // nanoseconds since boot
	}
	n := min(int(ndk.motionCount.ptr(ev)), maxPointers) //nolint:gosec // small count
	scroll := me.ActionMasked() == android.MotionActionScroll
	me.Pointers = make([]android.Pointer, n)
	for i := range n {
		idx := uintptr(i)
		p := &me.Pointers[i]
		p.ID = ndk.motionID.i32(ev, idx)
		p.ToolType = ndk.motionTool.i32(ev, idx)
		p.X = ndk.motionX.f32(ev, idx)
		p.Y = ndk.motionY.f32(ev, idx)
		p.Pressure = ndk.motionPressure.f32(ev, idx)
		p.TouchMajor = ndk.motionTouchMajor.f32(ev, idx)
		if scroll {
			p.VScroll = ndk.motionAxis.f32(ev, android.AxisVScroll, idx)
			p.HScroll = ndk.motionAxis.f32(ev, android.AxisHScroll, idx)
		}
	}
	return me
}

// PackagedAssets returns the APK's assets/ directory as an fs.FS, nil when
// the program was not started by NativeActivity.
func PackagedAssets() fs.FS {
	s := theAndroid
	s.mu.Lock()
	am := s.assets
	s.mu.Unlock()
	if am == 0 {
		return nil
	}
	return android.NewAssetFS(ndkAssets{am: am})
}

// ndkAssets implements android.AssetManager with AAssetManager.
type ndkAssets struct{ am uintptr }

func (m ndkAssets) OpenAsset(name string) (android.Asset, bool) {
	var a uintptr
	withCString(name, func(cname uintptr) {
		a = ndk.assetOpen.ptr(m.am, cname, android.AssetModeStreaming)
	})
	if a == 0 {
		return nil, false
	}
	return &ndkAsset{a: a}, true
}

func (m ndkAssets) ListDir(dir string) []string {
	var d uintptr
	withCString(dir, func(cdir uintptr) { d = ndk.dirOpen.ptr(m.am, cdir) })
	if d == 0 {
		return nil
	}
	defer ndk.dirClose.call(d)
	var names []string
	for {
		name := ndk.dirNext.ptr(d)
		if name == 0 {
			return names
		}
		names = append(names, goString(name))
	}
}

// ndkAsset is an open AAsset.
type ndkAsset struct{ a uintptr }

var errAssetClosed = errors.New("android: asset closed")

func (a *ndkAsset) Read(p []byte) (int, error) {
	if a.a == 0 {
		return 0, errAssetClosed
	}
	if len(p) == 0 {
		return 0, nil
	}
	var pin runtime.Pinner
	pin.Pin(&p[0])
	defer pin.Unpin()
	n := ndk.assetRead.i32(a.a, uintptr(unsafe.Pointer(&p[0])), uintptr(len(p)))
	switch {
	case n < 0:
		return 0, errors.New("android: asset read failed")
	case n == 0:
		return 0, io.EOF
	}
	return int(n), nil
}

func (a *ndkAsset) Seek(offset int64, whence int) (int64, error) {
	if a.a == 0 {
		return 0, errAssetClosed
	}
	pos := int64(ndk.assetSeek.call(a.a, uintptr(offset), uintptr(whence))) //nolint:gosec // off64_t and int travel as words
	if pos < 0 {
		return 0, errors.New("android: asset seek failed")
	}
	return pos, nil
}

func (a *ndkAsset) Length() int64 {
	if a.a == 0 {
		return 0
	}
	return int64(ndk.assetLength.call(a.a)) //nolint:gosec // off64_t
}

func (a *ndkAsset) Close() error {
	if a.a == 0 {
		return errAssetClosed
	}
	ndk.assetClose.call(a.a)
	a.a = 0
	return nil
}
