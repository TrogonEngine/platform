//go:build windows

package platform

// droptarget_windows.go — incoming file drag-and-drop through an OLE
// IDropTarget, so a drag is reported while it is over the window
// (EventDragEnter, EventDragMove, EventDragLeave) and not only on the drop.
// WM_DROPFILES (handleDropFiles) stays as the fallback for a window whose
// RegisterDragDrop failed, for example because OleInitialize did.

import (
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procRegisterDragDrop = ole32.NewProc("RegisterDragDrop")
	procRevokeDragDrop   = ole32.NewProc("RevokeDragDrop")
	procReleaseStgMedium = ole32.NewProc("ReleaseStgMedium")
)

// IID_IDropTarget {00000122-0000-0000-C000-000000000046}.
var iidIDropTarget = comGUID{0x00000122, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}

// IDataObject vtable slot of GetData: QueryInterface, AddRef, Release, GetData.
const vtblDataObjectGetData = 3

const dropEffectLink = 4

// dropTarget is the IDropTarget registered for one window. Like the drag
// source objects in drag_windows.go it lives in GlobalAlloc memory, out of
// the garbage collector's sight, and frees itself with its last reference.
// It holds the HWND, not the window, and finds the window through the
// platform's registry on every call, so a call that arrives after the window
// is gone does nothing.
//
// OLE calls it on the thread that registered it, the window thread, from
// inside that thread's message loop or a DoDragDrop modal loop.
type dropTarget struct {
	vtblPtr  uintptr
	refCount int32
	hwnd     uintptr
}

var dropTargetVtbl struct {
	once sync.Once
	vtbl uintptr
}

func initDropTargetVtbl() {
	dropTargetVtbl.once.Do(func() {
		dropTargetVtbl.vtbl = newComVtbl(
			// IUnknown
			dropTargetQueryInterface, dropTargetAddRef, dropTargetRelease,
			// IDropTarget; the POINTL argument is passed differently on
			// 32-bit x86, see droptarget_point_*_windows.go.
			dropTargetDragEnter, dropTargetDragOver, dropTargetDragLeave, dropTargetDrop,
		)
	})
}

// newDropTarget returns a drop target for hwnd with one reference, or nil if
// memory is exhausted.
func newDropTarget(hwnd uintptr) *dropTarget {
	initDropTargetVtbl()
	if dropTargetVtbl.vtbl == 0 {
		return nil
	}
	mem := newComObject(unsafe.Sizeof(dropTarget{}))
	if mem == nil {
		return nil
	}
	obj := (*dropTarget)(mem)
	obj.vtblPtr = dropTargetVtbl.vtbl
	obj.refCount = 1
	obj.hwnd = hwnd
	return obj
}

func (o *dropTarget) comPtr() uintptr { return uintptr(unsafe.Pointer(o)) }

// registerDropTarget registers an IDropTarget for w. It reports false when
// OLE refused, and the caller then falls back to WM_DROPFILES.
func registerDropTarget(w *win32Window) bool {
	if err := procRegisterDragDrop.Find(); err != nil {
		return false
	}
	target := newDropTarget(uintptr(w.hwnd))
	if target == nil {
		return false
	}
	hr, _, _ := syscall.SyscallN(procRegisterDragDrop.Addr(), uintptr(w.hwnd), target.comPtr())
	// RegisterDragDrop holds its own reference; drop the creation one. On
	// failure that frees the object.
	dropTargetRelease(target.comPtr())
	if hr != 0 {
		logger().Debug("RegisterDragDrop failed, using WM_DROPFILES", "hr", hr)
		return false
	}
	return true
}

// revokeDropTarget undoes registerDropTarget. OLE releases its reference to
// the drop target, which then frees itself.
func revokeDropTarget(hwnd uintptr) {
	if hwnd == 0 || procRevokeDragDrop.Find() != nil {
		return
	}
	syscall.SyscallN(procRevokeDragDrop.Addr(), hwnd)
}

