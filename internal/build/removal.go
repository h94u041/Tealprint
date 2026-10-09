package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
)

// MarkRecord is a ChangeMarked event read back.
type MarkRecord struct {
	Seq       int64          `json:"seq"`
	At        time.Time      `json:"at"`
	Actor     string         `json:"actor"`
	Blocks    []string       `json:"blocks"`
	ChangeSet string         `json:"changeSet,omitempty"`
	Fields    map[string]any `json:"mark"` // op, path, command, exitCode, note, detail, preview
}

// Path and Command of a mark.
func (m MarkRecord) Path() string    { return str(m.Fields["path"]) }
func (m MarkRecord) Command() string { return str(m.Fields["command"]) }

// Reverted reports whether the user took this change back.
func (m MarkRecord) Reverted() bool { v, _ := m.Fields["reverted"].(bool); return v }

// Label is the human label of a change: the one given, or one made from it.
func (m MarkRecord) Label() string {
	if l := str(m.Fields["label"]); l != "" {
		return l
	}
	return AutoLabel(str(m.Fields["op"]), m.Path(), m.Command())
}

// AutoLabel describes a change in a few words.
func AutoLabel(op, path, command string) string {
	verb := map[string]string{OpAdd: "新增", OpModify: "修改", OpDelete: "刪除", OpInstall: "安裝", OpUninstall: "卸載", OpCommand: "執行"}[op]
	if verb == "" {
		verb = op
	}
	if path != "" {
		return verb + " " + path
	}
	return verb + " " + command
}

// ReadMarks reads every mark, oldest first.
func ReadMarks(ctx context.Context, log events.Log) ([]MarkRecord, error) {
	var out []MarkRecord
	labels := map[int64]map[string]any{} // ChangeLabeled: the latest label per mark
	reverted := map[int64]bool{}         // ChangeReverted
	err := log.Read(ctx, 0, func(e events.Event) error {
		if e.Type == "ChangeLabeled" || e.Type == "ChangeReverted" {
			var f map[string]any
			if json.Unmarshal(e.Payload, &f) == nil {
				if of, ok := f["of"].(float64); ok {
					if e.Type == "ChangeLabeled" {
						labels[int64(of)] = f
					} else {
						reverted[int64(of)] = true
					}
				}
			}
			return nil
		}
		if e.Type != "ChangeMarked" {
			return nil
		}
		var f map[string]any
		if json.Unmarshal(e.Payload, &f) != nil {
			return nil
		}
		m := MarkRecord{Seq: e.Seq, At: e.At, Actor: e.Actor, ChangeSet: str(f["changeSet"]), Fields: f}
		if list, ok := f["blocks"].([]any); ok {
			for _, b := range list {
				if s, ok := b.(string); ok {
					m.Blocks = union(m.Blocks, []string{s})
				}
			}
		}
		if b := str(f["block"]); b != "" { // marks written before several blocks were allowed
			m.Blocks = union(m.Blocks, []string{b})
		}
		out = append(out, m)
		return nil
	})
	for i := range out {
		if l, ok := labels[out[i].Seq]; ok {
			out[i].Fields["label"], out[i].Fields["note"], out[i].Fields["relabeled"] = l["label"], l["note"], true
		}
		if reverted[out[i].Seq] {
			out[i].Fields["reverted"] = true
		}
	}
	// A mark made again ("of" an earlier one) extends that change's blocks.
	bySeq := map[int64]int{}
	for i, m := range out {
		bySeq[m.Seq] = i
	}
	for _, m := range out {
		if of, ok := m.Fields["of"].(float64); ok {
			if i, ok := bySeq[int64(of)]; ok {
				out[i].Blocks = union(out[i].Blocks, m.Blocks)
			}
		}
	}
	return out, err
}

