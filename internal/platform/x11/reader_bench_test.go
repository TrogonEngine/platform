//go:build linux

package x11

import (
	"bufio"
	"encoding/binary"
	"slices"
	"testing"
)

// readerBenchStream is a burst of pointer input as the server sends it:
// core MotionNotify events and XI2 GenericEvents with a 48-byte payload.
func readerBenchStream(n int) []byte {
	motion := make([]byte, 32)
	motion[0] = EventMotionNotify
	generic := make([]byte, 32+48)
	generic[0] = EventGenericEvent
	binary.LittleEndian.PutUint32(generic[4:], 48/4)
	var out []byte
	for range n {
		out = slices.Concat(out, motion, generic)
	}
	return out
}

// BenchmarkReaderLoop measures the per-event cost of demultiplexing input
// on the reader goroutine and popping it on the consumer side.
func BenchmarkReaderLoop(b *testing.B) {
	const perWrite = 256
	stream := readerBenchStream(perWrite / 2)
	c, server := newPipeConnection(b)
	c.reader, c.eventQ = bufio.NewReader(c.conn), newEventQueue()
	c.detectableRepeat.Store(true)
	go c.readerLoop()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		go func() { _, _ = server.Write(stream) }()
		for got := 0; got < perWrite; {
			if ev, _ := c.WaitForEvent(); ev != nil {
				got++
			}
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*perWrite), "ns/event")
}
