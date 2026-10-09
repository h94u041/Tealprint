//go:build !windows

package agent

import "os/exec"

func hide(*exec.Cmd) {}
