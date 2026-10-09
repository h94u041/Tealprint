package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
)

// Rolling back one block (spec 8): every change marked to it (and to the
// features inside it) is taken back. Two ways, the user's choice:
//   - directly: each change's diff is applied in reverse to the file as it is
//     now, so changes other blocks made to the same file stay; what no longer
//     matches is a conflict, left for the user (or the AI);
//   - by the AI: a 施工 request locked to the block, with its changes listed;
//     the usual rules for going beyond the block apply.
// Changes also contained by other features, the same batch's changes to other
// blocks, and the blocks that depend on this one are shown first.

// RollbackPlan is what rolling a block back involves.
type RollbackPlan struct {
	Block      string         `json:"block"`
	Name       string         `json:"name"`
	Marks      []RollbackMark `json:"marks"`      // its changes, newest first
	BatchMarks []RollbackMark `json:"batchMarks"` // the same batches' changes to other blocks
	Dependents []string       `json:"dependents"` // names of blocks built on it
}

// RollbackMark is one change that would be taken back.
type RollbackMark struct {
	Seq       int64    `json:"seq"`
	Label     string   `json:"label"`
	Op        string   `json:"op"`
	Path      string   `json:"path,omitempty"`
	Blocks    []string `json:"blocks"`
	Shared    bool     `json:"shared"`    // also contained by a feature outside this block
	Automatic bool     `json:"automatic"` // can be taken back directly (not a command)
}

// PlanRollback lists what rolling a block back involves.
func PlanRollback(ctx context.Context, p Project, blockID string) (RollbackPlan, error) {
	plan := RollbackPlan{Block: blockID, Marks: []RollbackMark{}, BatchMarks: []RollbackMark{}, Dependents: []string{}}
	var inside map[string]bool
	var names map[string]string
	found := false
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		n, ok := g.Node(blockID)
		if !ok || n.Type != "Block" {
			return
		}
		found = true
		plan.Name = str(n.Attrs["name"])
		inside = subtree(g, blockID)
		names = map[string]string{}
		for _, x := range g.Nodes() {
			names[x.ID] = str(x.Attrs["name"])
		}
		for _, e := range g.Edges() {
			if e.Type == "depends_on" && inside[e.To] && !inside[e.From] {
				plan.Dependents = append(plan.Dependents, names[e.From])
			}
		}
	})
	if !found {
		return plan, fmt.Errorf("%w：找不到這個積木", ErrResolution)
	}
	sort.Strings(plan.Dependents)
	marks, err := ReadMarks(ctx, p.Engine.Log())
	if err != nil {
		return plan, err
	}
	batches := map[string]bool{}
	mine := map[int64]bool{}
	for i := len(marks) - 1; i >= 0; i-- {
		m := marks[i]
		if m.Reverted() || !touches(m.Blocks, inside) {
			continue
		}
		rm := rollbackMark(m)
		rm.Shared = !allIn(m.Blocks, inside)
		plan.Marks = append(plan.Marks, rm)
		mine[m.Seq] = true
		if m.ChangeSet != "" {
			batches[m.ChangeSet] = true
		}
	}
	for i := len(marks) - 1; i >= 0; i-- {
		m := marks[i]
		if m.Reverted() || mine[m.Seq] || m.ChangeSet == "" || !batches[m.ChangeSet] {
			continue
		}
		plan.BatchMarks = append(plan.BatchMarks, rollbackMark(m))
	}
	return plan, nil
}

func rollbackMark(m MarkRecord) RollbackMark {
	op := str(m.Fields["op"])
	return RollbackMark{Seq: m.Seq, Label: m.Label(), Op: op, Path: m.Path(), Blocks: m.Blocks,
		Automatic: m.Path() != "" && (op == OpAdd || op == OpModify || op == OpDelete || op == opBaseline)}
}

func touches(blocks []string, inside map[string]bool) bool {
	for _, b := range blocks {
		if inside[b] {
			return true
		}
	}
	return false
}

func allIn(blocks []string, inside map[string]bool) bool {
	for _, b := range blocks {
		if !inside[b] {
			return false
		}
	}
	return true
}

