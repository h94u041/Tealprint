// Package project manages the projects one core serves (spec 3.5). The project
// list is application settings, not engineering state, so it is a JSON file;
// each project's engineering state lives in its own event log.
package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"tealprint/internal/capability"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/ids"
	"tealprint/internal/mcpsrc"
	"tealprint/internal/projection"
	"tealprint/internal/store"
	"tealprint/internal/types"
)

// Info describes one project.
type Info struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Root      string    `json:"root"`    // source folder
	DataDir   string    `json:"dataDir"` // events and objects
	SelfHost  bool      `json:"selfHost,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// Hidden projects were removed from the list; their data is kept, and
	// adding the same folder again brings them back.
	Hidden bool `json:"hidden,omitempty"`
	// TestCommand overrides the detected test command ("" = detect).
	TestCommand string `json:"testCommand,omitempty"`
	NoTests     bool   `json:"noTests,omitempty"`
	// Ignore are extra folder names the scan never enters.
	Ignore []string `json:"ignore,omitempty"`
	// HandLevel is how much the builder may do without asking (hands.Levels;
	// "" is standard); AllowedCommands are commands the user stopped being asked about.
	HandLevel       string   `json:"handLevel,omitempty"`
	AllowedCommands []string `json:"allowedCommands,omitempty"`
	// PermissionMode is how the builder works right now (hands.Modes; "" asks
	// by the rules): it can change during construction (item 2).
	PermissionMode string `json:"permissionMode,omitempty"`
	// AutoPort: when a service's port is taken, find a free one without asking.
	AutoPort bool `json:"autoPort,omitempty"`
	// Parallel is how many constructions build at once (並行施工; 0 or 1:
	// one at a time, in the project folder; more: each in its own workspace).
	Parallel int `json:"parallel,omitempty"`
	// Builder is who constructs: "" (the built-in coding agent) or
	// BuilderClaudeCode (Claude Code, held to the same rules).
	Builder string `json:"builder,omitempty"`
	// MCPSources are MCP servers plugged in as reference (U8), such as a
	// tig's `tigwx mcp`: the builders and the planning conversations use them.
	MCPSources []mcpsrc.Source `json:"mcpSources,omitempty"`
	// Smooth is 暢通 (W1): the AI decides in the user's place what would be
	// asked about constructions, and records each decision.
	Smooth bool `json:"smooth,omitempty"`
	// DirectAgentCommands are agent commands (R4, without the slash; "remote-control"
	// for Remote Control) that run without asking first.
	DirectAgentCommands []string `json:"directAgentCommands,omitempty"`
}

// Builders a project can choose.
const BuilderClaudeCode = "claude-code"

// Tests returns the project's test command: the user's, none, or detected.
func (p Info) Tests(detect func(root string) []string) []string {
	switch {
	case p.NoTests:
		return nil
	case strings.TrimSpace(p.TestCommand) != "":
		return strings.Fields(p.TestCommand)
	}
	return detect(p.Root)
}

// Registry is the persisted project list.
type Registry struct {
	mu    sync.Mutex
	home  string
	items []Info
}

// OpenRegistry loads home/projects.json, creating an empty list when missing.
func OpenRegistry(home string) (*Registry, error) {
	r := &Registry{home: home}
	data, err := os.ReadFile(r.file())
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &r.items); err != nil {
		return nil, fmt.Errorf("project: %s: %w", r.file(), err)
	}
	return r, nil
}

func (r *Registry) file() string { return filepath.Join(r.home, "projects.json") }

// List returns all projects.
func (r *Registry) List() []Info {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Info(nil), r.items...)
}

// Get returns one project.
func (r *Registry) Get(id string) (Info, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.items {
		if p.ID == id {
			return p, true
		}
	}
	return Info{}, false
}

// FindByRoot returns the project for a source folder.
func (r *Registry) FindByRoot(root string) (Info, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.items {
		if samePath(p.Root, root) {
			return p, true
		}
	}
	return Info{}, false
}

// Add registers a project. dataDir may be empty to use home/projects/<id>.
func (r *Registry) Add(name, root, dataDir string, selfHost bool) (Info, error) {
	if strings.TrimSpace(root) == "" {
		return Info{}, errors.New("project: a source folder is required")
	}
	root, err := filepath.Abs(strings.TrimSpace(root))
	if err != nil {
		return Info{}, err
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return Info{}, fmt.Errorf("project: %s is not a folder", root)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = filepath.Base(root)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, p := range r.items {
		if !samePath(p.Root, root) {
			continue
		}
		if !p.Hidden {
			return Info{}, fmt.Errorf("project: %s is already the project %q", root, p.Name)
		}
		r.items[i].Hidden = false // restore a removed project with its history
		if err := r.save(); err != nil {
			r.items[i].Hidden = true
			return Info{}, err
		}
		return r.items[i], nil
	}
	p := Info{ID: ids.New(), Name: name, Root: root, DataDir: dataDir, SelfHost: selfHost, CreatedAt: time.Now().UTC()}
	if p.DataDir == "" {
		p.DataDir = filepath.Join(r.home, "projects", p.ID)
	}
	r.items = append(r.items, p)
	if err := r.save(); err != nil {
		r.items = r.items[:len(r.items)-1]
		return Info{}, err
	}
	return p, nil
}

// Update changes a project's settings. A new root must be a folder no
// other project uses.
func (r *Registry) Update(id string, change func(*Info) error) (Info, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, p := range r.items {
		if p.ID != id {
			continue
		}
		next := p
		next.Ignore = append([]string(nil), p.Ignore...)
		if err := change(&next); err != nil {
			return Info{}, err
		}
		next.Name = strings.TrimSpace(next.Name)
		if next.Name == "" {
			return Info{}, errors.New("project: the name cannot be empty")
		}
		if !samePath(next.Root, p.Root) {
			if p.SelfHost {
				return Info{}, errors.New("project: TealPrint's own folder is set when the core starts")
			}
			root, err := filepath.Abs(strings.TrimSpace(next.Root))
			if err != nil {
				return Info{}, err
			}
			if st, err := os.Stat(root); err != nil || !st.IsDir() {
				return Info{}, fmt.Errorf("project: %s is not a folder", root)
			}
			for _, o := range r.items {
				if o.ID != id && samePath(o.Root, root) {
					return Info{}, fmt.Errorf("project: %s is already the project %q", root, o.Name)
				}
			}
			next.Root = root
		}
		r.items[i] = next
		if err := r.save(); err != nil {
			r.items[i] = p
			return Info{}, err
		}
		return next, nil
	}
	return Info{}, fmt.Errorf("project: unknown project %s", id)
}

// Remove takes a project off the list and keeps its data (see Info.Hidden).
func (r *Registry) Remove(id string) error {
	_, err := r.Update(id, func(p *Info) error {
		if p.SelfHost {
			return errors.New("project: TealPrint's own project cannot be removed")
		}
		p.Hidden = true
		return nil
	})
	return err
}

func (r *Registry) save() error {
	if err := os.MkdirAll(r.home, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r.items, "", "  ")
	if err != nil {
		return err
	}
	tmp := r.file() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.file())
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// Runtime is an opened project.
type Runtime struct {
	Info       Info
	Store      store.Store
	Types      *types.Registry
	Projection *projection.Projection
	Engine     *engine.Engine
	Caps       *capability.Registry
}

// Manager opens projects on first use and keeps them open.
type Manager struct {
	reg   *Registry
	open  func(dir string) (store.Store, error)
	setup func(ctx context.Context, rt *Runtime) error

	mu       sync.Mutex
	runtimes map[string]*Runtime
}

// NewManager returns a manager. open creates the project's Storage capability;
// setup runs once after a project is opened (for example, blueprint sync).
func NewManager(reg *Registry, open func(dir string) (store.Store, error), setup func(ctx context.Context, rt *Runtime) error) *Manager {
	return &Manager{reg: reg, open: open, setup: setup, runtimes: map[string]*Runtime{}}
}

// Registry returns the project list.
func (m *Manager) Registry() *Registry { return m.reg }

// Runtime opens (or returns the already opened) project.
func (m *Manager) Runtime(ctx context.Context, id string) (*Runtime, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rt, ok := m.runtimes[id]; ok {
		// Settings may have changed (rename, new folder); hand out a fresh copy
		// rather than writing into the one other requests may be reading.
		if info, ok := m.reg.Get(id); ok && !reflect.DeepEqual(info, rt.Info) {
			next := *rt
			next.Info = info
			m.runtimes[id] = &next
			return &next, nil
		}
		return rt, nil
	}
	info, ok := m.reg.Get(id)
	if !ok {
		return nil, fmt.Errorf("project: unknown project %s", id)
	}
	st, err := m.open(info.DataDir)
	if err != nil {
		return nil, err
	}
	if _, err := events.Verify(ctx, st); err != nil {
		st.Close()
		return nil, fmt.Errorf("project %s: event log failed verification: %w", info.Name, err)
	}
	reg := types.NewRegistry()
	proj, err := projection.Rebuild(ctx, reg, st)
	if err != nil {
		st.Close()
		return nil, err
	}
	caps := capability.NewRegistry()
	if err := caps.Register(capability.KindStore, "default", st); err != nil {
		st.Close()
		return nil, err
	}
	rt := &Runtime{Info: info, Store: st, Types: reg, Projection: proj, Caps: caps, Engine: engine.New(st, proj, reg, caps)}
	if m.setup != nil {
		if err := m.setup(ctx, rt); err != nil {
			st.Close()
			return nil, fmt.Errorf("project %s: %w", info.Name, err)
		}
	}
	m.runtimes[id] = rt
	return rt, nil
}

// Close closes every opened project.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, rt := range m.runtimes {
		rt.Store.Close()
		delete(m.runtimes, id)
	}
}
