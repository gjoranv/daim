//go:build darwin || linux

// Package procgroup runs external tools so that they cannot prompt and so that
// stopping them also stops every process they started.
package procgroup

import (
	"os/exec"
	"syscall"
)

// detach starts the command in a new session without a controlling terminal,
// so neither the tool nor anything it starts, such as an SSH command, can
// prompt. Cancelling the command's context kills the whole process group, so
// no child outlives a timeout or an interrupted sync.
// killGroup kills every process remaining in the command's group after the
// command itself has exited.
func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