// RollbackChoice is what the user chose to take back directly.
type RollbackChoice struct {
	Shared bool `json:"shared"` // also the changes other features contain
	Batch  bool `json:"batch"`  // also the same batches' changes to other blocks
}

// RollbackConflict is a change that could not be taken back directly.
type RollbackConflict struct {
	Seq    int64  `json:"seq"`
	Label  string `json:"label"`
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason"`
}

// RollbackResult is how a direct rollback went.
type RollbackResult struct {
	Reverted  int                `json:"reverted"`
	Conflicts []RollbackConflict `json:"conflicts"`
}

// RollbackDirect takes a block's changes back by applying their diffs in
// reverse, newest first. What no longer matches is left as a conflict.
func RollbackDirect(ctx context.Context, p Project, blockID string, choice RollbackChoice) (RollbackResult, error) {
	res := RollbackResult{Conflicts: []RollbackConflict{}}
	plan, err := PlanRollback(ctx, p, blockID)
	if err != nil {
		return res, err
	}
	chosen := map[int64]bool{}
	for _, m := range plan.Marks {
		if !m.Shared || choice.Shared {
			chosen[m.Seq] = true
		} else {
			res.Conflicts = append(res.Conflicts, RollbackConflict{Seq: m.Seq, Label: m.Label, Path: m.Path, Reason: "也被其他功能包含，你選擇保留"})
		}
	}
	if choice.Batch {
		for _, m := range plan.BatchMarks {
			chosen[m.Seq] = true
		}
	}
	marks, err := ReadMarks(ctx, p.Engine.Log())
	if err != nil {
		return res, err
	}
	var drafts []events.Draft
	var touched []string
	for i := len(marks) - 1; i >= 0; i-- { // newest first
		m := marks[i]
		if !chosen[m.Seq] {
			continue
		}
		if str(m.Fields["parameter"]) != "" {
			if err := revertParameter(ctx, p, &m); err != nil {
				res.Conflicts = append(res.Conflicts, RollbackConflict{Seq: m.Seq, Label: m.Label(), Path: m.Path(), Reason: err.Error()})
			} else {
				res.Reverted++
			}
			continue
		}
		if reason := undo(ctx, p, m); reason != "" {
			res.Conflicts = append(res.Conflicts, RollbackConflict{Seq: m.Seq, Label: m.Label(), Path: m.Path(), Reason: reason})
			continue
		}
		res.Reverted++
		touched = append(touched, m.Path())
		raw, _ := json.Marshal(map[string]any{"of": m.Seq, "path": m.Path(), "changeSet": m.ChangeSet, "rollback": blockID})
		drafts = append(drafts, events.Draft{ID: ids.New(), Type: "ChangeReverted", Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw})
	}
	if len(drafts) > 0 {
		if _, err := p.Engine.Record(ctx, drafts); err != nil {
			return res, err
		}
	}
	if err := afterFiles(ctx, p, touched); err != nil {
		return res, err
	}
	return res, AdvanceBaseline(ctx, p, touched, "回滾積木")
}

// undo applies one change in reverse to the file as it is now; it returns
// why it could not ("" when it did).
func undo(ctx context.Context, p Project, m MarkRecord) string {
	path := m.Path()
	if path == "" {
		return "指令的效果無法直接撤回，請交給 AI"
	}
	full := filepath.Join(p.Root, filepath.FromSlash(path))
	detail := markText(ctx, p.Objects, m)
	if strings.HasPrefix(detail, "（前面 ") {
		return "紀錄的改動太長被截斷，無法安全地直接撤回，請交給 AI"
	}
	current, err := os.ReadFile(full)
	exists := err == nil
	switch str(m.Fields["op"]) {
	case OpAdd:
		if !exists {
			return "" // already gone
		}
		if normalize(current) != normalize([]byte(detail)) && strings.TrimSpace(normalize(current)) != strings.TrimSpace(detail) {
			return "新增之後檔案又被改過，直接刪除會丟掉之後的改動"
		}
		if err := os.Remove(full); err != nil {
			return err.Error()
		}
	case OpDelete:
		if exists {
			return "這個檔案已經又出現了"
		}
		content := strings.TrimPrefix(detail, "刪除前的內容：\n")
		if content == "刪除了二進位檔" || content == "" {
			return "沒有記下刪除前的內容，請交給 AI"
		}
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			return err.Error()
		}
	case OpModify, opBaseline:
		if !exists {
			return "檔案已經不在"
		}
		if str(m.Fields["op"]) == opBaseline {
			return "「接受現況」沒有記下之前的樣子，請交給 AI"
		}
		next, ok := reversePatch(string(current), detail)
		if !ok {
			return "這段之後又被改過，對不上了"
		}
		if err := os.WriteFile(full, []byte(next), 0o644); err != nil {
			return err.Error()
		}
	default:
		return "指令的效果無法直接撤回，請交給 AI"
	}
	return ""
}

