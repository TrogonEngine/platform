//go:build linux && !android

package platform

import (
	"reflect"
	"testing"

	"github.com/trogonengine/platform/internal/platform/eventqueue"
)

func drainEvents(q *eventqueue.Queue[Event]) []Event {
	var got []Event
	for {
		e, ok := q.Pop()
		if !ok {
			return got
		}
		got = append(got, e)
	}
}

// TestWaylandRequestSizeQueuesResize: a floating window that resizes itself
// queues the resize a configure would, so an idle App resizes the surface,
// calls OnResize and redraws; asking for the size it has, or an empty size,
// queues nothing.
func TestWaylandRequestSizeQueuesResize(t *testing.T) {
	wp := &waylandWindow{width: 640, height: 480, winID: 3, events: eventqueue.New[Event](eventqueue.DefaultCapacity)}
	applied := 0
	apply := func() { applied++ }

	if !wp.requestSize(800, 600, false, apply) {
		t.Error("requestSize(800, 600) reported no resize")
	}
	want := Event{Type: EventResize, WindowID: 3, Width: 800, Height: 600, PhysicalWidth: 800, PhysicalHeight: 600}
	if got := drainEvents(wp.events); !reflect.DeepEqual(got, []Event{want}) {
		t.Errorf("events after requestSize(800, 600) = %+v, want [%+v]", got, want)
	}
	if applied != 1 || wp.width != 800 || wp.height != 600 {
		t.Errorf("after requestSize(800, 600): applied %d times, size %dx%d", applied, wp.width, wp.height)
	}

	wp.requestSize(800, 600, false, apply)
	wp.requestSize(0, 600, false, apply)
	if got := drainEvents(wp.events); len(got) != 0 {
		t.Errorf("the same or an empty size queued %+v, want nothing", got)
	}
	if wp.width != 800 || wp.height != 600 {
		t.Errorf("an empty size changed the window to %dx%d", wp.width, wp.height)
	}
}

// TestWaylandRequestSizeIgnoredWhenCompositorOwnsSize: a maximized,
// fullscreen or tiled window keeps the compositor's size: nothing is sent
// to the compositor and nothing is queued.
func TestWaylandRequestSizeIgnoredWhenCompositorOwnsSize(t *testing.T) {
	cases := []struct {
		name                         string
		maximized, fullscreen, tiled bool
	}{
		{"maximized", true, false, false},
		{"fullscreen", false, true, false},
		{"tiled", false, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wp := &waylandWindow{width: 640, height: 480, maximized: tc.maximized, fullscreen: tc.fullscreen,
				events: eventqueue.New[Event](eventqueue.DefaultCapacity)}
			applied := false
			if wp.requestSize(800, 600, tc.tiled, func() { applied = true }) {
				t.Error("requestSize reported a resize")
			}
			if applied {
				t.Error("requestSize sent the size to the compositor")
			}
			if got := drainEvents(wp.events); len(got) != 0 {
				t.Errorf("requestSize queued %+v, want nothing", got)
			}
			if wp.width != 640 || wp.height != 480 {
				t.Errorf("size changed to %dx%d, want 640x480", wp.width, wp.height)
			}
		})
	}
}
