//go:build !windows

package versions

import "os/exec"

func hide(*exec.Cmd) {}
