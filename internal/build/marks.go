package build

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"tealprint/internal/drift"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
)

// Mark is one actual result of construction, tied to the block it belongs to.
// Every change a builder makes is marked: files added, changed or deleted,
// and commands that change things (installing or removing packages). This is
// how a block shows what was really done to it.
type Mark struct {
	Op       string `json:"op"` // add, modify, delete, command, install, uninstall
	Path     string `json:"path,omitempty"`
	Command  string `json:"command,omitempty"`
	ExitCode int    `json:"exitCode,omitempty"`
	Note     string `json:"note,omitempty"`
	// Label says in a few words what the change does, for people.
	Label string `json:"label,omitempty"`
	// Detail is the change itself: a diff, the new content or the command's
	// output. It is stored as an object; events carry its hash and a preview.
	Detail string `json:"-"`
}

// Mark operations.
const (
	OpAdd       = "add"
	OpModify    = "modify"
	OpDelete    = "delete"
	OpCommand   = "command"
	OpInstall   = "install"
	OpUninstall = "uninstall"
)

// BlockRef is a block a builder can mark changes with.
type BlockRef struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Area    string   `json:"area,omitempty"` // the feature area it is in
	Paths   []string `json:"paths,omitempty"`
	InScope bool     `json:"inScope,omitempty"`
}

// Blocks lists every block for a job, the ones in scope first.
func Blocks(g *graph.Graph, scope map[string]bool) []BlockRef {
	parents := g.Parents()
	paths := map[string][]string{}
	for _, e := range g.Edges() {
		if e.Type == "binds" || e.Type == "shares" {
			if a, ok := g.Node(e.To); ok {
				if p, _ := a.Attrs["path"].(string); p != "" {
					paths[e.From] = append(paths[e.From], p)
				}
			}
		}
	}
	var out []BlockRef
	for _, n := range g.Nodes() {
		if n.Type != "Block" {
			continue
		}
		ref := BlockRef{ID: n.ID, Name: str(n.Attrs["name"]), Paths: paths[n.ID], InScope: inScope(n.ID, scope, parents)}
		if a, ok := g.Node(parents[n.ID]); ok {
			ref.Area = str(a.Attrs["name"])
		}
		out = append(out, ref)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].InScope != out[j].InScope {
			return out[i].InScope
		}
		return out[i].Area+out[i].Name < out[j].Area+out[j].Name
	})
	return out
}

func str(v any) string { s, _ := v.(string); return s }

// recordMark stores a mark's detail as an object and writes a ChangeMarked
// event to the action stream.
func (r *Runner) recordMark(ctx context.Context, p Project, csID string, attempt int, a Action, outside []string) {
	m := a.Mark
	hash := ""
	if m.Detail != "" {
		hash, _ = p.Objects.PutObject(ctx, []byte(m.Detail))
	}
	raw, _ := json.Marshal(map[string]any{
		"changeSet": csID, "attempt": attempt, "blocks": a.Blocks, "tool": a.Tool,
		"op": m.Op, "path": m.Path, "command": m.Command, "exitCode": m.ExitCode, "note": m.Note,
		"label": m.Label, "outside": outside,
		"detail": hash, "preview": head(m.Detail, 1500),
	})
	p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "ChangeMarked", Stream: events.StreamAction, Actor: actorOf(r.builderFor(p)), Payload: raw}})
}

func head(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + "…"
}

// bindMarked links files a builder added to the blocks it marked them with,
// unless a block already owns them, so the blueprint knows the new code: the
// first block owns the file (binds), the others share it (shares).
func bindMarked(ctx context.Context, p Project, actor string, added map[string][]string) error {
	if len(added) == 0 {
		return nil
	}
	var cmds []engine.Command
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		files := make([]string, 0, len(added))
		for f := range added {
			if _, err := os.Stat(filepath.Join(p.Root, filepath.FromSlash(f))); err == nil {
				files = append(files, f)
			}
		}
		sort.Strings(files)
		owners := drift.Owners(g, files)
		artifacts := map[string]string{}
		for _, n := range g.Nodes() {
			if n.Type == "Artifact" {
				artifacts[str(n.Attrs["path"])] = n.ID
			}
		}
		for _, f := range files {
			var blocks []string
			for _, b := range added[f] {
				if n, ok := g.Node(b); ok && n.Type == "Block" {
					blocks = append(blocks, b)
				}
			}
			if _, owned := owners[f]; owned || len(blocks) == 0 {
				continue
			}
			aid, ok := artifacts[f]
			if !ok {
				aid = ids.New()
				artifacts[f] = aid
				cmds = append(cmds, command(engine.CreateNode, 0, map[string]any{"id": aid, "type": "Artifact", "attrs": map[string]any{"name": f, "path": f, "resolver": "gocode"}}))
			}
			cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "binds", "from": blocks[0], "to": aid}))
			for _, b := range blocks[1:] {
				cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "shares", "from": b, "to": aid}))
			}
		}
	})
	if len(cmds) == 0 {
		return nil
	}
	_, err := p.Engine.Execute(ctx, actor, cmds)
	return err
}

// union adds the blocks not in have yet.
func union(have, more []string) []string {
	for _, b := range more {
		found := false
		for _, h := range have {
			found = found || h == b
		}
		if !found {
			have = append(have, b)
		}
	}
	return have
}

// unmarked are the changed files no mark accounts for.
func unmarked(changed []string, marked map[string][]string) []string {
	out := []string{}
	for _, f := range changed {
		if _, ok := marked[f]; !ok && !strings.HasPrefix(f, ".git/") {
			out = append(out, f)
		}
	}
	return out
}
