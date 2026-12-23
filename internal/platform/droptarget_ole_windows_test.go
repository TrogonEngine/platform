//go:build windows

package platform

import (
	"fmt"
	"reflect"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A drag made with OLE's DoDragDrop over the window reaches its registered
// drop target: this is the path Explorer's drags take, run in-process. The
// drag source drops as soon as no mouse button is held, so the drag enters
// the window under the cursor and drops there at once.
func TestDropTargetThroughDoDragDrop(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	p := newPlatformManager().(*windowsPlatform)
	if err := p.Init(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		p.Destroy()
		windows.NewLazySystemDLL("ole32.dll").NewProc("OleUninitialize").Call()
	}()
	created, err := p.CreateWindow(Config{Title: "OLE drop test", Width: 320, Height: 240})
	if err != nil {
		t.Fatal(err)
	}
	w := created.(*win32Window)
	if !w.dropTarget {
		t.Skip("RegisterDragDrop failed")
	}
	w.Show()
	// Drain the window creation events before simulating a drag.
	for e := p.PollEvents(); e.Type != EventNone; {
		e = p.PollEvents()
	}
	dragEvents(p)

	var center point
	center.x, center.y = 160, 120
	syscall.SyscallN(procClientToScreen.Addr(), uintptr(w.hwnd), uintptr(unsafe.Pointer(&center)))
	procSetCursorPos.Call(uintptr(center.x), uintptr(center.y))
	var at point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&at)))
	if at != center {
		t.Skipf("cannot place the cursor over the window (at %v, want %v)", at, center)
	}

	paths := []string{`C:\dropped.txt`}
	var result DragResult = -1
	// DoDragDrop asks the source whether to go on only when input arrives, so
	// without any it waits for ever.
	stop, stopped := make(chan struct{}), make(chan struct{})
	tid := windows.GetCurrentThreadId()
	go func() {
		defer close(stopped)
		nudgeDrag(stop, w.hwnd, tid, center)
	}()
	// DoDragDrop is modal: the drop target has queued its events when it
	// returns.
	startDragWindows(paths, func(r DragResult) { result = r })
	close(stop)
	<-stopped
	got := dragEvents(p)
	if result != DragCopied {
		t.Errorf("drag result = %v, want copied", result)
	}
	var dropped *Event
	for i := range got {
		if got[i].Type == EventDragDrop {
			dropped = &got[i]
		}
	}
	if len(got) == 0 || got[0].Type != EventDragEnter || !reflect.DeepEqual(got[0].DragPaths, paths) {
		t.Errorf("first event is not a DragEnter with the paths: %+v", got)
	}
	if dropped == nil || !reflect.DeepEqual(dropped.DragPaths, paths) {
		t.Fatalf("no DragDrop with the paths: %+v", got)
	}
}

// nudgeDrag keeps the cursor moving inside the window until stop closes: with
// SetCursorPos first, then with injected input. After 15 seconds it panics
// with the state of the input, as nothing can end a stuck DoDragDrop.
func nudgeDrag(stop <-chan struct{}, hwnd windows.HWND, tid uint32, at point) {
	proc := func(name string, args ...uintptr) uintptr {
		r, _, _ := user32.NewProc(name).Call(args...)
		return r
	}
	describe := func(h uintptr) string {
		var class, title [128]uint16
		var pid uint32
		proc("GetClassNameW", h, uintptr(unsafe.Pointer(&class[0])), 128)
		proc("GetWindowTextW", h, uintptr(unsafe.Pointer(&title[0])), 128)
		tid := proc("GetWindowThreadProcessId", h, uintptr(unsafe.Pointer(&pid)))
		return fmt.Sprintf("%#x class %q title %q pid %d tid %d", h, windows.UTF16ToString(class[:]), windows.UTF16ToString(title[:]), pid, tid)
	}
	start := time.Now()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for dx := int32(1); ; dx = -dx {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		switch took := time.Since(start); {
		case took < 5*time.Second:
			procSetCursorPos.Call(uintptr(at.x+dx), uintptr(at.y))
		case took < 15*time.Second:
			proc("mouse_event", 1, uintptr(dx), 0, 0, 0) // MOUSEEVENTF_MOVE
		default:
			var cur point
			procGetCursorPos.Call(uintptr(unsafe.Pointer(&cur)))
			var gui windows.GUIThreadInfo
			gui.Size = uint32(unsafe.Sizeof(gui))
			guiErr := windows.GetGUIThreadInfo(tid, &gui)
			packed := uintptr(uint32(cur.x)) | uintptr(uint32(cur.y))<<32
			panic(fmt.Sprintf("DoDragDrop is stuck\nour window: %s\npid %d tid %d\ncursor %v, want near %v\nunder cursor: %s\nforeground: %s\ncapture: %s\ngui: %+v %v\nleft button %#x, escape %#x",
				describe(uintptr(hwnd)), windows.GetCurrentProcessId(), tid, cur, at,
				describe(proc("WindowFromPoint", packed)), describe(proc("GetForegroundWindow")), describe(uintptr(gui.Capture)), gui, guiErr,
				proc("GetAsyncKeyState", 1), proc("GetAsyncKeyState", 0x1b)))
		}
	}
}
