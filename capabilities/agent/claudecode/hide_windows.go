//go:build windows

package claudecode

import (
	"os/exec"
	"syscall"
)

// hide runs Claude Code with no window of its own.
func hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
