//go:build !windows

package claudecode

import "os/exec"

func hide(*exec.Cmd) {}
