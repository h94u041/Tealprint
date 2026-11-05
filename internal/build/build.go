// Package build runs construction (spec 7): it hands an approved ChangeSet to
// a Builder capability (the built-in agent or Claude Code), checks the result against the blueprint,
// and records everything. Results stay provisional until the user confirms.
package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/h94u041/tig"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/hands"
	"tealprint/internal/ids"
	"tealprint/internal/llm"
	"tealprint/internal/mcpsrc"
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
	// Permit must be asked before every command the builder runs: TealPrint
	// decides (and may ask the user, which blocks until they answer).
	Permit func(ctx context.Context, command string) Permission
	// Writes says whether the builder may change files now ("" yes, else why
	// not: the read-only mode). Nil: it may.
	Writes func() string
	// Env is the environment for the builder's commands: no secrets.
	Env []string
	// Inbox hands over what the user said since the last turn.
	Inbox func() []llm.Message
	// Tuning is the effort and model to use now ("": the defaults).
	Tuning func() (effort, model string)
	// Ask puts a question to the user and waits for the answer.
	Ask func(ctx context.Context, q Ask) (string, error)
	// Declare adds an adjustable setting the builder found (provisional).
	Declare func(ctx context.Context, d ParameterDecl) (string, error)
	// Bind takes the builder's report of which intents the changes carried out
	// and which sentences say so. Nil: the project has not joined tig.
	Bind func(ctx context.Context, b Binding) error
	// Before is a file's content before this construction (and whether it existed),
	// for builders that mark changes after making them.
	Before func(path string) ([]byte, bool)
	// Sources are the project's MCP servers plugged in as reference (U8).
	Sources []mcpsrc.Source
	// Converse puts the builder's model calls on the conversation of what is
	// being built (a service like Claude Code keeps it); nil: call directly.
	Converse func(llm.Completer) llm.Completer
}

// Action is one thing the builder did, for the action stream.
type Action struct {
	Kind    string `json:"kind"` // tool, text, result, error, mark, usage
	Tool    string `json:"tool,omitempty"`
	Summary string `json:"summary"`
	// Detail is the full text (what the builder said, or a tool's result).
	Detail string `json:"detail,omitempty"`
	// Images are pictures in it (an image file the builder read).
	Images []llm.Image `json:"-"`
	// Usage and Model report one model call (Kind "usage").
	Usage *llm.Usage `json:"usage,omitempty"`
	Model string     `json:"model,omitempty"`
	// Billing is llm.BillingSubscription when a subscription paid for the call.
	Billing string `json:"billing,omitempty"`
	// Mark is an actual change (Kind "mark").
	Mark *Mark `json:"mark,omitempty"`
}

// Outcome is how a builder run ended.
type Outcome struct {
	Summary string `json:"summary"`
	Failed  bool   `json:"failed"`
}

// Builder is the Builder capability (spec 3.4): the built-in agent or Claude Code.
type Builder interface {
	Name() string
	Build(ctx context.Context, job Job, onAction func(Action)) (Outcome, error)
}

// actorOf is the identity a builder's changes are recorded under; builders
// that do not say are Claude Code.
// builderFor is the project's builder, or the runner's default.
func (r *Runner) builderFor(p Project) Builder {
	if p.Builder != nil {
		return p.Builder
	}
	return r.Builder
}

func actorOf(b Builder) string {
	if a, ok := b.(interface{ Actor() string }); ok {
		return a.Actor()
	}
	return events.ActorClaudeCode
}