func dropTargetQueryInterface(this, riid, ppvObject uintptr) uintptr {
	if ppvObject == 0 {
		return 0x80070057 // E_INVALIDARG
	}
	guid := (*comGUID)(ptrFromAddress(riid))
	out := (*uintptr)(ptrFromAddress(ppvObject))
	if guidEqual(guid, &iidIUnknown) || guidEqual(guid, &iidIDropTarget) {
		*out = this
		dropTargetAddRef(this)
		return 0 // S_OK
	}
	*out = 0
	return 0x80004002 // E_NOINTERFACE
}

func dropTargetAddRef(this uintptr) uintptr {
	obj := (*dropTarget)(ptrFromAddress(this))
	return uintptr(atomic.AddInt32(&obj.refCount, 1))
}

func dropTargetRelease(this uintptr) uintptr {
	obj := (*dropTarget)(ptrFromAddress(this))
	n := atomic.AddInt32(&obj.refCount, -1)
	if n == 0 {
		freeComObject(this)
	}
	return uintptr(n)
}

// dropTargetWindow finds the live window a drop target belongs to.
func dropTargetWindow(this uintptr) (*windowsPlatform, *win32Window) {
	p := globalPlatform
	if p == nil {
		return nil, nil
	}
	hwnd := (*dropTarget)(ptrFromAddress(this)).hwnd
	p.windowMu.RLock()
	w := p.windows[windows.HWND(hwnd)]
	p.windowMu.RUnlock()
	if w == nil {
		return nil, nil
	}
	return p, w
}

// dropTargetEnter is IDropTarget::DragEnter. The file paths are read from
// the data object here, so OnDragEnter has them before anything is dropped.
// A drag that carries no files is refused and reports no events.
func dropTargetEnter(this, dataObj uintptr, x, y int32, effect uintptr) uintptr {
	p, w := dropTargetWindow(this)
	if w == nil {
		setDropEffect(effect, dropEffectNone)
		return 0
	}
	paths := dataObjectPaths(dataObj)
	w.drop = dropState{active: len(paths) > 0}
	if !w.drop.active {
		setDropEffect(effect, dropEffectNone)
		return 0
	}
	setDropEffect(effect, chooseDropEffect(dropEffectAllowed(effect)))
	lx, ly := w.screenToLogical(x, y)
	w.drop.x, w.drop.y = lx, ly
	p.queueEvent(Event{WindowID: w.id, Type: EventDragEnter, DragPaths: paths, DragX: lx, DragY: ly})
	return 0
}

// dropTargetOver is IDropTarget::DragOver. OLE calls it on every mouse move
// and also periodically while the pointer rests; only a move is reported.
func dropTargetOver(this uintptr, x, y int32, effect uintptr) uintptr {
	p, w := dropTargetWindow(this)
	if w == nil || !w.drop.active {
		setDropEffect(effect, dropEffectNone)
		return 0
	}
	setDropEffect(effect, chooseDropEffect(dropEffectAllowed(effect)))
	lx, ly := w.screenToLogical(x, y)
	if lx != w.drop.x || ly != w.drop.y {
		w.drop.x, w.drop.y = lx, ly
		p.queueEvent(Event{WindowID: w.id, Type: EventDragMove, DragX: lx, DragY: ly})
	}
	return 0
}

// dropTargetDragLeave is IDropTarget::DragLeave: the drag left the window or
// was canceled over it.
func dropTargetDragLeave(this uintptr) uintptr {
	p, w := dropTargetWindow(this)
	if w == nil || !w.drop.active {
		return 0
	}
	w.drop = dropState{}
	p.queueEvent(Event{WindowID: w.id, Type: EventDragLeave})
	return 0
}

// dropTargetDropAt is IDropTarget::Drop. The paths are read again from the
// data object, which is what is really dropped.
func dropTargetDropAt(this, dataObj uintptr, x, y int32, effect uintptr) uintptr {
	p, w := dropTargetWindow(this)
	if w == nil {
		setDropEffect(effect, dropEffectNone)
		return 0
	}
	active := w.drop.active
	w.drop = dropState{}
	paths := dataObjectPaths(dataObj)
	if !active || len(paths) == 0 {
		setDropEffect(effect, dropEffectNone)
		return 0
	}
	setDropEffect(effect, chooseDropEffect(dropEffectAllowed(effect)))
	lx, ly := w.screenToLogical(x, y)
	p.queueEvent(Event{WindowID: w.id, Type: EventDragDrop, DragPaths: paths, DragX: lx, DragY: ly})
	return 0
}

