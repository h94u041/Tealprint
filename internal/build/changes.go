package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
)

// The user has CRUD over every change, all on record: Create is asking the AI
// to work on a block (a Request locked to it), Read is the marks a block
// shows, Update is labelling a change (or asking the AI to rework it), and
// Delete is taking one change back.

// ErrNeedsConfirm means the action affects more than the user may expect;
// the answer says what, and the user confirms by asking again.
var ErrNeedsConfirm = errors.New("需要你確認")

// LabelMark gives a change a human label and note (the marks themselves never change).
func LabelMark(ctx context.Context, p Project, seq int64, label, note string) error {
	marks, err := ReadMarks(ctx, p.Engine.Log())
	if err != nil {
		return err
	}
	if find(marks, seq) == nil {
		return fmt.Errorf("%w：找不到這個改動", ErrResolution)
	}
	raw, _ := json.Marshal(map[string]any{"of": seq, "label": strings.TrimSpace(label), "note": strings.TrimSpace(note)})
	_, err = p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "ChangeLabeled", Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw}})
	return err
}

func find(marks []MarkRecord, seq int64) *MarkRecord {
	for i := range marks {
		if marks[i].Seq == seq {
			return &marks[i]
		}
	}
	return nil
}

// RevertCheck says what taking back a change would also affect.
type RevertCheck struct {
	Path string `json:"path,omitempty"`
	// Later are changes to the same file from later constructions: they go too.
	Later []string `json:"later,omitempty"`
	// Shared are other blocks that contain this change.
	Shared []string `json:"shared,omitempty"`
	// Cannot is why the change cannot be taken back automatically.
	Cannot string `json:"cannot,omitempty"`
}

func (c RevertCheck) needsConfirm() bool { return len(c.Later) > 0 || len(c.Shared) > 0 }

// CheckRevert says what taking back a change involves.
func CheckRevert(ctx context.Context, p Project, seq int64) (RevertCheck, *MarkRecord, error) {
	marks, err := ReadMarks(ctx, p.Engine.Log())
	if err != nil {
		return RevertCheck{}, nil, err
	}
	m := find(marks, seq)
	if m == nil {
		return RevertCheck{}, nil, fmt.Errorf("%w：找不到這個改動", ErrResolution)
	}
	c := RevertCheck{Path: m.Path()}
	if str(m.Fields["parameter"]) != "" { // a parameter change goes back to its old value
		if m.Reverted() {
			c.Cannot = "這個改動已經撤回了"
		}
		return c, m, nil
	}
	switch {
	case m.Reverted():
		c.Cannot = "這個改動已經撤回了"
	case m.Path() == "":
		c.Cannot = "指令（例如安裝、卸載）的效果無法自動還原；可以交給 AI 處理（例如把套件卸載）"
	case m.ChangeSet == "" && str(m.Fields["snapshot"]) == "":
		c.Cannot = "這筆是補標，不是施工的改動"
	}
	if c.Cannot != "" {
		return c, m, nil
	}
	if cs, ok := p.Engine.Projection().Detail(m.ChangeSet); ok && (cs.Node.Attrs["status"] == "building" || cs.Node.Attrs["status"] == "approved") {
		c.Cannot = "這次施工還在進行，結束後再撤回"
		return c, m, nil
	}
	for _, o := range marks {
		if o.Seq > m.Seq && o.Path() == m.Path() && o.ChangeSet != "" && o.ChangeSet != m.ChangeSet && !o.Reverted() {
			c.Later = append(c.Later, o.Label())
		}
	}
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		if len(m.Blocks) > 1 {
			for _, b := range m.Blocks[1:] {
				if n, ok := g.Node(b); ok {
					c.Shared = append(c.Shared, str(n.Attrs["name"]))
				}
			}
		}
	})
	return c, m, nil
}