// Project is what construction needs of an opened project.
type Project struct {
	// Builder is the project's own builder (nil: the runner's default).
	Builder Builder
	ID      string
	Root    string
	Engine  *engine.Engine
	Objects store.Objects
	// Skip are folder names that are not the project's files when it has no
	// Git (snapshots); Cache is a folder for caches that are safe to lose.
	Skip  []string
	Cache string
	// TigShared is a workspace's way to the project's tig objects ("": it has none).
	TigShared string
	// Hands are the project's rules for the builder's commands.
	Hands hands.Settings
	// Mode is the permission mode now (it can change during construction);
	// nil keeps Hands.Mode.
	Mode func() string
	// Parallel is how many constructions the project builds at once now
	// (並行施工); nil or 1: one at a time, in the project folder.
	Parallel func() int
	// Sources are the MCP servers the project plugs in as reference (U8).
	Sources []mcpsrc.Source
	// Remember stores a command the user allowed for good.
	Remember func(command string) error
	// Decide is set when the project is 暢通 (W1): the AI answers in the
	// user's place what would be asked (see decide.go). nil asks the user.
	Decide Decider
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
	// Converse puts a construction's model calls on the conversation of its
	// object (one block, or "" for the project); nil: no conversations.
	Converse func(p Project, object string, inner llm.Completer) llm.Completer
	// Terms judges whether a construction's changes use the glossary's terms
	// consistently (spec 9); nil: not checked.
	Terms llm.Completer
	// Finished is told when a construction ended (built, failed or stopped),
	// after its status is recorded; nil: nobody is told.
	Finished func(p Project, csID, goal, status string, stopped bool)

	mu sync.Mutex
	// locks keep a project's snapshots, merges and baseline one at a time.
	locks map[string]*sync.Mutex
	// active maps project id -> the ChangeSets being built, for MCP context.
	active map[string][]string
	// sessions are the running constructions' live controls, by ChangeSet.
	sessions map[string]*session
	// cancels stop a running construction (Stop), by ChangeSet.
	cancels map[string]running
	// slots are each project's running constructions (並行施工).
	slots map[string]*slots
	// tokens maps a builder's token -> the ChangeSet it works for.
	tokens map[string]string
	// building counts Build calls until they return (Busy).
	building int
	// wakes are closed when a construction of the project ends (施工鍊).
	wakes map[string]chan struct{}
}

// Active returns a ChangeSet being built in a project (the earliest started).
func (r *Runner) Active(projectID string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ids := r.active[projectID]; len(ids) > 0 {
		return ids[0], true
	}
	return "", false
}

// Building reports whether a ChangeSet of the project is being built now.
func (r *Runner) Building(projectID, csID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(r.active[projectID], csID)
}

// Busy reports whether any construction is running.
func (r *Runner) Busy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.building > 0
}

func (r *Runner) lock(projectID string) *sync.Mutex {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.locks == nil {
		r.locks = map[string]*sync.Mutex{}
	}
	if r.locks[projectID] == nil {
		r.locks[projectID] = &sync.Mutex{}
	}
	return r.locks[projectID]
}

// locked runs f holding the project's lock.
func (r *Runner) locked(projectID string, f func()) {
	l := r.lock(projectID)
	l.Lock()
	defer l.Unlock()
	f()
}

func (r *Runner) setActive(projectID, csID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active == nil {
		r.active = map[string][]string{}
	}
	if !slices.Contains(r.active[projectID], csID) {
		r.active[projectID] = append(r.active[projectID], csID)
	}
}

func (r *Runner) clearActive(projectID, csID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active[projectID] = slices.DeleteFunc(r.active[projectID], func(id string) bool { return id == csID })
	if len(r.active[projectID]) == 0 {
		delete(r.active, projectID)
	}
}

