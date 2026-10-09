// Package versions keeps TealPrint's builds of itself (spec 14): the stable
// app builds its next version from its own source into a separate folder,
// switches to it only when the user asks, and falls back to the installed app
// when a new version does not start.
package versions

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Status of a version.
const (
	Building = "building"
	Ready    = "ready"
	Failed   = "failed"
)

// Version is one build of TealPrint.
type Version struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	Commit    string    `json:"commit,omitempty"`
	Dirty     bool      `json:"dirty,omitempty"` // built with changes that were not committed
	Status    string    `json:"status"`
	Step      string    `json:"step,omitempty"`
	Error     string    `json:"error,omitempty"`
	Log       string    `json:"log,omitempty"` // the end of the failing step's output
}

// State is home/versions/versions.json.
type State struct {
	// Repo is TealPrint's own source folder (set by the core).
	Repo string `json:"repo,omitempty"`
	// Installed is the desktop app the user installed (not one of the versions).
	Installed string `json:"installed,omitempty"`
	// Current is the version to run; "" is the installed app.
	Current string `json:"current,omitempty"`
	// Launching is a version that was started but has not reported healthy.
	Launching string    `json:"launching,omitempty"`
	Versions  []Version `json:"versions"`
}

// Find returns a version by id.
func (s *State) Find(id string) *Version {
	for i := range s.Versions {
		if s.Versions[i].ID == id {
			return &s.Versions[i]
		}
	}
	return nil
}

// Desktop and Core are the executables in a version folder.
const (
	Desktop = "tealprint-desktop.exe"
	Core    = "tealprint-core.exe"
)

// DefaultHome is TealPrint's data folder (%APPDATA%\TealPrint on Windows).
func DefaultHome() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	return filepath.Join(base, "TealPrint")
}

// Dir is the folder of one version.
func Dir(home, id string) string { return filepath.Join(home, "versions", id) }

var mu sync.Mutex // serializes read-modify-write within one process

func file(home string) string { return filepath.Join(home, "versions", "versions.json") }

func load(home string) (State, error) {
	var s State
	data, err := os.ReadFile(file(home))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, fmt.Errorf("versions: %w", err)
	}
	return s, nil
}

func save(home string, s State) error {
	if err := os.MkdirAll(filepath.Dir(file(home)), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := file(home) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file(home))
}

// Load reads the state.
func Load(home string) (State, error) {
	mu.Lock()
	defer mu.Unlock()
	return load(home)
}

// Update changes the state in one step.
func Update(home string, change func(*State) error) (State, error) {
	mu.Lock()
	defer mu.Unlock()
	s, err := load(home)
	if err != nil {
		return s, err
	}
	if err := change(&s); err != nil {
		return s, err
	}
	return s, save(home, s)
}

func inside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Launch decides which desktop app should run, called when one starts as
// exe. It returns the executable to hand over to, or "" to keep running.
// A version that was started before and never reported healthy is dropped:
// the installed app runs again.
func Launch(home, exe string) (string, error) {
	var target string
	_, err := Update(home, func(s *State) error {
		if !inside(filepath.Join(home, "versions"), exe) {
			s.Installed = exe
		}
		// Handed over before, and now something else starts: that version never came up.
		if s.Launching != "" && s.Launching == s.Current && !inside(Dir(home, s.Launching), exe) {
			if v := s.Find(s.Current); v != nil {
				v.Status, v.Error = Failed, "啟動後沒有回報正常，已回到安裝版"
			}
			s.Current, s.Launching = "", ""
		}
		if s.Current == "" {
			if inside(filepath.Join(home, "versions"), exe) && s.Installed != "" {
				target = s.Installed // a version runs, but the user chose the installed app
			}
			return nil
		}
		want := filepath.Join(Dir(home, s.Current), Desktop)
		if _, err := os.Stat(want); err != nil {
			s.Current = ""
			return nil
		}
		if strings.EqualFold(filepath.Clean(want), filepath.Clean(exe)) {
			return nil
		}
		s.Launching = s.Current
		target = want
		return nil
	})
	return target, err
}

// Healthy is reported by a desktop app once its core is up.
func Healthy(home, exe string) error {
	_, err := Update(home, func(s *State) error {
		if s.Launching != "" && inside(Dir(home, s.Launching), exe) {
			s.Launching = ""
		}
		return nil
	})
	return err
}

// Target is the desktop app to start for the current choice.
func Target(home, running string) string {
	s, _ := Load(home)
	if s.Current != "" {
		if p := filepath.Join(Dir(home, s.Current), Desktop); fileExists(p) {
			return p
		}
	}
	if s.Installed != "" && fileExists(s.Installed) {
		return s.Installed
	}
	return running
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// Use makes a ready version current; "" chooses the installed app.
func Use(home, id string) (State, error) {
	return Update(home, func(s *State) error {
		if id != "" {
			v := s.Find(id)
			if v == nil || v.Status != Ready {
				return fmt.Errorf("版本 %s 還不能用", id)
			}
		}
		s.Current, s.Launching = id, ""
		return nil
	})
}
