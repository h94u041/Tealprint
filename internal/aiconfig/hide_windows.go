//go:build windows

package aiconfig

import (
	"context"
	"os/exec"
	"syscall"
)

// hidden runs a CLI without a console window flashing up.
func hidden(ctx context.Context, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	return cmd
}
