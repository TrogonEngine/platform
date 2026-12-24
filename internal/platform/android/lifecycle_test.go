package android

import (
	"slices"
	"testing"
)

type step struct {
	cmd    Command
	window uintptr
	want   []Signal
}

func runSteps(t *testing.T, l *Lifecycle, steps []step) {
	t.Helper()
	for i, s := range steps {
		got := l.Apply(s.cmd, s.window)
		if !slices.Equal(got, s.want) {
			t.Fatalf("step %d (%v): signals %v, want %v", i, s.cmd, got, s.want)
		}
	}
}

func TestLifecycleColdStart(t *testing.T) {
	var l Lifecycle
	runSteps(t, &l, []step{
		{CmdCreate, 0, nil},
		{CmdStart, 0, nil}, // the first start is not a resume: the app was never suspended
		{CmdResume, 0, nil},
		{CmdWindowCreated, 0xa0, []Signal{SigSurfaceCreated}},
		{CmdWindowResized, 0xa0, []Signal{SigResized}},
		{CmdWindowRedrawNeeded, 0xa0, []Signal{SigRedraw}},
		{CmdFocusGained, 0, []Signal{SigFocusGained}},
		{CmdFocusGained, 0, nil}, // no repeat
	})
	if l.State() != StateResumed || l.Window() != 0xa0 || !l.Focused() || !l.Visible() {
		t.Errorf("after start: state %v window %#x focused %v visible %v", l.State(), l.Window(), l.Focused(), l.Visible())
	}
}

func TestLifecycleBackgroundAndBack(t *testing.T) {
	var l Lifecycle
	runSteps(t, &l, []step{
		{CmdCreate, 0, nil}, {CmdStart, 0, nil}, {CmdResume, 0, nil},
		{CmdWindowCreated, 0xa0, []Signal{SigSurfaceCreated}},
		{CmdFocusGained, 0, []Signal{SigFocusGained}},
		// Home pressed: pause, focus loss, the surface goes, stop.
		{CmdPause, 0, nil},
		{CmdFocusLost, 0, []Signal{SigFocusLost}},
		{CmdWindowDestroyed, 0xa0, []Signal{SigSurfaceDestroyed}},
		{CmdStop, 0, []Signal{SigSuspended}},
	})
	if l.Visible() || l.State() != StateStopped {
		t.Fatalf("in background: visible %v state %v", l.Visible(), l.State())
	}
	runSteps(t, &l, []step{
		// Back to the app: a new window, often at another address.
		{CmdStart, 0, []Signal{SigResumed}},
		{CmdResume, 0, nil},
		{CmdWindowCreated, 0xb0, []Signal{SigSurfaceCreated}},
		{CmdFocusGained, 0, []Signal{SigFocusGained}},
	})
	if !l.Visible() || l.Window() != 0xb0 {
		t.Errorf("back in front: visible %v window %#x", l.Visible(), l.Window())
	}
}

func TestLifecycleStopBeforeSurfaceLoss(t *testing.T) {
	// Some devices stop the activity before the surface goes.
	var l Lifecycle
	runSteps(t, &l, []step{
		{CmdCreate, 0, nil}, {CmdStart, 0, nil}, {CmdResume, 0, nil},
		{CmdWindowCreated, 0xa0, []Signal{SigSurfaceCreated}},
		{CmdPause, 0, nil},
		{CmdStop, 0, []Signal{SigSuspended}},
	})
	if l.Visible() {
		t.Error("a stopped activity with a window is not visible")
	}
	runSteps(t, &l, []step{
		{CmdWindowDestroyed, 0xa0, []Signal{SigSurfaceDestroyed}},
		{CmdWindowDestroyed, 0xa0, nil}, // twice is harmless
		{CmdWindowResized, 0xa0, nil},   // no window, nothing to resize
		{CmdWindowRedrawNeeded, 0xa0, nil},
	})
}

func TestLifecyclePauseWithoutStop(t *testing.T) {
	// A dialog or split screen pauses the activity but keeps it visible:
	// still a surface, no suspension.
	var l Lifecycle
	runSteps(t, &l, []step{
		{CmdCreate, 0, nil}, {CmdStart, 0, nil}, {CmdResume, 0, nil},
		{CmdWindowCreated, 0xa0, []Signal{SigSurfaceCreated}},
		{CmdPause, 0, nil},
	})
	if l.State() != StateStarted || !l.Visible() {
		t.Errorf("paused: state %v visible %v", l.State(), l.Visible())
	}
	runSteps(t, &l, []step{{CmdResume, 0, nil}})
}

func TestLifecycleRecreatedActivity(t *testing.T) {
	// A configuration change the manifest does not handle destroys the
	// activity and creates another in the same process.
	var l Lifecycle
	runSteps(t, &l, []step{
		{CmdCreate, 0, nil}, {CmdStart, 0, nil}, {CmdResume, 0, nil},
		{CmdWindowCreated, 0xa0, []Signal{SigSurfaceCreated}},
		{CmdFocusGained, 0, []Signal{SigFocusGained}},
		{CmdPause, 0, nil},
		{CmdStop, 0, []Signal{SigSuspended}},
		// onDestroy with the window still reported: it is dropped first.
		{CmdDestroy, 0, []Signal{SigSurfaceDestroyed, SigFocusLost, SigDestroyed}},
		{CmdCreate, 0, nil},
		{CmdStart, 0, []Signal{SigResumed}},
		{CmdResume, 0, nil},
		{CmdWindowCreated, 0xc0, []Signal{SigSurfaceCreated}},
	})
}

func TestLifecycleWindowReplacedWithoutDestroy(t *testing.T) {
	var l Lifecycle
	runSteps(t, &l, []step{
		{CmdCreate, 0, nil}, {CmdStart, 0, nil},
		{CmdWindowCreated, 0xa0, []Signal{SigSurfaceCreated}},
		{CmdWindowCreated, 0xa0, nil}, // the same window again: nothing
		{CmdWindowCreated, 0xb0, []Signal{SigSurfaceDestroyed, SigSurfaceCreated}},
		{CmdWindowCreated, 0, nil}, // a null window is ignored
	})
	if l.Window() != 0xb0 {
		t.Errorf("window %#x, want 0xb0", l.Window())
	}
}

func TestLifecycleOtherSignals(t *testing.T) {
	var l Lifecycle
	runSteps(t, &l, []step{
		{CmdConfigChanged, 0, []Signal{SigConfigChanged}},
		{CmdLowMemory, 0, []Signal{SigLowMemory}},
		{CmdContentRectChanged, 0, []Signal{SigInsetsChanged}},
		{CmdFocusLost, 0, nil}, // never focused
		{CmdStop, 0, []Signal{SigSuspended}},
		{CmdStop, 0, nil}, // already suspended
	})
}

func TestNeedsAck(t *testing.T) {
	for s := SigResumed; s <= SigDestroyed; s++ {
		if got, want := NeedsAck(s), s == SigSurfaceDestroyed; got != want {
			t.Errorf("NeedsAck(%v) = %v", s, got)
		}
	}
}

func TestLifecycleNames(t *testing.T) {
	if CmdWindowDestroyed.String() != "WindowDestroyed" || Command(99).String() != "Command(99)" {
		t.Error("command names")
	}
	if SigSurfaceDestroyed.String() != "SurfaceDestroyed" || Signal(99).String() != "Signal(99)" {
		t.Error("signal names")
	}
	if StateResumed.String() != "Resumed" || ActivityState(99).String() != "ActivityState(99)" {
		t.Error("state names")
	}
}
