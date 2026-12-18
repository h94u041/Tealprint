package flowapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/hands"
	"tealprint/internal/ids"
	"tealprint/internal/llm"
	"tealprint/internal/plan"
	"tealprint/internal/verify"
)

// Verifications (spec 28): what the builder left for you to check yourself,
// by construction (a stage), each run with one click. What it runs goes
// through the hands rules like any command of the builder; the rules may ask
// you first, right where you pressed. A verification that does not pass
// becomes a request with one click, starting from it. What it needs is
// checked before it runs, and installed with you when missing (spec 29).

func (h handlers) mountVerify(s *api.Server) {
	s.Handle("GET /v1/projects/{pid}/verifications", api.ProjectScoped, h.verifications)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/review", api.ProjectUserOnly, h.review)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/review/stop", api.ProjectUserOnly, h.stopReview)
	s.Handle("GET /v1/projects/{pid}/verifications/{id}/run", api.ProjectScoped, h.verificationRun)
	s.Handle("POST /v1/projects/{pid}/verifications/{id}/run", api.ProjectUserOnly, h.runVerification)
	s.Handle("POST /v1/projects/{pid}/verifications/{id}/stop", api.ProjectUserOnly, h.stopVerification)
	s.Handle("POST /v1/projects/{pid}/verifications/{id}/focus", api.ProjectUserOnly, h.focusRun)
	s.Handle("POST /v1/projects/{pid}/buttons/{id}/focus", api.ProjectUserOnly, h.focusRun)
	s.Handle("POST /v1/projects/{pid}/frame", api.ProjectUserOnly, h.frame)
	s.Handle("GET /v1/projects/{pid}/results/file", api.ProjectUserOnly, h.resultFile)
	s.Handle("POST /v1/projects/{pid}/verifications/{id}/fail", api.ProjectUserOnly, h.failVerification)
	s.Handle("POST /v1/projects/{pid}/verifications/{id}/requires/{i}/check", api.ProjectUserOnly, h.checkRequire)
	s.Handle("POST /v1/projects/{pid}/verifications/{id}/requires/{i}/install", api.ProjectUserOnly, h.installRequire)
	// The verification conversation is the block conversation's, about a verification.
	s.Handle("GET /v1/projects/{pid}/verifications/{id}/chat", api.ProjectScoped, h.chatHistory)
	s.Handle("POST /v1/projects/{pid}/verifications/{id}/chat", api.ProjectUserOnly, h.chatSay)
	s.Handle("POST /v1/projects/{pid}/verifications/{id}/chat/stop", api.ProjectUserOnly, h.chatStop)
	s.Handle("POST /v1/projects/{pid}/verifications/{id}/chat/{seq}/send", api.ProjectUserOnly, h.chatSend)
}

type runOut struct {
	State   string    `json:"state"`
	Exit    int       `json:"exit"`
	Error   string    `json:"error,omitempty"`
	Last    string    `json:"last,omitempty"` // the last line of output
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended,omitzero"`
	Console bool      `json:"console,omitempty"`
	// What it actually runs and where it is: a port may have been moved.
	Command string `json:"command,omitempty"`
	Open    string `json:"open,omitempty"`
	Note    string `json:"note,omitempty"`
	// Produced is what a command left behind.
	Produced []string `json:"produced,omitempty"`
	// Diagnosis is the AI's reading of this run when it failed.
	Diagnosis *diagnosis `json:"diagnosis,omitempty"`
}

func runOf(st verify.Status) *runOut {
	return &runOut{State: st.State, Exit: st.Exit, Error: st.Error, Last: lastLine(st.Output), Started: st.Started, Ended: st.Ended, Console: st.Console, Command: st.Command, Open: st.Open, Note: st.Note, Produced: st.Produced}
}

type verificationOut struct {
	ID string `json:"id"`
	// Source is who offered it, for how it is run: "" a construction's verification,
	// button a button, live something running with nowhere else to be.
	Source string `json:"source,omitempty"`
	// Kept: it is in the buttons' document.
	Kept bool `json:"kept,omitempty"`
	verify.Spec
	Run *runOut `json:"run,omitempty"`
	// Installs are the installs of what it needs, by index.
	Installs map[int]*runOut `json:"installs,omitempty"`
}

