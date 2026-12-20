package platform

import (
	"sync"
	"time"

	"github.com/gogpu/gpucontext"
	"github.com/trogonengine/platform/internal/platform/android"
	"github.com/trogonengine/platform/internal/platform/eventqueue"
)

// The Android backend's state machine and event queue. This file has no
// build tag so that its rules run in the host's tests: the NDK is reached
// only through androidNative, which platform_android.go implements with
// libandroid.so and the tests with a fake.
//
// The process is started by NativeActivity, which loads the app as a shared
// library and calls ANativeActivity_onCreate (activity_export_android.go).
// That registers the activity callbacks (activity_android.go) and starts the
// app's main in a goroutine. The callbacks run on the Java main thread: they
// update androidState under its lock and queue events, which the app's loop
// polls on its own thread as on the desktop.

// androidNative is what androidState asks of the NDK.
type androidNative interface {
	// windowSize returns an ANativeWindow's size in pixels.
	windowSize(window uintptr) (w, h int)
	// config reads the density and night mode of the configuration.
	config(assets uintptr) (density, night int32, ok bool)
	// finish asks an activity to finish.
	finish(activity uintptr)
	// logError reports a backend error to logcat.
	logError(msg string)
}

// androidState is the process-wide state the activity callbacks and the
// platform manager share. One activity at a time; a recreated activity
// replaces the old one.
type androidState struct {
	native androidNative

	mu sync.Mutex

	life     android.Lifecycle
	activity uintptr // ANativeActivity*, 0 before onCreate and after onDestroy
	assets   uintptr // AAssetManager*

	density int32
	night   int32
	content android.Rect

	physW, physH int // size of the current native window, pixels

	// winID is the app's window once CreateWindow returned it, 0 before.
	// Until then the renderer cannot hold the native window, so its
	// destruction needs no acknowledgement; nor after winLive is cleared,
	// when the app is done with the window.
	winID   WindowID
	winLive bool

	// ackPending is set while a destroyed native window waits for the app
	// to release its GPU surface; ack receives that release.
	ackPending bool
	ack        chan struct{}
	ackTimeout time.Duration

	// changed wakes CreateWindow waiting for the first native window.
	changed *sync.Cond

	events *eventqueue.Queue[Event]
	wake   chan struct{}

	finishing bool          // the app asked the activity to finish
	destroyed chan struct{} // closed by onDestroy while finishing
}

// surfaceAckTimeout bounds how long onNativeWindowDestroyed waits for the
// app to release the GPU surface. Android reports the app as not responding
// after five seconds on its main thread; past this the window is let go and
// an error logged.
const surfaceAckTimeout = 3 * time.Second

func newAndroidState(native androidNative) *androidState {
	s := &androidState{
		native:     native,
		events:     eventqueue.New[Event](0),
		wake:       make(chan struct{}, 1),
		ack:        make(chan struct{}, 1),
		ackTimeout: surfaceAckTimeout,
		density:    android.DensityMedium,
	}
	s.changed = sync.NewCond(&s.mu)
	return s
}

// scale returns the scale factor. Caller holds mu.
func (s *androidState) scale() float64 { return android.ScaleFromDensity(s.density) }

// push queues an event for the app and wakes its loop.
func (s *androidState) push(ev Event) {
	s.events.Push(ev)
	s.wakeUp()
}

func (s *androidState) wakeUp() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// resizeEvent builds an EventResize for the current window size. Caller
// holds mu.
func (s *androidState) resizeEvent() Event {
	w, h := android.LogicalSize(s.physW, s.physH, s.scale())
	return Event{
		Type: EventResize, WindowID: s.winID,
		Width: w, Height: h, PhysicalWidth: s.physW, PhysicalHeight: s.physH,
	}
}

// readWindowSize refreshes the cached native window size. Caller holds mu.
func (s *androidState) readWindowSize() {
	if w := s.life.Window(); w != 0 {
		s.physW, s.physH = s.native.windowSize(w)
	} else {
		s.physW, s.physH = 0, 0
	}
}

// readConfig refreshes density and night mode and reports whether the
// density changed. Caller holds mu.
func (s *androidState) readConfig() bool {
	if s.assets == 0 {
		return false
	}
	density, night, ok := s.native.config(s.assets)
	if !ok {
		return false
	}
	s.night = night
	if density == s.density {
		return false
	}
	s.density = density
	return true
}

// create binds the state to a new activity.
func (s *androidState) create(activity, assets uintptr) {
	s.mu.Lock()
	s.activity = activity
	s.assets = assets
	s.readConfig()
	s.mu.Unlock()
	s.apply(android.CmdCreate, 0)
}

// callback applies an activity callback and, for a native window being
// destroyed, waits until the app released its GPU surface.
func (s *androidState) callback(cmd android.Command, window uintptr) {
	if s.apply(cmd, window) {
		s.waitSurfaceRelease()
	}
}

// apply runs one activity callback through the lifecycle and queues what
// the app must hear. It returns true when the caller must wait for the app
// to release the GPU surface before returning to Android.
func (s *androidState) apply(cmd android.Command, window uintptr) (wait bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sig := range s.life.Apply(cmd, window) {
		if s.applySignal(sig) {
			wait = true
		}
	}
	return wait
}

