//go:build !windows

package verify

import (
	"os/exec"
	"syscall"
)

// consoles: no console windows of their own here; an interactive command
// runs like any other.
const consoles = false

// prepare puts the run in its own process group, so it can be ended whole.
func prepare(cmd *exec.Cmd, _ string) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func prepareConsole(cmd *exec.Cmd, _, line string) { prepare(cmd, line) }

// killTree ends the process group (a dev server and what it started).
func killTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) != nil {
		cmd.Process.Kill()
	}
}
