package build

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/projection"
)

// A block's history, like a git graph: the block and each feature inside it
// are lanes; every change is an entry on the lanes it touched. Entries come
// from the record (marks, reverts, labels, the block's own events), so the
// history is as tamper-proof as the event log.

// Lane is one line of the graph: the block or a feature inside it.
type Lane struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Depth int    `json:"depth"`
}

// HistoryChange is one marked change inside an entry.
type HistoryChange struct {
	Seq      int64    `json:"seq"`
	Op       string   `json:"op"`
	Path     string   `json:"path,omitempty"`
	Command  string   `json:"command,omitempty"`
	Label    string   `json:"label"`
	Blocks   []string `json:"blocks"`
	Reverted bool     `json:"reverted,omitempty"`
	Preview  string   `json:"preview,omitempty"`
	Detail   string   `json:"detail,omitempty"`
}

// HistoryEntry is one node of the graph.
type HistoryEntry struct {
	Seq   int64  `json:"seq"`
	At    string `json:"at"`
	Actor string `json:"actor"`
	// Kind: construction, parameter, mark (marked again), revert, label, block.
	Kind      string          `json:"kind"`
	Title     string          `json:"title"`
	Lanes     []string        `json:"lanes"`             // lanes it touched
	Outside   []string        `json:"outside,omitempty"` // other features it touched
	ChangeSet string          `json:"changeSet,omitempty"`
	Status    string          `json:"status,omitempty"` // the construction's status now
	Counts    map[string]int  `json:"counts,omitempty"` // op -> how many
	Changes   []HistoryChange `json:"changes,omitempty"`
	Reverted  bool            `json:"reverted,omitempty"` // every change in it was taken back
}

// History is a block's graph, newest first.
type History struct {
	Lanes   []Lane         `json:"lanes"`
	Entries []HistoryEntry `json:"entries"`
}