// Result is what a construction recorded on its ChangeSet.
type Result struct {
	ChangedFiles []string      `json:"changedFiles"`
	Tests        TestResult    `json:"tests"`
	Drift        DriftSummary  `json:"drift"`
	Terms        []TermFinding `json:"terms,omitempty"` // the changes' inconsistent use of terms (provisional)
	Marks        int           `json:"marks"`           // changes on record
	Attempts     int           `json:"attempts"`
	RetryHeld    string        `json:"retryHeld,omitempty"` // why an implementation error was not retried
	Summary      string        `json:"summary"`
	Snapshot     string        `json:"snapshot"` // object hash of the Snapshot
	// Outside are the files changed beyond the construction's set.
	Outside    []string    `json:"outside,omitempty"`
	Commits    []CommitRef `json:"commits,omitempty"`    // the tig commits it wrote
	DocsMarked []string    `json:"docsMarked,omitempty"` // the documents whose hashids it changed
	TigError   string      `json:"tigError,omitempty"`   // why the binding is incomplete
	Error      string      `json:"error,omitempty"`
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
	r.mu.Lock()
	r.building++
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.building--
		r.mu.Unlock()
	}()
	// 施工鍊: first what it needs is finished; the ones needing nothing go
	// first, as many at once as the project builds (並行施工).
	inPlace, ok := r.waitTurn(ctx, p, csID)
	if !ok {
		if err := ctx.Err(); err != nil {
			return err // the core is stopping
		}
		return fmt.Errorf("%w: %s is no longer approved (withdrawn while waiting its turn)", ErrState, csID)
	}
	defer r.woken(p.ID) // after its place is free: the waiting ones look again
	defer r.give(p.ID)
	r.setActive(p.ID, csID)
	if cs, ok := p.Engine.Projection().Detail(csID); ok {
		r.openSession(csID, str(cs.Node.Attrs["effort"]), str(cs.Node.Attrs["model"]))
	}
	defer r.closeSession(csID)
	defer r.clearActive(p.ID, csID)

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

	runCtx, cancel := context.WithCancelCause(ctx)
	r.setCancel(p.ID, csID, cancel)
	res, err := r.run(runCtx, p, csID, inPlace)
	stopped := errors.Is(context.Cause(runCtx), ErrStopped)
	r.setCancel(p.ID, csID, nil)
	cancel(nil)
	status := policy.StatusBuilt
	if stopped {
		res.Error, err = ErrStopped.Error()+"；可以撤回這次施工，或確認已經完成的部分", ErrStopped
		status = policy.StatusFailed
	} else if err != nil {
		res.Error = err.Error()
		status = policy.StatusFailed
	} else if res.Tests.Ran && !res.Tests.Passed {
		status = policy.StatusFailed
	}
	// The code as TealPrint now leaves it: later changes outside TealPrint are
	// measured from here (spec 9).
	r.locked(p.ID, func() {
		if err := AdvanceBaseline(context.WithoutCancel(ctx), p, res.ChangedFiles, "施工結束"); err != nil {
			log.Printf("baseline after %s: %v", csID, err)
		}
	})
	// Not building any more before the final status is visible: whoever reads
	// "built" may act on the project right away.
	r.clearActive(p.ID, csID)
	r.progress(ctx, p, csID, "done", 1, statusMessage(status))
	err = r.set(ctx, p, csID, map[string]any{"status": status, "result": res, "finishedAt": time.Now().UTC().Format(time.RFC3339)})
	if r.Finished != nil {
		r.Finished(p, csID, str(cs.Node.Attrs["goal"]), status, stopped)
	}
	return err
}

// retryHeld says why an implementation error is not retried by itself, or
// "": 每次問 never retries by itself; 重大才問 does not for a major proposal.
func retryHeld(ctx context.Context, p Project, csID string) string {
	level := Level(ctx, p.Engine.Log(), policy.SafetyNet{BlockRollback: true}, "retry")
	major := false
	if d, ok := p.Engine.Projection().Detail(csID); ok {
		major = d.Node.Attrs["major"] == true || d.Node.Attrs["risk"] == "high"
	}
	switch {
	case level == policy.Always || level == policy.AlwaysLocked:
		return "測試失敗（實作錯誤）。依提問程度「每次問」不自動重試：看過結果後可以撤回或重新規劃"
	case level == policy.IfMajor && major:
		return "測試失敗（實作錯誤）。這是重大的提案，依提問程度「重大才問」不自動重試：看過結果後可以撤回或重新規劃"
	}
	return ""
}

func statusMessage(status string) string {
	if status == policy.StatusBuilt {
		return "施工完成，等你確認"
	}
	return "施工沒有成功，請看結果"
}

