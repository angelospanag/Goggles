package setup

import (
	"os/exec"
	"strconv"
)

func newProcessGroup(*exec.Cmd) {}

// killProcessGroup stops cmd and everything it started, by taskkill walking the tree.
func killProcessGroup(cmd *exec.Cmd) {
	// A kill that must not itself be cancelled.
	if exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run() != nil {
		_ = cmd.Process.Kill()
	}
}
