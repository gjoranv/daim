//go:build unix

package rootfs

import "syscall"

const nonblockOpenFlag = syscall.O_NONBLOCK
