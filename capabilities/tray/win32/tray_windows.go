// Package win32 is the system tray icon on Windows: the resident core's way
// back to TealPrint (spec 3.1).
//
// A hidden window owns the icon and receives its clicks on a thread of its
// own. Clicking the icon opens TealPrint; the right-click menu has 打開
// TealPrint and 結束. Notifications show as the icon's balloon.
package win32

import (
	"errors"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassEx       = user32.NewProc("RegisterClassExW")
	procCreateWindowEx        = user32.NewProc("CreateWindowExW")
	procDefWindowProc         = user32.NewProc("DefWindowProcW")
	procGetMessage            = user32.NewProc("GetMessageW")
	procTranslateMessage      = user32.NewProc("TranslateMessage")
	procDispatchMessage       = user32.NewProc("DispatchMessageW")
	procPostMessage           = user32.NewProc("PostMessageW")
	procRegisterWindowMessage = user32.NewProc("RegisterWindowMessageW")
	procCreatePopupMenu       = user32.NewProc("CreatePopupMenu")
	procAppendMenu            = user32.NewProc("AppendMenuW")
	procTrackPopupMenu        = user32.NewProc("TrackPopupMenu")
	procDestroyMenu           = user32.NewProc("DestroyMenu")
	procGetCursorPos          = user32.NewProc("GetCursorPos")
	procSetForegroundWindow   = user32.NewProc("SetForegroundWindow")
	procLoadIcon              = user32.NewProc("LoadIconW")
	procShellNotifyIcon       = shell32.NewProc("Shell_NotifyIconW")
	procExtractIconEx         = shell32.NewProc("ExtractIconExW")
	procGetModuleHandle       = kernel32.NewProc("GetModuleHandleW")
)

const (
	wmNull     = 0x0000
	wmLButtonU = 0x0202
	wmRButtonU = 0x0205
	wmTray     = 0x8000 + 1 // WM_APP + 1: the icon's messages

	nimAdd     = 0
	nimModify  = 1
	nimDelete  = 2
	nifMessage = 0x1
	nifIcon    = 0x2
	nifTip     = 0x4
	nifInfo    = 0x10
	niifInfo   = 0x1

	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100
	idiApplication = 32512

	menuOpen = 1
	menuQuit = 2
)

type notifyIconData struct {
	Size            uint32
	Wnd             uintptr
	ID              uint32
	Flags           uint32
	CallbackMessage uint32
	Icon            uintptr
	Tip             [128]uint16
	State           uint32
	StateMask       uint32
	Info            [256]uint16
	Version         uint32
	InfoTitle       [64]uint16
	InfoFlags       uint32
	GUID            windows.GUID
	BalloonIcon     uintptr
}

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type msg struct {
	Wnd     uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	X, Y    int32
	Private uint32
}

// Tray is the tray icon. Its zero value works; IconFrom names an exe whose
// icon it shows (the desktop app), or the default application icon.
type Tray struct {
	IconFrom string

	mu      sync.Mutex
	wnd     uintptr
	icon    uintptr
	shown   bool
	tip     string
	onOpen  func()
	onQuit  func()
	started bool
	ready   chan error
}

// the window procedure is a process-wide callback; one tray per process.
var current *Tray

var errTray = errors.New("系統匣圖示無法建立")

// Show implements resident.Tray.
func (t *Tray) Show(tip string, onOpen, onQuit func()) error {
	if err := t.start(); err != nil {
		return err
	}
	t.mu.Lock()
	t.tip, t.onOpen, t.onQuit = tip, onOpen, onQuit
	if t.shown {
		t.mu.Unlock()
		return nil
	}
	t.mu.Unlock()
	if !t.add() {
		return errTray
	}
	t.mu.Lock()
	t.shown = true
	t.mu.Unlock()
	return nil
}

// Hide implements resident.Tray.
func (t *Tray) Hide() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.shown {
		return
	}
	t.shown = false
	d := t.data(0)
	procShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&d)))
}

// Notify implements resident.Tray.
func (t *Tray) Notify(title, text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.shown {
		return
	}
	d := t.data(nifInfo)
	copyUTF16(d.InfoTitle[:], title)
	copyUTF16(d.Info[:], text)
	d.InfoFlags = niifInfo
	procShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&d)))
}

