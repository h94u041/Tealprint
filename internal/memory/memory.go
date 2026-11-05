// Package memory is engineering memory (spec 6): finding the memories that
// matter for a change, and turning positive feedback into long-term memory.
package memory

import (
	"encoding/json"
	"sort"

	"tealprint/internal/engine"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/policy"
)

// Tiers.
const (
	LongTerm = "long-term" // confirmed by the user or promoted by feedback
	Pending  = "pending"   // AI note or fact not confirmed yet
)

// Item is one memory as clients and prompts see it.
type Item struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Text     string   `json:"text"`
	Tier     string   `json:"tier"`
	Feedback int      `json:"feedback"`
	Objected bool     `json:"objected,omitempty"`
	Blocks   []string `json:"blocks"` // blocks it is attached to
	Global   bool     `json:"global,omitempty"`
	// Notice says it became long-term memory by itself (事後提示).
	Notice string `json:"notice,omitempty"`
}

// memoryEdges link memory nodes to what they are about (memory -> target or target -> memory).
var memoryEdges = map[string]bool{"about": true, "constrains": true, "anticipates": true, "decided_by": true}

// Text of a memory node: its text, or its name.
func Text(n *graph.Node) string {
	for _, k := range []string{"text", "name"} {
		if s, _ := n.Attrs[k].(string); s != "" {
			return s
		}
	}
	return ""
}

func item(n *graph.Node, blocks []string) Item {
	it := Item{ID: n.ID, Type: n.Type, Text: Text(n), Tier: LongTerm, Feedback: policy.Feedback(n), Objected: policy.Objected(n), Blocks: blocks}
	it.Notice, _ = n.Attrs["promotionNotice"].(string)
	if n.Provisional {
		it.Tier = Pending
	}
	if it.Blocks == nil {
		it.Blocks = []string{}
	}
	return it
}

// attachments maps memory node -> blocks it is linked to.
func attachments(g *graph.Graph) map[string][]string {
	out := map[string][]string{}
	for _, e := range g.Edges() {
		if !memoryEdges[e.Type] {
			continue
		}
		from, _ := g.Node(e.From)
		to, _ := g.Node(e.To)
		if from == nil || to == nil {
			continue
		}
		switch {
		case policy.MemoryTypes[from.Type] && to.Type == "Block":
			out[from.ID] = append(out[from.ID], to.ID)
		case policy.MemoryTypes[to.Type] && from.Type == "Block":
			out[to.ID] = append(out[to.ID], from.ID)
		}
	}
	return out
}

// All returns every memory, newest first.
func All(g *graph.Graph) []Item {
	att := attachments(g)
	var out []Item
	for _, n := range g.Nodes() {
		if policy.MemoryTypes[n.Type] {
			it := item(n, att[n.ID])
			it.Global = len(att[n.ID]) == 0
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out
}

// Relevant returns the memories that matter for a change to scope: memories
// attached to those blocks or the areas containing them, plus project-wide
// ones (not attached to any block). Future directions are always included:
// forgetting them is the failure this exists to prevent (spec 4.20). No scope
// means every memory: blocks are worked out from tig now and memory is the
// project's, whatever it was attached to before (spec 32).
func Relevant(g *graph.Graph, scope []string) []Item {
	parents := g.Parents()
	in := map[string]bool{}
	for _, id := range scope {
		for cur, seen := id, 0; cur != "" && seen < 64; seen++ {
			in[cur] = true
			cur = parents[cur]
		}
	}
	att := attachments(g)
	var out []Item
	for _, n := range g.Nodes() {
		if !policy.MemoryTypes[n.Type] || policy.Objected(n) {
			continue
		}
		blocks := att[n.ID]
		relevant := scope == nil || len(blocks) == 0 || n.Type == "FutureDirection"
		for _, b := range blocks {
			if in[b] {
				relevant = true
			}
		}
		if relevant {
			it := item(n, blocks)
			it.Global = len(blocks) == 0
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Tier != out[j].Tier {
			return out[i].Tier == LongTerm
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Levels are the confirmation levels of promoting memory (spec 5.2): AI
// notes and engineering facts.
type Levels struct {
	Note policy.Level
	Fact policy.Level
}

// DefaultLevels are the points' defaults: notes become long-term by
// themselves, facts touching many blocks are asked about.
var DefaultLevels = Levels{Note: policy.Never, Fact: policy.IfMajor}

// Feedback returns the commands that record one round of positive feedback
// for the memories used by a confirmed change, and promote those that reached
// the threshold — or ask, as the level of the point says: 不過問 promotes,
// 事後提示 promotes and leaves a notice, 重大才問 asks when it is attached to
// many blocks (major, spec 6), 每次問 always asks. Run the commands as the
// TealPrint actor.
func Feedback(g *graph.Graph, used []string, levels Levels) []engine.Command {
	att := attachments(g)
	var cmds []engine.Command
	for _, id := range used {
		n, ok := g.Node(id)
		if !ok || !policy.MemoryTypes[n.Type] || policy.Objected(n) {
			continue
		}
		count := policy.Feedback(n) + 1
		attrs := map[string]any{"feedback": count}
		level := levels.Fact
		if n.Type == "Note" {
			level = levels.Note
		}
		major := len(att[n.ID]) >= policy.MajorBlockCount
		ask := level == policy.Always || level == policy.AlwaysLocked || (level == policy.IfMajor && major)
		ready := n.Provisional && count >= policy.FeedbackThreshold
		if ready && !ask && level == policy.Notify {
			attrs["promotionNotice"] = "被沿用 " + itoa(count) + " 次、沒有異議，依提問程度「事後提示」自己成為長期記憶；不對的話可以提出異議"
		}
		cmds = append(cmds, command(engine.UpdateNode, n.Revision, map[string]any{"id": n.ID, "attrs": attrs}))
		if !ready {
			continue
		}
		if ask {
			if asking(g, n.ID) {
				continue // the question is already out
			}
			qid := ids.New()
			cmds = append(cmds,
				command(engine.CreateNode, 0, map[string]any{"id": qid, "type": "Question", "attrs": map[string]any{
					"kind": "promote", "status": "open",
					"text":    "這條記憶已經被沿用 " + itoa(count) + " 次、沒有異議，要讓它成為長期記憶嗎？「" + Text(n) + "」",
					"options": []string{"成為長期記憶", "先不要"},
				}}),
				command(engine.CreateEdge, 0, map[string]any{"type": "asks_about", "from": qid, "to": n.ID}),
			)
			continue
		}
		// The update above bumps the revision; the guard checks the new count.
		cmds = append(cmds, command(engine.ConfirmNode, n.Revision+1, map[string]any{"id": n.ID, "via": "feedback"}))
	}
	return cmds
}

// Object returns the command for the user marking a memory as wrong: its
// feedback resets and it stops being used (spec 9.6).
func Object(n *graph.Node) engine.Command {
	return command(engine.UpdateNode, n.Revision, map[string]any{"id": n.ID, "attrs": map[string]any{"objected": true, "feedback": 0}})
}

// asking reports whether a promotion question about a memory is still open.
func asking(g *graph.Graph, id string) bool {
	for _, e := range g.Edges() {
		if e.Type != "asks_about" || e.To != id {
			continue
		}
		if q, ok := g.Node(e.From); ok && q.Attrs["kind"] == "promote" && q.Attrs["status"] == "open" {
			return true
		}
	}
	return false
}

func command(typ string, rev int, payload any) engine.Command {
	raw, _ := json.Marshal(payload)
	return engine.Command{Type: typ, ExpectedRevision: rev, Payload: raw}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
