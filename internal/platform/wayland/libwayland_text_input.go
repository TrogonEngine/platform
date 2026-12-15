//go:build linux

package wayland

// libwayland_text_input.go — zwp_text_input_manager_v3 and zwp_text_input_v3
// (text-input-unstable-v3).
//
// The compositor relays an input method's preedit, commit and
// delete-surrounding requests to the focused client through this protocol,
// and the client reports its cursor rectangle, content type and surrounding
// text. The events are double-buffered: they take effect together on done.
// This file only moves messages; the platform package interprets them.
//
// Uses the same C-compatible interface descriptor pattern as
// libwayland_cursor_shape.go.

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/trogonengine/goffi/ffi"
)

// zwp_text_input_v3 request opcodes.
const (
	textInputDestroy            = 0
	textInputEnable             = 1
	textInputDisable            = 2
	textInputSetSurroundingText = 3
	textInputSetTextChangeCause = 4
	textInputSetContentType     = 5
	textInputSetCursorRectangle = 6
	textInputCommit             = 7
)

// TextInputMaxSurrounding is the largest surrounding text, in bytes, that
// set_surrounding_text accepts (Wayland messages are limited to 4096 bytes).
const TextInputMaxSurrounding = 4000

// TextInputHandler receives zwp_text_input_v3 events on the thread that
// dispatches the Wayland queue. Surfaces are wl_surface proxies. Integers
// are already sign-extended; text is UTF-8 as the compositor sent it.
type TextInputHandler interface {
	TextInputEnter(surface uintptr)
	TextInputLeave(surface uintptr)
	TextInputPreedit(text string, cursorBegin, cursorEnd int32)
	TextInputCommit(text string)
	TextInputDeleteSurrounding(before, after uint32)
	TextInputDone(serial uint32)
}

var textInputInterfaces struct {
	once sync.Once

	manager   cWlInterface
	textInput cWlInterface

	managerMethods   [2]cWlMessage
	textInputMethods [8]cWlMessage
	textInputEvents  [6]cWlMessage
	nullTypes        [4]uintptr
}

var (
	textInputListener  [6]uintptr
	textInputHandlesMu sync.Mutex
	textInputHandles   = map[uintptr]*LibwaylandHandle{}
)

func initTextInputInterfaces() {
	textInputInterfaces.once.Do(func() {
		nt := uintptr(unsafe.Pointer(&textInputInterfaces.nullTypes[0]))

		textInputInterfaces.managerMethods[0] = cWlMessage{cstr("destroy\x00"), cstr("\x00"), nt}
		textInputInterfaces.managerMethods[1] = cWlMessage{cstr("get_text_input\x00"), cstr("no\x00"), nt}
		textInputInterfaces.manager = cWlInterface{
			Name:        cstr("zwp_text_input_manager_v3\x00"),
			Version:     1,
			MethodCount: 2,
			Methods:     uintptr(unsafe.Pointer(&textInputInterfaces.managerMethods[0])),
		}

		textInputInterfaces.textInputMethods[textInputDestroy] = cWlMessage{cstr("destroy\x00"), cstr("\x00"), nt}
		textInputInterfaces.textInputMethods[textInputEnable] = cWlMessage{cstr("enable\x00"), cstr("\x00"), nt}
		textInputInterfaces.textInputMethods[textInputDisable] = cWlMessage{cstr("disable\x00"), cstr("\x00"), nt}
		textInputInterfaces.textInputMethods[textInputSetSurroundingText] = cWlMessage{cstr("set_surrounding_text\x00"), cstr("sii\x00"), nt}
		textInputInterfaces.textInputMethods[textInputSetTextChangeCause] = cWlMessage{cstr("set_text_change_cause\x00"), cstr("u\x00"), nt}
		textInputInterfaces.textInputMethods[textInputSetContentType] = cWlMessage{cstr("set_content_type\x00"), cstr("uu\x00"), nt}
		textInputInterfaces.textInputMethods[textInputSetCursorRectangle] = cWlMessage{cstr("set_cursor_rectangle\x00"), cstr("iiii\x00"), nt}
		textInputInterfaces.textInputMethods[textInputCommit] = cWlMessage{cstr("commit\x00"), cstr("\x00"), nt}

		textInputInterfaces.textInputEvents[0] = cWlMessage{cstr("enter\x00"), cstr("o\x00"), nt}
		textInputInterfaces.textInputEvents[1] = cWlMessage{cstr("leave\x00"), cstr("o\x00"), nt}
		textInputInterfaces.textInputEvents[2] = cWlMessage{cstr("preedit_string\x00"), cstr("?sii\x00"), nt}
		textInputInterfaces.textInputEvents[3] = cWlMessage{cstr("commit_string\x00"), cstr("?s\x00"), nt}
		textInputInterfaces.textInputEvents[4] = cWlMessage{cstr("delete_surrounding_text\x00"), cstr("uu\x00"), nt}
		textInputInterfaces.textInputEvents[5] = cWlMessage{cstr("done\x00"), cstr("u\x00"), nt}
		textInputInterfaces.textInput = cWlInterface{
			Name:        cstr("zwp_text_input_v3\x00"),
			Version:     1,
			MethodCount: 8,
			Methods:     uintptr(unsafe.Pointer(&textInputInterfaces.textInputMethods[0])),
			EventCount:  6,
			Events:      uintptr(unsafe.Pointer(&textInputInterfaces.textInputEvents[0])),
		}

		textInputListener[0] = ffi.NewCallback(textInputEnterCb)
		textInputListener[1] = ffi.NewCallback(textInputLeaveCb)
		textInputListener[2] = ffi.NewCallback(textInputPreeditCb)
		textInputListener[3] = ffi.NewCallback(textInputCommitCb)
		textInputListener[4] = ffi.NewCallback(textInputDeleteCb)
		textInputListener[5] = ffi.NewCallback(textInputDoneCb)
	})
}

