//go:build !windows

package main

// newWindow: elsewhere the browser is opened the usual way.
func newWindow(string, string) (string, []string) { return "", nil }
