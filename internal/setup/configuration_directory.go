package setup

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The nearest existing ancestor binds creation to the directory seen in preview,
// even when the configuration's parent directories do not exist yet.
type configurationDestination struct {
	Parent   string
	Ancestor string
	Identity os.FileInfo
}

func inspectConfigurationDestination(path string) (configurationDestination, error) {
	parent, err := resolvedConfigurationParent(path)
	if err != nil {
		return configurationDestination{}, err
	}
	for ancestor := parent; ; ancestor = filepath.Dir(ancestor) {
		info, err := os.Stat(ancestor)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return configurationDestination{}, err
		}
		if !info.IsDir() {
			return configurationDestination{}, fmt.Errorf("configuration parent %s is not a directory", ancestor)
		}
		return configurationDestination{Parent: parent, Ancestor: ancestor, Identity: info}, nil
	}
}

func (p *Plan) validateConfigurationDestination() error {
	if p.configuration.Create == nil {
		return nil
	}
	if err := p.checkConfigurationLocation(p.configuration.Path); err != nil {
		return err
	}
	want := p.configuration.Create.Destination
	parent, err := resolvedConfigurationParent(p.configuration.Path)
	if err != nil {
		return err
	}
	info, err := os.Stat(want.Ancestor)
	if err != nil {
		return err
	}
	if parent != want.Parent || !os.SameFile(info, want.Identity) {
		return fmt.Errorf("configuration destination changed since preview; run daim setup again")
	}
	return nil
}

// Every mkdir and open is relative to a pinned, verified directory. A path
// replacement cannot redirect configuration writes after validation.
// Appending "/." requires a directory so FIFO replacements cannot block opens.
func (d configurationDestination) open() (*os.Root, error) {
	root, err := os.OpenRoot(d.Ancestor + "/.")
	if err != nil {
		return nil, err
	}
	if err := verifyConfigurationDirectory(root, d.Identity); err != nil {
		root.Close()
		return nil, err
	}
	rel, err := filepath.Rel(d.Ancestor, d.Parent)
	if err != nil {
		root.Close()
		return nil, err
	}
	if rel == "." {
		return root, nil
	}
	for _, component := range strings.Split(rel, string(filepath.Separator)) {
		err := root.Mkdir(component, 0700)
		if err != nil && !errors.Is(err, os.ErrExist) {
			root.Close()
			return nil, err
		}
		parent, openErr := root.Open(".")
		if openErr != nil {
			root.Close()
			return nil, openErr
		}
		syncErr := parent.Sync()
		parent.Close()
		info, statErr := root.Lstat(component)
		child, openErr := root.OpenRoot(component + "/.")
		root.Close()
		if err := errors.Join(syncErr, statErr, openErr); err != nil {
			if child != nil {
				child.Close()
			}
			return nil, err
		}
		if err := verifyConfigurationDirectory(child, info); err != nil {
			child.Close()
			return nil, err
		}
		root = child
	}
	return root, nil
}

func verifyConfigurationDirectory(root *os.Root, want os.FileInfo) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil {
		return err
	}
	if !want.IsDir() || !os.SameFile(info, want) {
		return fmt.Errorf("configuration directory changed since preview; run daim setup again")
	}
	return nil
}

func createConfigurationTemporary(root *os.Root) (*os.File, error) {
	for range 10 {
		var random [8]byte
		if _, err := rand.Read(random[:]); err != nil {
			return nil, err
		}
		name := fmt.Sprintf(".daim-config-%d.tmp", binary.LittleEndian.Uint64(random[:]))
		file, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
		if !errors.Is(err, os.ErrExist) {
			return file, err
		}
	}
	return nil, fmt.Errorf("cannot create an unused configuration temporary file")
}
