// Package build runs construction (spec 7): it hands an approved ChangeSet to
// a Builder capability (Claude Code), checks the result against the blueprint,
// and records everything. Results stay provisional until the user confirms.
package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"tealprint/internal/drift"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/memory"
	"tealprint/internal/policy"
	"tealprint/internal/store"
)

// MaxAttempts is how often an implementation error is retried (spec 19 proposal).
const MaxAttempts = 3

// Job is what a builder gets for one attempt.
type Job struct {
	Root     string
	Prompt   string
	MCPURL   string
	MCPToken string
}

// Action is one thing the builder did, for the action stream.
type Action struct {
	Kind    string `json:"kind"` // tool, text, result, error
	Tool    string `json:"tool,omitempty"`
	Summary string `json:"summary"`
}

// Outcome is how a builder run ended.
type Outcome struct {
	Summary string `json:"summary"`
	Failed  bool   `json:"failed"`
}

// Builder is the Builder capability (spec 3.4): Claude Code today, replaceable.
type Builder interface {
	Name() string
	Build(ctx context.Context, job Job, onAction func(Action)) (Outcome, error)
}

// Project is what construction needs of an opened project.
type Project struct {
	ID      string
	Root    string
	Engine  *engine.Engine
	Objects store.Objects
	Scan    func() (drift.Code, error)
}

// Tokens issues and revokes builder identity tokens.
type Tokens interface {
	IssueToken(actor, projectID string) string
	RevokeToken(token string)
}

// Runner runs constructions, one at a time per project.
type Runner struct {
	Builder Builder
	Tokens  Tokens
	// MCPURL returns the MCP endpoint of a project.
	MCPURL func(projectID string) string
	// TestCommand returns the test command for a project root, or nil.
	TestCommand func(root string) []string

	mu    sync.Mutex
	locks map[string]*sync.Mutex
	// active maps project id -> the ChangeSet being built, for MCP context.
	active map[string]string
}

// Active returns the ChangeSet being built in a project.
func (r *Runner) Active(projectID string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.active[projectID]
	return id, ok
}

func (r *Runner) lock(projectID string) *sync.Mutex {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.locks == nil {
		r.locks = map[string]*sync.Mutex{}
		r.active = map[string]string{}
	}
	if r.locks[projectID] == nil {
		r.locks[projectID] = &sync.Mutex{}
	}
	return r.locks[projectID]
}

func (r *Runner) setActive(projectID, csID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if csID == "" {
		delete(r.active, projectID)
	} else {
		r.active[projectID] = csID
	}
}

// Result is what a construction recorded on its ChangeSet.
type Result struct {
	ChangedFiles []string          `json:"changedFiles"`
	OutOfScope   map[string]string `json:"outOfScope"` // file -> owning block name
	Unowned      []string          `json:"unowned"`
	Tests        TestResult        `json:"tests"`
	Drift        DriftSummary      `json:"drift"`
	Adopted      int               `json:"adopted"` // provisional blocks made for unowned code
	Attempts     int               `json:"attempts"`
	Summary      string            `json:"summary"`
	Snapshot     string            `json:"snapshot"` // object hash of the Snapshot
	Error        string            `json:"error,omitempty"`
}

// TestResult is the project's test run after construction.
type TestResult struct {
	Ran            bool     `json:"ran"`
	Command        []string `json:"command,omitempty"`
	Passed         bool     `json:"passed"`
	Classification string   `json:"classification,omitempty"` // implementation, environment
	Output         string   `json:"output,omitempty"`         // object hash of the full output
	Tail           string   `json:"tail,omitempty"`
}

// DriftSummary counts drift findings after construction.
type DriftSummary struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
}

// Build runs an approved ChangeSet to completion. It never returns before the
// ChangeSet is marked built or failed (unless the ChangeSet cannot be read).
func (r *Runner) Build(ctx context.Context, p Project, csID string) error {
	l := r.lock(p.ID)
	l.Lock()
	defer l.Unlock()
	r.setActive(p.ID, csID)
	defer r.setActive(p.ID, "")

	cs, ok := p.Engine.Projection().Detail(csID)
	if !ok || cs.Node.Type != "ChangeSet" {
		return fmt.Errorf("build: unknown ChangeSet %s", csID)
	}
	if cs.Node.Attrs["status"] != policy.StatusApproved {
		return fmt.Errorf("build: ChangeSet %s is %v, not approved", csID, cs.Node.Attrs["status"])
	}
	if err := r.set(ctx, p, csID, map[string]any{"status": policy.StatusBuilding, "startedAt": time.Now().UTC().Format(time.RFC3339)}); err != nil {
		return err
	}

	res, err := r.run(ctx, p, csID)
	status := policy.StatusBuilt
	if err != nil {
		res.Error = err.Error()
		status = policy.StatusFailed
	} else if res.Tests.Ran && !res.Tests.Passed {
		status = policy.StatusFailed
	}
	r.progress(ctx, p, csID, "done", 1, statusMessage(status))
	return r.set(ctx, p, csID, map[string]any{"status": status, "result": res, "finishedAt": time.Now().UTC().Format(time.RFC3339)})
}

