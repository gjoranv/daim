package release

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"time"
)

// WriteArchive writes the package prefix as a gzip-compressed tar archive with
// every entry under root, the single top-level directory that Homebrew enters
// after unpacking. Entries are sorted and carry fixed owners, modes, and
// timestamps, so the same package always produces the same archive bytes.
func WriteArchive(prefix, root, filename string) (err error) {
	out, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			os.Remove(filename)
		}
	}()
	compressed, err := gzip.NewWriterLevel(out, gzip.BestCompression)
	if err != nil {
		return err
	}
	archive := tar.NewWriter(compressed)
	err = filepath.WalkDir(prefix, func(filename string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(prefix, filename)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		header := &tar.Header{
			Name:    path.Join(root, filepath.ToSlash(rel)),
			ModTime: time.Unix(0, 0),
			Uname:   "root",
			Gname:   "root",
			Format:  tar.FormatPAX,
		}
		switch {
		case entry.IsDir():
			header.Typeflag = tar.TypeDir
			header.Name += "/"
			header.Mode = 0755
			return archive.WriteHeader(header)
		case info.Mode().IsRegular():
			header.Typeflag = tar.TypeReg
			header.Size = info.Size()
			header.Mode = 0644
			if info.Mode()&0100 != 0 {
				header.Mode = 0755
			}
		default:
			return fmt.Errorf("package entry %s is not a regular file or directory", filename)
		}
		if err := archive.WriteHeader(header); err != nil {
			return err
		}
		in, err := os.Open(filename)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.Copy(archive, in)
		return err
	})
	if err != nil {
		return err
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return compressed.Close()
}
