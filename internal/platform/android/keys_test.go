package android

import (
	"testing"

	"github.com/gogpu/gpucontext"
)

func TestTranslateKey(t *testing.T) {
	tests := []struct {
		name string
		ev   KeyEvent
		want KeyResult
	}{
		{
			name: "letter press",
			ev:   KeyEvent{Action: KeyActionDown, KeyCode: KeycodeA + 2},
			want: KeyResult{Deliver: true, Down: true, Key: gpucontext.KeyC, Char: 'c', LayoutText: "c", Handled: true},
		},
		{
			name: "shifted letter",
			ev:   KeyEvent{Action: KeyActionDown, KeyCode: KeycodeA, MetaState: MetaShiftOn | 0x40},
			want: KeyResult{Deliver: true, Down: true, Key: gpucontext.KeyA, Mods: gpucontext.ModShift, Char: 'A', LayoutText: "A", Handled: true},
		},
		{
			name: "caps lock and shift cancel",
			ev:   KeyEvent{Action: KeyActionDown, KeyCode: KeycodeZ, MetaState: MetaShiftOn | MetaCapsLockOn},
			want: KeyResult{Deliver: true, Down: true, Key: gpucontext.KeyZ, Mods: gpucontext.ModShift | gpucontext.ModCapsLock, Char: 'z', LayoutText: "z", Handled: true},
		},
		{
			name: "ctrl+c types nothing but keeps layout text",
			ev:   KeyEvent{Action: KeyActionDown, KeyCode: KeycodeA + 2, MetaState: MetaCtrlOn | 0x2000},
			want: KeyResult{Deliver: true, Down: true, Key: gpucontext.KeyC, Mods: gpucontext.ModControl, LayoutText: "c", Handled: true},
		},
		{
			name: "shifted digit",
			ev:   KeyEvent{Action: KeyActionDown, KeyCode: Keycode0 + 2, MetaState: MetaShiftOn},
			want: KeyResult{Deliver: true, Down: true, Key: gpucontext.Key2, Mods: gpucontext.ModShift, Char: '@', LayoutText: "@", Handled: true},
		},
		{
			name: "auto-repeat",
			ev:   KeyEvent{Action: KeyActionDown, KeyCode: KeycodeDel, RepeatCount: 3},
			want: KeyResult{Deliver: true, Down: true, Repeat: true, Key: gpucontext.KeyBackspace, Handled: true},
		},
		{
			name: "enter has control layout text",
			ev:   KeyEvent{Action: KeyActionDown, KeyCode: KeycodeEnter},
			want: KeyResult{Deliver: true, Down: true, Key: gpucontext.KeyEnter, LayoutText: "\r", Handled: true},
		},
		{
			name: "release types nothing",
			ev:   KeyEvent{Action: KeyActionUp, KeyCode: KeycodeA},
			want: KeyResult{Deliver: true, Key: gpucontext.KeyA, Handled: true},
		},
		{
			name: "back press",
			ev:   KeyEvent{Action: KeyActionDown, KeyCode: KeycodeBack},
			want: KeyResult{Deliver: true, Down: true, Key: gpucontext.KeyBrowserBack, Handled: true},
		},
		{
			name: "back release asks to close",
			ev:   KeyEvent{Action: KeyActionUp, KeyCode: KeycodeBack},
			want: KeyResult{Deliver: true, Key: gpucontext.KeyBrowserBack, CloseRequest: true, Handled: true},
		},
		{
			name: "canceled back release does not",
			ev:   KeyEvent{Action: KeyActionUp, KeyCode: KeycodeBack, Flags: KeyFlagCanceled},
			want: KeyResult{Deliver: true, Key: gpucontext.KeyBrowserBack, Handled: true},
		},
		{
			name: "volume reaches the app and the system",
			ev:   KeyEvent{Action: KeyActionDown, KeyCode: KeycodeVolumeUp},
			want: KeyResult{Deliver: true, Down: true, Key: gpucontext.KeyAudioVolumeUp},
		},
		{
			name: "gamepad button goes to the system",
			ev:   KeyEvent{Action: KeyActionDown, KeyCode: 96, Source: SourceGamepad},
			want: KeyResult{Down: true},
		},
		{
			name: "action multiple is not read",
			ev:   KeyEvent{Action: KeyActionMultiple, KeyCode: KeycodeUnknown},
			want: KeyResult{},
		},
		{
			name: "numpad digit without num lock",
			ev:   KeyEvent{Action: KeyActionDown, KeyCode: KeycodeNumpad0 + 1},
			want: KeyResult{Deliver: true, Down: true, Key: gpucontext.KeyNumpad1, Handled: true},
		},
		{
			name: "numpad digit with num lock",
			ev:   KeyEvent{Action: KeyActionDown, KeyCode: KeycodeNumpad0 + 1, MetaState: MetaNumLockOn},
			want: KeyResult{Deliver: true, Down: true, Key: gpucontext.KeyNumpad1, Mods: gpucontext.ModNumLock, Char: '1', LayoutText: "1", Handled: true},
		},
		{
			name: "dpad",
			ev:   KeyEvent{Action: KeyActionDown, KeyCode: KeycodeDpadLeft},
			want: KeyResult{Deliver: true, Down: true, Key: gpucontext.KeyLeft, Handled: true},
		},
		{
			name: "function key",
			ev:   KeyEvent{Action: KeyActionUp, KeyCode: KeycodeF1 + 11},
			want: KeyResult{Deliver: true, Key: gpucontext.KeyF12, Handled: true},
		},
		{
			name: "at sign has text but no key",
			ev:   KeyEvent{Action: KeyActionDown, KeyCode: KeycodeAt},
			want: KeyResult{Deliver: true, Down: true, Char: '@', LayoutText: "@", Handled: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := TranslateKey(tt.ev); got != tt.want {
				t.Errorf("TranslateKey(%+v)\n got %+v\nwant %+v", tt.ev, got, tt.want)
			}
		})
	}
}

func TestModifiersFromMeta(t *testing.T) {
	got := ModifiersFromMeta(MetaShiftOn | MetaCtrlOn | MetaAltOn | MetaMetaOn | MetaSymOn | MetaFunctionOn)
	want := gpucontext.ModShift | gpucontext.ModControl | gpucontext.ModAlt | gpucontext.ModSuper
	if got != want {
		t.Errorf("ModifiersFromMeta = %v, want %v", got, want)
	}
	if got := ModifiersFromMeta(0); got != 0 {
		t.Errorf("ModifiersFromMeta(0) = %v, want 0", got)
	}
}

func TestKeyFromKeycodeRanges(t *testing.T) {
	for code := int32(KeycodeA); code <= KeycodeZ; code++ {
		if got := KeyFromKeycode(code); got != gpucontext.KeyA+gpucontext.Key(code-KeycodeA) {
			t.Fatalf("letter %d = %v", code, got)
		}
	}
	for code := int32(Keycode0); code <= Keycode9; code++ {
		if got := KeyFromKeycode(code); got != gpucontext.Key0+gpucontext.Key(code-Keycode0) {
			t.Fatalf("digit %d = %v", code, got)
		}
	}
	if got := KeyFromKeycode(KeycodeUnknown); got != gpucontext.KeyUnknown {
		t.Errorf("unknown key code = %v", got)
	}
}