// Where a stage comes from.
const (
	stageChangeSet = "changeSet" // what a construction left
	stageRequest   = "request"   // what you asked to see, as the planner answered
	stageKept      = "kept"      // the buttons' document
	stageLive      = "live"      // running, and nothing else lists it
)

// stageOut is something that can be verified: whatever offered it, its items are
// looked at the same way.
type stageOut struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	// Blocks are the blocks it is about.
	Blocks []string `json:"blocks,omitempty"`
	// Reply is what the planner said, for a request.
	Reply     string `json:"reply,omitempty"`
	ChangeSet string `json:"changeSet,omitempty"`
	Goal      string `json:"goal"`
	Status    string `json:"status"`
	Candidate bool   `json:"candidate,omitempty"` // not in the project yet
	HasResult bool   `json:"hasResult,omitempty"` // it left something to take
	// Review is the independent reading of it, and Checks what that runs.
	Review    *build.Review     `json:"review,omitempty"`
	Checks    []string          `json:"checks,omitempty"`
	VerifyHow []string          `json:"verifyHow"`
	Items     []verificationOut `json:"items"`
}

func specOf(n graph.Node) verify.Spec {
	var s verify.Spec
	raw, _ := json.Marshal(n.Attrs)
	json.Unmarshal(raw, &s)
	return s
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\r\n\t "), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func (h handlers) verifications(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	stages := map[string]*stageOut{}
	var requests []graph.Node
	proposals := map[string]graph.Node{} // the newest of each request
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		stage := func(cs *graph.Node) *stageOut {
			if s, ok := stages[cs.ID]; ok {
				return s
			}
			goal, _ := cs.Attrs["goal"].(string)
			status, _ := cs.Attrs["status"].(string)
			s := &stageOut{ID: cs.ID, Source: stageChangeSet, Blocks: changeSetBlocks(cs), ChangeSet: cs.ID, Goal: goal, Status: status, Candidate: build.IsCandidate(cs), HasResult: cs.Attrs["tigAfter"] != nil, VerifyHow: strsOf(cs.Attrs["verifyHow"]), Items: []verificationOut{}}
			if review, ok := build.ReviewOf(cs); ok {
				s.Review = &review
			}
			s.Checks = strsOf(cs.Attrs["checks"])
			stages[cs.ID] = s
			return s
		}
		for _, n := range g.Nodes() {
			switch n.Type {
			case "Request":
				if st, _ := n.Attrs["status"].(string); st == statusAnswered || n.Attrs["verify"] == true {
					requests = append(requests, *n)
				}
			case "ChangeSet":
				if req, _ := n.Attrs["request"].(string); req != "" && n.ID > proposals[req].ID {
					proposals[req] = *n
				}
				// Built with how to verify it, but nothing to run: still a stage.
				if st, _ := n.Attrs["status"].(string); len(strsOf(n.Attrs["verifyHow"])) > 0 && (st == "built" || st == "confirmed") {
					stage(n)
				}
			case "Verification":
				cs, ok := g.Node(fmt.Sprint(n.Attrs["changeSet"]))
				if !ok || n.Attrs["replacedBy"] != nil { // fixed by 排錯: the new one is kept
					continue
				}
				out := verificationOut{ID: n.ID, Spec: specOf(*n)}
				if st, ran := h.d.Verify.Status(n.ID); ran {
					out.Run = runOf(st)
					out.Run.Diagnosis = diagnosisOf(n.ID, st)
				}
				for i := range requirements(out.Spec, out.Run) {
					if st, ran := h.d.Verify.Status(installID(n.ID, i)); ran {
						if out.Installs == nil {
							out.Installs = map[int]*runOut{}
						}
						out.Installs[i] = runOf(st)
					}
				}
				s := stage(cs)
				s.Items = append(s.Items, out)
			}
		}
	})
	built := make([]*stageOut, 0, len(stages))
	for _, s := range stages {
		sort.Slice(s.Items, func(i, j int) bool { return s.Items[i].ID < s.Items[j].ID })
		built = append(built, s)
	}
	asked, rest := h.withoutConstruction(p, requests, proposals, built)
	out := append(built, asked...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID }) // newest first (UUIDv7)
	// Nothing to look at is an empty list, never null.
	api.WriteJSON(w, http.StatusOK, append(append(make([]*stageOut, 0, len(rest)+len(out)), rest...), out...))
}

