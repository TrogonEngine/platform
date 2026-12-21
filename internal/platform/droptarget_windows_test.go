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

func TestChooseDropEffect(t *testing.T) {
	for _, tc := range []struct{ allowed, want uint32 }{
		{dropEffectCopy | dropEffectMove | dropEffectLink, dropEffectCopy},
		{dropEffectMove | dropEffectLink, dropEffectLink},
		{dropEffectMove, dropEffectMove},
		{dropEffectNone, dropEffectNone},
	} {
		if got := chooseDropEffect(tc.allowed); got != tc.want {
			t.Errorf("chooseDropEffect(%#x) = %#x, want %#x", tc.allowed, got, tc.want)
		}
	}
}

// dragEvents takes the drag events out of the platform queue.
func dragEvents(p *windowsPlatform) []Event {
	var out []Event
	for {
		e := p.dequeueEvent()
		switch e.Type {
		case EventNone:
			return out
		case EventDragEnter, EventDragMove, EventDragLeave, EventDragDrop:
			out = append(out, e)
		}
	}
}

// The drop target reports a file drag while it is over the window, with the
// paths known from the enter on, and the drop with the paths dropped. Its
// methods are called directly here, as OLE would, with the drag source's
// own data object.
func TestDropTargetReportsTheDragInProgress(t *testing.T) {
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
	created, err := p.CreateWindow(Config{Title: "Drop target test", Width: 320, Height: 240})
	if err != nil {
		t.Fatal(err)
	}
	w := created.(*win32Window)
	if !w.dropTarget {
		t.Error("RegisterDragDrop failed; the window fell back to WM_DROPFILES")
	}
	dragEvents(p)

	paths := []string{`C:\a.txt`, `C:\dir\b c.png`}
	hGlobal, err := buildDropFilesHGlobal(paths)
	if err != nil {
		t.Fatal(err)
	}
	data := newSimpleDataObject(hGlobal)
	defer dataObjRelease(data.comPtr())
	target := newDropTarget(uintptr(w.hwnd))
	defer dropTargetRelease(target.comPtr())
	this := target.comPtr()

	var origin point
	syscall.SyscallN(procClientToScreen.Addr(), uintptr(w.hwnd), uintptr(unsafe.Pointer(&origin)))
	scale := w.scaleFactor()
	if scale < 1 {
		scale = 1
	}
	effect := outsideGoHeap[uint32](t)
	at := func(x, y int32) (int32, int32) { return origin.x + x, origin.y + y }
	logical := func(v int32) float64 { return float64(v) / scale }

	*effect = dropEffectCopy | dropEffectMove
	x, y := at(10, 20)
	dropTargetEnter(this, data.comPtr(), x, y, uintptr(unsafe.Pointer(effect)))
	if *effect != dropEffectCopy {
		t.Errorf("DragEnter effect = %#x, want copy", *effect)
	}
	got := dragEvents(p)
	if len(got) != 1 || got[0].Type != EventDragEnter || !reflect.DeepEqual(got[0].DragPaths, paths) ||
		got[0].DragX != logical(10) || got[0].DragY != logical(20) || got[0].WindowID != w.id {
		t.Fatalf("after DragEnter: %+v", got)
	}

	// OLE repeats DragOver while the pointer rests; only motion is news.
	*effect = dropEffectCopy
	dropTargetOver(this, x, y, uintptr(unsafe.Pointer(effect)))
	if got := dragEvents(p); len(got) != 0 {
		t.Fatalf("DragOver without motion reported %+v", got)
	}
	x, y = at(30, 40)
	dropTargetOver(this, x, y, uintptr(unsafe.Pointer(effect)))
	got = dragEvents(p)
	if len(got) != 1 || got[0].Type != EventDragMove || got[0].DragX != logical(30) || got[0].DragY != logical(40) {
		t.Fatalf("after DragOver: %+v", got)
	}

	dropTargetDragLeave(this)
	if got := dragEvents(p); len(got) != 1 || got[0].Type != EventDragLeave {
		t.Fatalf("after DragLeave: %+v", got)
	}

	*effect = dropEffectCopy | dropEffectLink
	dropTargetEnter(this, data.comPtr(), x, y, uintptr(unsafe.Pointer(effect)))
	x, y = at(50, 60)
	*effect = dropEffectCopy | dropEffectLink
	dropTargetDropAt(this, data.comPtr(), x, y, uintptr(unsafe.Pointer(effect)))
	if *effect != dropEffectCopy {
		t.Errorf("Drop effect = %#x, want copy", *effect)
	}
	got = dragEvents(p)
	if len(got) != 2 || got[0].Type != EventDragEnter || got[1].Type != EventDragDrop ||
		!reflect.DeepEqual(got[1].DragPaths, paths) || got[1].DragX != logical(50) || got[1].DragY != logical(60) {
		t.Fatalf("after Drop: %+v", got)
	}

	// A drag without files is refused and reports nothing.
	*effect = dropEffectCopy
	dropTargetEnter(this, 0, x, y, uintptr(unsafe.Pointer(effect)))
	dropTargetOver(this, x+5, y, uintptr(unsafe.Pointer(effect)))
	dropTargetDragLeave(this)
	if *effect != dropEffectNone {
		t.Errorf("effect for a drag without files = %#x, want none", *effect)
	}
	if got := dragEvents(p); len(got) != 0 {
		t.Fatalf("a drag without files reported %+v", got)
	}

	// After the window is gone the target does nothing.
	w.Destroy()
	*effect = dropEffectCopy
	dropTargetEnter(this, data.comPtr(), x, y, uintptr(unsafe.Pointer(effect)))
	if *effect != dropEffectNone {
		t.Errorf("effect for a destroyed window = %#x, want none", *effect)
	}
	if got := dragEvents(p); len(got) != 0 {
		t.Fatalf("a destroyed window reported %+v", got)
	}
}
