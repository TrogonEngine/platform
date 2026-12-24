package android

import "fmt"

// Command is a NativeActivity callback, in the order the activity reports
// them on its Java main thread.
type Command uint8

// The NativeActivity callbacks the lifecycle reacts to.
const (
	CmdCreate Command = iota + 1
	CmdStart
	CmdResume
	CmdPause
	CmdStop
	CmdDestroy
	CmdWindowCreated
	CmdWindowResized
	CmdWindowRedrawNeeded
	CmdWindowDestroyed
	CmdFocusGained
	CmdFocusLost
	CmdConfigChanged
	CmdLowMemory
	CmdContentRectChanged
)

var commandNames = [...]string{
	CmdCreate:             "Create",
	CmdStart:              "Start",
	CmdResume:             "Resume",
	CmdPause:              "Pause",
	CmdStop:               "Stop",
	CmdDestroy:            "Destroy",
	CmdWindowCreated:      "WindowCreated",
	CmdWindowResized:      "WindowResized",
	CmdWindowRedrawNeeded: "WindowRedrawNeeded",
	CmdWindowDestroyed:    "WindowDestroyed",
	CmdFocusGained:        "FocusGained",
	CmdFocusLost:          "FocusLost",
	CmdConfigChanged:      "ConfigChanged",
	CmdLowMemory:          "LowMemory",
	CmdContentRectChanged: "ContentRectChanged",
}

func (c Command) String() string {
	if int(c) < len(commandNames) && commandNames[c] != "" {
		return commandNames[c]
	}
	return fmt.Sprintf("Command(%d)", c)
}

// Signal is what the app is told after a command.
type Signal uint8

// The signals of the lifecycle.
const (
	// SigResumed: the activity is visible again after a stop (onStart).
	SigResumed Signal = iota + 1
	// SigSuspended: the activity is no longer visible (onStop). Stop
	// rendering and save state.
	SigSuspended
	// SigSurfaceCreated: a native window exists; GPU surfaces can be made.
	SigSurfaceCreated
	// SigSurfaceDestroyed: the native window goes away. The app must drop
	// its GPU surface before the backend lets the activity continue.
	SigSurfaceDestroyed
	// SigResized: the native window changed size.
	SigResized
	// SigRedraw: the system wants a new frame (after a resize, say).
	SigRedraw
	SigFocusGained
	SigFocusLost
	// SigConfigChanged: density, orientation or night mode may differ.
	SigConfigChanged
	// SigInsetsChanged: the content rectangle (the window minus system
	// bars and the soft keyboard) changed.
	SigInsetsChanged
	SigLowMemory
	// SigDestroyed: the activity is gone. The process may get a new one.
	SigDestroyed
)

var signalNames = [...]string{
	SigResumed:          "Resumed",
	SigSuspended:        "Suspended",
	SigSurfaceCreated:   "SurfaceCreated",
	SigSurfaceDestroyed: "SurfaceDestroyed",
	SigResized:          "Resized",
	SigRedraw:           "Redraw",
	SigFocusGained:      "FocusGained",
	SigFocusLost:        "FocusLost",
	SigConfigChanged:    "ConfigChanged",
	SigInsetsChanged:    "InsetsChanged",
	SigLowMemory:        "LowMemory",
	SigDestroyed:        "Destroyed",
}

func (s Signal) String() string {
	if int(s) < len(signalNames) && signalNames[s] != "" {
		return signalNames[s]
	}
	return fmt.Sprintf("Signal(%d)", s)
}

// ActivityState is where the activity is between onCreate and onDestroy.
type ActivityState uint8

// The activity states.
const (
	StateNone ActivityState = iota
	StateCreated
	StateStarted // visible, not in front (onStart, or onPause)
	StateResumed // in front (onResume)
	StateStopped
	StateDestroyed
)

func (s ActivityState) String() string {
	switch s {
	case StateNone:
		return "None"
	case StateCreated:
		return "Created"
	case StateStarted:
		return "Started"
	case StateResumed:
		return "Resumed"
	case StateStopped:
		return "Stopped"
	case StateDestroyed:
		return "Destroyed"
	}
	return fmt.Sprintf("ActivityState(%d)", s)
}

// Lifecycle is the NativeActivity state machine. It turns the callbacks
// into the signals the app acts on, so the backend applies each callback
// under one lock and the rules live, and are tested, here. One Lifecycle
// lasts the whole process: an activity recreated after a configuration
// change continues it.
type Lifecycle struct {
	state     ActivityState
	window    uintptr // ANativeWindow*, 0 when none
	focused   bool
	suspended bool // stopped since the app last heard it was visible
}

// State returns the activity state.
func (l *Lifecycle) State() ActivityState { return l.state }

// Window returns the current ANativeWindow, 0 when there is none.
func (l *Lifecycle) Window() uintptr { return l.window }

// Focused reports whether the activity's window has input focus.
func (l *Lifecycle) Focused() bool { return l.focused }

// Visible reports whether the activity is started (visible, maybe behind
// another window) and has a native window: rendering is useful.
func (l *Lifecycle) Visible() bool {
	return l.window != 0 && (l.state == StateStarted || l.state == StateResumed)
}

// Apply applies one callback and returns the signals for the app, in order.
// window is the ANativeWindow of the window callbacks, ignored otherwise.
func (l *Lifecycle) Apply(cmd Command, window uintptr) []Signal {
	var out []Signal
	switch cmd {
	case CmdCreate:
		l.state = StateCreated
	case CmdStart:
		l.state = StateStarted
		if l.suspended {
			l.suspended = false
			out = append(out, SigResumed)
		}
	case CmdResume:
		l.state = StateResumed
	case CmdPause:
		if l.state == StateResumed {
			l.state = StateStarted
		}
	case CmdStop:
		l.state = StateStopped
		if !l.suspended {
			l.suspended = true
			out = append(out, SigSuspended)
		}
	case CmdDestroy:
		if l.window != 0 {
			l.window = 0
			out = append(out, SigSurfaceDestroyed)
		}
		if l.focused {
			l.focused = false
			out = append(out, SigFocusLost)
		}
		l.state = StateDestroyed
		out = append(out, SigDestroyed)
	case CmdWindowCreated:
		if window == 0 {
			break
		}
		if l.window != 0 && l.window != window {
			// The old window was never reported destroyed: drop it first.
			out = append(out, SigSurfaceDestroyed)
		}
		if l.window != window {
			l.window = window
			out = append(out, SigSurfaceCreated)
		}
	case CmdWindowResized:
		if l.window != 0 {
			out = append(out, SigResized)
		}
	case CmdWindowRedrawNeeded:
		if l.window != 0 {
			out = append(out, SigRedraw)
		}
	case CmdWindowDestroyed:
		if l.window != 0 {
			l.window = 0
			out = append(out, SigSurfaceDestroyed)
		}
	case CmdFocusGained:
		if !l.focused {
			l.focused = true
			out = append(out, SigFocusGained)
		}
	case CmdFocusLost:
		if l.focused {
			l.focused = false
			out = append(out, SigFocusLost)
		}
	case CmdConfigChanged:
		out = append(out, SigConfigChanged)
	case CmdLowMemory:
		out = append(out, SigLowMemory)
	case CmdContentRectChanged:
		out = append(out, SigInsetsChanged)
	}
	return out
}

// NeedsAck reports whether the activity must wait, before its callback
// returns, until the app has acted on the signal: the native window stays
// valid only until onNativeWindowDestroyed returns.
func NeedsAck(s Signal) bool { return s == SigSurfaceDestroyed }
