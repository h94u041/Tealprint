//go:build windows

package verify

import (
	"unicode/utf16"
	"unsafe"
)

var (
	procGetOEMCP            = kernel32.NewProc("GetOEMCP")
	procMultiByteToWideChar = kernel32.NewProc("MultiByteToWideChar")
)

// consoleCP is the code page a program writes in when nobody told it otherwise.
var consoleCP = func() uintptr {
	cp, _, _ := procGetOEMCP.Call()
	return cp
}

// fromConsole reads bytes in the console's code page. The conversion reports failure by
// returning 0.
func fromConsole(b []byte) (string, bool) {
	if len(b) == 0 {
		return "", true
	}
	cp := consoleCP()
	from, size := uintptr(unsafe.Pointer(&b[0])), uintptr(len(b))
	n, _, _ := procMultiByteToWideChar.Call(cp, 0, from, size, 0, 0)
	if n == 0 {
		return "", false
	}
	wide := make([]uint16, n)
	n, _, _ = procMultiByteToWideChar.Call(cp, 0, from, size, uintptr(unsafe.Pointer(&wide[0])), n)
	if n == 0 {
		return "", false
	}
	return string(utf16.Decode(wide[:n])), true
}