// chooseDropEffect picks the effect reported to the drag source. The app
// reads the files where they are, so copy is preferred; a source that offers
// only link or move gets that, so the drop is not refused.
func chooseDropEffect(allowed uint32) uint32 {
	switch {
	case allowed&dropEffectCopy != 0:
		return dropEffectCopy
	case allowed&dropEffectLink != 0:
		return dropEffectLink
	case allowed&dropEffectMove != 0:
		return dropEffectMove
	default:
		return dropEffectNone
	}
}

func dropEffectAllowed(effect uintptr) uint32 {
	if effect == 0 {
		return 0
	}
	return *(*uint32)(ptrFromAddress(effect))
}

func setDropEffect(effect uintptr, value uint32) {
	if effect != 0 {
		*(*uint32)(ptrFromAddress(effect)) = value
	}
}

// dataRequest holds the arguments of IDataObject::GetData.
type dataRequest struct {
	format formatETC
	medium stgMedium
}

// dataObjectPaths reads the CF_HDROP file list of an IDataObject, nil when it
// has none.
func dataObjectPaths(dataObj uintptr) []string {
	if dataObj == 0 {
		return nil
	}
	// GetData may be this program's own, when a file dragged out of a window is
	// dropped on it. It then runs as a callback, which can move the goroutine's
	// stack, so its arguments must not live there.
	mem := newComObject(unsafe.Sizeof(dataRequest{}))
	if mem == nil {
		return nil
	}
	defer freeComObject(uintptr(mem))
	req := (*dataRequest)(mem)
	req.format = formatETC{cfFormat: cfHDROP, dwAspect: dvaspectContent, lindex: -1, tymed: tymedHGlobal}
	hr, _, _ := syscall.SyscallN(comVtbl(dataObj)[vtblDataObjectGetData], dataObj,
		uintptr(unsafe.Pointer(&req.format)), uintptr(unsafe.Pointer(&req.medium)))
	if hr != 0 {
		return nil
	}
	var paths []string
	if req.medium.tymed == tymedHGlobal && req.medium.hGlobal != 0 {
		paths = dropFilePaths(req.medium.hGlobal)
	}
	syscall.SyscallN(procReleaseStgMedium.Addr(), uintptr(unsafe.Pointer(&req.medium)))
	return paths
}

// dropFilePaths lists the files of an HDROP.
func dropFilePaths(hDrop uintptr) []string {
	count, _, _ := syscall.SyscallN(procDragQueryFileW.Addr(), hDrop, 0xFFFFFFFF, 0, 0)
	if count == 0 {
		return nil
	}
	paths := make([]string, 0, count)
	buf := make([]uint16, 260) // MAX_PATH
	for i := uintptr(0); i < count; i++ {
		// The length in characters, without the terminating NUL.
		needed, _, _ := syscall.SyscallN(procDragQueryFileW.Addr(), hDrop, i, 0, 0)
		if needed == 0 {
			continue
		}
		if needed+1 > uintptr(len(buf)) {
			buf = make([]uint16, needed+1)
		}
		syscall.SyscallN(procDragQueryFileW.Addr(), hDrop, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		paths = append(paths, syscall.UTF16ToString(buf[:needed]))
	}
	return paths
}

// screenToLogical converts a point in physical screen pixels, as OLE reports
// it, to window-local logical DIP, the units of drag and pointer events.
func (w *win32Window) screenToLogical(x, y int32) (float64, float64) {
	pt := point{x: x, y: y}
	syscall.SyscallN(procScreenToClient.Addr(), uintptr(w.hwnd), uintptr(unsafe.Pointer(&pt)))
	return w.physicalToLogical(float64(pt.x), float64(pt.y))
}

// dropState is the OLE drag over a window (window thread only).
type dropState struct {
	active bool    // a drag with files is over the window
	x, y   float64 // last reported position, logical DIP
}