// AddMarkBlocks is the user marking an existing change again: it also
// belongs to these blocks (it is contained by those features too).
func AddMarkBlocks(ctx context.Context, p Project, seq int64, blocks []string) error {
	marks, err := ReadMarks(ctx, p.Engine.Log())
	if err != nil {
		return err
	}
	var src *MarkRecord
	for i := range marks {
		if marks[i].Seq == seq {
			src = &marks[i]
		}
	}
	if src == nil {
		return fmt.Errorf("%w：找不到這個標記", ErrResolution)
	}
	var add []string
	var cmds []engine.Command
	failure := error(nil)
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		artifact := ""
		for _, n := range g.Nodes() {
			if n.Type == "Artifact" && src.Path() != "" && str(n.Attrs["path"]) == src.Path() {
				artifact = n.ID
			}
		}
		for _, b := range blocks {
			if n, ok := g.Node(b); !ok || n.Type != "Block" {
				failure = fmt.Errorf("%w：沒有這個積木", ErrResolution)
				return
			}
			if !contains(src.Blocks, b) {
				add = append(add, b)
			}
		}
		// The file is shared by the new blocks on the blueprint too.
		if src.Path() == "" || len(add) == 0 {
			return
		}
		if artifact == "" {
			artifact = ids.New()
			cmds = append(cmds, command(engine.CreateNode, 0, map[string]any{"id": artifact, "type": "Artifact", "attrs": map[string]any{"name": src.Path(), "path": src.Path(), "resolver": "gocode"}}))
		}
		for _, b := range add {
			if !linked(g, b, artifact) {
				cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "shares", "from": b, "to": artifact}))
			}
		}
	})
	if failure != nil {
		return failure
	}
	if len(add) == 0 {
		return nil
	}
	f := map[string]any{}
	for k, v := range src.Fields {
		f[k] = v
	}
	f["blocks"], f["of"], f["note"] = add, src.Seq, "使用者補標：這個改動也屬於這些積木"
	delete(f, "block")
	raw, _ := json.Marshal(f)
	if _, err := p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "ChangeMarked", Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw}}); err != nil {
		return err
	}
	if len(cmds) > 0 {
		_, err = p.Engine.Execute(ctx, events.ActorUser, cmds)
	}
	return err
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func linked(g *graph.Graph, block, artifact string) bool {
	for _, e := range g.Edges() {
		if e.From == block && e.To == artifact && (e.Type == "binds" || e.Type == "shares") {
			return true
		}
	}
	return false
}

// Shared is a change marked to the block being removed and to blocks outside
// it: those features contain it too, so it cannot go with the block.
type Shared struct {
	Path    string   `json:"path,omitempty"`
	Command string   `json:"command,omitempty"`
	Others  []string `json:"others"` // block ids outside the removed block
	Names   []string `json:"names"`  // their names
}

func (s Shared) what() string {
	if s.Path != "" {
		return s.Path
	}
	return "指令 " + s.Command
}

// subtree is a block and every feature inside it.
func subtree(g *graph.Graph, id string) map[string]bool {
	out := map[string]bool{id: true}
	parents := g.Parents()
	for _, n := range g.Nodes() {
		for cur, i := n.ID, 0; cur != "" && i < 64; i++ {
			if cur == id {
				out[n.ID] = true
				break
			}
			cur = parents[cur]
		}
	}
	return out
}

