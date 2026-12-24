package ios

import (
	"unicode"

	"github.com/gogpu/gpucontext"
)

// TextInput is one piece of keyboard input: a key pressed and released
// when Key is set, a typed character otherwise.
type TextInput struct {
	Key  gpucontext.Key
	Char rune
}

// InsertText maps the text UIKeyInput's insertText: receives to input. The
// on-screen keyboard sends Return as "\n" and Tab as "\t"; they become key
// presses, as on a desktop keyboard. Other control characters are dropped.
// Everything else (letters, emoji, dictated or pasted text) is typed
// character by character.
func InsertText(s string) []TextInput {
	out := make([]TextInput, 0, len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r':
			out = append(out, TextInput{Key: gpucontext.KeyEnter})
		case r == '\t':
			out = append(out, TextInput{Key: gpucontext.KeyTab})
		case r == unicode.ReplacementChar || unicode.IsControl(r):
		default:
			out = append(out, TextInput{Char: r})
		}
	}
	return out
}

// DeleteBackward is UIKeyInput's deleteBackward: a Backspace press.
func DeleteBackward() TextInput { return TextInput{Key: gpucontext.KeyBackspace} }
