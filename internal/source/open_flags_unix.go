//go:build unix

package source

import "syscall"

// A replacement FIFO must not block the open before its type can be checked.
const nonblockOpenFlag = syscall.O_NONBLOCK
