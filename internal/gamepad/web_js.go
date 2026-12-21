//go:build js && wasm

package gamepad

import (
	"fmt"
	"log/slog"
	"syscall/js"
	"time"

	"github.com/trogonengine/platform/input"
)

// webReadJS copies the state of every pad into a Float32Array in the layout
// of web.go, and returns the number of pads. One call per poll: every object
// read from Go leaves garbage in both heaps, and the browser makes new pad
// objects for every getGamepads.
const webReadJS = `
const pads = navigator.getGamepads ? navigator.getGamepads() : [];
buf.fill(0);
let n = 0;
for (let i = 0; i < pads.length && i < %[1]d; i++) {
	const p = pads[i];
	if (!p || !p.connected) continue;
	const o = i * %[2]d;
	buf[o] = p.mapping === "standard" ? %[3]d : %[4]d;
	for (let j = 0; j < %[5]d && j < p.buttons.length; j++) {
		buf[o + 1 + 2*j] = p.buttons[j].pressed ? 1 : 0;
		buf[o + 2 + 2*j] = p.buttons[j].value;
	}
	for (let j = 0; j < %[6]d && j < p.axes.length; j++) {
		buf[o + 1 + 2*%[5]d + j] = p.axes[j];
	}
	n++;
}
return n;`

// web reads the browser's pads. It is sampled: Poll reads every pad once.
type web struct {
	log   *slog.Logger
	pads  webPads
	read  js.Value // the function made from webReadJS, or undefined
	f32   js.Value
	u8    js.Value
	buf   [webBytes]byte
	state [webSlots]webState
	seen  bool // a pad was announced: before that, getGamepads is not called

	funcs []js.Func
	wake  func()
}

func newSystemBackend(cfg Config) Backend {
	w := &web{log: cfg.Logger}
	w.pads.id = func(slot int) string {
		p := js.Global().Get("navigator").Call("getGamepads").Index(slot)
		if p.Type() != js.TypeObject {
			return ""
		}
		return p.Get("id").String()
	}
	w.pads.rumbles = func(slot int) bool {
		p := js.Global().Get("navigator").Call("getGamepads").Index(slot)
		if p.Type() != js.TypeObject {
			return false
		}
		act := p.Get("vibrationActuator")
		return act.Type() == js.TypeObject && act.Get("playEffect").Type() == js.TypeFunction
	}
	w.pads.ignored = func(name string) {
		w.log.Info("gamepad: ignored a pad whose buttons the browser does not know", "name", name)
	}
	return w
}

// Start implements [Backend].
func (w *web) Start(wake func()) (err error) {
	nav := js.Global().Get("navigator")
	if nav.Type() != js.TypeObject || nav.Get("getGamepads").Type() != js.TypeFunction {
		w.log.Info("gamepad: this browser has no Gamepad API")
		return nil
	}
	w.wake = wake
	w.f32 = js.Global().Get("Float32Array").New(webBytes / 4)
	w.u8 = js.Global().Get("Uint8Array").New(w.f32.Get("buffer"))
	func() {
		// A page whose Content Security Policy forbids eval cannot make
		// the function; Poll then reads the pads object by object.
		defer func() {
			if r := recover(); r != nil {
				w.log.Info("gamepad: cannot make the reader function; reading pads one by one", "err", r)
				w.read = js.Undefined()
			}
		}()
		src := fmt.Sprintf(webReadJS, webSlots, webStride, webStandard, webOther, standardButtons, webAxes)
		w.read = js.Global().Get("Function").New("buf", src)
	}()
	connected := js.FuncOf(func(js.Value, []js.Value) any {
		w.seen = true
		if w.wake != nil {
			w.wake()
		}
		return nil
	})
	gone := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			if pad := args[0].Get("gamepad"); pad.Type() == js.TypeObject {
				w.pads.left(pad.Get("index").Int())
			}
		}
		if w.wake != nil {
			w.wake()
		}
		return nil
	})
	js.Global().Call("addEventListener", "gamepadconnected", connected)
	js.Global().Call("addEventListener", "gamepaddisconnected", gone)
	w.funcs = []js.Func{connected, gone}
	return nil
}

// Close implements [Backend].
func (w *web) Close() {
	if len(w.funcs) == 2 {
		js.Global().Call("removeEventListener", "gamepadconnected", w.funcs[0])
		js.Global().Call("removeEventListener", "gamepaddisconnected", w.funcs[1])
	}
	for _, f := range w.funcs {
		f.Release()
	}
	w.funcs = nil
}

// Poll implements [Backend].
func (w *web) Poll(sink Sink) {
	if !w.seen {
		return
	}
	if w.read.Type() == js.TypeFunction {
		w.read.Invoke(w.f32)
		js.CopyBytesToGo(w.buf[:], w.u8)
		decodeWeb(w.buf[:], &w.state)
	} else {
		w.readSlow()
	}
	w.pads.sample(&w.state, sink)
}

// readSlow reads the pads object by object.
func (w *web) readSlow() {
	w.state = [webSlots]webState{}
	pads := js.Global().Get("navigator").Call("getGamepads")
	for i := 0; i < pads.Length() && i < webSlots; i++ {
		p := pads.Index(i)
		if p.Type() != js.TypeObject || !p.Get("connected").Bool() {
			continue
		}
		s := &w.state[i]
		s.connected, s.standard = true, p.Get("mapping").String() == "standard"
		buttons, axes := p.Get("buttons"), p.Get("axes")
		for j := 0; j < standardButtons && j < buttons.Length(); j++ {
			b := buttons.Index(j)
			s.pressed[j], s.value[j] = b.Get("pressed").Bool(), float32(b.Get("value").Float())
		}
		for j := 0; j < webAxes && j < axes.Length(); j++ {
			s.axes[j] = float32(axes.Index(j).Float())
		}
	}
}

// Rumble implements [Backend] with the "dual-rumble" effect, where the
// browser has it.
func (w *web) Rumble(id input.GamepadID, low, high float32, d time.Duration) error {
	slot := w.pads.slotOf(id)
	if slot < 0 {
		return ErrNotConnected
	}
	p := js.Global().Get("navigator").Call("getGamepads").Index(slot)
	if p.Type() != js.TypeObject {
		return ErrNotConnected
	}
	act := p.Get("vibrationActuator")
	if act.Type() != js.TypeObject || act.Get("playEffect").Type() != js.TypeFunction {
		return ErrNoRumble
	}
	if d <= 0 || low <= 0 && high <= 0 {
		if act.Get("reset").Type() == js.TypeFunction {
			act.Call("reset")
		}
		return nil
	}
	clamp := func(v float32) float64 { return float64(min(max(v, 0), 1)) }
	act.Call("playEffect", "dual-rumble", map[string]any{
		"startDelay": 0, "duration": d.Milliseconds(),
		"strongMagnitude": clamp(low), "weakMagnitude": clamp(high),
	})
	return nil
}
