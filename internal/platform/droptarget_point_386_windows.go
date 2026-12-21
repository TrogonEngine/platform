//go:build windows && 386

package platform

// IDropTarget methods take a POINTL by value. On 32-bit x86 its two LONGs
// take two stack slots.

func dropTargetDragEnter(this, dataObj, _, x, y, effect uintptr) uintptr {
	return dropTargetEnter(this, dataObj, int32(x), int32(y), effect)
}

func dropTargetDragOver(this, _, x, y, effect uintptr) uintptr {
	return dropTargetOver(this, int32(x), int32(y), effect)
}

func dropTargetDrop(this, dataObj, _, x, y, effect uintptr) uintptr {
	return dropTargetDropAt(this, dataObj, int32(x), int32(y), effect)
}