// reversePatch takes a diff back out of a text: where the diff's new side
// (context and added lines) appears exactly once, it becomes the old side.
func reversePatch(text, diff string) (string, bool) {
	crlf := strings.Contains(text, "\r\n")
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var oldSide, newSide []string
	for _, l := range strings.Split(strings.ReplaceAll(diff, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(l, "--- "), strings.HasPrefix(l, "+++ "), strings.HasPrefix(l, "@@"), l == "":
		case strings.HasPrefix(l, "+"):
			newSide = append(newSide, l[1:])
		case strings.HasPrefix(l, "-"):
			oldSide = append(oldSide, l[1:])
		case strings.HasPrefix(l, " "):
			oldSide = append(oldSide, l[1:])
			newSide = append(newSide, l[1:])
		}
	}
	if len(newSide) == 0 {
		return text, false // nothing to find it by
	}
	at := -1
	for i := 0; i+len(newSide) <= len(lines); i++ {
		match := true
		for j, l := range newSide {
			if lines[i+j] != l {
				match = false
				break
			}
		}
		if match {
			if at >= 0 {
				return text, false // more than one place: ambiguous
			}
			at = i
		}
	}
	if at < 0 {
		return text, false
	}
	out := append(append(append([]string{}, lines[:at]...), oldSide...), lines[at+len(newSide):]...)
	joined := strings.Join(out, "\n")
	if crlf {
		joined = strings.ReplaceAll(joined, "\n", "\r\n")
	}
	return joined, true
}

// afterFiles keeps the blueprint true to files that are gone: no block claims them.
func afterFiles(ctx context.Context, p Project, paths []string) error {
	var cmds []engine.Command
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type != "Artifact" {
				continue
			}
			path := str(n.Attrs["path"])
			if !contains(paths, path) {
				continue
			}
			if _, err := os.Stat(filepath.Join(p.Root, filepath.FromSlash(path))); errors.Is(err, os.ErrNotExist) {
				cmds = append(cmds, command(engine.RemoveNode, n.Revision, map[string]any{"id": n.ID}))
			}
		}
	})
	if len(cmds) == 0 {
		return nil
	}
	_, err := p.Engine.Execute(ctx, events.ActorUser, cmds)
	return err
}

// RollbackRequest is the request that hands a block's rollback to the AI.
func RollbackRequest(plan RollbackPlan, choice RollbackChoice) string {
	var b strings.Builder
	fmt.Fprintf(&b, "回滾「%s」：把標記到這個積木（含內部功能）的改動撤回，讓程式碼回到這些改動之前的樣子。", plan.Name)
	b.WriteString("同一個檔案裡其他功能的改動要保留；撤不乾淨的地方說明原因。要撤回的改動：\n")
	for _, m := range plan.Marks {
		if m.Shared && !choice.Shared {
			continue
		}
		fmt.Fprintf(&b, "- #%d %s（%s %s）\n", m.Seq, m.Label, m.Op, m.Path)
	}
	if choice.Batch {
		for _, m := range plan.BatchMarks {
			fmt.Fprintf(&b, "- #%d %s（同一批次，%s %s）\n", m.Seq, m.Label, m.Op, m.Path)
		}
	}
	if len(plan.Dependents) > 0 {
		fmt.Fprintf(&b, "注意：%s 依賴這個積木，回滾後要檢查它們是否還能運作。\n", strings.Join(plan.Dependents, "、"))
	}
	return b.String()
}