// applySignal queues the events of one signal. Caller holds mu.
func (s *androidState) applySignal(sig android.Signal) (wait bool) {
	id := s.winID
	switch sig {
	case android.SigResumed:
		s.push(Event{Type: EventResumed, WindowID: id})
	case android.SigSuspended:
		s.push(Event{Type: EventSuspended, WindowID: id})
	case android.SigSurfaceCreated:
		s.readWindowSize()
		s.push(Event{Type: EventSurfaceCreated, WindowID: id})
		s.push(s.resizeEvent())
		s.changed.Broadcast()
	case android.SigSurfaceDestroyed:
		s.readWindowSize()
		if s.winLive {
			// Drop an acknowledgement left over from a timed-out wait.
			select {
			case <-s.ack:
			default:
			}
			s.ackPending = true
			wait = true
		}
		s.push(Event{Type: EventSurfaceDestroyed, WindowID: id})
		s.changed.Broadcast()
	case android.SigResized:
		s.readWindowSize()
		s.push(s.resizeEvent())
	case android.SigRedraw, android.SigInsetsChanged:
		s.push(Event{Type: EventExpose, WindowID: id})
	case android.SigFocusGained, android.SigFocusLost:
		s.push(Event{Type: EventFocus, WindowID: id, Focused: sig == android.SigFocusGained})
	case android.SigConfigChanged:
		s.readWindowSize()
		if s.readConfig() {
			w, h := android.LogicalSize(s.physW, s.physH, s.scale())
			s.push(Event{Type: EventScaleChanged, WindowID: id, ScaleFactor: s.scale(), Width: w, Height: h})
			s.push(s.resizeEvent())
		}
	case android.SigLowMemory:
		s.push(Event{Type: EventLowMemory, WindowID: id})
	case android.SigDestroyed:
		s.activity = 0
		if s.destroyed != nil {
			close(s.destroyed)
			s.destroyed = nil
		}
	}
	return wait
}

// waitSurfaceRelease blocks the activity callback until the app released
// the GPU surface, or ackTimeout passed.
func (s *androidState) waitSurfaceRelease() {
	select {
	case <-s.ack:
	case <-time.After(s.ackTimeout):
		s.native.logError("android: the app did not release its GPU surface in time; letting the native window go")
	}
	s.mu.Lock()
	s.ackPending = false
	s.mu.Unlock()
}

// releaseSurface acknowledges a pending native window destruction.
func (s *androidState) releaseSurface() {
	s.mu.Lock()
	pending := s.ackPending
	s.ackPending = false
	s.mu.Unlock()
	if pending {
		select {
		case s.ack <- struct{}{}:
		default:
		}
	}
}

// windowGone tells that the app is done with its window: a later native
// window destruction needs no acknowledgement, and one pending is released.
func (s *androidState) windowGone() {
	s.mu.Lock()
	s.winLive = false
	s.mu.Unlock()
	s.releaseSurface()
}

// finish asks the activity to finish, once.
func (s *androidState) finish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finishing {
		return
	}
	s.finishing = true
	if s.activity == 0 {
		return
	}
	s.destroyed = make(chan struct{})
	s.native.finish(s.activity)
}

// waitDestroyed waits until the finishing activity is destroyed, at most d.
func (s *androidState) waitDestroyed(d time.Duration) {
	s.mu.Lock()
	ch := s.destroyed
	s.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case <-ch:
	case <-time.After(d):
	}
}

// pollEvent returns the next queued event, EventNone when there is none.
func (s *androidState) pollEvent() Event {
	ev, ok := s.events.Pop()
	if !ok {
		return Event{Type: EventNone}
	}
	return ev
}

// waitEvents blocks until an event is queued or WakeUp is called.
func (s *androidState) waitEvents() {
	if s.events.Len() > 0 {
		return
	}
	<-s.wake
}

// keyInput queues the events of a key event and reports whether the app
// took it (AInputQueue_finishEvent's handled flag).
func (s *androidState) keyInput(ke android.KeyEvent) bool {
	res := android.TranslateKey(ke)
	s.mu.Lock()
	id := s.winID
	s.mu.Unlock()
	if res.Deliver {
		typ := EventKeyUp
		if res.Down {
			typ = EventKeyDown
		}
		s.events.Push(Event{Type: typ, WindowID: id, Key: res.Key, Mods: res.Mods,
			Payload: keyEventPayload(res.LayoutText)})
		if res.Char != 0 {
			s.events.Push(Event{Type: EventChar, WindowID: id, Char: res.Char, Mods: res.Mods})
		}
	}
	if res.CloseRequest {
		// Back asks the app to close; its close handler may veto.
		s.events.Push(Event{Type: EventClose, WindowID: id})
	}
	s.wakeUp()
	return res.Handled
}

// motionInput queues the events of a motion event and reports whether the
// app took it.
func (s *androidState) motionInput(me *android.MotionEvent, tr *android.MotionTranslator) bool {
	s.mu.Lock()
	scale, id := s.scale(), s.winID
	s.mu.Unlock()
	res := tr.Translate(me, scale)
	for _, p := range res.Pointers {
		s.events.Push(Event{Type: pointerEventType(p.Type), WindowID: id, Pointer: p})
	}
	if res.Scroll != nil {
		s.events.Push(Event{Type: EventScroll, WindowID: id, Scroll: *res.Scroll})
	}
	if len(res.Pointers) > 0 || res.Scroll != nil {
		s.wakeUp()
	}
	return res.Handled
}

// pointerEventType maps a gpucontext pointer event type to the platform's.
// A cancel travels as a pointer-up whose Pointer.Type is PointerCancel.
func pointerEventType(t gpucontext.PointerEventType) EventType {
	switch t {
	case gpucontext.PointerDown:
		return EventPointerDown
	case gpucontext.PointerUp, gpucontext.PointerCancel:
		return EventPointerUp
	case gpucontext.PointerEnter:
		return EventPointerEnter
	case gpucontext.PointerLeave:
		return EventPointerLeave
	}
	return EventPointerMove
}
