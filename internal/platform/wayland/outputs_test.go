//go:build linux

package wayland

import "testing"

func TestOutputInfo(t *testing.T) {
	o := NewWlOutput(nil, 5)
	send := func(opcode Opcode, build func(*MessageBuilder)) {
		t.Helper()
		b := NewMessageBuilder()
		build(b)
		if err := o.dispatch(b.BuildMessage(5, opcode)); err != nil {
			t.Fatal(err)
		}
	}
	send(outputEventGeometry, func(b *MessageBuilder) {
		for _, v := range []int32{-1920, 40, 600, 340, 2} {
			b.PutInt32(v)
		}
		b.PutString("Acme")
		b.PutString("P27")
		b.PutInt32(0)
	})
	mode := func(flags uint32, w, h, refresh int32) {
		send(outputEventMode, func(b *MessageBuilder) {
			b.PutUint32(flags)
			b.PutInt32(w)
			b.PutInt32(h)
			b.PutInt32(refresh)
		})
	}
	mode(outputModeCurrent, 2560, 1440, 143856)
	mode(2, 1024, 768, 60000) // preferred, not in use
	send(outputEventName, func(b *MessageBuilder) { b.PutString("DP-2") })
	send(outputEventDone, func(*MessageBuilder) {})

	want := OutputInfo{Name: "DP-2", Make: "Acme", Model: "P27", X: -1920, Y: 40, Width: 2560, Height: 1440, Refresh: 143856}
	if got := o.Info(); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if o.Subpixel() != 2 {
		t.Errorf("subpixel %d, want 2", o.Subpixel())
	}
}

func TestNameOutputs(t *testing.T) {
	infos := []OutputInfo{{Make: "Acme", Model: "P27"}, {Make: "Acme", Model: "P27"}, {}, {Name: "DP-1"}}
	nameOutputs(infos)
	for i, want := range []string{"Acme P27", "Acme P27 (2)", "Display", "DP-1"} {
		if infos[i].Name != want {
			t.Errorf("output %d is %q, want %q", i, infos[i].Name, want)
		}
	}
}
