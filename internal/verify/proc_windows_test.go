//go:build windows

package verify

import (
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

// The line that keeps a console window open ends with the exit code of the
// command, and leaves ! and % in it alone. Here it runs without a window:
// with nothing to read, pause does not wait.
func TestConsoleLine(t *testing.T) {
	for line, want := range map[string]int{"cmd /c exit 4": 4, "echo hi! 100%": 0} {
		cmd := exec.Command("cmd")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow, CmdLine: consoleLine("跑 & 測試", line)}
		out, err := cmd.CombinedOutput()
		code := 0
		if e, ok := err.(*exec.ExitError); ok {
			code = e.ExitCode()
		}
		if code != want {
			t.Errorf("%s: exit %d, want %d (%q)", line, code, want, out)
		}
		if want == 0 && !strings.Contains(string(out), "hi! 100%") {
			t.Errorf("%s: output %q", line, out)
		}
	}
	if got := plain(` a&b "c" `); got != "TealPrint 驗證：ab c" {
		t.Fatalf("plain = %q", got)
	}
}
