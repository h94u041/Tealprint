//go:build !windows

package verify

// ListeningOf is only there on Windows so far.
func ListeningOf(int) ([]int, bool) { return nil, false }

// familyOf is only the process itself here so far.
func familyOf(pid int) map[uint32]bool { return map[uint32]bool{uint32(pid): true} }
