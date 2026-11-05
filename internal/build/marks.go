package build

import (
	"context"
	"encoding/json"

	"tealprint/internal/events"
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
		"changeSet": csID, "attempt": attempt, "tool": a.Tool,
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
