//go:build linux

package gamepad

import (
	"encoding/binary"
	"strconv"
	"unsafe"
)

// Event type and effect codes of the kernel's input-event-codes.h and
// input.h, for rumble.
const (
	evSyn    = 0x00
	evFF     = 0x15
	ffRumble = 0x50

	synReport  = 0
	synDropped = 3
)

// rumbles reports whether the device declares the rumble effect.
func (d *Device) rumbles() bool { return d.FF[ffRumble/64]&(1<<(ffRumble%64)) != 0 }

// The kernel's struct ff_effect: type, id and direction (16 bits each), a
// struct ff_trigger and a struct ff_replay (two 16-bit words each), then a
// union whose largest member, struct ff_periodic_effect, ends in a pointer.
// The union starts at byte 16 on every architecture, and is 24 bytes plus
// that pointer long.
const (
	ffEffectSize = 16 + 24 + int(unsafe.Sizeof(uintptr(0)))
	// EVIOCSFF is _IOW('E', 0x80, struct ff_effect).
	evIOCSFF = 1<<30 | uintptr(ffEffectSize)<<16 | 'E'<<8 | 0x80
)

// ffRumbleEffect encodes a rumble effect of ms milliseconds, with the given
// strong (low frequency) and weak (high frequency) magnitudes. An id of -1
// uploads a new effect; the kernel writes the one it gives back at byte 2.
func ffRumbleEffect(id int16, strong, weak, ms uint16) [ffEffectSize]byte {
	var e [ffEffectSize]byte
	binary.NativeEndian.PutUint16(e[0:], ffRumble)
	binary.NativeEndian.PutUint16(e[2:], uint16(id)) //nolint:gosec // G115: the kernel's s16 id, bit for bit
	binary.NativeEndian.PutUint16(e[10:], ms)        // replay.length
	binary.NativeEndian.PutUint16(e[16:], strong)
	binary.NativeEndian.PutUint16(e[18:], weak)
	return e
}

// ffPlay encodes the struct input_event that starts or stops an uploaded
// effect.
func ffPlay(id int16, on bool) [strconv.IntSize/8*2 + 8]byte {
	var r [strconv.IntSize/8*2 + 8]byte
	t := strconv.IntSize / 8 * 2
	binary.NativeEndian.PutUint16(r[t:], evFF)
	binary.NativeEndian.PutUint16(r[t+2:], uint16(id)) //nolint:gosec // G115: the kernel's s16 id, bit for bit
	if on {
		binary.NativeEndian.PutUint32(r[t+4:], 1)
	}
	return r
}
