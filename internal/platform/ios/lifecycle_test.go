package ios

import (
	"slices"
	"testing"
)

type step struct {
	cmd  Command
	want []Signal
}

func runSteps(t *testing.T, l *Lifecycle, steps []step) {
	t.Helper()
	for i, s := range steps {
		got := l.Apply(s.cmd)
		if !slices.Equal(got, s.want) {
			t.Fatalf("step %d (%v): signals %v, want %v", i, s.cmd, got, s.want)
		}
	}
}

func TestLifecycleColdStart(t *testing.T) {
	var l Lifecycle
	if l.Visible() || l.Surface() {
		t.Fatal("a lifecycle before launch is not visible")
	}
	runSteps(t, &l, []step{
		{CmdLaunched, nil}, // the renderer makes the first surface itself
		{CmdDidBecomeActive, []Signal{SigFocusGained}},
		{CmdDidBecomeActive, nil}, // no repeat
	})
	if l.State() != StateActive || !l.Focused() || !l.Visible() || !l.Surface() {
		t.Errorf("after launch: state %v focused %v visible %v", l.State(), l.Focused(), l.Visible())
	}
}

func TestLifecycleInterruption(t *testing.T) {
	// Control Center, an alert or a call banner: the app stays on screen,
	// keeps its surface and is suspended until it is active again.
	var l Lifecycle
	runSteps(t, &l, []step{
		{CmdLaunched, nil},
		{CmdDidBecomeActive, []Signal{SigFocusGained}},
		{CmdWillResignActive, []Signal{SigFocusLost, SigSuspended}},
		{CmdWillResignActive, nil},
	})
	if l.State() != StateInactive || !l.Visible() || l.Focused() {
		t.Errorf("interrupted: state %v visible %v focused %v", l.State(), l.Visible(), l.Focused())
	}
	runSteps(t, &l, []step{
		{CmdDidBecomeActive, []Signal{SigFocusGained, SigResumed}},
	})
}

func TestLifecycleBackgroundRoundTrip(t *testing.T) {
	var l Lifecycle
	runSteps(t, &l, []step{
		{CmdLaunched, nil},
		{CmdDidBecomeActive, []Signal{SigFocusGained}},
		{CmdWillResignActive, []Signal{SigFocusLost, SigSuspended}},
		{CmdDidEnterBackground, []Signal{SigSurfaceDestroyed}},
	})
	if l.State() != StateBackground || l.Visible() || l.Surface() {
		t.Errorf("background: state %v visible %v surface %v", l.State(), l.Visible(), l.Surface())
	}
	runSteps(t, &l, []step{
		// The surface comes back before the app is active, so the first
		// frame after OnResumed has somewhere to go.
		{CmdWillEnterForeground, []Signal{SigSurfaceCreated}},
		{CmdDidBecomeActive, []Signal{SigFocusGained, SigResumed}},
	})
}

func TestLifecycleBackgroundWithoutResign(t *testing.T) {
	// iOS always resigns first, but the state machine must not depend on
	// it: entering the background still suspends and drops the surface.
	var l Lifecycle
	runSteps(t, &l, []step{
		{CmdLaunched, nil},
		{CmdDidBecomeActive, []Signal{SigFocusGained}},
		{CmdDidEnterBackground, []Signal{SigFocusLost, SigSuspended, SigSurfaceDestroyed}},
		{CmdDidEnterBackground, nil},
		// A skipped foreground callback still gets the surface back.
		{CmdDidBecomeActive, []Signal{SigSurfaceCreated, SigFocusGained, SigResumed}},
	})
}

func TestLifecycleLaunchInBackground(t *testing.T) {
	// A background launch (location, fetch) never makes the app active.
	var l Lifecycle
	runSteps(t, &l, []step{
		{CmdLaunched, nil},
		{CmdDidEnterBackground, []Signal{SigSuspended, SigSurfaceDestroyed}},
		{CmdWillEnterForeground, []Signal{SigSurfaceCreated}},
		{CmdDidBecomeActive, []Signal{SigFocusGained, SigResumed}},
	})
}

func TestLifecycleMemoryAndTerminate(t *testing.T) {
	var l Lifecycle
	runSteps(t, &l, []step{
		{CmdLaunched, nil},
		{CmdDidBecomeActive, []Signal{SigFocusGained}},
		{CmdMemoryWarning, []Signal{SigLowMemory}},
		{CmdWillTerminate, []Signal{SigFocusLost, SigSuspended, SigTerminate}},
		{CmdWillTerminate, nil},
		{CmdDidBecomeActive, nil},
		{CmdWillEnterForeground, nil},
	})
	if l.State() != StateTerminated {
		t.Errorf("state %v, want Terminated", l.State())
	}
}

func TestNeedsAck(t *testing.T) {
	for s := SigResumed; s <= SigTerminate; s++ {
		if got := NeedsAck(s); got != (s == SigSurfaceDestroyed) {
			t.Errorf("NeedsAck(%v) = %v", s, got)
		}
	}
}

func TestNames(t *testing.T) {
	if CmdDidEnterBackground.String() != "DidEnterBackground" || Command(99).String() != "Command(99)" {
		t.Error("command names")
	}
	if SigSurfaceDestroyed.String() != "SurfaceDestroyed" || Signal(99).String() != "Signal(99)" {
		t.Error("signal names")
	}
	if StateBackground.String() != "Background" || AppState(99).String() != "AppState(99)" {
		t.Error("state names")
	}
	if OrientationLandscapeLeft.String() != "LandscapeLeft" || Orientation(9).String() != "Orientation(9)" {
		t.Error("orientation names")
	}
}
