//go:build windows

package main

import (
	"os/exec"
	"strconv"
)

// Killing only the child leaves its descendants running and holding the output pipe.
func killProcessTreeOnCancel(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
		return cmd.Process.Kill()
	}
}
