// Package flowapi is the API for the construction loop (spec 7): requests,
// proposals, questions, approval, construction results, memory and policy.
// Every decision here is the user's; the AI side runs in the background and
// reports through events.
package flowapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sort"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/llm"
	"tealprint/internal/memory"
	"tealprint/internal/plan"
	"tealprint/internal/policy"
)

// Deps are what the routes need from the core.
type Deps struct {
	Project func(ctx context.Context, projectID string) (build.Project, error)
	// Files lists the project's source files for the planner.
	Files   func(ctx context.Context, projectID string) ([]string, error)
	Planner plan.Completer
	Runner  *build.Runner
	Safety  policy.SafetyNet
	// Background outlives requests; planning and construction run in it.
	Background context.Context
}

// Mount registers the routes.
func Mount(s *api.Server, d Deps) {
	h := handlers{d}
	s.Handle("POST /v1/projects/{pid}/requests", api.ProjectUserOnly, h.newRequest)
	s.Handle("GET /v1/projects/{pid}/flow", api.ProjectScoped, h.flow)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/approve", api.ProjectUserOnly, h.approve)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/reject", api.ProjectUserOnly, h.decide(build.Reject))
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/confirm", api.ProjectUserOnly, h.decide(build.Confirm))
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/undo", api.ProjectUserOnly, h.undo)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/replan", api.ProjectUserOnly, h.replan)
	s.Handle("POST /v1/projects/{pid}/questions/{id}/answer", api.ProjectUserOnly, h.answer)
	s.Handle("GET /v1/projects/{pid}/memory", api.ProjectScoped, h.memory)
	s.Handle("POST /v1/projects/{pid}/memory", api.ProjectUserOnly, h.addMemory)
	s.Handle("POST /v1/projects/{pid}/memory/{id}/object", api.ProjectUserOnly, h.object)
	s.Handle("GET /v1/projects/{pid}/policy", api.ProjectScoped, h.policy)
	s.Handle("GET /v1/projects/{pid}/actions", api.ProjectScoped, h.actions)
	s.Handle("POST /v1/projects/{pid}/drift/adopt", api.ProjectUserOnly, h.adopt)
	s.Handle("POST /v1/projects/{pid}/blocks/{id}/resolve", api.ProjectUserOnly, h.resolve)
}

type handlers struct{ d Deps }

func (h handlers) project(w http.ResponseWriter, r *http.Request) (build.Project, bool) {
	p, err := h.d.Project(r.Context(), r.PathValue("pid"))
	if err != nil {
		api.WriteError(w, http.StatusNotFound, err)
		return p, false
	}
	return p, true
}

func status(err error) int {
	switch {
	case errors.Is(err, build.ErrState), errors.Is(err, engine.ErrConflict):
		return http.StatusConflict
	case errors.Is(err, engine.ErrForbidden):
		return http.StatusForbidden
	}
	return http.StatusBadRequest
}

func command(typ string, rev int, payload any) engine.Command {
	raw, _ := json.Marshal(payload)
	return engine.Command{Type: typ, ExpectedRevision: rev, Payload: raw}
}

// newRequest records the user's words and starts planning in the background.
func (h handlers) newRequest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil || req.Text == "" {
		api.WriteError(w, http.StatusBadRequest, errors.New("text is required"))
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	id := ids.New()
	if _, err := p.Engine.Execute(r.Context(), events.ActorUser, []engine.Command{
		command(engine.CreateNode, 0, map[string]any{"id": id, "type": "Request", "attrs": map[string]any{"name": req.Text, "text": req.Text, "status": "planning"}}),
	}); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	h.plan(r.PathValue("pid"), plan.Input{RequestID: id, Text: req.Text})
	api.WriteJSON(w, http.StatusOK, map[string]string{"request": id})
}