// verification finds a verification by the path's id.
func (h handlers) verification(w http.ResponseWriter, r *http.Request) (build.Project, graph.Node, bool) {
	p, ok := h.project(w, r)
	if !ok {
		return p, graph.Node{}, false
	}
	d, ok := p.Engine.Projection().Detail(r.PathValue("id"))
	if !ok || d.Node.Type != "Verification" {
		api.WriteError(w, http.StatusNotFound, errors.New("找不到這個驗證"))
		return p, graph.Node{}, false
	}
	return p, d.Node, true
}

func (h handlers) verificationRun(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := h.verification(w, r); !ok {
		return
	}
	st, ran := h.d.Verify.Status(r.PathValue("id"))
	if !ran {
		api.WriteJSON(w, http.StatusOK, map[string]any{})
		return
	}
	api.WriteJSON(w, http.StatusOK, st)
}

// allowAnswer is your answer to a question of the hands rules.
type allowAnswer struct {
	Allow string `json:"allow"` // "", "once" or "always"
	// SkipChecks runs a verification without checking what it needs first.
	SkipChecks bool `json:"skipChecks"`
	// Port is your answer about a port that was taken.
	Port *portChoice `json:"port"`
	// Restart stops it first when it is running.
	Restart bool `json:"restart"`
}

func readAllow(w http.ResponseWriter, r *http.Request) (allowAnswer, bool) {
	var req allowAnswer
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return req, false
		}
	}
	return req, true
}

// runVerification runs a verification's command under the hands rules: an
// allowed one runs; one the rules ask about comes back as a question you
// answer right there (allow: once or always); a denied one does not run.
// Every decision is on the record, like the builder's. What it needs is
// checked first: when something is missing, the checks come back (prepare)
// and nothing runs, unless you chose to run it anyway. One that opens
// something says so (open): opening is the app's.
func (h handlers) runVerification(w http.ResponseWriter, r *http.Request) {
	req, ok := readAllow(w, r)
	if !ok {
		return
	}
	p, v, ok := h.verification(w, r)
	if !ok {
		return
	}
	spec := specOf(v)
	if spec.Kind == verify.KindSteps {
		api.WriteError(w, http.StatusBadRequest, errors.New("步驟驗證沒有要執行的指令：照著步驟做"))
		return
	}
	// Answering the question about the command comes after the checks passed.
	if !req.SkipChecks && req.Allow == "" && len(spec.Requires) > 0 {
		if checks := h.checkAll(r.Context(), h.tryIn(r.Context(), p, v), spec); !allPresent(checks) {
			api.WriteJSON(w, http.StatusOK, map[string]any{"prepare": checks})
			return
		}
	}
	if spec.Kind == verify.KindOpen {
		api.WriteJSON(w, http.StatusOK, map[string]any{"open": true})
		return
	}
	if !h.gateCommand(w, r, p, v, spec.Command, req.Allow, purposeRun) {
		return
	}
	if req.Restart {
		h.d.Verify.Stop(v.ID)
	}
	way, ok := h.clearPort(w, r, p, v, spec, req.Allow, req.Port)
	if !ok {
		return
	}
	diagnoses.Delete(v.ID)
	err := h.d.Verify.Start(h.d.Background, verify.Job{ID: v.ID, Project: p.ID, Root: h.tryIn(r.Context(), p, v).Root, Kind: spec.Kind,
		Command: way.spec.Command, Open: way.spec.Open, Env: append(hands.Env(), way.env...), Console: spec.Interactive, Title: spec.Title, Note: way.note})
	if errors.Is(err, verify.ErrRunning) {
		api.WriteError(w, http.StatusConflict, err)
		return
	}
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	go h.watch(p, v, spec)
	api.WriteJSON(w, http.StatusOK, map[string]any{"started": true, "address": way.spec.Open, "note": way.note})
}

// What a command started from a verification is for.
const (
	purposeRun     = "run"
	purposeCheck   = "check"
	purposeInstall = "install"
)

