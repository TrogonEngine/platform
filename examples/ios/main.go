// Command ios is the smallest Trogon Engine app for iOS. It clears the
// screen to a color that follows the last touch, shows and hides the
// on-screen keyboard with a two-finger tap, logs typed text, the lifecycle,
// the safe area and a file packaged in the app bundle.
//
// It is an ordinary gogpu program: on the desktop it opens a window. For
// iOS, build-app.sh in this directory builds it as a c-archive and links it
// into an .app with main.m (see README.md).
package main

import (
	"io/fs"
	"log"

	"github.com/gogpu/gpucontext"
	gogpu "github.com/trogonengine/platform"
)

func main() {
	app := gogpu.NewApp(gogpu.DefaultConfig().
		WithTitle("Trogon on iOS").
		WithSize(390, 844))

	if assets := gogpu.PackagedAssets(); assets != nil {
		b, err := fs.ReadFile(assets, "hello.txt")
		log.Printf("assets/hello.txt: %q %v", b, err)
	}

	red, green := float32(0.1), float32(0.2)
	keyboard := false
	down := map[int]bool{}
	pointers := app.EventSource().(gpucontext.PointerEventSource)
	pointers.OnPointer(func(ev gpucontext.PointerEvent) {
		switch ev.Type {
		case gpucontext.PointerDown:
			down[ev.PointerID] = true
			if len(down) == 2 {
				keyboard = !keyboard
				app.SetIMEEnabled(keyboard)
			}
		case gpucontext.PointerUp, gpucontext.PointerCancel:
			delete(down, ev.PointerID)
			return
		}
		w, h := app.Size()
		if w > 0 && h > 0 && ev.IsPrimary {
			red, green = float32(ev.X/float64(w)), float32(ev.Y/float64(h))
			app.RequestRedraw()
		}
	})
	app.EventSource().OnKeyPress(func(ev gpucontext.KeyEvent) {
		log.Printf("key %v", ev.Key)
	})
	app.EventSource().OnTextInput(func(text string) {
		log.Printf("text %q", text)
	})
	app.OnDraw(func(dc *gogpu.Context) {
		dc.Clear(red, green, 0.5, 1)
	})

	app.OnSuspended(func() { log.Print("suspended") })
	app.OnResumed(func() { log.Print("resumed") })
	app.OnSurfaceDestroyed(func() { log.Print("surface destroyed") })
	app.OnSurfaceAvailable(func() { log.Print("surface available") })
	app.OnMemoryWarning(func() { log.Print("low memory") })
	app.OnResize(func(w, h int) {
		log.Printf("resize %dx%d DIP, safe area %+v", w, h, app.PrimaryWindow().SafeArea())
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
