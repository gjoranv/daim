//go:build !darwin && !linux

package setup

import (
	"fmt"
	"os"
)

func openConfigTemporary(parent *os.Root, name string) (*os.File, error) {
	return parent.Open(name)
}

func lockConfiguration(parent *os.Root) (*os.File, error) {
	return nil, fmt.Errorf("setup locking is unsupported on this platform")
}

func renameExclusiveIn(parent *os.File, from, to string) error {
	return fmt.Errorf("atomic setup moves are unsupported on this platform")
}

func fileID(info os.FileInfo) (uint64, uint64, error) {
	return 0, 0, fmt.Errorf("setup filesystem identities are unsupported on this platform")
}

func lockFile(filename string) (*os.File, error) {
	return nil, fmt.Errorf("setup locking is unsupported on this platform")
}

func renameExclusive(from, to string) error {
	return fmt.Errorf("atomic setup moves are unsupported on this platform")
}
