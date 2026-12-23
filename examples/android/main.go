// Command android sets the screen color from touch or a controller, logs
// the lifecycle and a file packaged in the APK, and quits on Back.
//
// It is an ordinary gogpu program: on the desktop it opens a window. For
// Android, build-apk.sh in this directory builds it as a NativeActivity APK
// (see README.md).
package main

import (
	"io/fs"
	"log"

	"github.com/gogpu/gpucontext"
	gogpu "github.com/trogonengine/platform"
	"github.com/trogonengine/platform/input"
)

func main() {
	app := gogpu.NewApp(gogpu.DefaultConfig().
		WithTitle("Trogon on Android").
		WithSize(480, 800).WithGamepads(true))

	if assets := gogpu.PackagedAssets(); assets != nil {
		b, err := fs.ReadFile(assets, "hello.txt")
		log.Printf("assets/hello.txt: %q %v", b, err)
	}

	red, green := float32(0.1), float32(0.2)
	pointers := app.EventSource().(gpucontext.PointerEventSource)
	pointers.OnPointer(func(ev gpucontext.PointerEvent) {
		w, h := app.Size()
		if w > 0 && h > 0 && ev.Type != gpucontext.PointerUp && ev.Type != gpucontext.PointerCancel {
			red, green = float32(ev.X/float64(w)), float32(ev.Y/float64(h))
			app.RequestRedraw()
		}
	})
	app.EventSource().OnKeyPress(func(ev gpucontext.KeyEvent) {
		log.Printf("key %v mods %v", ev.Key, ev.Mods)
	})
	app.OnGamepad(func(e input.GamepadEvent) {
		if e.Kind == input.GamepadAxisMotion {
			if state, ok := app.Gamepads().State(e.ID); ok {
				x, y := state.LeftStick(input.DefaultGamepadDeadzone)
				red, green = (1+x)*.5, (1+y)*.5
				app.RequestRedraw()
			}
		} else {
			log.Printf("controller %d event %v button %v", e.ID, e.Kind, e.Button)
		}
	})
	app.OnDraw(func(dc *gogpu.Context) {
		dc.Clear(red, green, 0.5, 1)
	})

	app.OnSuspended(func() { log.Print("suspended") })
	app.OnResumed(func() { log.Print("resumed") })
	app.OnSurfaceDestroyed(func() { log.Print("surface destroyed") })
	app.OnSurfaceAvailable(func() { log.Print("surface available") })
	app.OnMemoryWarning(func() { log.Print("low memory") })
	app.OnResize(func(w, h int) { log.Printf("resize %dx%d DIP", w, h) })

	// Back asks to close the window, and closing it ends the app. A game
	// that uses Back for its menus vetoes the close with
	// app.PrimaryWindow().SetOnClose(func() bool { return false }).

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
