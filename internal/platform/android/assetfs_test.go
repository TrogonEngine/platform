package android

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
	"testing"
	"testing/fstest"
)

// fakeAssets is an AssetManager over a map of file contents.
type fakeAssets struct {
	files map[string]string
	open  int // assets opened and not closed
}

type fakeAsset struct {
	*bytes.Reader
	m *fakeAssets
}

func (a *fakeAsset) Length() int64 { return a.Size() }
func (a *fakeAsset) Close() error  { a.m.open--; return nil }

func (m *fakeAssets) OpenAsset(name string) (Asset, bool) {
	s, ok := m.files[name]
	if !ok {
		return nil, false
	}
	m.open++
	return &fakeAsset{Reader: bytes.NewReader([]byte(s)), m: m}, true
}

// ListDir lists the files directly in dir, never subdirectories, as
// AAssetDir does.
func (m *fakeAssets) ListDir(dir string) []string {
	var out []string
	for name := range m.files {
		if path.Dir(name) == dir || dir == "" && !strings.Contains(name, "/") {
			out = append(out, path.Base(name))
		}
	}
	return out
}

func TestAssetFSFlat(t *testing.T) {
	m := &fakeAssets{files: map[string]string{
		"game.pak":    "PAK\x00data",
		"config.json": `{"vsync":true}`,
	}}
	if err := fstest.TestFS(NewAssetFS(m), "game.pak", "config.json"); err != nil {
		t.Fatal(err)
	}
	if m.open != 0 {
		t.Errorf("%d assets left open", m.open)
	}
}

func TestAssetFSNested(t *testing.T) {
	m := &fakeAssets{files: map[string]string{
		"levels/one.lvl":   "1",
		"levels/two.lvl":   "22",
		"shaders/a/b.wgsl": "fn main() {}",
	}}
	fsys := NewAssetFS(m)

	b, err := fs.ReadFile(fsys, "levels/two.lvl")
	if err != nil || string(b) != "22" {
		t.Fatalf("ReadFile = %q, %v", b, err)
	}
	entries, err := fs.ReadDir(fsys, "levels")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name() != "one.lvl" || entries[1].Name() != "two.lvl" || entries[0].IsDir() {
		t.Errorf("ReadDir(levels) = %v", entries)
	}
	info, _ := entries[1].Info()
	if info.Size() != 2 {
		t.Errorf("two.lvl size %d", info.Size())
	}
	st, err := fs.Stat(fsys, "shaders/a")
	if err != nil || !st.IsDir() {
		t.Errorf("Stat(shaders/a) = %v, %v", st, err)
	}
	// A directory holding only directories cannot be found: AAssetManager
	// lists no subdirectories.
	if _, err := fs.Stat(fsys, "shaders"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Stat(shaders) err = %v, want not exist", err)
	}
	if _, err := fsys.Open("missing.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Open(missing) err = %v", err)
	}
	if _, err := fsys.Open("/levels/one.lvl"); !errors.Is(err, fs.ErrInvalid) {
		t.Errorf("Open(absolute) err = %v", err)
	}
	if m.open != 0 {
		t.Errorf("%d assets left open", m.open)
	}
}

func TestAssetFileSeekAndClose(t *testing.T) {
	m := &fakeAssets{files: map[string]string{"a.bin": "0123456789"}}
	f, err := NewAssetFS(m).Open("a.bin")
	if err != nil {
		t.Fatal(err)
	}
	s := f.(io.ReadSeeker)
	if _, err := s.Seek(4, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 3)
	if _, err := io.ReadFull(s, buf); err != nil || string(buf) != "456" {
		t.Errorf("read after seek = %q, %v", buf, err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("second close = %v", err)
	}
	if _, err := f.Read(buf); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("read after close = %v", err)
	}
	if _, err := s.Seek(0, io.SeekStart); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("seek after close = %v", err)
	}
	dir, _ := NewAssetFS(m).Open(".")
	if _, err := dir.Read(buf); err == nil {
		t.Error("reading a directory succeeded")
	}
}