// gateCommand applies the hands rules to a command started from a verification:
// true when it may run now. Otherwise the answer is already written — the
// question for you, or why not. Every decision is on the record, except a
// check the rules let run: it only looks, on every click.
func (h handlers) gateCommand(w http.ResponseWriter, r *http.Request, p build.Project, v graph.Node, command, allow, purpose string) bool {
	verdict := hands.Decide(command, p.Hands)
	gate := func(decision, by, answer string) {
		raw, _ := json.Marshal(map[string]any{"verification": v.ID, "changeSet": v.Attrs["changeSet"], "command": command, "purpose": purpose,
			"decision": decision, "class": verdict.Class, "reason": verdict.Reason, "by": by, "answer": answer})
		p.Engine.Record(r.Context(), []events.Draft{{ID: ids.New(), Type: "HandGate", Stream: events.StreamAction, Actor: events.ActorTealPrint, Payload: raw}})
	}
	switch verdict.Decision {
	case hands.Deny:
		gate(hands.Deny, "rules", "")
		api.WriteError(w, http.StatusForbidden, fmt.Errorf("TealPrint 不允許這個指令：%s", verdict.Reason))
		return false
	case hands.Ask:
		switch allow {
		case "":
			gate(hands.Ask, "rules", "")
			api.WriteJSON(w, http.StatusOK, map[string]any{"ask": map[string]string{"command": command, "reason": verdict.Reason, "class": verdict.Class}})
			return false
		case "once":
			gate(hands.Ask, "user", build.CommandAllowOnce)
		case "always":
			gate(hands.Ask, "user", build.CommandAllowAlways)
			if p.Remember != nil {
				if err := p.Remember(command); err != nil {
					api.WriteError(w, http.StatusInternalServerError, err)
					return false
				}
			}
		default:
			api.WriteError(w, http.StatusBadRequest, errors.New("allow 是 once 或 always"))
			return false
		}
	default:
		if purpose != purposeCheck {
			gate(hands.Allow, "rules", "")
		}
	}
	return true
}

func (h handlers) stopVerification(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := h.verification(w, r); !ok {
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"stopped": h.d.Verify.Stop(r.PathValue("id"))})
}

// failVerification is 「變成修正需求」: a request that starts from the
// verification — what it is, how it ended, what you said.
func (h handlers) failVerification(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Note  string `json:"note"`
		Steps []int  `json:"steps"` // the steps that did not pass (0-based)
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
	}
	p, v, ok := h.verification(w, r)
	if !ok {
		return
	}
	start := h.verificationStart(p, v, true, req.Note, req.Steps)
	text := fmt.Sprintf("修正：驗證「%s」沒有通過", specOf(v).Title)
	if note := strings.TrimSpace(req.Note); note != "" {
		text += "：" + note
	}
	id, err := h.requestFull(r.Context(), r.PathValue("pid"), p, text, nil, nil, false, false, start)
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]string{"request": id})
}

const maxRunOutput = 3 << 10 // the end of a run's output given to the AI

// verificationStart writes a verification down as where a request starts:
// one that did not pass (with how it ended), or one talked about.
func (h handlers) verificationStart(p build.Project, v graph.Node, failed bool, note string, steps []int) *requestStart {
	spec := specOf(v)
	cs := fmt.Sprint(v.Attrs["changeSet"])
	var goal string
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		if n, ok := g.Node(cs); ok {
			goal, _ = n.Attrs["goal"].(string)
		}
	})
	var b strings.Builder
	if failed {
		fmt.Fprintf(&b, "使用者執行了驗證「%s」，沒有通過。", spec.Title)
	} else {
		fmt.Fprintf(&b, "使用者在驗證「%s」的對話裡提出這個需求。", spec.Title)
	}
	fmt.Fprintf(&b, "%s\n- 驗證屬於的施工：%s（%s）\n- 去哪裡看：%s\n", startRule, goal, cs, spec.Where)
	if spec.Command != "" {
		fmt.Fprintf(&b, "- 指令：%s\n", spec.Command)
	}
	if spec.Open != "" {
		fmt.Fprintf(&b, "- 打開：%s\n", spec.Open)
	}
	for _, i := range steps {
		if i >= 0 && i < len(spec.Steps) {
			fmt.Fprintf(&b, "- 沒有通過的步驟 %d：%s → 應該看到：%s\n", i+1, spec.Steps[i].Do, spec.Steps[i].Expect)
		}
	}
	if note = strings.TrimSpace(note); note != "" {
		fmt.Fprintf(&b, "- 使用者說：%s\n", note)
	}
	if st, ran := h.d.Verify.Status(v.ID); failed && ran {
		fmt.Fprintf(&b, "- 執行結果：%s，結束代碼 %d", st.State, st.Exit)
		if st.Error != "" {
			b.WriteString("，" + st.Error)
		}
		out := st.Output
		if len(out) > maxRunOutput {
			out = "…" + strings.ToValidUTF8(out[len(out)-maxRunOutput:], "")
		}
		if strings.TrimSpace(out) != "" {
			fmt.Fprintf(&b, "\n- 最後的輸出：\n```\n%s\n```", strings.TrimRight(out, "\n"))
		}
		b.WriteString("\n")
	}
	return &requestStart{Anchor: map[string]any{"intent": "verification", "verification": v.ID, "title": spec.Title, "changeSet": cs}, Text: b.String()}
}

