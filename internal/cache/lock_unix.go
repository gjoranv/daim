//go:build darwin || linux

package cache

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

const syscallNoFollow = unix.O_NOFOLLOW

// nonblockOpenFlag keeps a file replaced by a FIFO from blocking an open
// before its type can be checked.
const nonblockOpenFlag = unix.O_NONBLOCK

func lockFile(file *os.File) error {
	err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return ErrBusy
	}
	return err
}
