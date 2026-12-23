//go:build windows

package platform

import (
	"reflect"
	"runtime"
	"syscall"
	"testing"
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
	// Another program's window may cover this one, as the terminal of the CI
	// runner does: DoDragDrop would then get no input and wait for ever.
	const topmost = ^uintptr(0) // HWND_TOPMOST
	procSetWindowPos.Call(uintptr(w.hwnd), topmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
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
	// WindowFromPoint takes the point by value: in one register on 64-bit
	// Windows, in two stack slots on x86.
	arg := []uintptr{uintptr(uint32(at.x)), uintptr(uint32(at.y))}
	if unsafe.Sizeof(arg[0]) == 8 {
		arg = []uintptr{uintptr(uint64(uint32(at.x)) | uint64(uint32(at.y))<<32)}
	}
	under, _, _ := user32.NewProc("WindowFromPoint").Call(arg...)
	if under != uintptr(w.hwnd) {
		t.Skipf("another window (%#x) covers the test window", under)
	}

	paths := []string{`C:\dropped.txt`}
	var result DragResult = -1
	// DoDragDrop is modal: the drop target has queued its events when it
	// returns.
	startDragWindows(paths, func(r DragResult) { result = r })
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
