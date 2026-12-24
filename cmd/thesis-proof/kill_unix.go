//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// killWholeGroup makes cancellation stop the command and everything it started.
func killWholeGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
