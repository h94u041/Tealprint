//go:build !windows

package aiconfig

import (
	"context"
	"os/exec"
)

// hidden runs a CLI (no console windows to hide here).
func hidden(ctx context.Context, bin string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, bin, args...)
}
