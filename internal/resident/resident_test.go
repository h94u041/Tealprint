package resident

import (
	"sync"
	"testing"
)

type fakeTray struct {
	mu      sync.Mutex
	shown   bool
	open    func()
	quit    func()
	notices []string
}

func (f *fakeTray) Show(_ string, onOpen, onQuit func()) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shown, f.open, f.quit = true, onOpen, onQuit
	return nil
}
func (f *fakeTray) Hide() { f.mu.Lock(); f.shown = false; f.mu.Unlock() }
func (f *fakeTray) Notify(title, text string) {
	f.mu.Lock()
	f.notices = append(f.notices, text)
	f.mu.Unlock()
}

// A desktop app process the test ends by closing done.
type proc struct{ done chan struct{} }

func (p proc) wait() { <-p.done }

func gone(k *Keeper, p proc) {
	close(p.done)
	for {
		k.mu.Lock()
		n := len(k.alive)
		k.mu.Unlock()
		if n == 0 {
			return
		}
	}
}

func TestEndsWithTheDesktopButNotDuringAConstruction(t *testing.T) {
	busy := true
	k := &Keeper{Home: t.TempDir(), Busy: func() bool { return busy }}
	if k.Step() {
		t.Fatal("a core started by hand ended")
	}
	p := proc{make(chan struct{})}
	k.Watch(1, p.wait)
	if k.Step() {
		t.Fatal("ended while the desktop app is open")
	}
	gone(k, p)
	if k.Step() {
		t.Fatal("ended in the middle of a construction")
	}
	busy = false
	if !k.Step() {
		t.Fatal("did not end after the construction")
	}
}

func TestAnAttachedDesktopDoesNotEndACoreStartedByHand(t *testing.T) {
	k := &Keeper{Home: t.TempDir()}
	p := proc{make(chan struct{})}
	k.watch(7, p.wait, false)
	gone(k, p)
	if k.Step() {
		t.Fatal("a core started by hand ended with an attached desktop app")
	}
}

func TestResidentStaysInTheTray(t *testing.T) {
	home := t.TempDir()
	SaveSettings(home, Settings{Resident: true})
	tray := &fakeTray{}
	started := 0
	var next proc
	k := &Keeper{Home: home, Tray: tray, Desktop: "tealprint-desktop.exe", Token: "tok", Busy: func() bool { return false },
		Start: func(path string, env []string) (int, func(), error) {
			started++
			next = proc{make(chan struct{})}
			return 100 + started, next.wait, nil
		}}
	p := proc{make(chan struct{})}
	k.Watch(1, p.wait)
	k.Step()
	if tray.shown {
		t.Fatal("tray shown while the desktop app is open")
	}
	k.Notify("TealPrint", "施工完成")
	if len(tray.notices) != 0 {
		t.Fatal("notified while the desktop app is open")
	}
	gone(k, p)
	if k.Step() || !tray.shown {
		t.Fatalf("resident: ended or no tray (shown %v)", tray.shown)
	}
	k.Notify("TealPrint", "施工完成，等你確認")
	if len(tray.notices) != 1 {
		t.Fatalf("notices = %v", tray.notices)
	}

	// 打開 TealPrint starts the desktop app once.
	tray.open()
	if opened, _ := k.OpenDesktop(); opened || started != 1 {
		t.Fatalf("started %d desktop apps", started)
	}
	k.Step()
	if tray.shown {
		t.Fatal("tray stayed with the desktop app open")
	}

	// 結束 ends it when the window is gone, even in resident mode.
	gone(k, next)
	k.Step()
	tray.quit()
	if !k.Step() || tray.shown {
		t.Fatal("did not end after 結束")
	}
}
