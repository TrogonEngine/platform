//go:build windows && !386

package platform

// IDropTarget methods take a POINTL by value. On 64-bit Windows an 8-byte
// struct travels in one argument slot: x in the low 32 bits, y in the high.

func dropTargetDragEnter(this, dataObj, _, pt, effect uintptr) uintptr {
	x, y := unpackPointl(pt)
	return dropTargetEnter(this, dataObj, x, y, effect)
}

func dropTargetDragOver(this, _, pt, effect uintptr) uintptr {
	x, y := unpackPointl(pt)
	return dropTargetOver(this, x, y, effect)
}

func dropTargetDrop(this, dataObj, _, pt, effect uintptr) uintptr {
	x, y := unpackPointl(pt)
	return dropTargetDropAt(this, dataObj, x, y, effect)
}

func unpackPointl(pt uintptr) (x, y int32) {
	return int32(uint32(pt)), int32(uint32(uint64(pt) >> 32))
}
