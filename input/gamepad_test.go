package input

import (
	"math"
	"strings"
	"sync"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestGamepadsState(t *testing.T) {
	var g GamepadsState
	if _, ok := g.First(); ok || g.Count() != 0 {
		t.Fatal("pads before any connected")
	}
	if g.Connect(0, GamepadInfo{}) {
		t.Error("ID 0 connected")
	}
	if !g.Connect(5, GamepadInfo{Name: "a"}) || !g.Connect(9, GamepadInfo{Name: "b"}) || g.Connect(5, GamepadInfo{}) {
		t.Fatal("connect")
	}
	if ids := g.IDs(make([]GamepadID, 0, MaxGamepads)); len(ids) != 2 || ids[0] != 5 || ids[1] != 9 {
		t.Errorf("IDs %v", ids)
	}
	if info, ok := g.Info(9); !ok || info.Name != "b" {
		t.Errorf("info %+v", info)
	}
	g.SetButton(5, GamepadButtonEast, true)
	g.SetButton(5, GamepadButtonEast, false) // a tap within one frame
	g.SetButton(5, GamepadButtonGuide, true)
	g.SetButton(5, GamepadButtonCount, true) // ignored
	g.SetAxis(5, GamepadAxisRightTrigger, .5)
	g.SetAxis(5, GamepadAxisRightX, -1)
	g.SetAxis(5, GamepadAxisCount, 1) // ignored
	s, ok := g.State(5)
	if !ok || s.ID != 5 || !s.JustPressed(GamepadButtonEast) || !s.JustReleased(GamepadButtonEast) || s.Pressed(GamepadButtonEast) ||
		!s.Pressed(GamepadButtonGuide) || s.Buttons() != 1<<GamepadButtonGuide || s.Axis(GamepadAxisRightTrigger) != .5 || s.Axis(GamepadAxisCount) != 0 {
		t.Errorf("state %+v", s)
	}
	if x, y := s.RightStick(.5); x != -1 || y != 0 {
		t.Errorf("right stick %v, %v", x, y)
	}
	if s.Pressed(GamepadButtonCount) || s.JustPressed(GamepadButtonCount) || s.JustReleased(GamepadButtonCount) {
		t.Errorf("state %+v", s)
	}
	g.UpdateFrame()
	s, _ = g.State(5)
	if s.JustPressed(GamepadButtonEast) || s.JustReleased(GamepadButtonEast) || !s.Pressed(GamepadButtonGuide) {
		t.Errorf("after the frame %+v", s)
	}
	g.Disconnect(5)
	if _, ok := g.State(5); ok {
		t.Error("state of a disconnected pad")
	}
	if id, _ := g.First(); id != 9 || g.Count() != 1 {
		t.Errorf("first %d", id)
	}
	// The freed slot is reused clean.
	g.Connect(10, GamepadInfo{})
	if s, ok := g.State(10); !ok || s.Buttons() != 0 || s.Axis(GamepadAxisRightTrigger) != 0 {
		t.Errorf("reused slot %+v", s)
	}
	for id := GamepadID(11); g.Count() < MaxGamepads; id++ {
		g.Connect(id, GamepadInfo{})
	}
	if g.Connect(99, GamepadInfo{}) {
		t.Error("connected past MaxGamepads")
	}
}

// TestGamepadsConcurrent: the platform writes while games read; run with
// -race.
func TestGamepadsConcurrent(t *testing.T) {
	var g GamepadsState
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 1000 {
			id := GamepadID(i%3 + 1)
			g.Connect(id, GamepadInfo{})
			g.SetButton(id, GamepadButtonSouth, i%2 == 0)
			g.SetAxis(id, GamepadAxisLeftX, float32(i))
			g.Disconnect(id)
		}
	})
	ids := make([]GamepadID, 0, MaxGamepads)
	for range 1000 {
		for _, id := range g.IDs(ids[:0]) {
			g.State(id)
			g.Info(id)
		}
		g.UpdateFrame()
	}
	wg.Wait()
}

func TestGamepadPollingAllocatesNothing(t *testing.T) {
	var g GamepadsState
	g.Connect(1, GamepadInfo{Name: "pad"})
	ids := make([]GamepadID, 0, MaxGamepads)
	if n := testing.AllocsPerRun(100, func() {
		for _, id := range g.IDs(ids[:0]) {
			s, _ := g.State(id)
			s.LeftStick(DefaultGamepadDeadzone)
		}
	}); n != 0 {
		t.Errorf("%v allocations", n)
	}
}

