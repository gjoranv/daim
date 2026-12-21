//go:build !darwin && !linux

package procgroup

import "os/exec"

// detach leaves the command unchanged on platforms without process groups.
func detach(cmd *exec.Cmd) {}

func killGroup(cmd *exec.Cmd) {}
