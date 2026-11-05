// Package agentapi serves the agent's commands (R1–R4): what commands there
// are, running one on the project's conversation, and Remote Control. A
// command not on the project's list of direct commands is not run until the
// user confirms it; every run goes on the project's conversation.
package agentapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"tealprint/internal/agentcmd"
	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/convo"
)

// RemoteControl is Remote Control's name on the list of direct commands.
const RemoteControl = "remote-control"

type Deps struct {
	Project func(ctx context.Context, id string) (build.Project, error)
	Keeper  func(p build.Project) convo.Keeper
	// Agents in order of preference; the first installed one is used.
	Agents  []agentcmd.Agent
	Remotes *agentcmd.Remotes
	// Direct are the project's commands that run without asking; Allow adds one.
	Direct func(project string) []string
	Allow  func(project, command string) error
	// Timeout of one command (0: 15 minutes).
	Timeout time.Duration
}

type handlers struct{ d Deps }

func Mount(s *api.Server, d Deps) {
	if d.Remotes == nil {
		d.Remotes = agentcmd.NewRemotes()
	}
	h := handlers{d}
	s.Handle("GET /v1/projects/{pid}/agent", api.ProjectScoped, h.info)
	s.Handle("POST /v1/projects/{pid}/agent/run", api.ProjectUserOnly, h.run)
	s.Handle("POST /v1/projects/{pid}/agent/remote", api.ProjectUserOnly, h.remote)
	s.Handle("POST /v1/projects/{pid}/agent/remote/answer", api.ProjectUserOnly, h.answer)
}

func (h handlers) project(w http.ResponseWriter, r *http.Request) (build.Project, bool) {
	p, err := h.d.Project(r.Context(), r.PathValue("pid"))
	if err != nil {
		api.WriteError(w, http.StatusNotFound, err)
		return p, false
	}
	return p, true
}

func (h handlers) direct(pid, name string) bool {
	return h.d.Direct != nil && slices.Contains(h.d.Direct(pid), name)
}

func (h handlers) info(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	pid := r.PathValue("pid")
	out := map[string]any{"agent": "", "commands": []agentcmd.Command{}, "direct": []string{}, "remote": h.d.Remotes.State(pid), "canRemote": false}
	if h.d.Direct != nil {
		if d := h.d.Direct(pid); d != nil {
			out["direct"] = d
		}
	}
	if a := agentcmd.Pick(h.d.Agents...); a != nil {
		out["agent"], out["commands"] = a.Name(), a.Commands(p.Root)
		_, out["canRemote"] = a.(agentcmd.Remote)
	}
	session, _ := h.d.Keeper(p).Session(r.Context(), "")
	out["session"] = session
	api.WriteJSON(w, http.StatusOK, out)
}

type confirmable struct {
	// Confirm: the user saw what will run and goes on.
	Confirm bool `json:"confirm"`
	// Always: from now on it runs without asking.
	Always bool `json:"always"`
}

// gate reports whether the command may run now; otherwise it has answered
// that it needs the user's confirmation.
func (h handlers) gate(w http.ResponseWriter, pid, name string, c confirmable, ask map[string]any) bool {
	if h.direct(pid, name) || c.Confirm {
		if c.Always && h.d.Allow != nil {
			h.d.Allow(pid, name)
		}
		return true
	}
	ask["needsConfirm"] = true
	api.WriteJSON(w, http.StatusOK, ask)
	return false
}

func (h handlers) run(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Line string `json:"line"`
		confirmable
	}
	json.NewDecoder(r.Body).Decode(&req)
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	pid := r.PathValue("pid")
	a := agentcmd.Pick(h.d.Agents...)
	if a == nil {
		api.WriteError(w, http.StatusConflict, errors.New("這台電腦沒有可用的 agent：請安裝 Claude Code（或 Gemini CLI）"))
		return
	}
	name := agentcmd.Name(req.Line)
	if name == "" {
		api.WriteError(w, http.StatusBadRequest, errors.New("沒有指令"))
		return
	}
	k := h.d.Keeper(p)
	if !h.gate(w, pid, name, req.confirmable, map[string]any{"command": name, "line": req.Line, "agent": a.Name(), "target": k.Label("")}) {
		return
	}
	session, err := k.Session(r.Context(), "")
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	timeout := h.d.Timeout
	if timeout == 0 {
		timeout = 15 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), timeout)
	defer cancel()
	res, runErr := a.Run(ctx, p.Root, session, k.Label(""), req.Line)
	if res.Session != "" { // the agent keeps the conversation: the run is a turn of it
		t := convo.Turn{Session: res.Session, Sent: req.Line, Reply: res.Text, Usage: res.Usage, Model: res.Model}
		if runErr != nil {
			t.Error = runErr.Error()
		}
		k.Record(ctx, "", t)
	}
	out := map[string]any{"agent": a.Name(), "command": name, "text": res.Text}
	if runErr != nil {
		out["error"] = runErr.Error()
	}
	if st := h.d.Remotes.State(pid); st.On {
		out["warning"] = "Remote Control 開著：在手機或 claude.ai 上的對話和這裡同時進行，兩邊會分岔。"
	}
	api.WriteJSON(w, http.StatusOK, out)
}

func (h handlers) remote(w http.ResponseWriter, r *http.Request) {
	var req struct {
		On bool `json:"on"`
		confirmable
	}
	json.NewDecoder(r.Body).Decode(&req)
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	pid := r.PathValue("pid")
	if !req.On {
		if err := h.d.Remotes.Stop(pid); err != nil {
			api.WriteError(w, http.StatusInternalServerError, err)
			return
		}
		api.WriteJSON(w, http.StatusOK, h.d.Remotes.State(pid))
		return
	}
	a, _ := agentcmd.Pick(h.d.Agents...).(agentcmd.Remote)
	if a == nil {
		api.WriteError(w, http.StatusConflict, errors.New("Remote Control 需要 Claude Code"))
		return
	}
	k := h.d.Keeper(p)
	name := k.Label("")
	if !h.gate(w, pid, RemoteControl, req.confirmable, map[string]any{"command": RemoteControl, "agent": a.Name(), "target": name}) {
		return
	}
	session, err := k.Session(r.Context(), "")
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	connect := func(on agentcmd.RemoteEvents) (agentcmd.Link, error) { return a.Connect(p.Root, session, name, on) }
	// What is said on the phone is the project's conversation too.
	record := func(t agentcmd.Turn) {
		k.Record(context.Background(), "", convo.Turn{Session: t.Session, Sent: t.Sent, Reply: t.Reply, Usage: t.Usage, Model: t.Model, Error: t.Error})
	}
	if err := h.d.Remotes.Start(pid, agentcmd.RemoteState{Name: name, Agent: a.Name(), Session: session}, connect, record); err != nil {
		api.WriteError(w, http.StatusConflict, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, h.d.Remotes.State(pid))
}

// answer: the user allows, or does not, what Remote Control asked.
func (h handlers) answer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID    string `json:"id"`
		Allow bool   `json:"allow"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	pid := r.PathValue("pid")
	if err := h.d.Remotes.Answer(pid, req.ID, req.Allow); err != nil {
		api.WriteError(w, http.StatusConflict, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, h.d.Remotes.State(pid))
}
