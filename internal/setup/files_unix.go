//go:build darwin || linux

package setup

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func openConfigTemporary(parent *os.Root, name string) (*os.File, error) {
	return parent.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}

func fileID(info os.FileInfo) (uint64, uint64, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, fmt.Errorf("filesystem identity unavailable for %s", info.Name())
	}
	return uint64(stat.Dev), uint64(stat.Ino), nil
}

func lockFile(filename string) (*os.File, error) {
	file, err := os.OpenFile(filename, os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	return lockOpenedFile(file, err)
}

func lockConfiguration(parent *os.Root) (*os.File, error) {
	file, err := parent.OpenFile(configurationLockName, os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	return lockOpenedFile(file, err)
}

func lockOpenedFile(file *os.File, err error) (*os.File, error) {
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		return nil, fmt.Errorf("another setup operation holds %s: %w", file.Name(), err)
	}
	return file, nil
}
