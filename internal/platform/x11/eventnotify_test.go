//go:build linux

package x11

import (
	"bufio"
	"encoding/binary"
	"slices"
	"testing"
	"time"
)

// The ring keeps events in order across growth and wrap-around.
func TestEventQueueRingOrder(t *testing.T) {
	q := newEventQueue()
	next, want := 0, 0
	for round := range 50 {
		for range round%7 + 1 {
			q.push(&DestroyNotifyEvent{Window: ResourceID(next)})
			next++
		}
		for range round%5 + 1 {
			ev := q.pop()
			if ev == nil {
				break
			}
			if got := ev.(*DestroyNotifyEvent).Window; got != ResourceID(want) {
				t.Fatalf("pop = %d, want %d", got, want)
			}
			want++
		}
	}
	for ev := q.pop(); ev != nil; ev = q.pop() {
		if got := ev.(*DestroyNotifyEvent).Window; got != ResourceID(want) {
			t.Fatalf("pop = %d, want %d", got, want)
		}
		want++
	}
	if want != next || q.len() != 0 {
		t.Fatalf("popped %d of %d, %d left", want, next, q.len())
	}
}

// waitToken fails the test unless ch gets a token well inside the 100 ms
// the platform layer used to poll with.
func waitToken(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(50 * time.Millisecond):
		t.Fatalf("no notify token after %s", what)
	}
}

// The reader goroutine signals the notify channel as soon as it queues an
// event, and closing the connection signals it too, so one select over
// every connection's channel wakes without polling.
func TestEventNotifyWakesOnEventAndClose(t *testing.T) {
	c, server := newPipeConnection(t)
	c.reader, c.eventQ = bufio.NewReader(c.conn), newEventQueue()
	notify := make(chan struct{}, 1)
	c.SetEventNotify(notify)
	if c.HasPendingEvents() {
		t.Fatal("HasPendingEvents = true on an idle connection")
	}
	go c.readerLoop()

	motion := make([]byte, 32)
	motion[0] = EventMotionNotify
	go func() { _, _ = server.Write(motion) }()
	waitToken(t, notify, "an event")
	if !c.HasPendingEvents() {
		t.Fatal("HasPendingEvents = false with an event queued")
	}
	if ev, _ := c.PollEvent(); ev == nil {
		t.Fatal("PollEvent = nil after the notify token")
	}
	if c.HasPendingEvents() {
		t.Fatal("HasPendingEvents = true after the event was popped")
	}

	_ = server.Close()
	waitToken(t, notify, "the connection closed")
	if !c.HasPendingEvents() {
		t.Fatal("HasPendingEvents = false on a closed connection")
	}
}

// Core events are read into a reused header buffer, so a GenericEvent's
// Data, which is handed out, must not alias it.
func TestReaderLoopGenericEventOwnsData(t *testing.T) {
	c, server := newPipeConnection(t)
	c.reader, c.eventQ = bufio.NewReader(c.conn), newEventQueue()
	go c.readerLoop()

	generic := make([]byte, 32+8)
	generic[0] = EventGenericEvent
	binary.LittleEndian.PutUint32(generic[4:], 2)
	binary.LittleEndian.PutUint16(generic[8:], 7) // evtype
	generic[32] = 0xAB
	motion := make([]byte, 32)
	motion[0] = EventMotionNotify
	for i := 8; i < 32; i++ {
		motion[i] = 0xFF
	}
	go func() { _, _ = server.Write(slices.Concat(generic, motion, motion)) }()

	var got []Event
	for len(got) < 3 {
		ev, err := c.WaitForEvent()
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, ev)
	}
	ge, ok := got[0].(*GenericEvent)
	if !ok {
		t.Fatalf("first event = %T, want *GenericEvent", got[0])
	}
	if len(ge.Data) != 40 || ge.EventType != 7 || ge.Data[8] != 7 || ge.Data[9] != 0 || ge.Data[32] != 0xAB {
		t.Fatalf("GenericEvent data changed by later reads: % x", ge.Data)
	}
}
