//go:build !windows

package verify

// bringToFront is only there on Windows so far.
func bringToFront(int) bool { return false }