// RevertMark takes back one change: the file goes back to how it was before
// that construction. When later constructions changed the same file, or other
// features contain the change, it needs confirm.
func RevertMark(ctx context.Context, p Project, seq int64, confirm bool) (RevertCheck, error) {
	c, m, err := CheckRevert(ctx, p, seq)
	if err != nil {
		return c, err
	}
	if c.Cannot != "" {
		return c, fmt.Errorf("%w：%s", ErrResolution, c.Cannot)
	}
	if str(m.Fields["parameter"]) != "" {
		return c, revertParameter(ctx, p, m)
	}
	if c.needsConfirm() && !confirm {
		return c, ErrNeedsConfirm
	}
	// A construction's change goes back to before that construction; an
	// external change to how TealPrint had left the file.
	hash := str(m.Fields["snapshot"])
	if m.ChangeSet != "" {
		cs, ok := p.Engine.Projection().Detail(m.ChangeSet)
		if !ok {
			return c, fmt.Errorf("%w：這次施工的紀錄不見了", ErrResolution)
		}
		hash, _ = cs.Node.Attrs["snapshot"].(string)
	}
	if hash == "" {
		return c, fmt.Errorf("%w：這次施工沒有快照", ErrResolution)
	}
	raw, err := p.Objects.GetObject(ctx, hash)
	if err != nil {
		return c, err
	}
	var snap Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return c, err
	}
	if err := Restore(ctx, p.Root, snap, p.Objects, []string{m.Path()}); err != nil {
		return c, err
	}
	// Every mark of this file from this construction and later ones is taken back.
	marks, _ := ReadMarks(ctx, p.Engine.Log())
	var drafts []events.Draft
	for _, o := range marks {
		if o.Path() == m.Path() && o.Seq >= m.Seq && o.ChangeSet != "" && !o.Reverted() {
			raw, _ := json.Marshal(map[string]any{"of": o.Seq, "path": o.Path(), "changeSet": o.ChangeSet, "because": seq})
			drafts = append(drafts, events.Draft{ID: ids.New(), Type: "ChangeReverted", Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw})
		}
	}
	if m.ChangeSet == "" { // an external change: only this one
		raw, _ := json.Marshal(map[string]any{"of": m.Seq, "path": m.Path(), "because": seq})
		drafts = append(drafts, events.Draft{ID: ids.New(), Type: "ChangeReverted", Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw})
	}
	// Same construction, earlier marks of the same file: the restore took them back too.
	for _, o := range marks {
		if o.Path() == m.Path() && o.Seq < m.Seq && o.ChangeSet == m.ChangeSet && !o.Reverted() {
			raw, _ := json.Marshal(map[string]any{"of": o.Seq, "path": o.Path(), "changeSet": o.ChangeSet, "because": seq})
			drafts = append(drafts, events.Draft{ID: ids.New(), Type: "ChangeReverted", Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw})
		}
	}
	if _, err := p.Engine.Record(ctx, drafts); err != nil {
		return c, err
	}
	if err := AdvanceBaseline(ctx, p, []string{m.Path()}, "撤回改動"); err != nil {
		return c, err
	}
	// A file that no longer exists leaves the blueprint, so no block claims code that is gone.
	if _, err := os.Stat(filepath.Join(p.Root, filepath.FromSlash(m.Path()))); err == nil {
		return c, nil
	}
	var cmds []engine.Command
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Artifact" && str(n.Attrs["path"]) == m.Path() {
				cmds = append(cmds, command(engine.RemoveNode, n.Revision, map[string]any{"id": n.ID}))
			}
		}
	})
	if len(cmds) > 0 {
		_, err = p.Engine.Execute(ctx, events.ActorUser, cmds)
	}
	return c, err
}

// Scope is the blocks a request is locked to, and the features inside them.
func Scope(g *graph.Graph, blocks []string) map[string]bool {
	out := map[string]bool{}
	for _, b := range blocks {
		for id := range subtree(g, b) {
			out[id] = true
		}
	}
	return out
}
