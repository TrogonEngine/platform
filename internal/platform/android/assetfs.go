package android

import (
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"time"
)

// AssetManager is the part of AAssetManager the asset file system uses. The
// backend implements it with NDK calls; tests use a map.
type AssetManager interface {
	// OpenAsset opens a file of the APK's assets/ directory
	// (AAssetManager_open), false when there is none.
	OpenAsset(name string) (Asset, bool)
	// ListDir returns the names of the files directly in an assets
	// directory, "" being assets/ itself (AAssetManager_openDir and
	// AAssetDir_getNextFileName). Android lists files only, never
	// subdirectories.
	ListDir(dir string) []string
}

// Asset is an open AAsset.
type Asset interface {
	io.ReadSeeker
	Length() int64
	Close() error
}

// AssetFS is an fs.FS over the APK's assets/ directory. Paths are
// slash-separated and relative to assets/, as fs.ValidPath requires.
//
// AAssetManager does not list subdirectories, so a directory is found only
// when it holds at least one file directly, and ReadDir returns files only.
type AssetFS struct {
	m AssetManager
}

// NewAssetFS returns the file system of an asset manager.
func NewAssetFS(m AssetManager) *AssetFS { return &AssetFS{m: m} }

var _ fs.FS = (*AssetFS)(nil)

// Open opens a file, or a directory that holds files.
func (f *AssetFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if name != "." {
		if a, ok := f.m.OpenAsset(name); ok {
			return &assetFile{a: a, info: assetInfo{name: path.Base(name), size: a.Length()}}, nil
		}
	}
	dir := name
	if dir == "." {
		dir = ""
	}
	names := f.m.ListDir(dir)
	if len(names) == 0 && name != "." {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	slices.Sort(names)
	return &assetDir{fsys: f, dir: dir, names: names, info: assetInfo{name: path.Base(name), dir: true}}, nil
}

// assetInfo is the fs.FileInfo of an asset or an asset directory.
type assetInfo struct {
	name string
	size int64
	dir  bool
}

func (i assetInfo) Name() string { return i.name }
func (i assetInfo) Size() int64  { return i.size }
func (i assetInfo) Mode() fs.FileMode {
	if i.dir {
		return fs.ModeDir | 0o555
	}
	return 0o444
}
func (i assetInfo) ModTime() time.Time         { return time.Time{} }
func (i assetInfo) IsDir() bool                { return i.dir }
func (i assetInfo) Sys() any                   { return nil }
func (i assetInfo) Info() (fs.FileInfo, error) { return i, nil }
func (i assetInfo) Type() fs.FileMode          { return i.Mode().Type() }

// assetFile is an open asset.
type assetFile struct {
	a      Asset
	info   assetInfo
	closed bool
}

func (f *assetFile) Stat() (fs.FileInfo, error) { return f.info, nil }

func (f *assetFile) Read(p []byte) (int, error) {
	if f.closed {
		return 0, fs.ErrClosed
	}
	return f.a.Read(p)
}

func (f *assetFile) Seek(offset int64, whence int) (int64, error) {
	if f.closed {
		return 0, fs.ErrClosed
	}
	return f.a.Seek(offset, whence)
}

func (f *assetFile) Close() error {
	if f.closed {
		return fs.ErrClosed
	}
	f.closed = true
	return f.a.Close()
}

// assetDir is an open asset directory.
type assetDir struct {
	fsys  *AssetFS
	dir   string
	names []string
	next  int
	info  assetInfo
}

func (d *assetDir) Stat() (fs.FileInfo, error) { return d.info, nil }

func (d *assetDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.dir, Err: errors.New("is a directory")}
}

func (d *assetDir) Close() error { return nil }

// ReadDir returns the directory's files, as fs.ReadDirFile describes.
func (d *assetDir) ReadDir(n int) ([]fs.DirEntry, error) {
	rest := d.names[d.next:]
	if n > 0 && len(rest) == 0 {
		return nil, io.EOF
	}
	if n > 0 && n < len(rest) {
		rest = rest[:n]
	}
	out := make([]fs.DirEntry, 0, len(rest))
	for _, name := range rest {
		info := assetInfo{name: name}
		if a, ok := d.fsys.m.OpenAsset(path.Join(d.dir, name)); ok {
			info.size = a.Length()
			_ = a.Close()
		}
		out = append(out, info)
	}
	d.next += len(rest)
	return out, nil
}