// plan runs the planner in the background and records how it ended on the Request.
func (h handlers) plan(pid string, in plan.Input) {
	go func() {
		ctx := h.d.Background
		p, err := h.d.Project(ctx, pid)
		if err != nil {
			log.Printf("plan: %v", err)
			return
		}
		if h.d.Files != nil {
			in.Files, _ = h.d.Files(ctx, pid)
		}
		cs, err := plan.Propose(ctx, h.d.Planner, p.Engine, p.Objects, in)
		attrs := map[string]any{"status": "planned", "changeSet": cs, "error": nil}
		if err != nil {
			attrs = map[string]any{"status": "failed", "error": err.Error(), "errorCode": llm.Code(err)}
		}
		if d, ok := p.Engine.Projection().Detail(in.RequestID); ok {
			p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, d.Node.Revision, map[string]any{"id": in.RequestID, "attrs": attrs})})
		}
	}()
}

func (h handlers) build(pid, csID string) {
	go func() {
		p, err := h.d.Project(h.d.Background, pid)
		if err != nil {
			log.Printf("build: %v", err)
			return
		}
		if err := h.d.Runner.Build(h.d.Background, p, csID); err != nil {
			log.Printf("build %s: %v", csID, err)
		}
	}()
}

func (h handlers) approve(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	needsBuild, err := build.Approve(r.Context(), p.Engine, r.PathValue("id"))
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	if needsBuild {
		h.build(r.PathValue("pid"), r.PathValue("id"))
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"building": needsBuild})
}

func (h handlers) decide(fn func(context.Context, *engine.Engine, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := h.project(w, r)
		if !ok {
			return
		}
		if err := fn(r.Context(), p.Engine, r.PathValue("id")); err != nil {
			api.WriteError(w, status(err), err)
			return
		}
		api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func (h handlers) undo(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if err := build.Undo(r.Context(), p, r.PathValue("id")); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// replan replaces a proposal whose questions are all answered with a new one.
func (h handlers) replan(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	csID := r.PathValue("id")
	d, found := p.Engine.Projection().Detail(csID)
	if !found || d.Node.Type != "ChangeSet" {
		api.WriteError(w, http.StatusNotFound, errors.New("unknown ChangeSet"))
		return
	}
	answers, open := build.Answers(p.Engine, csID)
	if open > 0 {
		api.WriteError(w, http.StatusConflict, errors.New("還有問題沒有回答"))
		return
	}
	reqID, _ := d.Node.Attrs["request"].(string)
	req, found := p.Engine.Projection().Detail(reqID)
	if !found {
		api.WriteError(w, http.StatusNotFound, errors.New("the request of this ChangeSet is gone"))
		return
	}
	if err := build.Supersede(r.Context(), p.Engine, csID); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	in := plan.Input{RequestID: reqID, Text: req.Node.Attrs["text"].(string)}
	for _, a := range answers {
		in.Answers = append(in.Answers, plan.Answer{Question: a["question"], Answer: a["answer"]})
	}
	p.Engine.Execute(r.Context(), events.ActorUser, []engine.Command{command(engine.UpdateNode, req.Node.Revision, map[string]any{"id": reqID, "attrs": map[string]any{"status": "planning"}})})
	h.plan(r.PathValue("pid"), in)
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h handlers) answer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Answer string `json:"answer"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Answer == "" {
		api.WriteError(w, http.StatusBadRequest, errors.New("answer is required"))
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if err := build.Answer(r.Context(), p.Engine, r.PathValue("id"), req.Answer); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// flowNode is a Request, ChangeSet or Question with everything the UI needs.
type flowNode struct {
	ID          string         `json:"id"`
	Type        string         `json:"type"`
	Attrs       map[string]any `json:"attrs"`
	Revision    int            `json:"revision"`
	Actor       string         `json:"actor"`
	Provisional bool           `json:"provisional"`
}

func (h handlers) flow(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	out := map[string][]flowNode{"requests": {}, "changeSets": {}, "questions": {}}
	key := map[string]string{"Request": "requests", "ChangeSet": "changeSets", "Question": "questions"}
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if k, ok := key[n.Type]; ok {
				out[k] = append(out[k], flowNode{ID: n.ID, Type: n.Type, Attrs: n.Attrs, Revision: n.Revision, Actor: n.Actor, Provisional: n.Provisional})
			}
		}
	})
	for k := range out {
		sort.Slice(out[k], func(i, j int) bool { return out[k][i].ID > out[k][j].ID }) // newest first (UUIDv7)
		if len(out[k]) > 100 {
			out[k] = out[k][:100]
		}
	}
	api.WriteJSON(w, http.StatusOK, out)
}

func (h handlers) memory(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	var items []memory.Item
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) { items = memory.All(g) })
	if items == nil {
		items = []memory.Item{}
	}
	api.WriteJSON(w, http.StatusOK, items)
}

var memoryLinks = map[string]string{"Note": "about", "Decision": "", "Constraint": "constrains", "FutureDirection": "anticipates"}

// addMemory records a memory the user states: it is long-term right away.
func (h handlers) addMemory(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type   string   `json:"type"`
		Text   string   `json:"text"`
		Blocks []string `json:"blocks"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Text == "" {
		api.WriteError(w, http.StatusBadRequest, errors.New("type and text are required"))
		return
	}
	link, known := memoryLinks[req.Type]
	if !known {
		api.WriteError(w, http.StatusBadRequest, errors.New("type must be Note, Decision, Constraint or FutureDirection"))
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	id := ids.New()
	cmds := []engine.Command{command(engine.CreateNode, 0, map[string]any{"id": id, "type": req.Type, "attrs": map[string]any{"text": req.Text, "name": req.Text}})}
	for _, b := range req.Blocks {
		if link == "" { // decided_by points from the block to the decision
			cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "decided_by", "from": b, "to": id}))
		} else {
			cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": link, "from": id, "to": b}))
		}
	}
	if _, err := p.Engine.Execute(r.Context(), events.ActorUser, cmds); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]string{"id": id})
}