func (t *Tray) add() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	d := t.data(nifMessage | nifIcon | nifTip)
	d.CallbackMessage = wmTray
	d.Icon = t.icon
	copyUTF16(d.Tip[:], t.tip)
	ok, _, _ := procShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&d)))
	return ok != 0
}

func (t *Tray) data(flags uint32) notifyIconData {
	d := notifyIconData{Wnd: t.wnd, ID: 1, Flags: flags}
	d.Size = uint32(unsafe.Sizeof(d))
	return d
}

// start creates the hidden window and its message loop once.
func (t *Tray) start() error {
	t.mu.Lock()
	if !t.started {
		t.started = true
		t.ready = make(chan error, 1)
		current = t
		go t.loop()
	}
	ready := t.ready
	t.mu.Unlock()
	err := <-ready
	ready <- err // later callers see it too
	return err
}

func (t *Tray) loop() {
	runtime.LockOSThread()
	instance, _, _ := procGetModuleHandle.Call(0)
	className, _ := windows.UTF16PtrFromString("TealPrintTray")
	wc := wndClassEx{WndProc: windows.NewCallback(wndProc), Instance: instance, ClassName: className}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, _ := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		t.ready <- errTray
		return
	}
	title, _ := windows.UTF16PtrFromString("TealPrint")
	wnd, _, _ := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)),
		0, 0, 0, 0, 0, 0, 0, instance, 0)
	if wnd == 0 {
		t.ready <- errTray
		return
	}
	t.mu.Lock()
	t.wnd = wnd
	t.icon = loadIcon(t.IconFrom)
	t.mu.Unlock()
	t.ready <- nil
	var m msg
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// taskbarCreated is broadcast when Explorer restarts: the icon is added again.
var taskbarCreated = func() uintptr {
	name, _ := windows.UTF16PtrFromString("TaskbarCreated")
	r, _, _ := procRegisterWindowMessage.Call(uintptr(unsafe.Pointer(name)))
	return r
}()

func wndProc(wnd, message, wParam, lParam uintptr) uintptr {
	t := current
	switch {
	case message == wmTray && t != nil:
		switch lParam & 0xffff {
		case wmLButtonU:
			t.call(menuOpen)
		case wmRButtonU:
			t.call(t.menu(wnd))
		}
		return 0
	case message == taskbarCreated && taskbarCreated != 0 && t != nil:
		t.mu.Lock()
		shown := t.shown
		t.mu.Unlock()
		if shown {
			t.add()
		}
		return 0
	}
	r, _, _ := procDefWindowProc.Call(wnd, message, wParam, lParam)
	return r
}

func (t *Tray) menu(wnd uintptr) int {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return 0
	}
	defer procDestroyMenu.Call(menu)
	open, _ := windows.UTF16PtrFromString("打開 TealPrint")
	quit, _ := windows.UTF16PtrFromString("結束")
	procAppendMenu.Call(menu, 0, menuOpen, uintptr(unsafe.Pointer(open)))
	procAppendMenu.Call(menu, 0, menuQuit, uintptr(unsafe.Pointer(quit)))
	var pt struct{ X, Y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// Without the foreground the menu would not close when clicking away.
	procSetForegroundWindow.Call(wnd)
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmReturnCmd|tpmRightButton, uintptr(pt.X), uintptr(pt.Y), 0, wnd, 0)
	procPostMessage.Call(wnd, wmNull, 0, 0)
	return int(cmd)
}

// call runs a menu choice off the window's thread.
func (t *Tray) call(cmd int) {
	t.mu.Lock()
	open, quit := t.onOpen, t.onQuit
	t.mu.Unlock()
	switch {
	case cmd == menuOpen && open != nil:
		go open()
	case cmd == menuQuit && quit != nil:
		go quit()
	}
}

func loadIcon(exe string) uintptr {
	if exe != "" {
		if p, err := windows.UTF16PtrFromString(exe); err == nil {
			var small uintptr
			if n, _, _ := procExtractIconEx.Call(uintptr(unsafe.Pointer(p)), 0, 0, uintptr(unsafe.Pointer(&small)), 1); n != 0 && small != 0 {
				return small
			}
		}
	}
	icon, _, _ := procLoadIcon.Call(0, idiApplication)
	return icon
}

func copyUTF16(dst []uint16, s string) {
	u, _ := windows.UTF16FromString(s)
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}
