//go:build !windows

package verify

// fromConsole is only there on Windows: elsewhere programs write UTF-8.
func fromConsole([]byte) (string, bool) { return "", false }