// run builds a construction: in the project folder (inPlace), or in its own
// workspace whose changes are merged into the project folder when it ends,
// whatever way it ends (as building in place would leave them).
func (r *Runner) run(ctx context.Context, p Project, csID string, inPlace bool) (res Result, err error) {
	res = Result{ChangedFiles: []string{}}
	var binding Binding // the builder's latest report
	var bindingMu sync.Mutex

	r.progress(ctx, p, csID, "snapshot", 0.05, "記下施工前的狀態")
	var snap Snapshot
	r.locked(p.ID, func() { snap, err = Snap(ctx, p, tig.ReasonBefore, "") })
	if err != nil {
		return res, err
	}
	raw, _ := json.Marshal(snap)
	if res.Snapshot, err = p.Objects.PutObject(ctx, raw); err != nil {
		return res, err
	}

	// bp is where the builder works: the project, or its workspace.
	bp := p
	merged := inPlace
	mergeNow := func() error {
		if merged {
			return nil
		}
		merged = true
		var files []string
		var err error
		r.locked(p.ID, func() { files, err = merge(context.WithoutCancel(ctx), p, bp, snap) })
		if err == nil {
			res.ChangedFiles = files
		}
		return err
	}
	if !inPlace {
		r.progress(ctx, p, csID, "workspace", 0.07, "準備這次施工自己的工作區（同時施工）")
		ws, w, werr := openWorkspace(ctx, p, csID, snap)
		defer w.close()
		if werr != nil {
			return res, fmt.Errorf("準備施工的工作區：%w", werr)
		}
		bp = ws
		defer func() {
			if merr := mergeNow(); merr != nil {
				if err == nil {
					err = merr
				} else {
					err = fmt.Errorf("%w；%w", err, merr)
				}
			}
		}()
	}

	task, used := TaskPrompt(p, csID)
	if err := r.set(ctx, p, csID, map[string]any{"memoryUsed": used, "snapshot": res.Snapshot}); err != nil {
		return res, err
	}

	token := r.issue(p, csID)
	defer r.revoke(token)

	prompt := task
	var markedMu sync.Mutex // the builder may report from several goroutines
	for attempt := 1; attempt <= MaxAttempts; attempt++ {
		res.Attempts = attempt
		r.progress(ctx, p, csID, "builder", 0.1+0.6*float64(attempt-1)/MaxAttempts, fmt.Sprintf("%s 施工中（第 %d 次）", r.builderFor(p).Name(), attempt))
		permit := func(c context.Context, command string) Permission { return r.permit(c, bp, csID, command) }
		declare := func(c context.Context, d ParameterDecl) (string, error) {
			return DeclareParameter(c, p, actorOf(r.builderFor(p)), d)
		}
		var bind func(context.Context, Binding) error
		if p.Joined() {
			bind = func(_ context.Context, b Binding) error {
				if err := b.Check(); err != nil {
					return err
				}
				bindingMu.Lock()
				defer bindingMu.Unlock()
				binding = b
				return nil
			}
		}
		outcome, err := r.builderFor(p).Build(ctx, Job{Root: bp.Root, Prompt: prompt, MCPURL: r.MCPURL(p.ID), MCPToken: token, Permit: permit, Writes: func() string { return ReadOnly(p) }, Env: hands.Env(), Declare: declare, Bind: bind, Sources: p.Sources,
			Inbox: func() []llm.Message {
				if s := r.sessionOf(csID); s != nil {
					s.mu.Lock()
					defer s.mu.Unlock()
					in := s.inbox
					s.inbox = nil
					return in
				}
				return nil
			},
			Tuning: func() (string, string) {
				if s := r.sessionOf(csID); s != nil {
					s.mu.Lock()
					defer s.mu.Unlock()
					return s.effort, s.model
				}
				return "", ""
			},
			Ask: func(c context.Context, q Ask) (string, error) { return r.ask(c, p, csID, q) },
			Before: func(path string) ([]byte, bool) {
				return snapshotContent(ctx, p, snap, path)
			},
			Converse: r.converse(p, csID),
		}, func(a Action) {
			markedMu.Lock()
			defer markedMu.Unlock()
			if a.Mark != nil {
				r.recordMark(ctx, p, csID, attempt, a, nil)
				res.Marks++
				return
			}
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
		res.Tests = r.test(ctx, bp)
		if !res.Tests.Ran || res.Tests.Passed || res.Tests.Classification != "implementation" || attempt == MaxAttempts {
			break
		}
		// Only implementation errors are retried; everything else stops (spec 7.8).
		// The retry's confirmation level may say to stop and leave it to you.
		if why := retryHeld(ctx, p, csID); why != "" {
			res.RetryHeld = why
			r.progress(ctx, p, csID, "retry", 0.75, why)
			break
		}
		r.progress(ctx, p, csID, "retry", 0.75, "測試失敗（實作錯誤），自動重試")
		prompt = task + "\n\n## 上一次施工後測試失敗\n請修正程式碼讓測試通過。不要為了通過而修改或刪除測試，除非測試本身與這次的完成條件矛盾；遇到這種情況請用 raise_decision_required 提出。\n\n```\n" + res.Tests.Tail + "\n```\n"
	}

	r.progress(ctx, p, csID, "checks", 0.9, "比對變更與積木圖")
	var changed []string
	if inPlace {
		if changed, err = Changed(ctx, p, snap); err != nil {
			return res, err
		}
	} else {
		r.progress(ctx, p, csID, "merge", 0.88, "把工作區的變更合併進專案")
		if err := mergeNow(); err != nil {
			return res, err
		}
		changed = res.ChangedFiles
	}
	res.ChangedFiles = changed
	var after Snapshot
	if len(changed) > 0 {
		// A key moment in tig; failing it does not fail the construction. The
		// history shows the construction as the change between the two.
		var serr error
		r.locked(p.ID, func() { after, serr = Snap(ctx, p, tig.ReasonAfter, events.ActorAgent) })
		if serr == nil {
			r.set(ctx, p, csID, map[string]any{"tigAfter": after.Tree})
		}
	}
	// What it changed beyond its set is recorded and joins the set (spec 32):
	// the commits about to be written name those files too.
	res.Outside = outsideSet(p, csID, changed)
	if len(res.Outside) > 0 {
		r.set(ctx, p, csID, map[string]any{"setOutside": res.Outside})
	}
	// The design and the code are bound: commits and hashids (spec 31).
	bindingMu.Lock()
	report := binding
	bindingMu.Unlock()
	if p.Joined() && (len(changed) > 0 || len(report.Marks) > 0) {
		r.progress(ctx, p, csID, "tig", 0.93, "把改動綁到文檔的文句")
		r.locked(p.ID, func() {
			var terr error
			res.Commits, res.DocsMarked, terr = r.writeCommits(ctx, p, csID, snap, after, changed, report)
			if terr != nil {
				log.Printf("tig after %s: %v", csID, terr)
				res.TigError = terr.Error()
			}
		})
	}
	ForgetPicture(p)
	// How far the code is from the design: tig's own report (spec 31).
	if a, err := p.Tig().Analyze(ctx, ""); err == nil {
		rep := a.Report
		res.Drift = DriftSummary{Errors: len(rep.Broken), Warnings: len(rep.Stale)}
	}
	// Term drift: only what this construction changed (spec 9).
	if r.Terms != nil && len(res.ChangedFiles) > 0 {
		r.progress(ctx, p, csID, "terms", 0.95, "檢查名詞是否一致")
		if fs, err := CheckTerms(ctx, r.Terms, p, snap, res.ChangedFiles); err != nil {
			log.Printf("terms after %s: %v", csID, err)
		} else {
			res.Terms = fs
			res.Drift.Warnings += len(fs)
		}
	}
	return res, nil
}

// TaskPrompt builds the builder's task: the ChangeSet, the blocks in scope
// with their code, definitions, relevant memory, and the harness rules.
func TaskPrompt(p Project, csID string) (string, []string) {
	var b strings.Builder
	var used []string
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		cs, _ := g.Node(csID)
		a := cs.Attrs
		fmt.Fprintf(&b, "# 施工任務（由 TealPrint 管理）\n\n目標：%v\n", a["goal"])
		b.WriteString(setPrompt(cs))
		if done := strs(a["doneWhen"]); len(done) > 0 {
			b.WriteString("\n## 完成條件\n")
			for _, d := range done {
				fmt.Fprintf(&b, "- %s\n", d)
			}
		}
		// How you will check it yourself (spec 28): the builder leaves the
		// actual verifications with add_verification.
		if how := strs(a["verifyHow"]); len(how) > 0 {
			b.WriteString("\n## 預定的驗證方式（施工完成後用 add_verification 留下實際的驗證）\n")
			for _, d := range how {
				fmt.Fprintf(&b, "- %s\n", d)
			}
		}
		// Where the request starts (spec 28): code you marked, or a failed verification.
		if req, ok := g.Node(fmt.Sprint(a["request"])); ok {
			if start, _ := req.Attrs["start"].(string); start != "" {
				fmt.Fprintf(&b, "\n## 起點\n%s\n", start)
			}
		}
		mems := memory.Relevant(g, nil)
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
	b.WriteString(tigPrompt(p))
	if used == nil {
		used = []string{}
	}
	return b.String(), used
}

// setPrompt is the relation set the builder is handed instead of the whole
// project (spec 32): the sentences to make true, the ones they touch, the
// commits behind those and the files.
func setPrompt(cs *graph.Node) string {
	var b strings.Builder
	b.WriteString("\n## 這次施工的集合\n這是這次施工需要的全部關聯，由 tig 算出來的。先讀這裡列的檔案，不用通讀專案。\n")
	if news := list(cs.Attrs["newSentences"]); len(news) > 0 {
		b.WriteString("\n### 要成真的文句（已經寫進文檔，還沒有 hashid）\n")
		for _, s := range news {
			fmt.Fprintf(&b, "- %s", str(s["text"]))
			if u := str(s["under"]); u != "" {
				fmt.Fprintf(&b, "（%s）", u)
			}
			b.WriteString("\n")
		}
	}
	set, _ := cs.Attrs["set"].(map[string]any)
	if ss := list(set["sentences"]); len(ss) > 0 {
		b.WriteString("\n### 相關的文句\n")
		for _, s := range ss {
			fmt.Fprintf(&b, "- %s", str(s["text"]))
			if ids := strs(s["ids"]); len(ids) > 0 {
				fmt.Fprintf(&b, "（%s）", strings.Join(ids, " "))
			}
			b.WriteString("\n")
		}
	}
	if cs := list(set["commits"]); len(cs) > 0 {
		b.WriteString("\n### 這些文句背後的 hashid\n")
		for _, c := range cs {
			fmt.Fprintf(&b, "- %s：%s", str(c["short"]), str(c["intent"]))
			if fs := strs(c["files"]); len(fs) > 0 {
				fmt.Fprintf(&b, "（%s）", strings.Join(fs, "、"))
			}
			b.WriteString("\n")
		}
	}
	if fs := strs(set["files"]); len(fs) > 0 {
		b.WriteString("\n### 檔案\n")
		for _, f := range fs {
			fmt.Fprintf(&b, "- %s\n", f)
		}
	}
	if yes, _ := set["baseline"].(bool); yes {
		b.WriteString("\n有文句對到舊程式基準，它的檔案沒有全部列出；需要時自己找。\n")
	}
	return b.String()
}

const rules = `
## 規則（TealPrint harness）
- 只改這次的意圖需要的東西。真的需要動到集合以外的檔案可以動，不用問，但 TealPrint 會記錄並列給使用者看，也會把它們併入集合，所以真的需要才動。
- 不要發明新的抽象或新的名詞。缺東西時，呼叫 MCP 工具 raise_blueprint_gap，列出可能的做法；不確定需求的意思時，呼叫 raise_decision_required。
- 需要新名詞時，呼叫 propose_definition。
- 發現值得記住的工程事實時，呼叫 add_note（會成為待確認的記憶）。
- 完成後用 report_progress 簡短回報做了什麼。
- 做出使用者可以親自驗證的東西時（可以跑的指令、可以打開的服務或畫面、自己有視窗的程式、可以照著操作的功能），呼叫 add_verification 留下驗證方式：使用者會在「驗證」分頁一鍵執行，結果在彈出的視窗看到。服務要寫出啟動指令與打開的位置；要使用者打字互動的指令設 interactive；執行前要先裝的東西（工具、套件）寫在 requires，附檢查與安裝的指令。
- 這次施工結束後，TealPrint 會跑測試、比對變更與文檔，結果由使用者確認。
`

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
	cmd.Env = hands.Env() // the project's tests run code the builder wrote: no secrets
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
	if a.Kind == "usage" && a.Usage != nil {
		r.recordUsage(ctx, p, csID, a.Model, a.Billing, *a.Usage)
		return
	}
	fields := map[string]any{"changeSet": csID, "attempt": attempt, "kind": a.Kind, "tool": a.Tool, "summary": tail(a.Summary, 500)}
	// The conversation view shows what was said and returned; long text is kept whole as an object.
	if a.Detail != "" {
		fields["detail"] = head(a.Detail, 4000)
		if len(a.Detail) > 4000 {
			if h, err := p.Objects.PutObject(ctx, []byte(a.Detail)); err == nil {
				fields["detailObject"] = h
			}
		}
	}
	if len(a.Images) > 0 {
		fields["images"] = storeImages(ctx, p, a.Images)
	}
	raw, _ := json.Marshal(fields)
	p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "ToolActionRecorded", Stream: events.StreamAction, Actor: actorOf(r.builderFor(p)), Payload: raw}})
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
