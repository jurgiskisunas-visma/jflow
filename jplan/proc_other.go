//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// The child leads its own process group, so one signal to the negative pid reaches every descendant.
func killProcessTreeOnCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
