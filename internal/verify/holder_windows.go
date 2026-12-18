//go:build windows

package verify

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func hidden(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd
}

// HolderOf is the program listening on the port (false: it cannot be told).
func HolderOf(port int) (Holder, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := hidden(ctx, "netstat", "-ano").Output()
	if err != nil {
		return Holder{}, false
	}
	pids := listeners(string(out), port)
	if len(pids) == 0 {
		return Holder{}, false
	}
	h := Holder{PID: pids[0]}
	if list, err := hidden(ctx, "tasklist", "/FI", "PID eq "+strconv.Itoa(h.PID), "/FO", "CSV", "/NH").Output(); err == nil {
		h.Name = taskName(string(list))
	}
	return h, true
}

// StopHolder ends the program and what it started.
func StopHolder(pid int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := hidden(ctx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("停不掉 PID %d：%s", pid, strings.TrimSpace(string(out)))
	}
	return nil
}