// RemovalCheck lists what removing a block would take away from other
// features: changes marked to it and to blocks outside it, and code it binds
// that other blocks share.
func RemovalCheck(ctx context.Context, p Project, id string) ([]Shared, error) {
	marks, err := ReadMarks(ctx, p.Engine.Log())
	if err != nil {
		return nil, err
	}
	byKey := map[string]*Shared{}
	var keys []string
	add := func(path, cmd string, others []string) {
		key := path + "\x00" + cmd
		s, ok := byKey[key]
		if !ok {
			s = &Shared{Path: path, Command: cmd}
			byKey[key] = s
			keys = append(keys, key)
		}
		s.Others = union(s.Others, others)
	}
	var failure error
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		n, ok := g.Node(id)
		if !ok || n.Type != "Block" {
			failure = fmt.Errorf("%w：找不到這個積木", ErrResolution)
			return
		}
		inside := subtree(g, id)
		for _, m := range marks {
			if m.Reverted() {
				continue // taken back: nothing left to share
			}
			var in, out []string
			for _, b := range m.Blocks {
				if _, exists := g.Node(b); !exists {
					continue // a block removed earlier
				}
				if inside[b] {
					in = append(in, b)
				} else {
					out = append(out, b)
				}
			}
			if len(in) > 0 && len(out) > 0 {
				add(m.Path(), m.Command(), out)
			}
		}
		// Code bound inside and shared from outside (or the other way round).
		users := map[string][]string{} // artifact -> outside blocks
		insideArtifacts := map[string]bool{}
		for _, e := range g.Edges() {
			if e.Type != "binds" && e.Type != "shares" {
				continue
			}
			if inside[e.From] {
				insideArtifacts[e.To] = true
			} else if b, ok := g.Node(e.From); ok && b.Type == "Block" {
				users[e.To] = union(users[e.To], []string{e.From})
			}
		}
		var insidePaths []string
		for a := range insideArtifacts {
			if art, ok := g.Node(a); ok {
				insidePaths = append(insidePaths, str(art.Attrs["path"]))
			}
		}
		// Within: the same path, or a file inside a folder the block binds.
		within := func(path string) bool {
			for _, p := range insidePaths {
				if path == p || strings.HasPrefix(path, p+"/") {
					return true
				}
			}
			return false
		}
		for a, others := range users {
			if art, ok := g.Node(a); ok && (insideArtifacts[a] || within(str(art.Attrs["path"]))) {
				add(str(art.Attrs["path"]), "", others)
			}
		}
		for _, k := range keys {
			s := byKey[k]
			sort.Strings(s.Others)
			for _, o := range s.Others {
				if b, ok := g.Node(o); ok {
					s.Names = append(s.Names, str(b.Attrs["name"]))
				}
			}
		}
	})
	if failure != nil {
		return nil, failure
	}
	sort.Strings(keys)
	out := []Shared{}
	for _, k := range keys {
		out = append(out, *byKey[k])
	}
	return out, nil
}

// Removal answers (spec 5.3: the user decides by question).
const (
	RemovalKeep = "保留這個積木"
	RemovalMove = "移除積木，共用的部分改由其他積木擁有（不刪程式碼）"
	RemovalAI   = "交給 AI 提出拆分提案"
)

// RequestRemoval is the user asking to remove a block. With nothing shared
// it is removed right away. Otherwise a question asks first: the shared
// changes are contained by other features and cannot simply go.
func RequestRemoval(ctx context.Context, p Project, id string) (question string, shared []Shared, err error) {
	shared, err = RemovalCheck(ctx, p, id)
	if err != nil {
		return "", nil, err
	}
	if len(shared) == 0 {
		return "", shared, removeBlock(ctx, p, id, nil)
	}
	var name string
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		if n, ok := g.Node(id); ok {
			name = str(n.Attrs["name"])
		}
	})
	var lines []string
	for _, s := range shared {
		lines = append(lines, fmt.Sprintf("%s（也屬於「%s」）", s.what(), strings.Join(s.Names, "」「")))
	}
	question = ids.New()
	_, err = p.Engine.Execute(ctx, events.ActorUser, []engine.Command{
		command(engine.CreateNode, 0, map[string]any{"id": question, "type": "Question", "attrs": map[string]any{
			"kind": "removal", "block": id, "status": "open", "shared": shared,
			"text":    fmt.Sprintf("要移除「%s」，但有 %d 個改動也被其他功能包含，不能跟著移除：%s。要怎麼做？", name, len(shared), strings.Join(lines, "；")),
			"options": []string{RemovalKeep, RemovalMove, RemovalAI},
		}}),
		command(engine.CreateEdge, 0, map[string]any{"type": "asks_about", "from": question, "to": id}),
	})
	return question, shared, err
}

