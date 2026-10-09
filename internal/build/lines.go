package build

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"tealprint/internal/engine"
	"tealprint/internal/events"
)

// Lines between blocks besides dependencies (spec 13.1): blocks built from the
// same words of the user (same batch), and features that do not conform to
// the working document yet.

// Batch is the blocks built from the same words of the user.
type Batch struct {
	ID        string    `json:"id"`
	Label     string    `json:"label"`
	ChangeSet string    `json:"changeSet"`
	At        time.Time `json:"at"`
	Blocks    []string  `json:"blocks"`
}

// Batch units: a whole request, or each message (words said while building
// start a new batch).
const (
	UnitRequest = "request"
	UnitMessage = "message"
)

// Batches groups the changes constructions marked by the words that asked for
// them, newest first.
func Batches(ctx context.Context, en *engine.Engine, unit string) ([]Batch, error) {
	marks, err := ReadMarks(ctx, en.Log())
	if err != nil {
		return nil, err
	}
	type said struct {
		seq  int64
		text string
		at   time.Time
	}
	saidIn := map[string][]said{} // ChangeSet -> words said during it, in order
	if unit == UnitMessage {
		err = en.Log().Read(ctx, 0, func(e events.Event) error {
			if e.Type != "UserSaid" {
				return nil
			}
			var f map[string]any
			if json.Unmarshal(e.Payload, &f) == nil {
				cs := str(f["changeSet"])
				saidIn[cs] = append(saidIn[cs], said{e.Seq, str(f["text"]), e.At})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	byID := map[string]*Batch{}
	var order []string
	for _, m := range marks {
		if m.ChangeSet == "" || m.Reverted() || len(m.Blocks) == 0 {
			continue
		}
		id, label, at := m.ChangeSet, "", m.At
		if d, ok := en.Projection().Detail(m.ChangeSet); ok {
			label = str(d.Node.Attrs["goal"])
			if req, ok := en.Projection().Detail(str(d.Node.Attrs["request"])); ok && str(req.Node.Attrs["text"]) != "" {
				label = str(req.Node.Attrs["text"])
			}
		}
		// The last words said before this change started its batch.
		for i, s := range saidIn[m.ChangeSet] {
			if s.seq < m.Seq {
				id, label, at = fmt.Sprintf("%s#%d", m.ChangeSet, i+1), s.text, s.at
			}
		}
		b := byID[id]
		if b == nil {
			b = &Batch{ID: id, Label: oneLine(label), ChangeSet: m.ChangeSet, At: at}
			byID[id] = b
			order = append(order, id)
		}
		for _, blk := range m.Blocks {
			if !contains(b.Blocks, blk) {
				b.Blocks = append(b.Blocks, blk)
			}
		}
	}
	out := make([]Batch, 0, len(order))
	for _, id := range order {
		sort.Strings(byID[id].Blocks)
		out = append(out, *byID[id])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out, nil
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}

// MarkConformance records a judgment that a feature does not conform to the
// working document yet (reason), or conforms again (""). It is the builder's
// mark (spec 13.1: the 不符文檔 lines); the user can set it too.
func MarkConformance(ctx context.Context, en *engine.Engine, actor, block, reason string) error {
	d, ok := en.Projection().Detail(block)
	if !ok || d.Node.Type != "Block" {
		return fmt.Errorf("%w：找不到這個積木", ErrResolution)
	}
	var v any
	if r := strings.TrimSpace(reason); r != "" {
		v = r
	}
	_, err := en.Execute(ctx, actor, []engine.Command{command(engine.UpdateNode, d.Node.Revision, map[string]any{"id": block, "attrs": map[string]any{"docMismatch": v}})})
	return err
}
