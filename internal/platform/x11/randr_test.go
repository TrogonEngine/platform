//go:build linux

package x11

import (
	"math"
	"testing"
)

func randrReply(order ByteOrder, header func(*Encoder), body func(*Encoder)) []byte {
	e := NewEncoder(order)
	e.PutBytes(make([]byte, 8))
	header(e)
	e.PutBytes(make([]byte, 32-e.Len()))
	body(e)
	return e.Bytes()
}

func TestParseMonitors(t *testing.T) {
	for _, order := range []ByteOrder{LSBFirst, MSBFirst} {
		reply := randrReply(order,
			func(e *Encoder) { e.PutUint32(1); e.PutUint32(2); e.PutUint32(3) },
			func(e *Encoder) {
				for _, m := range []struct {
					atom    uint32
					primary uint8
					x       int16
					outputs []uint32
				}{{70, 1, 0, []uint32{66}}, {71, 0, -1920, []uint32{67, 68}}} {
					e.PutUint32(m.atom)
					e.PutUint8(m.primary)
					e.PutUint8(1)
					e.PutUint16(uint16(len(m.outputs)))
					e.PutInt16(m.x)
					e.PutInt16(10)
					e.PutUint16(1920)
					e.PutUint16(1080)
					e.PutUint32(600)
					e.PutUint32(340)
					for _, id := range m.outputs {
						e.PutUint32(id)
					}
				}
			})
		got, err := parseMonitors(order, reply)
		if err != nil {
			t.Fatal(err)
		}
		want := []Monitor{
			{nameAtom: 70, Primary: true, Y: 10, Width: 1920, Height: 1080, output: 66},
			{nameAtom: 71, X: -1920, Y: 10, Width: 1920, Height: 1080, output: 67},
		}
		if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
			t.Errorf("order %c: %+v, want %+v", order, got, want)
		}
		for cut := range len(reply) {
			if _, err := parseMonitors(order, reply[:cut]); err == nil {
				t.Errorf("a reply cut to %d bytes parsed", cut)
			}
		}
	}
}

func TestParseModes(t *testing.T) {
	reply := randrReply(LSBFirst,
		func(e *Encoder) {
			e.PutUint32(1)  // timestamp
			e.PutUint32(99) // config timestamp
			e.PutUint16(1)
			e.PutUint16(2)
			e.PutUint16(3)
		},
		func(e *Encoder) {
			e.PutBytes(make([]byte, 12)) // one CRTC, two outputs
			mode := func(id, clock uint32, htotal, vtotal uint16, flags uint32) {
				e.PutUint32(id)
				e.PutBytes(make([]byte, 4))
				e.PutUint32(clock)
				e.PutBytes(make([]byte, 4))
				e.PutUint16(htotal)
				e.PutBytes(make([]byte, 6))
				e.PutUint16(vtotal)
				e.PutBytes(make([]byte, 2))
				e.PutUint32(flags)
			}
			mode(5, 148500000, 2200, 1125, 0)
			mode(6, 74250000, 2200, 1125, 1<<4) // interlaced
			mode(7, 1, 0, 0, 0)                 // nonsense from a virtual server
		})
	stamp, rates, err := parseModes(LSBFirst, reply)
	if err != nil {
		t.Fatal(err)
	}
	if stamp != 99 || math.Abs(rates[5]-60) > 0.01 || math.Abs(rates[6]-60) > 0.01 || rates[7] != 0 {
		t.Errorf("stamp %d, rates %v", stamp, rates)
	}
	for cut := range len(reply) {
		if _, _, err := parseModes(LSBFirst, reply[:cut]); err == nil {
			t.Errorf("a reply cut to %d bytes parsed", cut)
		}
	}
}

func TestKeysymLabel(t *testing.T) {
	for _, tt := range []struct {
		sym  Keysym
		want string
	}{
		{Keysyma, "A"}, {Keysym0, "0"}, {0xe9, "É"}, {0xdf, "ß"},
		{0x6c6, "Ф"}, // Cyrillic_ef
		{KeysymSpace, ""}, {KeysymReturn, ""}, {KeysymEscape, ""}, {KeysymF1, ""},
		{KeysymVoidSymbol, ""}, {0, ""},
	} {
		if got := KeysymLabel(tt.sym); got != tt.want {
			t.Errorf("KeysymLabel(%#x) = %q, want %q", uint32(tt.sym), got, tt.want)
		}
	}
}