// AnswerRemoval applies the user's answer to a removal question. For
// RemovalAI it returns the request to hand to the planner.
func AnswerRemoval(ctx context.Context, p Project, questionID, answer string) (request string, err error) {
	d, ok := p.Engine.Projection().Detail(questionID)
	if !ok || d.Node.Attrs["kind"] != "removal" {
		return "", fmt.Errorf("%w：這不是移除積木的問題", ErrResolution)
	}
	if d.Node.Attrs["status"] == "answered" {
		return "", fmt.Errorf("%w：這個問題已經回答過了", ErrState)
	}
	block := str(d.Node.Attrs["block"])
	if err := Answer(ctx, p.Engine, questionID, answer); err != nil {
		return "", err
	}
	switch answer {
	case RemovalMove:
		shared, err := RemovalCheck(ctx, p, block) // the state may have changed since the question
		if err != nil {
			return "", err
		}
		return "", removeBlock(ctx, p, block, shared)
	case RemovalAI:
		var name string
		p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
			if n, ok := g.Node(block); ok {
				name = str(n.Attrs["name"])
			}
		})
		return fmt.Sprintf("我想移除「%s」，但它有改動也被其他功能包含：%v。請提出拆分的提案：把共用的部分歸到真正使用它的功能（必要時修改程式碼），讓「%s」可以安全移除。", name, d.Node.Attrs["text"], name), nil
	}
	return "", nil // kept, or the user's own words: nothing is removed
}

// removeBlock removes a block and the features in it, after the check.
// Shared code passes to the other blocks; no code is deleted.
func removeBlock(ctx context.Context, p Project, id string, shared []Shared) error {
	var cmds []engine.Command
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		inside := subtree(g, id)
		artifacts := map[string]string{}
		for _, n := range g.Nodes() {
			if n.Type == "Artifact" {
				artifacts[str(n.Attrs["path"])] = n.ID
			}
		}
		owned := func(a string) bool {
			for _, e := range g.Edges() {
				if e.Type == "binds" && e.To == a && !inside[e.From] {
					return true
				}
			}
			return false
		}
		for _, s := range shared {
			if s.Path == "" || len(s.Others) == 0 {
				continue
			}
			to := s.Others[0]
			aid, ok := artifacts[s.Path]
			if !ok {
				aid = ids.New()
				artifacts[s.Path] = aid
				cmds = append(cmds, command(engine.CreateNode, 0, map[string]any{"id": aid, "type": "Artifact", "attrs": map[string]any{"name": s.Path, "path": s.Path, "resolver": "gocode"}}))
			} else if owned(aid) {
				continue
			}
			// The other block now owns it instead of sharing it.
			for _, e := range g.Edges() {
				if e.Type == "shares" && e.From == to && e.To == aid {
					cmds = append(cmds, command(engine.RemoveEdge, 0, map[string]any{"id": e.ID}))
				}
			}
			cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "binds", "from": to, "to": aid}))
		}
		var nodes []*graph.Node
		for nid := range inside {
			if n, ok := g.Node(nid); ok {
				nodes = append(nodes, n)
			}
		}
		sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
		for _, n := range nodes {
			// The guard lets a block go only after this check (policy.Guard).
			cmds = append(cmds,
				command(engine.UpdateNode, n.Revision, map[string]any{"id": n.ID, "attrs": map[string]any{"removal": "checked"}}),
				command(engine.RemoveNode, n.Revision+1, map[string]any{"id": n.ID}),
			)
		}
	})
	if len(cmds) == 0 {
		return errors.New("沒有東西可以移除")
	}
	_, err := p.Engine.Execute(ctx, events.ActorUser, cmds)
	return err
}
