//go:build windows

package main

import (
	"golang.org/x/sys/windows/registry"
)

// newWindow is your default browser and how to ask it for a new window with
// target, from what Windows keeps for web addresses; "" when unknown.
func newWindow(scheme, target string) (string, []string) {
	if scheme == "file" {
		scheme = "http" // a file opens in the same browser
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\Shell\Associations\UrlAssociations\`+scheme+`\UserChoice`, registry.QUERY_VALUE)
	if err != nil {
		return "", nil
	}
	prog, _, err := k.GetStringValue("ProgId")
	k.Close()
	if err != nil || prog == "" {
		return "", nil
	}
	k, err = registry.OpenKey(registry.CLASSES_ROOT, prog+`\shell\open\command`, registry.QUERY_VALUE)
	if err != nil {
		return "", nil
	}
	command, _, err := k.GetStringValue("")
	k.Close()
	if err != nil {
		return "", nil
	}
	exe := exeOf(command)
	args := newWindowArgs(exe, target)
	if args == nil {
		return "", nil
	}
	return exe, args
}
