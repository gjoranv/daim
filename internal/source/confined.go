package source

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/gjoranv/daim/internal/entry"
)

func (s *filesSource) scanConfinedRoot(r root) ([]entry.Entry, error) {
	return s.scanConfinedRootWith(r, nil)
}

func (s *filesSource) scanConfinedRootWith(r root, reject func(*RejectedFile) error) ([]entry.Entry, error) {
	boundary, err := s.openScopeRoot(r)
	if err != nil {
		return nil, s.unavailable(r.dir, "error", "cannot open source scope", err)
	}
	defer boundary.Close()
	info, err := boundary.Stat(".")
	if err != nil || !os.SameFile(r.info, info) {
		return nil, s.unavailable(r.dir, "error", "source scope changed while opening it", err)
	}
	scope := ScopeFor(s.cfg)
	var entries []entry.Entry
	err = walkScopeDirectory(boundary, ".", scope, func(parent *os.Root, rel string, d fs.DirEntry) error {
		if !scope.EntryAllowed(rel) {
			return nil
		}
		location := filepath.Join(r.walkDir, filepath.FromSlash(rel))
		rejected := func(problem string, err error) error {
			if reject == nil {
				return s.unavailable(location, "error", problem, err)
			}
			return reject(&RejectedFile{Source: s.cfg.Name, ID: s.idFor(rel, r.project), Location: location, Problem: problem, Err: err})
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return rejected("symlinked Markdown entries are unsupported", nil)
		}
		if !d.Type().IsRegular() {
			return rejected("documentation entry is not a regular file", nil)
		}
		file, err := openRegularFile(parent, d)
		if err != nil {
			return rejected("cannot open scoped file", err)
		}
		data, readErr := io.ReadAll(file)
		fileInfo, statErr := file.Stat()
		closeErr := file.Close()
		for _, err := range []error{readErr, statErr, closeErr} {
			if err != nil {
				return rejected("cannot read scoped file", err)
			}
		}
		entries = append(entries, s.fileEntry(data, fileInfo, location, rel, r.project))
		return nil
	})
	if err != nil {
		var unavailable *AvailabilityError
		if errors.As(err, &unavailable) {
			return nil, err
		}
		return nil, s.unavailable(r.dir, "error", "cannot walk source scope", err)
	}
	return entries, nil
}

// walkScopeDirectory pins each verified directory until its children have been
// read. Replacing an ancestor path cannot redirect subsequent file opens.
func walkScopeDirectory(dir *os.Root, rel string, scope FileScope, visit func(*os.Root, string, fs.DirEntry) error) error {
	children, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return err
	}
	for _, d := range children {
		childRel := filepath.Join(rel, d.Name())
		if !d.IsDir() {
			if err := visit(dir, filepath.ToSlash(childRel), d); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(d.Name(), ".") || scope.excludesTree(filepath.ToSlash(childRel)) {
			continue
		}
		child, err := openVerifiedChild(dir, d.Name())
		if err != nil {
			return err
		}
		err = walkScopeDirectory(child, childRel, scope, visit)
		child.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// openRegularFile checks the opened object against the walk entry before any
// bytes are read. Its parent is a pinned directory inside the verified scope.
func openRegularFile(parent *os.Root, d fs.DirEntry) (*os.File, error) {
	before, err := d.Info()
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("walk entry %s is not a regular file", d.Name())
	}
	file, err := parent.OpenFile(d.Name(), os.O_RDONLY|nonblockOpenFlag, 0)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		file.Close()
		return nil, fmt.Errorf("file %s changed while opening it", d.Name())
	}
	return file, nil
}

func (s *filesSource) openScopeRoot(r root) (*os.Root, error) {
	if s.snapshot != nil {
		return s.snapshot.Root.OpenRoot(".")
	}
	if s.cfg.CheckoutRoot == "" || s.cfg.Role != "docs" {
		return os.OpenRoot(r.walkDir)
	}
	checkout, err := filepath.EvalSymlinks(s.cfg.CheckoutRoot)
	if err != nil {
		return nil, err
	}
	binding, err := os.OpenRoot(checkout)
	if err != nil {
		return nil, err
	}
	defer binding.Close()
	// Anchor at the explicit binding and open the declared subpath without
	// following a redirect introduced after the initial availability check.
	return openVerifiedDirectory(binding, s.cfg.Subpath)
}

func openVerifiedDirectory(boundary *os.Root, rel string) (*os.Root, error) {
	parent, err := boundary.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	if rel == "." || rel == "" {
		return parent, nil
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		next, err := openVerifiedChild(parent, part)
		parent.Close()
		if err != nil {
			return nil, err
		}
		parent = next
	}
	return parent, nil
}

// openDirectory opens a child directory without blocking. Root opens the last
// component of a path like any file, so a FIFO swapped in after the caller's
// check would block until a writer appears; as an intermediate component
// followed by "." it is opened with O_DIRECTORY and a FIFO fails at once.
func openDirectory(parent *os.Root, name string) (*os.Root, error) {
	return parent.OpenRoot(name + "/.")
}

func openVerifiedChild(parent *os.Root, part string) (*os.Root, error) {
	before, err := parent.Lstat(part)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() {
		return nil, fmt.Errorf("resolved directory %s changed or became a symlink", part)
	}
	next, err := openDirectory(parent, part)
	if err != nil {
		return nil, err
	}
	after, err := next.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		next.Close()
		return nil, fmt.Errorf("resolved directory %s changed while opening it", part)
	}
	return next, nil
}
