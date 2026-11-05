// Package resident decides when the core ends, and keeps it in the system
// tray when the user wants it to stay (spec 3.1).
//
// The core ends with the desktop app, but not in the middle of a
// construction: it waits for it to finish. In resident mode (a setting) it
// stays after the desktop app is closed, with a tray icon to open TealPrint
// again or to end it, and tells the user when a construction finished or
// failed.
//
// A desktop app that starts while the core is running asks the core to open
// a window for it (OpenDesktop): the core starts the desktop app itself and
// hands it the user token through its environment, so the token is never
// written anywhere.
package resident

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// Settings are the core's own settings, kept in the TealPrint folder.
type Settings struct {
	// Resident keeps the core running after the desktop app is closed.
	Resident bool `json:"resident"`
}

const settingsFile = "core-settings.json"

// LoadSettings reads the settings (defaults when there are none).
func LoadSettings(home string) Settings {
	var s Settings
	if raw, err := os.ReadFile(filepath.Join(home, settingsFile)); err == nil {
		json.Unmarshal(raw, &s)
	}
	return s
}

// SaveSettings writes the settings.
func SaveSettings(home string, s Settings) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(home, settingsFile+".tmp")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(home, settingsFile))
}

// Tray is the system tray icon.
type Tray interface {
	// Show puts the icon in the tray (again a no-op when it is there).
	Show(tip string, onOpen, onQuit func()) error
	// Hide takes it away.
	Hide()
	// Notify shows a notification from the icon.
	Notify(title, text string)
}

// Keeper watches the desktop apps and says when the core may end.
type Keeper struct {
	Home string
	// Busy reports a construction in progress.
	Busy func() bool
	// Desktop is the desktop app to start for OpenDesktop.
	Desktop string
	// Token is the user token handed to the desktop apps the core starts.
	Token string
	// Tray is nil where there is none.
	Tray Tray
	// Start starts a process (exec by default; replaced in tests).
	Start func(path string, env []string) (pid int, wait func(), err error)

	mu       sync.Mutex
	watching bool // started with a desktop app: ends when they are all gone
	alive    map[int]bool
	quitting bool
	trayOn   bool
}

// Watch makes the core follow a desktop app: while one is open the core
// stays; when the last one is gone the core ends (see Run).
func (k *Keeper) Watch(pid int, wait func()) { k.watch(pid, wait, true) }

func (k *Keeper) watch(pid int, wait func(), follow bool) {
	k.mu.Lock()
	if k.alive == nil {
		k.alive = map[int]bool{}
	}
	k.watching = k.watching || follow
	k.alive[pid] = true
	k.mu.Unlock()
	go func() {
		wait()
		k.mu.Lock()
		delete(k.alive, pid)
		k.mu.Unlock()
	}()
}

// WatchPID watches a process the core did not start.
func (k *Keeper) WatchPID(pid int) { k.watch(pid, waitPID(pid), true) }

// Attach keeps the core while a desktop app that connected to it is open,
// without making a core started by hand end with it.
func (k *Keeper) Attach(pid int) { k.watch(pid, waitPID(pid), false) }

func waitPID(pid int) func() {
	return func() {
		if p, err := os.FindProcess(pid); err == nil {
			p.Wait()
		}
	}
}

// ErrNoDesktop: the core does not know where the desktop app is.
var ErrNoDesktop = errors.New("找不到桌面程式")

// OpenDesktop opens a desktop app window: nothing when one is open already.
func (k *Keeper) OpenDesktop() (opened bool, err error) {
	k.mu.Lock()
	open := len(k.alive) > 0
	k.mu.Unlock()
	if open {
		return false, nil
	}
	if k.Desktop == "" {
		return false, ErrNoDesktop
	}
	start := k.Start
	if start == nil {
		start = startProcess
	}
	pid, wait, err := start(k.Desktop, append(os.Environ(), "TEALPRINT_USER_TOKEN="+k.Token))
	if err != nil {
		return false, err
	}
	k.Watch(pid, wait)
	return true, nil
}

func startProcess(path string, env []string) (int, func(), error) {
	cmd := exec.Command(path)
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		return 0, nil, err
	}
	return cmd.Process.Pid, func() { cmd.Wait() }, nil
}

// Quit ends the core once no construction is running.
func (k *Keeper) Quit() {
	k.mu.Lock()
	k.quitting = true
	k.mu.Unlock()
	if k.busy() && k.Tray != nil {
		k.Tray.Notify("TealPrint", "施工完成後就會結束")
	}
}

// Notify tells the user something when no desktop app is open to show it.
func (k *Keeper) Notify(title, text string) {
	k.mu.Lock()
	show := k.trayOn && len(k.alive) == 0
	k.mu.Unlock()
	if show {
		k.Tray.Notify(title, text)
	}
}

func (k *Keeper) busy() bool { return k.Busy != nil && k.Busy() }

// Step looks at the situation once and says whether the core should end now.
func (k *Keeper) Step() (end bool) {
	k.mu.Lock()
	open, watching, quitting := len(k.alive) > 0, k.watching, k.quitting
	k.mu.Unlock()
	resident := LoadSettings(k.Home).Resident && !quitting
	switch {
	case open:
		k.tray(false)
		return false
	case resident:
		k.tray(true)
		return false
	case !watching && !quitting:
		return false // started by hand: runs until stopped
	case k.busy():
		return false // the construction finishes first
	}
	k.tray(false)
	return true
}

func (k *Keeper) tray(on bool) {
	if k.Tray == nil {
		return
	}
	k.mu.Lock()
	changed := k.trayOn != on
	k.trayOn = on
	k.mu.Unlock()
	if !changed {
		return
	}
	if !on {
		k.Tray.Hide()
		return
	}
	if err := k.Tray.Show("TealPrint（常駐中）", func() { k.OpenDesktop() }, k.Quit); err != nil {
		k.mu.Lock()
		k.trayOn = false
		k.mu.Unlock()
	}
}

// Run checks every interval and returns when the core should end.
func (k *Keeper) Run(stop <-chan struct{}, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if k.Step() {
			return
		}
		select {
		case <-stop:
			k.tray(false)
			return
		case <-t.C:
		}
	}
}
