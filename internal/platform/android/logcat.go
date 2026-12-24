package android

import (
	"bytes"
	"sync"
	"unicode/utf8"
)

// MaxLogLine is the longest message one logcat entry carries; logd drops
// what goes past its ~4 KiB payload, so longer lines are split.
const MaxLogLine = 4000

// LineWriter turns a byte stream, such as a redirected stdout or stderr,
// into logcat entries: one per line, a line longer than MaxLogLine in
// pieces cut at rune boundaries. Emit receives each entry without its
// newline. It is safe for concurrent use.
type LineWriter struct {
	Priority int32
	Emit     func(priority int32, line string)

	mu  sync.Mutex
	buf []byte
}

// Write emits every complete line of p and keeps the rest for the next
// write.
func (w *LineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.emit(w.buf[:i])
		w.buf = w.buf[i+1:]
	}
	for len(w.buf) >= MaxLogLine {
		n := cutAt(w.buf, MaxLogLine)
		w.Emit(w.Priority, string(w.buf[:n]))
		w.buf = w.buf[n:]
	}
	if len(w.buf) == 0 {
		w.buf = nil // let the backing array go after a long line
	}
	return len(p), nil
}

// Flush emits a pending partial line.
func (w *LineWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.emit(w.buf)
		w.buf = nil
	}
}

// emit sends one line, in MaxLogLine pieces.
func (w *LineWriter) emit(line []byte) {
	line = bytes.TrimSuffix(line, []byte("\r"))
	for len(line) > MaxLogLine {
		n := cutAt(line, MaxLogLine)
		w.Emit(w.Priority, string(line[:n]))
		line = line[n:]
	}
	w.Emit(w.Priority, string(line))
}

// cutAt returns a length of at most limit that does not split a rune.
func cutAt(b []byte, limit int) int {
	n := limit
	for n > 0 && !utf8.RuneStart(b[n]) {
		n--
	}
	if n == 0 {
		return limit
	}
	return n
}
