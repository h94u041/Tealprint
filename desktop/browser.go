package main

import (
	"path/filepath"
	"strings"
)

// exeOf is the program of a command line as Windows keeps it for a file type
// ("C:\...\chrome.exe" --single-argument %1).
func exeOf(command string) string {
	command = strings.TrimSpace(command)
	if strings.HasPrefix(command, `"`) {
		if end := strings.Index(command[1:], `"`); end >= 0 {
			return command[1 : end+1]
		}
		return ""
	}
	if i := strings.Index(strings.ToLower(command), ".exe"); i >= 0 {
		return command[:i+4]
	}
	return ""
}

// newWindowArgs are how a browser is asked to open target in a new window;
// nil when it is not a browser we know how to ask.
func newWindowArgs(exe, target string) []string {
	switch strings.ToLower(filepath.Base(exe)) {
	case "chrome.exe", "msedge.exe", "brave.exe", "vivaldi.exe", "chromium.exe", "opera.exe", "launcher.exe":
		return []string{"--new-window", target}
	case "firefox.exe", "librewolf.exe", "waterfox.exe", "floorp.exe":
		return []string{"-new-window", target}
	}
	return nil
}