// tryIn is the project as a verification should see it: a construction still in the
// pool is tried in a copy of what it left, since the project does not have it yet.
func (h handlers) tryIn(ctx context.Context, p build.Project, v graph.Node) build.Project {
	root, err := build.RootOf(ctx, p, fmt.Sprint(v.Attrs["changeSet"]))
	if err != nil {
		log.Printf("驗證 %s 的位置：%v", v.ID, err)
		return p
	}
	p.Root = root
	return p
}

// review is 獨立驗證: you pressed for it. The checks fixed at planning go through the
// hands rules like any command; what they ask about is asked first, all at once.
// allow: once runs them, skip goes on without them.
func (h handlers) review(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Allow string `json:"allow"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	d, found := p.Engine.Projection().Detail(id)
	if !found || d.Node.Type != "ChangeSet" {
		api.WriteError(w, http.StatusNotFound, errors.New("unknown ChangeSet"))
		return
	}
	if h.d.Planner == nil {
		api.WriteError(w, http.StatusConflict, errors.New("沒有設定模型，不能做獨立驗證"))
		return
	}
	checks := build.ReviewChecks(&d.Node, p.Hands)
	asks := []build.ReviewCheck{}
	for _, c := range checks {
		if c.Decision == hands.Ask {
			asks = append(asks, c)
		}
	}
	if len(asks) > 0 {
		switch req.Allow {
		case "":
			api.WriteJSON(w, http.StatusOK, map[string]any{"ask": asks})
			return
		case "once":
			for i := range checks {
				checks[i].Run = checks[i].Run || checks[i].Decision == hands.Ask
			}
		case "skip":
		default:
			api.WriteError(w, http.StatusBadRequest, errors.New("allow 是 once 或 skip"))
			return
		}
	}
	bg := h.d.Background
	if bg == nil {
		bg = context.Background()
	}
	run, err := build.StartReview(r.Context(), bg, p, id)
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	for _, c := range checks {
		decision, by, answer := c.Decision, "rules", ""
		if c.Decision == hands.Ask {
			by, answer = "user", req.Allow
		}
		raw, _ := json.Marshal(map[string]any{"changeSet": id, "command": c.Command, "purpose": "review",
			"decision": decision, "class": c.Class, "reason": c.Reason, "by": by, "answer": answer})
		p.Engine.Record(r.Context(), []events.Draft{{ID: ids.New(), Type: "HandGate", Stream: events.StreamAction, Actor: events.ActorTealPrint, Payload: raw}})
	}
	call := ids.New()
	go build.RunReview(run, p, id, checks, func(ctx context.Context, req llm.Request) (llm.Response, error) {
		resp, err := h.d.Planner.Complete(ctx, req)
		plan.Record(ctx, p.Engine, p.Objects, call, resp, err)
		return resp, err
	})
	api.WriteJSON(w, http.StatusOK, map[string]bool{"started": true})
}

// stopReview stops a review that is running.
func (h handlers) stopReview(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"stopped": build.StopReview(r.Context(), p, r.PathValue("id"))})
}