// textInputHandlerFor returns the handler registered for a zwp_text_input_v3.
func textInputHandlerFor(obj uintptr) TextInputHandler {
	textInputHandlesMu.Lock()
	h := textInputHandles[obj]
	textInputHandlesMu.Unlock()
	if h == nil {
		return nil
	}
	return h.textInputHandler
}

func textInputEnterCb(_, obj, surface uintptr) {
	if t := textInputHandlerFor(obj); t != nil {
		t.TextInputEnter(surface)
	}
}

func textInputLeaveCb(_, obj, surface uintptr) {
	if t := textInputHandlerFor(obj); t != nil {
		t.TextInputLeave(surface)
	}
}

func textInputPreeditCb(_, obj, text, begin, end uintptr) {
	if t := textInputHandlerFor(obj); t != nil {
		t.TextInputPreedit(cstrToStringMax(text, TextInputMaxSurrounding+96), int32(uint32(begin)), int32(uint32(end)))
	}
}

func textInputCommitCb(_, obj, text uintptr) {
	if t := textInputHandlerFor(obj); t != nil {
		t.TextInputCommit(cstrToStringMax(text, TextInputMaxSurrounding+96))
	}
}

func textInputDeleteCb(_, obj, before, after uintptr) {
	if t := textInputHandlerFor(obj); t != nil {
		t.TextInputDeleteSurrounding(uint32(before), uint32(after))
	}
}

func textInputDoneCb(_, obj, serial uintptr) {
	if t := textInputHandlerFor(obj); t != nil {
		t.TextInputDone(uint32(serial))
	}
}

// cstrToStringMax reads a NUL-terminated C string of at most limit bytes one
// byte at a time, so it never reads past the terminator.
func cstrToStringMax(ptr uintptr, limit int) string {
	if ptr == 0 {
		return ""
	}
	p := *(*unsafe.Pointer)(unsafe.Pointer(&ptr))
	n := 0
	for n < limit && *(*byte)(unsafe.Add(p, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(p), n))
}

