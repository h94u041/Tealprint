//go:build windows

package verify

import (
	"syscall"
	"unsafe"
)

var (
	user32                       = syscall.NewLazyDLL("user32.dll")
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procGetWindow                = user32.NewProc("GetWindow")
	procIsIconic                 = user32.NewProc("IsIconic")
	procShowWindow               = user32.NewProc("ShowWindow")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop         = user32.NewProc("BringWindowToTop")
	procFlashWindow              = user32.NewProc("FlashWindow")
	procCreateSnapshot           = kernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32First           = kernel32.NewProc("Process32FirstW")
	procProcess32Next            = kernel32.NewProc("Process32NextW")
)

const (
	snapProcess = 0x2
	swRestore   = 9
	gwOwner     = 4
)

type processEntry struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

// familyOf is a process and everything it started, however deep: a program is
// usually a few processes below the shell that started it.
func familyOf(pid int) map[uint32]bool {
	family := map[uint32]bool{uint32(pid): true}
	snap, _, _ := procCreateSnapshot.Call(snapProcess, 0)
	if snap == 0 || snap == ^uintptr(0) {
		return family
	}
	defer syscall.CloseHandle(syscall.Handle(snap))
	var parents [][2]uint32
	var e processEntry
	e.Size = uint32(unsafe.Sizeof(e))
	for ok, _, _ := procProcess32First.Call(snap, uintptr(unsafe.Pointer(&e))); ok != 0; ok, _, _ = procProcess32Next.Call(snap, uintptr(unsafe.Pointer(&e))) {
		parents = append(parents, [2]uint32{e.ProcessID, e.ParentProcessID})
	}
	for grew := true; grew; {
		grew = false
		for _, p := range parents {
			if family[p[1]] && !family[p[0]] {
				family[p[0]] = true
				grew = true
			}
		}
	}
	return family
}

// bringToFront shows the first window of a process and what it started. Windows
// may refuse to give a background program the foreground; then the window comes up
// behind and flashes in the taskbar. False when it has no window.
func bringToFront(pid int) bool {
	family := familyOf(pid)
	var found uintptr
	callback := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		var owner uint32
		procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&owner)))
		if !family[owner] {
			return 1
		}
		if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
			return 1
		}
		if owned, _, _ := procGetWindow.Call(hwnd, gwOwner); owned != 0 {
			return 1
		}
		found = hwnd
		return 0
	})
	procEnumWindows.Call(callback, 0)
	if found == 0 {
		return false
	}
	if minimized, _, _ := procIsIconic.Call(found); minimized != 0 {
		procShowWindow.Call(found, swRestore)
	}
	procBringWindowToTop.Call(found)
	if ok, _, _ := procSetForegroundWindow.Call(found); ok == 0 {
		procFlashWindow.Call(found, 1)
	}
	return true
}