func statusMessage(status string) string {
	if status == policy.StatusBuilt {
		return "施工完成，等你確認"
	}
	return "施工沒有成功，請看結果"
}

func (r *Runner) run(ctx context.Context, p Project, csID string) (Result, error) {
	res := Result{OutOfScope: map[string]string{}, ChangedFiles: []string{}, Unowned: []string{}}

	r.progress(ctx, p, csID, "snapshot", 0.05, "記下施工前的狀態")
	snap, err := TakeSnapshot(ctx, p.Root, p.Objects)
	if err != nil {
		return res, err
	}
	raw, _ := json.Marshal(snap)
	if res.Snapshot, err = p.Objects.PutObject(ctx, raw); err != nil {
		return res, err
	}

	task, scope, used := TaskPrompt(p, csID)
	if err := r.set(ctx, p, csID, map[string]any{"memoryUsed": used, "snapshot": res.Snapshot}); err != nil {
		return res, err
	}

	token := r.Tokens.IssueToken(events.ActorClaudeCode, p.ID)
	defer r.Tokens.RevokeToken(token)

	prompt := task
	for attempt := 1; attempt <= MaxAttempts; attempt++ {
		res.Attempts = attempt
		r.progress(ctx, p, csID, "builder", 0.1+0.6*float64(attempt-1)/MaxAttempts, fmt.Sprintf("%s 施工中（第 %d 次）", r.Builder.Name(), attempt))
		outcome, err := r.Builder.Build(ctx, Job{Root: p.Root, Prompt: prompt, MCPURL: r.MCPURL(p.ID), MCPToken: token}, func(a Action) {
			r.action(ctx, p, csID, attempt, a)
		})
		if err != nil {
			return res, fmt.Errorf("施工者無法執行：%w", err)
		}
		res.Summary = outcome.Summary
		if outcome.Failed {
			return res, fmt.Errorf("施工者回報失敗：%s", outcome.Summary)
		}

		r.progress(ctx, p, csID, "tests", 0.75, "執行測試")
		res.Tests = r.test(ctx, p)
		if !res.Tests.Ran || res.Tests.Passed || res.Tests.Classification != "implementation" || attempt == MaxAttempts {
			break
		}
		// Only implementation errors are retried; everything else stops (spec 7.8).
		r.progress(ctx, p, csID, "retry", 0.75, "測試失敗（實作錯誤），自動重試")
		prompt = task + "\n\n## 上一次施工後測試失敗\n請修正程式碼讓測試通過。不要為了通過而修改或刪除測試，除非測試本身與這次的完成條件矛盾；遇到這種情況請用 raise_decision_required 提出。\n\n```\n" + res.Tests.Tail + "\n```\n"
	}

	r.progress(ctx, p, csID, "checks", 0.9, "比對變更與積木圖")
	changed, err := Changed(ctx, p.Root, snap)
	if err != nil {
		return res, err
	}
	res.ChangedFiles = changed
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		owners := drift.Owners(g, changed)
		parents := g.Parents()
		for _, f := range changed {
			owner, ok := owners[f]
			if !ok {
				res.Unowned = append(res.Unowned, f)
				continue
			}
			if !inScope(owner, scope, parents) {
				name := owner
				if n, ok := g.Node(owner); ok {
					name, _ = n.Attrs["name"].(string)
				}
				res.OutOfScope[f] = name
			}
		}
	})
	// Code that no block owns gets a provisional block (spec 9).
	if n, err := Adopt(ctx, p); err == nil {
		res.Adopted = n
	}
	if p.Scan != nil {
		if code, err := p.Scan(); err == nil {
			var report drift.Report
			p.Engine.Projection().Read(func(g *graph.Graph, _ int64) { report = drift.Check(g, code) })
			res.Drift = DriftSummary{Errors: report.Errors, Warnings: report.Warnings}
		}
	}
	return res, nil
}

func inScope(block string, scope map[string]bool, parents map[string]string) bool {
	for cur, n := block, 0; cur != "" && n < 64; n++ {
		if scope[cur] {
			return true
		}
		cur = parents[cur]
	}
	return false
}

