package flowapi

import (
	"encoding/json"
	"errors"
	"fmt"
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
	s.Handle("GET /v1/projects/{pid}/verifications/{id}/run", api.ProjectScoped, h.verificationRun)
	s.Handle("POST /v1/projects/{pid}/verifications/{id}/run", api.ProjectUserOnly, h.runVerification)
	s.Handle("POST /v1/projects/{pid}/verifications/{id}/stop", api.ProjectUserOnly, h.stopVerification)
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
	// Diagnosis is the AI's reading of this run when it failed.
	Diagnosis *diagnosis `json:"diagnosis,omitempty"`
}

func runOf(st verify.Status) *runOut {
	return &runOut{State: st.State, Exit: st.Exit, Error: st.Error, Last: lastLine(st.Output), Started: st.Started, Ended: st.Ended, Console: st.Console}
}

type verificationOut struct {
	ID string `json:"id"`
	verify.Spec
	Run *runOut `json:"run,omitempty"`
	// Installs are the installs of what it needs, by index.
	Installs map[int]*runOut `json:"installs,omitempty"`
}

// stageOut is a construction that can be verified.
type stageOut struct {
	ChangeSet string            `json:"changeSet"`
	Goal      string            `json:"goal"`
	Status    string            `json:"status"`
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
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		stage := func(cs *graph.Node) *stageOut {
			if s, ok := stages[cs.ID]; ok {
				return s
			}
			goal, _ := cs.Attrs["goal"].(string)
			status, _ := cs.Attrs["status"].(string)
			s := &stageOut{ChangeSet: cs.ID, Goal: goal, Status: status, VerifyHow: strsOf(cs.Attrs["verifyHow"]), Items: []verificationOut{}}
			stages[cs.ID] = s
			return s
		}
		for _, n := range g.Nodes() {
			switch n.Type {
			case "ChangeSet":
				// Built with how to verify it, but nothing to run: still a stage.
				if st, _ := n.Attrs["status"].(string); len(strsOf(n.Attrs["verifyHow"])) > 0 && (st == "built" || st == "confirmed") {
					stage(n)
				}
			case "Verification":
				cs, ok := g.Node(fmt.Sprint(n.Attrs["changeSet"]))
				if !ok {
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
	out := make([]*stageOut, 0, len(stages))
	for _, s := range stages {
		sort.Slice(s.Items, func(i, j int) bool { return s.Items[i].ID < s.Items[j].ID })
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ChangeSet > out[j].ChangeSet }) // newest first (UUIDv7)
	api.WriteJSON(w, http.StatusOK, out)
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
		if checks := h.checkAll(r.Context(), p, spec); !allPresent(checks) {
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
	diagnoses.Delete(v.ID)
	err := h.d.Verify.Start(h.d.Background, verify.Job{ID: v.ID, Project: p.ID, Root: p.Root, Kind: spec.Kind,
		Command: spec.Command, Open: spec.Open, Env: hands.Env(), Console: spec.Interactive, Title: spec.Title})
	if errors.Is(err, verify.ErrRunning) {
		api.WriteError(w, http.StatusConflict, err)
		return
	}
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	go h.watch(p, v, spec)
	api.WriteJSON(w, http.StatusOK, map[string]any{"started": true})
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
