//go:build !darwin && !linux

package cache

import (
	"fmt"
	"os"
)

const syscallNoFollow = 0

const nonblockOpenFlag = 0

func lockFile(file *os.File) error {
	return fmt.Errorf("cache locking is unsupported on this platform")
}
