//go:build !windows

package setup

import (
	"os/exec"
	"syscall"
)

// newProcessGroup puts cmd in its own process group, so stopping it reaches what it started.
func newProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killProcessGroup(cmd *exec.Cmd) {
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