// TaskPrompt builds the builder's task: the ChangeSet, the blocks in scope
// with their code, definitions, relevant memory, and the harness rules.
func TaskPrompt(p Project, csID string) (string, map[string]bool, []string) {
	var b strings.Builder
	scope := map[string]bool{}
	var used []string
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		cs, _ := g.Node(csID)
		a := cs.Attrs
		fmt.Fprintf(&b, "# 施工任務（由 TealPrint 管理）\n\n目標：%v\n\n## 要修改的積木\n", a["goal"])
		for _, it := range list(a["items"]) {
			id, _ := it["block"].(string)
			scope[id] = true
			fmt.Fprintf(&b, "- %s（修改程度：%v）：%v；完成後狀態：%v\n", blockLine(g, id), it["degree"], it["summary"], it["targetStatus"])
		}
		for _, id := range strs(a["createdBlocks"]) {
			scope[id] = true
			fmt.Fprintf(&b, "- 新功能 %s\n", blockLine(g, id))
		}
		if done := strs(a["doneWhen"]); len(done) > 0 {
			b.WriteString("\n## 完成條件\n")
			for _, d := range done {
				fmt.Fprintf(&b, "- %s\n", d)
			}
		}
		var scopeIDs []string
		for id := range scope {
			scopeIDs = append(scopeIDs, id)
		}
		sort.Strings(scopeIDs)
		mems := memory.Relevant(g, scopeIDs)
		if len(mems) > 0 {
			b.WriteString("\n## 必須遵守的工程記憶\n")
			for _, m := range mems {
				fmt.Fprintf(&b, "- [%s] %s\n", m.Type, m.Text)
				used = append(used, m.ID)
			}
		}
		var defs []string
		for _, n := range g.Nodes() {
			if n.Type == "Definition" && !n.Provisional {
				defs = append(defs, fmt.Sprintf("- %v：%v", n.Attrs["name"], n.Attrs["meaning"]))
			}
		}
		if len(defs) > 0 {
			b.WriteString("\n## 名詞表（只用這些名詞的這個意思）\n" + strings.Join(defs, "\n") + "\n")
		}
	})
	b.WriteString(rules)
	if used == nil {
		used = []string{}
	}
	return b.String(), scope, used
}

const rules = `
## 規則（TealPrint harness）
- 只修改上面列出的積木所對應的功能；改到範圍外的程式碼會被記錄並提示使用者。
- 不要發明新的抽象或新的名詞。缺東西時，呼叫 MCP 工具 raise_blueprint_gap，列出可能的做法；不確定需求的意思時，呼叫 raise_decision_required。
- 需要新名詞時，呼叫 propose_definition。
- 發現值得記住的工程事實時，呼叫 add_note（會成為待確認的記憶）。
- 可以用 get_task_context、list_blocks、get_definitions 查詢積木圖。
- 完成後用 report_progress 簡短回報做了什麼。
- 這次施工結束後，TealPrint 會跑測試、比對變更與積木圖，結果由使用者確認。
`

func blockLine(g *graph.Graph, id string) string {
	n, ok := g.Node(id)
	if !ok {
		return id
	}
	line := fmt.Sprintf("「%v」（%v）", n.Attrs["name"], n.Attrs["description"])
	var paths []string
	for _, e := range g.Edges() {
		if e.From == id && (e.Type == "binds" || e.Type == "shares") {
			if a, ok := g.Node(e.To); ok {
				paths = append(paths, fmt.Sprint(a.Attrs["path"]))
			}
		}
	}
	if len(paths) > 0 {
		line += " 程式碼：" + strings.Join(paths, "、")
	}
	return line
}

func (r *Runner) test(ctx context.Context, p Project) TestResult {
	var cmdline []string
	if r.TestCommand != nil {
		cmdline = r.TestCommand(p.Root)
	}
	if len(cmdline) == 0 {
		return TestResult{}
	}
	tctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(tctx, cmdline[0], cmdline[1:]...)
	cmd.Dir = p.Root
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	res := TestResult{Ran: true, Command: cmdline, Passed: err == nil}
	if h, perr := p.Objects.PutObject(ctx, out.Bytes()); perr == nil {
		res.Output = h
	}
	res.Tail = tail(out.String(), 4000)
	if err != nil {
		res.Classification = "implementation"
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || strings.Contains(out.String(), "is not recognized") || strings.Contains(out.String(), "command not found") {
			res.Classification = "environment"
		}
	}
	return res
}

func (r *Runner) set(ctx context.Context, p Project, csID string, attrs map[string]any) error {
	for i := 0; i < 3; i++ {
		d, ok := p.Engine.Projection().Detail(csID)
		if !ok {
			return fmt.Errorf("build: ChangeSet %s disappeared", csID)
		}
		raw, _ := json.Marshal(map[string]any{"id": csID, "attrs": attrs})
		_, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{{Type: engine.UpdateNode, ExpectedRevision: d.Node.Revision, Payload: raw}})
		if !errors.Is(err, engine.ErrConflict) {
			return err
		}
	}
	return fmt.Errorf("build: ChangeSet %s keeps changing", csID)
}

func (r *Runner) progress(ctx context.Context, p Project, csID, step string, value float64, message string) {
	raw, _ := json.Marshal(map[string]any{"changeSet": csID, "step": step, "progress": value, "message": message})
	p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "BuildProgress", Stream: events.StreamAction, Actor: events.ActorTealPrint, Payload: raw}})
}

func (r *Runner) action(ctx context.Context, p Project, csID string, attempt int, a Action) {
	raw, _ := json.Marshal(map[string]any{"changeSet": csID, "attempt": attempt, "kind": a.Kind, "tool": a.Tool, "summary": tail(a.Summary, 500)})
	p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "ToolActionRecorded", Stream: events.StreamAction, Actor: events.ActorClaudeCode, Payload: raw}})
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

func list(v any) []map[string]any {
	arr, _ := v.([]any)
	out := make([]map[string]any, 0, len(arr))
	for _, x := range arr {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func strs(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