// TestStickDeadzone: 0.12 of the stick's travel gives 0 and 0.20 gives
// 0.09, in every direction, and no position gives more than 1.
func TestStickDeadzone(t *testing.T) {
	for deg := range 360 {
		sin, cos := math.Sincos(float64(deg) * math.Pi / 180)
		at := func(r float64) (x, y float32) {
			return StickDeadzone(float32(r*cos), float32(r*sin), DefaultGamepadDeadzone)
		}
		if x, y := at(.1199); x != 0 || y != 0 {
			t.Fatalf("%d°: %v, %v inside the dead zone", deg, x, y)
		}
		x, y := at(.20)
		if l := math.Hypot(float64(x), float64(y)); math.Round(l*100) != 9 || math.Abs(float64(x)-l*cos) > 1e-6 || math.Abs(float64(y)-l*sin) > 1e-6 {
			t.Fatalf("%d°: 0.20 gives %v, %v (length %v)", deg, x, y, l)
		}
		x, y = at(1)
		if l := math.Hypot(float64(x), float64(y)); l > 1 || l < .99999 {
			t.Fatalf("%d°: full travel gives length %v", deg, l)
		}
	}
	for i := -100; i <= 100; i++ {
		for j := -100; j <= 100; j++ {
			x, y := StickDeadzone(float32(i)/100, float32(j)/100, DefaultGamepadDeadzone)
			if l := math.Hypot(float64(x), float64(y)); l > 1 {
				t.Fatalf("(%d, %d) gives length %v", i, j, l)
			}
		}
	}
	nan := float32(math.NaN())
	if x, y := StickDeadzone(nan, 1, DefaultGamepadDeadzone); x != 0 || y != 0 {
		t.Fatal("NaN passed through")
	}
	if x, _ := StickDeadzone(.5, 0, 5); x != 0 {
		t.Error("a radius past 0.9 is not clamped")
	}
}

func TestAxisDeadzone(t *testing.T) {
	nan := float32(math.NaN())
	for _, tc := range []struct{ v, r, want float32 }{
		{0, .1, 0}, {.1, .1, 0}, {-.1, .1, 0}, {.55, .1, .5}, {-.55, .1, -.5}, {1, .1, 1}, {2, .1, 1}, {-2, .1, -1},
		{.5, 0, .5}, {.5, -1, .5}, {nan, .1, 0},
	} {
		if got := AxisDeadzone(tc.v, tc.r); math.Abs(float64(got-tc.want)) > 1e-6 {
			t.Errorf("AxisDeadzone(%v, %v) = %v, want %v", tc.v, tc.r, got, tc.want)
		}
	}
}

// TestGamepadLabels: every button of every family has a short label, and
// the families differ where the pads do.
func TestGamepadLabels(t *testing.T) {
	for f := GamepadFamilyXbox; f <= GamepadFamilySwitch; f++ {
		for b := range GamepadButtonCount {
			l := b.Label(f)
			first, _ := utf8.DecodeRuneInString(l)
			if l == "" || utf8.RuneCountInString(l) > 8 || unicode.IsSpace(first) {
				t.Errorf("%s button %d: %q", f, b, l)
			}
		}
	}
	if GamepadButtonCount.Label(GamepadFamilyXbox) != "" {
		t.Error("a label past the layout")
	}
	if GamepadButtonSouth.Label(GamepadFamilySwitch) != "B" || GamepadButtonSouth.Label(GamepadFamilyPlayStation) != "×" ||
		GamepadButtonSouth.Label(GamepadFamily(9)) != "A" || GamepadButtonGuide.Label(GamepadFamilyPlayStation) != "PS" {
		t.Error("family labels")
	}
	names := []string{GamepadFamilyXbox.String(), GamepadFamilyPlayStation.String(), GamepadFamilySwitch.String(), GamepadFamily(9).String()}
	for k := GamepadConnected; k <= GamepadAxisMotion+1; k++ {
		names = append(names, k.String())
	}
	if got := strings.Join(names, " "); got != "Xbox PlayStation Switch Xbox GamepadConnected GamepadDisconnected GamepadButtonDown GamepadButtonUp GamepadAxisMotion GamepadEventKind(?)" {
		t.Errorf("names %q", got)
	}
}
