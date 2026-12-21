package ios

import (
	"slices"
	"testing"

	"github.com/gogpu/gpucontext"
)

func TestInsertText(t *testing.T) {
	got := InsertText("aé😀\n\t\x07b")
	want := []TextInput{
		{Char: 'a'}, {Char: 'é'}, {Char: '😀'},
		{Key: gpucontext.KeyEnter}, {Key: gpucontext.KeyTab},
		{Char: 'b'},
	}
	if !slices.Equal(got, want) {
		t.Errorf("InsertText = %+v, want %+v", got, want)
	}
	if got := InsertText("\r"); !slices.Equal(got, []TextInput{{Key: gpucontext.KeyEnter}}) {
		t.Errorf("carriage return: %+v", got)
	}
	if got := InsertText("\xff"); len(got) != 0 {
		t.Errorf("invalid UTF-8: %+v", got)
	}
	if DeleteBackward() != (TextInput{Key: gpucontext.KeyBackspace}) {
		t.Error("DeleteBackward")
	}
}
