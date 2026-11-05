package main

import (
	"slices"
	"testing"
)

func TestNewWindow(t *testing.T) {
	for command, want := range map[string]string{
		`"C:\Program Files\Google\Chrome\Application\chrome.exe" --single-argument %1`: `C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Apps\firefox.exe -osint -url "%1"`:                                         `C:\Apps\firefox.exe`,
		`"unclosed`:                                                                    "",
		`rundll32 url.dll,FileProtocolHandler %1`:                                      "",
	} {
		if got := exeOf(command); got != want {
			t.Errorf("exeOf(%s) = %q, want %q", command, got, want)
		}
	}
	if got := newWindowArgs(`C:\x\msedge.exe`, "http://localhost:5173/"); !slices.Equal(got, []string{"--new-window", "http://localhost:5173/"}) {
		t.Errorf("edge: %v", got)
	}
	if got := newWindowArgs(`C:\x\Firefox.EXE`, "http://a/"); !slices.Equal(got, []string{"-new-window", "http://a/"}) {
		t.Errorf("firefox: %v", got)
	}
	if got := newWindowArgs(`C:\x\unknown.exe`, "http://a/"); got != nil {
		t.Errorf("unknown browser: %v", got)
	}
}