// SetupTextInput binds zwp_text_input_manager_v3 and creates the seat's
// zwp_text_input_v3. Events go to handler. It needs SetupInput first.
func (h *LibwaylandHandle) SetupTextInput(name, version uint32, handler TextInputHandler) error {
	if h.inputSeat == 0 {
		return fmt.Errorf("wayland: text input needs a seat")
	}
	initTextInputInterfaces()
	mgr, err := h.registryBind(name, unsafe.Pointer(&textInputInterfaces.manager), min(version, 1))
	if err != nil {
		return fmt.Errorf("wayland: bind zwp_text_input_manager_v3: %w", err)
	}
	h.textInputMgr = mgr
	ti, err := h.marshalConstructorObj(mgr, 1, unsafe.Pointer(&textInputInterfaces.textInput), h.inputSeat)
	if err != nil {
		return fmt.Errorf("wayland: get_text_input failed: %w", err)
	}
	h.textInput = ti
	h.textInputHandler = handler
	textInputHandlesMu.Lock()
	textInputHandles[ti] = h
	textInputHandlesMu.Unlock()
	if err := h.addListener(ti, uintptr(unsafe.Pointer(&textInputListener[0]))); err != nil {
		return fmt.Errorf("wayland: add text input listener: %w", err)
	}
	return nil
}

// HasTextInput reports whether a zwp_text_input_v3 exists.
func (h *LibwaylandHandle) HasTextInput() bool { return h.textInput != 0 }

// TextInputEnable sends zwp_text_input_v3.enable. Like every state request it
// takes effect on the next TextInputCommit.
func (h *LibwaylandHandle) TextInputEnable() { h.textInputVoid(textInputEnable) }

// TextInputDisable sends zwp_text_input_v3.disable.
func (h *LibwaylandHandle) TextInputDisable() { h.textInputVoid(textInputDisable) }

// TextInputCommit sends zwp_text_input_v3.commit and flushes the connection.
func (h *LibwaylandHandle) TextInputCommit() {
	if h.textInput == 0 {
		return
	}
	h.marshalVoid(h.textInput, textInputCommit)
	_ = h.flushWithRetry()
}

// TextInputSetSurrounding sends set_surrounding_text. cursor and anchor are
// byte offsets in text, which must be at most TextInputMaxSurrounding bytes.
func (h *LibwaylandHandle) TextInputSetSurrounding(text string, cursor, anchor int32) {
	if h.textInput == 0 {
		return
	}
	buf := make([]byte, len(text)+1)
	copy(buf, text)
	// marshalVoid is a Go wrapper: pin what it passes as a uintptr (P1-FFI-001).
	var pinner runtime.Pinner
	pinner.Pin(&buf[0])
	h.marshalVoid(h.textInput, textInputSetSurroundingText, uintptr(unsafe.Pointer(&buf[0])), uintptr(uint32(cursor)), uintptr(uint32(anchor)))
	pinner.Unpin()
}

// TextInputSetChangeCause sends set_text_change_cause: 0 for the input
// method, 1 for any other change.
func (h *LibwaylandHandle) TextInputSetChangeCause(cause uint32) {
	if h.textInput != 0 {
		h.marshalVoid(h.textInput, textInputSetTextChangeCause, uintptr(cause))
	}
}

// TextInputSetContentType sends set_content_type with protocol hint and
// purpose values.
func (h *LibwaylandHandle) TextInputSetContentType(hint, purpose uint32) {
	if h.textInput != 0 {
		h.marshalVoid(h.textInput, textInputSetContentType, uintptr(hint), uintptr(purpose))
	}
}

// TextInputSetCursorRectangle sends set_cursor_rectangle in surface-local
// logical coordinates.
func (h *LibwaylandHandle) TextInputSetCursorRectangle(x, y, width, height int32) {
	if h.textInput != 0 {
		h.marshalVoid(h.textInput, textInputSetCursorRectangle, uintptr(uint32(x)), uintptr(uint32(y)), uintptr(uint32(width)), uintptr(uint32(height)))
	}
}

func (h *LibwaylandHandle) textInputVoid(opcode uint32) {
	if h.textInput != 0 {
		h.marshalVoid(h.textInput, opcode)
	}
}

// DestroyTextInput destroys the text input and its manager.
func (h *LibwaylandHandle) DestroyTextInput() {
	if h.textInput != 0 {
		textInputHandlesMu.Lock()
		delete(textInputHandles, h.textInput)
		textInputHandlesMu.Unlock()
		h.marshalVoid(h.textInput, textInputDestroy)
		h.proxyDestroy(h.textInput)
		h.textInput = 0
	}
	if h.textInputMgr != 0 {
		h.marshalVoid(h.textInputMgr, 0)
		h.proxyDestroy(h.textInputMgr)
		h.textInputMgr = 0
	}
	h.textInputHandler = nil
}
