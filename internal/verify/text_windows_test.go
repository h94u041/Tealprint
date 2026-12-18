//go:build windows

package verify

import (
	"os/exec"
	"strings"
	"testing"
)

// big5 stands in for a Traditional Chinese Windows, whatever this machine is set to.
func big5(t *testing.T) {
	was := consoleCP
	consoleCP = func() uintptr { return 950 }
	t.Cleanup(func() { consoleCP = was })
}

func TestAConsoleCodePageIsRead(t *testing.T) {
	big5(t)
	wrote := []byte{0xBF, 0xF9, 0xBB, 0x7E, '\r', '\n'} // 錯誤 in Big5
	if got := readable(wrote, false); got != "錯誤\r\n" {
		t.Fatalf("got %q", got)
	}
}

// One run can hold both: a script in UTF-8 and what the shell itself says.
func TestEachLineIsLookedAtByItself(t *testing.T) {
	big5(t)
	wrote := append([]byte("合計 1220\n"), 0xBF, 0xF9, 0xBB, 0x7E, '\n')
	wrote = append(wrote, []byte("結束\n")...)
	if got := readable(wrote, false); got != "合計 1220\n錯誤\n結束\n" {
		t.Fatalf("got %q", got)
	}
}

// A Big5 line that happens to end like the beginning of a UTF-8 character is whole.
func TestALastLineInACodePageIsNotCut(t *testing.T) {
	big5(t)
	wrote := []byte{0xA4, 0xA4, 0xA4, 0xE5} // 中文, and 0xE5 could begin a UTF-8 character
	if got := readable(wrote, false); got != "中文" {
		t.Fatalf("got %q", got)
	}
}

func TestWhatTheShellSaysIsReadable(t *testing.T) {
	if _, err := exec.LookPath("powershell"); err != nil {
		t.Skip("no powershell")
	}
	raw, _ := exec.Command("powershell", "-NoProfile", "-Command", "[Console]::OutputEncoding=[Text.Encoding]::GetEncoding(950); Write-Output '錯誤'").Output()
	big5(t)
	if got := readable(raw, false); !strings.Contains(got, "錯誤") {
		t.Fatalf("got %q from % x", got, raw)
	}
}
