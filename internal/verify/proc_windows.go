//go:build windows

package verify

import (
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

const (
	createNoWindow   = 0x08000000
	createNewConsole = 0x00000010
)

// consoles: an interactive command can have a console window of its own.
const consoles = true

// prepare runs the line as you would type it after cmd /C (no Go quoting),
// without flashing a console window.
func prepare(cmd *exec.Cmd, line string) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow, CmdLine: "cmd /C " + line}
}

// prepareConsole runs the line in a console window of its own, which stays
// open when it ends — showing the exit code until you press a key — and
// ends with the line's exit code.
func prepareConsole(cmd *exec.Cmd, title, line string) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewConsole, CmdLine: consoleLine(title, line)}
}

// consoleLine is the line with what keeps its window open. %^X% is left
// alone when the line is read and expanded by CALL when it runs, so it holds
// the exit code of the line, not the one from before it.
func consoleLine(title, line string) string {
	return `cmd /S /C "title ` + plain(title) + ` & ` + line +
		` & (call set TP_EXIT=%^ERRORLEVEL%) & echo. & call echo （結束代碼 %^TP_EXIT%，按任意鍵關閉這個視窗） & pause >nul & call exit %^TP_EXIT%"`
}

// plain is a window title without what cmd would read as more than text.
func plain(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune("&|<>^\"%!()\r\n", r) {
			return -1
		}
		return r
	}, s)
	if s = strings.TrimSpace(s); s == "" {
		return "TealPrint"
	}
	return "TealPrint 驗證：" + s
}

// killTree ends the process and everything it started (a dev server's node).
func killTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if kill.Run() != nil {
		cmd.Process.Kill()
	}
}
