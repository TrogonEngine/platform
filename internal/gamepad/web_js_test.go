package gamepad

import (
	"errors"
	"log/slog"
	"syscall/js"
	"testing"
)

// fakeNavigator installs a navigator with one standard pad and a window
// event registry, as a browser has them; Node has neither.
const fakeNavigator = `
globalThis.__listeners = {};
globalThis.addEventListener = (type, f) => { __listeners[type] = f; };
globalThis.removeEventListener = (type) => { delete __listeners[type]; };
const buttons = [];
for (let i = 0; i < 17; i++) buttons.push({pressed: false, value: 0});
globalThis.__pad = {
	id: "Xbox 360 Controller (STANDARD GAMEPAD Vendor: 045e Product: 028e)",
	index: 0, connected: true, mapping: "standard", buttons, axes: [0, 0, 0, 0],
	vibrationActuator: {playEffect: (type, p) => { globalThis.__effect = [type, p.duration, p.strongMagnitude, p.weakMagnitude].join(" "); }},
};
globalThis.__odd = {id: "Weird stick", index: 1, connected: true, mapping: "", buttons: [], axes: [1]};
Object.defineProperty(globalThis, "navigator", {configurable: true, value: {getGamepads: () => [__pad, __odd, null, null]}});
`

// TestWebBackend: the backend reads a browser's pads through its reader
// function and object by object alike, and rumbles them.
func TestWebBackend(t *testing.T) {
	js.Global().Call("eval", fakeNavigator)
	for _, slow := range []bool{false, true} {
		w := newSystemBackend(Config{Logger: slog.New(slog.DiscardHandler)}).(*web)
		wakes := 0
		if err := w.Start(func() { wakes++ }); err != nil {
			t.Fatal(err)
		}
		if slow {
			w.read = js.Undefined()
		}
		var sink recordSink
		w.Poll(&sink)
		if len(sink.calls) != 0 {
			t.Fatal("read pads before any was announced")
		}
		js.Global().Get("__listeners").Call("gamepadconnected", map[string]any{})
		if wakes != 1 {
			t.Errorf("%d wakes", wakes)
		}
		w.Poll(&sink)
		if len(sink.calls) != 2 || sink.calls[0].kind != "connected" || sink.calls[0].info.Name != "Xbox 360 Controller" || !sink.calls[0].info.Rumble {
			t.Fatalf("slow=%v: %+v", slow, sink.calls)
		}
		id := sink.calls[0].id
		pad := js.Global().Get("__pad")
		pad.Get("buttons").Index(1).Set("pressed", true)
		pad.Get("buttons").Index(1).Set("value", 1)
		pad.Get("buttons").Index(7).Set("value", .5)
		pad.Get("axes").SetIndex(1, -0.25)
		sink.calls = nil
		w.Poll(&sink)
		want := State{Buttons: 1<<ButtonEast | 1<<ButtonRT, Axes: [6]float32{0, -0.25, 0, 0, 0, .5}}
		if len(sink.calls) != 1 || sink.calls[0].state != want {
			t.Errorf("slow=%v: %+v", slow, sink.calls)
		}
		if err := w.Rumble(id, 1, .5, 250e6); err != nil {
			t.Fatal(err)
		}
		if got := js.Global().Get("__effect").String(); got != "dual-rumble 250 1 0.5" {
			t.Errorf("effect %q", got)
		}
		if err := w.Rumble(id+99, 1, 1, 1); !errors.Is(err, ErrNotConnected) {
			t.Errorf("rumble of no pad: %v", err)
		}
		js.Global().Get("__listeners").Call("gamepaddisconnected", map[string]any{"gamepad": pad})
		sink.calls = nil
		w.Poll(&sink)
		if len(sink.calls) < 2 || sink.calls[0].kind != "disconnected" || sink.calls[1].kind != "connected" || sink.calls[1].id == id {
			t.Errorf("a pad replaced in its slot: %+v", sink.calls)
		}
		w.Close()
		pad.Get("buttons").Index(1).Set("pressed", false)
		pad.Get("buttons").Index(1).Set("value", 0)
		pad.Get("buttons").Index(7).Set("value", 0)
		pad.Get("axes").SetIndex(1, 0)
		if js.Global().Get("__listeners").Get("gamepadconnected").Truthy() {
			t.Error("a listener stayed")
		}
	}
}
