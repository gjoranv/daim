// Package rootfs provides directory and regular-file reads that reject special
// files without waiting for a FIFO writer. The caller retains ownership of roots.
package rootfs

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// OpenRegular checks the opened object's type before a caller reads any bytes.
// A nonblocking open lets the type check reject a replacement FIFO immediately.
// Pass root.OpenFile for confined reads or os.OpenFile for an absolute path.
func OpenRegular(open func(string, int, os.FileMode) (*os.File, error), name string) (*os.File, error) {
	file, err := open(name, os.O_RDONLY|nonblockOpenFlag, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("file %s is not a regular file", name)
	}
	return file, nil
}

// ReadFile retains root confinement and reads only a verified regular file.
func ReadFile(root *os.Root, name string) ([]byte, error) {
	file, err := OpenRegular(root.OpenFile, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

// OpenRoot requires a directory before opening the final component.
func OpenRoot(name string) (*os.Root, error) {
	return os.OpenRoot(name + string(filepath.Separator) + ".")
}

// New supplies directory-only ReadDir calls to fs.WalkDir. Other operations
// retain the root's existing confinement and pathname validation.
func New(root *os.Root) fs.FS {
	return directoryFS{FS: root.FS(), root: root}
}

type directoryFS struct {
	fs.FS
	root *os.Root
}

func (f directoryFS) Stat(name string) (fs.FileInfo, error) {
	return fs.Stat(f.FS, name)
}

func (f directoryFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	// Root opens intermediate components with O_DIRECTORY. Making the child
	// intermediate rejects a FIFO before an open can wait for a writer.
	dir, err := f.root.OpenRoot(filepath.FromSlash(name) + string(filepath.Separator) + ".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return fs.ReadDir(dir.FS(), ".")
}
