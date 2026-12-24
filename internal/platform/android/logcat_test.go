package android

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

type logSink struct{ lines []string }

func (s *logSink) emit(prio int32, line string) {
	if prio != LogWarn {
		panic("wrong priority")
	}
	s.lines = append(s.lines, line)
}

func TestLineWriterSplitsLines(t *testing.T) {
	var sink logSink
	w := &LineWriter{Priority: LogWarn, Emit: sink.emit}
	_, _ = w.Write([]byte("first\nsec"))
	_, _ = w.Write([]byte("ond\r\n\nthird"))
	if want := []string{"first", "second", ""}; !slices.Equal(sink.lines, want) {
		t.Fatalf("lines %q, want %q", sink.lines, want)
	}
	w.Flush()
	w.Flush()
	if want := []string{"first", "second", "", "third"}; !slices.Equal(sink.lines, want) {
		t.Errorf("after flush %q, want %q", sink.lines, want)
	}
}

func TestLineWriterLongLines(t *testing.T) {
	var sink logSink
	w := &LineWriter{Priority: LogWarn, Emit: sink.emit}
	// 'é' is two bytes: a cut at MaxLogLine would split one.
	long := "a" + strings.Repeat("é", MaxLogLine)
	n, err := w.Write([]byte(long + "\n"))
	if err != nil || n != len(long)+1 {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if strings.Join(sink.lines, "") != long {
		t.Fatal("pieces do not rebuild the line")
	}
	for _, l := range sink.lines {
		if len(l) > MaxLogLine || !utf8.ValidString(l) {
			t.Errorf("piece of %d bytes, valid %v", len(l), utf8.ValidString(l))
		}
	}

	// A long line without a newline is emitted as it fills.
	sink.lines = nil
	_, _ = w.Write([]byte(strings.Repeat("x", MaxLogLine+10)))
	if len(sink.lines) != 1 || len(sink.lines[0]) != MaxLogLine {
		t.Fatalf("partial long line: %d pieces", len(sink.lines))
	}
	w.Flush()
	if len(sink.lines) != 2 || sink.lines[1] != strings.Repeat("x", 10) {
		t.Errorf("rest after flush: %q", sink.lines[1:])
	}
}
