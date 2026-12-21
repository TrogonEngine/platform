package ios

import "fmt"

// Command is a UIApplicationDelegate callback, in the order UIKit reports
// them on the main thread.
type Command uint8

// The application delegate callbacks the lifecycle reacts to.
const (
	// CmdLaunched is application:didFinishLaunchingWithOptions:, after the
	// backend made the window, the view and its CAMetalLayer.
	CmdLaunched Command = iota + 1
	CmdWillResignActive
	CmdDidBecomeActive
	CmdDidEnterBackground
	CmdWillEnterForeground
	CmdMemoryWarning
	CmdWillTerminate
)

var commandNames = [...]string{
	CmdLaunched:            "Launched",
	CmdWillResignActive:    "WillResignActive",
	CmdDidBecomeActive:     "DidBecomeActive",
	CmdDidEnterBackground:  "DidEnterBackground",
	CmdWillEnterForeground: "WillEnterForeground",
	CmdMemoryWarning:       "MemoryWarning",
	CmdWillTerminate:       "WillTerminate",
}

func (c Command) String() string {
	if int(c) < len(commandNames) && commandNames[c] != "" {
		return commandNames[c]
	}
	return fmt.Sprintf("Command(%d)", c)
}

// Signal is what the app is told after a command. The names match the
// Android backend's: the platform turns both into the same events.
type Signal uint8

// The signals of the lifecycle.
const (
	// SigResumed: the app is active again after a suspension.
	SigResumed Signal = iota + 1
	// SigSuspended: the app stops being active (an alert, the app
	// switcher, Control Center, a call, or the way to the background).
	// Stop the game clock and save state.
	SigSuspended
	// SigSurfaceCreated: the app is coming back to the foreground; the GPU
	// surface can be made again on the same CAMetalLayer.
	SigSurfaceCreated
	// SigSurfaceDestroyed: the app enters the background, where iOS
	// forbids GPU work. The app must drop its GPU surface before the
	// backend lets the delegate callback return.
	SigSurfaceDestroyed
	SigFocusGained
	SigFocusLost
	SigLowMemory
	// SigTerminate: iOS ends the process (applicationWillTerminate:).
	SigTerminate
)

var signalNames = [...]string{
	SigResumed:          "Resumed",
	SigSuspended:        "Suspended",
	SigSurfaceCreated:   "SurfaceCreated",
	SigSurfaceDestroyed: "SurfaceDestroyed",
	SigFocusGained:      "FocusGained",
	SigFocusLost:        "FocusLost",
	SigLowMemory:        "LowMemory",
	SigTerminate:        "Terminate",
}

func (s Signal) String() string {
	if int(s) < len(signalNames) && signalNames[s] != "" {
		return signalNames[s]
	}
	return fmt.Sprintf("Signal(%d)", s)
}

// AppState is UIApplicationState plus the states around it.
type AppState uint8

// The application states.
const (
	StateNotRunning AppState = iota
	StateInactive            // in the foreground, not receiving events
	StateActive              // in the foreground, receiving events
	StateBackground
	StateTerminated
)

func (s AppState) String() string {
	switch s {
	case StateNotRunning:
		return "NotRunning"
	case StateInactive:
		return "Inactive"
	case StateActive:
		return "Active"
	case StateBackground:
		return "Background"
	case StateTerminated:
		return "Terminated"
	}
	return fmt.Sprintf("AppState(%d)", s)
}

// Lifecycle is the UIApplication state machine. It turns the delegate
// callbacks into the signals the app acts on, so the backend applies each
// callback under one lock and the rules live, and are tested, here.
//
// The rules: leaving the active state suspends (OnSuspended), becoming
// active again resumes (OnResumed). Entering the background also releases
// the GPU surface, since iOS kills an app that submits GPU work there; the
// way back to the foreground recreates it before the app is active again.
// The CAMetalLayer itself stays: only the wgpu surface on it goes.
type Lifecycle struct {
	state     AppState
	surface   bool // the app may hold a GPU surface on the layer
	focused   bool
	suspended bool // suspended since the app last heard it was resumed
}

// State returns the application state.
func (l *Lifecycle) State() AppState { return l.state }

// Focused reports whether the app receives events (it is active).
func (l *Lifecycle) Focused() bool { return l.focused }

// Surface reports whether the app may hold a GPU surface: launched and not
// in the background.
func (l *Lifecycle) Surface() bool { return l.surface }

// Visible reports whether rendering is useful: in the foreground, active or
// not (an inactive app is still on screen, behind an alert, say).
func (l *Lifecycle) Visible() bool {
	return l.surface && (l.state == StateInactive || l.state == StateActive)
}

// Apply applies one callback and returns the signals for the app, in order.
func (l *Lifecycle) Apply(cmd Command) []Signal {
	var out []Signal
	switch cmd {
	case CmdLaunched:
		// The renderer makes the first surface when the app starts: no
		// signal for it.
		l.state = StateInactive
		l.surface = true
	case CmdDidBecomeActive:
		if l.state == StateTerminated {
			break
		}
		if !l.surface {
			// The foreground callback was skipped: make the surface anyway.
			l.surface = true
			out = append(out, SigSurfaceCreated)
		}
		l.state = StateActive
		if !l.focused {
			l.focused = true
			out = append(out, SigFocusGained)
		}
		if l.suspended {
			l.suspended = false
			out = append(out, SigResumed)
		}
	case CmdWillResignActive:
		if l.state == StateActive {
			l.state = StateInactive
		}
		out = l.suspend(out)
	case CmdDidEnterBackground:
		l.state = StateBackground
		out = l.suspend(out)
		if l.surface {
			l.surface = false
			out = append(out, SigSurfaceDestroyed)
		}
	case CmdWillEnterForeground:
		if l.state == StateTerminated {
			break
		}
		l.state = StateInactive
		if !l.surface {
			l.surface = true
			out = append(out, SigSurfaceCreated)
		}
	case CmdMemoryWarning:
		out = append(out, SigLowMemory)
	case CmdWillTerminate:
		if l.state == StateTerminated {
			break
		}
		out = l.suspend(out)
		l.state = StateTerminated
		out = append(out, SigTerminate)
	}
	return out
}

// suspend adds the signals of leaving the active state.
func (l *Lifecycle) suspend(out []Signal) []Signal {
	if l.focused {
		l.focused = false
		out = append(out, SigFocusLost)
	}
	if !l.suspended {
		l.suspended = true
		out = append(out, SigSuspended)
	}
	return out
}

// NeedsAck reports whether the delegate callback must wait, before it
// returns, until the app has acted on the signal: once
// applicationDidEnterBackground: returns, GPU work is no longer allowed.
func NeedsAck(s Signal) bool { return s == SigSurfaceDestroyed }
