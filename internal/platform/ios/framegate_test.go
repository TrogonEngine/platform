package ios

import (
	"sync"
	"testing"
)

func TestFrameGate(t *testing.T) {
	var g FrameGate
	if !g.Ready() {
		t.Fatal("a new gate is open")
	}
	if g.Tick() {
		t.Fatal("a tick on an open gate must not wake the loop")
	}
	g.Presented()
	if g.Ready() {
		t.Fatal("the gate stays closed until the next refresh")
	}
	if !g.Tick() || !g.Ready() {
		t.Fatal("the tick after a present opens the gate and wakes the loop")
	}
	g.Presented()
	g.Open()
	if !g.Ready() {
		t.Fatal("Open opens the gate")
	}
}

func TestFrameGateConcurrent(t *testing.T) {
	var g FrameGate
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 1000 {
				g.Presented()
				g.Tick()
				g.Ready()
			}
		})
	}
	wg.Wait()
	g.Tick()
	if !g.Ready() {
		t.Fatal("gate closed after the last tick")
	}
}