func (h handlers) object(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	d, found := p.Engine.Projection().Detail(r.PathValue("id"))
	if !found || !policy.MemoryTypes[d.Node.Type] {
		api.WriteError(w, http.StatusNotFound, errors.New("unknown memory"))
		return
	}
	if _, err := p.Engine.Execute(r.Context(), events.ActorUser, []engine.Command{memory.Object(&d.Node)}); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h handlers) policy(w http.ResponseWriter, r *http.Request) {
	api.WriteJSON(w, http.StatusOK, map[string]any{"points": policy.Points(h.d.Safety), "majorBlockCount": policy.MajorBlockCount, "feedbackThreshold": policy.FeedbackThreshold})
}

// actions returns the recent action-stream events of one ChangeSet.
func (h handlers) actions(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	cs := r.URL.Query().Get("changeSet")
	var out []events.Event
	p.Engine.Log().Read(r.Context(), 0, func(e events.Event) error {
		if e.Stream != events.StreamAction {
			return nil
		}
		var payload struct {
			ChangeSet string `json:"changeSet"`
		}
		if json.Unmarshal(e.Payload, &payload) == nil && (cs == "" || payload.ChangeSet == cs) {
			out = append(out, e)
			if len(out) > 300 {
				out = out[1:]
			}
		}
		return nil
	})
	if out == nil {
		out = []events.Event{}
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// adopt gives code that no block owns provisional blocks (spec 9).
func (h handlers) adopt(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	n, err := build.Adopt(r.Context(), p)
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]int{"adopted": n})
}

// resolve applies the user's choice for a drift finding on a block.
func (h handlers) resolve(w http.ResponseWriter, r *http.Request) {
	var res build.Resolution
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&res); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if err := build.Resolve(r.Context(), p, r.PathValue("id"), res); err != nil {
		code := status(err)
		if errors.Is(err, build.ErrResolution) {
			code = http.StatusBadRequest
		}
		api.WriteError(w, code, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