// BlockHistory builds a block's history.
func BlockHistory(ctx context.Context, p Project, block string) (History, error) {
	h := History{Lanes: []Lane{}, Entries: []HistoryEntry{}}
	inside := map[string]bool{}
	names := map[string]string{}
	csGoal, csStatus, csItems := map[string]string{}, map[string]string{}, map[string][]string{}
	paramName := map[string]string{}
	var found bool
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		n, ok := g.Node(block)
		if !ok || n.Type != "Block" {
			return
		}
		found = true
		inside = subtree(g, block)
		parents := g.Parents()
		depth := func(id string) int {
			d := 0
			for cur := id; cur != block && cur != "" && d < 64; cur = parents[cur] {
				d++
			}
			return d
		}
		for _, n := range g.Nodes() {
			switch n.Type {
			case "Block":
				names[n.ID] = str(n.Attrs["name"])
				if inside[n.ID] {
					h.Lanes = append(h.Lanes, Lane{ID: n.ID, Name: str(n.Attrs["name"]), Depth: depth(n.ID)})
				}
			case "ChangeSet":
				csGoal[n.ID], csStatus[n.ID] = str(n.Attrs["goal"]), str(n.Attrs["status"])
				for _, it := range list(n.Attrs["items"]) {
					csItems[n.ID] = append(csItems[n.ID], str(it["block"]))
				}
				csItems[n.ID] = append(csItems[n.ID], strs(n.Attrs["createdBlocks"])...)
			case "Parameter":
				paramName[n.ID] = str(n.Attrs["name"])
			}
		}
	})
	if !found {
		return h, fmt.Errorf("%w：找不到這個積木", ErrResolution)
	}
	sort.Slice(h.Lanes, func(i, j int) bool {
		a, b := h.Lanes[i], h.Lanes[j]
		if (a.ID == block) != (b.ID == block) {
			return a.ID == block
		}
		return a.Name < b.Name
	})

	split := func(blocks []string) (in, out []string) {
		for _, b := range blocks {
			if inside[b] {
				in = union(in, []string{b})
			} else if names[b] != "" {
				out = union(out, []string{names[b]})
			}
		}
		return
	}

	// Marks: constructions group by ChangeSet; parameter changes and marks made again stand alone.
	marks, err := ReadMarks(ctx, p.Engine.Log())
	if err != nil {
		return h, err
	}
	groups := map[string]*HistoryEntry{}
	for _, m := range marks {
		in, out := split(m.Blocks)
		if len(in) == 0 {
			continue
		}
		c := HistoryChange{Seq: m.Seq, Op: str(m.Fields["op"]), Path: m.Path(), Command: m.Command(), Label: m.Label(), Blocks: m.Blocks,
			Reverted: m.Reverted(), Preview: str(m.Fields["preview"]), Detail: str(m.Fields["detail"])}
		at := m.At.Local().Format("2006-01-02 15:04")
		switch {
		case m.ChangeSet != "":
			e, ok := groups[m.ChangeSet]
			if !ok {
				title := csGoal[m.ChangeSet]
				if title == "" {
					title = "施工"
				}
				e = &HistoryEntry{Seq: m.Seq, At: at, Actor: m.Actor, Kind: "construction", Title: title, ChangeSet: m.ChangeSet, Status: csStatus[m.ChangeSet], Counts: map[string]int{}}
				groups[m.ChangeSet] = e
			}
			e.Lanes, e.Outside = union(e.Lanes, in), union(e.Outside, out)
			e.Counts[c.Op]++
			e.Changes = append(e.Changes, c)
		case str(m.Fields["parameter"]) != "":
			h.Entries = append(h.Entries, HistoryEntry{Seq: m.Seq, At: at, Actor: m.Actor, Kind: "parameter", Title: m.Label(), Lanes: in, Outside: out,
				Changes: []HistoryChange{c}, Reverted: c.Reverted})
		default:
			h.Entries = append(h.Entries, HistoryEntry{Seq: m.Seq, At: at, Actor: m.Actor, Kind: "mark", Title: "補標：" + m.Label(), Lanes: in, Outside: out,
				Changes: []HistoryChange{c}})
		}
	}
	for _, e := range groups {
		e.Reverted = true
		for _, c := range e.Changes {
			e.Reverted = e.Reverted && c.Reverted
		}
		h.Entries = append(h.Entries, *e)
	}
	// Constructions of this block that left no marks (another builder, or one that failed early).
	for cs, items := range csItems {
		if _, marked := groups[cs]; marked {
			continue
		}
		switch csStatus[cs] {
		case "built", "confirmed", "failed", "undone":
		default:
			continue
		}
		in, out := split(items)
		if len(in) > 0 {
			groups[cs] = &HistoryEntry{Kind: "construction", Title: csGoal[cs], ChangeSet: cs, Status: csStatus[cs], Lanes: in, Outside: out}
		}
	}

	// The record: reverts, labels, and the block's own events.
	bySeq := map[int64]MarkRecord{}
	for _, m := range marks {
		bySeq[m.Seq] = m
	}
	reverts := map[int64]*HistoryEntry{} // grouped by the change that was taken back
	err = p.Engine.Log().Read(ctx, 0, func(e events.Event) error {
		at := e.At.Local().Format("2006-01-02 15:04")
		switch e.Type {
		case "ChangeReverted", "ChangeLabeled":
			var f map[string]any
			if json.Unmarshal(e.Payload, &f) != nil {
				return nil
			}
			of, _ := f["of"].(float64)
			m, ok := bySeq[int64(of)]
			if !ok {
				return nil
			}
			in, _ := split(m.Blocks)
			if len(in) == 0 {
				return nil
			}
			if e.Type == "ChangeLabeled" {
				h.Entries = append(h.Entries, HistoryEntry{Seq: e.Seq, At: at, Actor: e.Actor, Kind: "label", Title: "改標籤：" + m.Label(), Lanes: in})
				return nil
			}
			key := int64(of)
			if b, ok := f["because"].(float64); ok {
				key = int64(b)
			}
			r, ok := reverts[key]
			if !ok {
				r = &HistoryEntry{Seq: e.Seq, At: at, Actor: e.Actor, Kind: "revert", Title: "撤回：" + bySeq[key].Label(), Counts: map[string]int{}}
				reverts[key] = r
			}
			r.Lanes = union(r.Lanes, in)
			r.Counts[str(m.Fields["op"])]++
		case projection.NodeCreated, projection.NodeUpdated, projection.NodeConfirmed:
			var pl struct {
				ID    string         `json:"id"`
				Type  string         `json:"type"`
				Attrs map[string]any `json:"attrs"`
			}
			if json.Unmarshal(e.Payload, &pl) != nil || !inside[pl.ID] {
				return nil
			}
			if title := blockEvent(e.Type, pl.Type, pl.Attrs); title != "" {
				h.Entries = append(h.Entries, HistoryEntry{Seq: e.Seq, At: at, Actor: e.Actor, Kind: "block", Title: title, Lanes: []string{pl.ID}})
			}
		case projection.EdgeCreated:
			var pl projection.EdgeCreatedPayload
			if json.Unmarshal(e.Payload, &pl) == nil && pl.Type == "configures" && inside[pl.To] {
				name := paramName[pl.From]
				if name == "" {
					name = "（已移除）"
				}
				h.Entries = append(h.Entries, HistoryEntry{Seq: e.Seq, At: at, Actor: e.Actor, Kind: "block", Title: "新增參數「" + name + "」", Lanes: []string{pl.To}})
			}
		}
		// Constructions without marks take the time of their ChangeSet.
		if e.Type == projection.NodeCreated {
			var pl projection.NodeCreatedPayload
			if json.Unmarshal(e.Payload, &pl) == nil {
				if g, ok := groups[pl.ID]; ok && g.Seq == 0 {
					g.Seq, g.At, g.Actor = e.Seq, at, e.Actor
					h.Entries = append(h.Entries, *g)
				}
			}
		}
		return nil
	})
	if err != nil {
		return h, err
	}
	for _, r := range reverts {
		h.Entries = append(h.Entries, *r)
	}
	sort.Slice(h.Entries, func(i, j int) bool { return h.Entries[i].Seq > h.Entries[j].Seq })
	if len(h.Entries) > 300 {
		h.Entries = h.Entries[:300]
	}
	return h, nil
}

// blockEvent describes a block's own event; "" for ones not worth a node.
func blockEvent(typ, nodeType string, attrs map[string]any) string {
	switch typ {
	case projection.NodeCreated:
		if nodeType != "Block" {
			return ""
		}
		return "建立「" + str(attrs["name"]) + "」"
	case projection.NodeConfirmed:
		return "確認了 AI 提出的內容"
	}
	var parts []string
	if v, ok := attrs["name"]; ok && v != nil {
		parts = append(parts, "改名為「"+str(v)+"」")
	}
	if v, ok := attrs["status"]; ok && v != nil {
		parts = append(parts, "狀態改成"+map[string]string{"constructed": "已施工", "partial": "部分施工", "planned": "只有圖紙"}[str(v)])
	}
	if _, ok := attrs["description"]; ok {
		parts = append(parts, "改了說明")
	}
	if v, ok := attrs["missing"]; ok {
		if list, _ := v.([]any); len(list) > 0 {
			parts = append(parts, fmt.Sprintf("還缺 %d 項", len(list)))
		}
	}
	return strings.Join(parts, "、")
}
