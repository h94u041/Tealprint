package flowapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/docs"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/plan"
	"tealprint/internal/policy"
)

// A request's planning ends one way or another (spec 7): planned, failed,
// canceled by you, or interrupted when TealPrint closed while planning. It
// never stays "planning" with nothing behind it.

// Request statuses beyond planning/planned/failed.
const (
	requestCanceled = "canceled" // you canceled the planning
	requestDropped  = "dropped"  // you removed a failed request
)

// Why planning failed when it was not the model's answer.
const (
	codeInterrupted = "interrupted"
	codeTimeout     = "timeout"
)

// planLimit is how long planning may take before it is stopped.
var planLimit = 15 * time.Minute

// planRun is a planning in progress; canceling it stops the model call.
type planRun struct{ cancel context.CancelFunc }

// planning holds the requests being planned in this run, by request ID.
var planning sync.Map

func (h handlers) mountRequests(s *api.Server) {
	s.Handle("POST /v1/projects/{pid}/requests/{id}/cancel", api.ProjectUserOnly, h.cancelRequest)
	s.Handle("POST /v1/projects/{pid}/requests/{id}/retry", api.ProjectUserOnly, h.retryRequest)
	s.Handle("POST /v1/projects/{pid}/requests/{id}/drop", api.ProjectUserOnly, h.dropRequest)
	s.Handle("POST /v1/projects/{pid}/requests/{id}/supplement", api.ProjectUserOnly, h.supplementRequest)
}

// supplementRequest is something the user adds while waiting for the
// planning (spec 25): every plan of the request carries it from now on, and
// one added while planning has the request planned again when that ends.
func (h handlers) supplementRequest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil || strings.TrimSpace(in.Text) == "" {
		api.WriteError(w, http.StatusBadRequest, errors.New("text is required"))
		return
	}
	p, req, ok := h.requestNode(w, r)
	if !ok {
		return
	}
	list := append(supplementsOf(req), strings.TrimSpace(in.Text))
	if _, err := p.Engine.Execute(r.Context(), events.ActorUser, []engine.Command{command(engine.UpdateNode, req.Revision, map[string]any{"id": req.ID, "attrs": map[string]any{"supplements": list}})}); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// supplementsOf are what the user added to a request while waiting.
func supplementsOf(req graph.Node) []string {
	var out []string
	switch v := req.Attrs["supplements"].(type) {
	case []string:
		out = append(out, v...)
	case []any:
		for _, s := range v {
			if t, ok := s.(string); ok {
				out = append(out, t)
			}
		}
	}
	return out
}

// supplementsIn counts the supplements a planner input carries.
func supplementsIn(in plan.Input) (n int) {
	for _, a := range in.Answers {
		if a.Question == docs.SupplementQuestion {
			n++
		}
	}
	return n
}

// RecoverPlanning marks the requests an earlier run left planning as
// interrupted: nothing plans them any more. It is called when a project is
// first opened in a run.
func RecoverPlanning(ctx context.Context, p build.Project) {
	var stale []graph.Node
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type != "Request" || n.Attrs["status"] != policy.StatusPlanning {
				continue
			}
			if _, running := planning.Load(n.ID); !running {
				stale = append(stale, *n)
			}
		}
	})
	for _, n := range stale {
		if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, n.Revision, map[string]any{"id": n.ID, "attrs": map[string]any{
			"status": policy.StatusFailed, "errorCode": codeInterrupted, "error": "規劃被中斷：TealPrint 在規劃途中關閉了。",
		}})}); err != nil {
			log.Printf("interrupted request %s: %v", n.ID, err)
		}
	}
}

// requestNode is a Request of the project, by the route's id.
func (h handlers) requestNode(w http.ResponseWriter, r *http.Request) (build.Project, graph.Node, bool) {
	p, ok := h.project(w, r)
	if !ok {
		return p, graph.Node{}, false
	}
	d, found := p.Engine.Projection().Detail(r.PathValue("id"))
	if !found || d.Node.Type != "Request" {
		api.WriteError(w, http.StatusNotFound, errors.New("unknown request"))
		return p, graph.Node{}, false
	}
	return p, d.Node, true
}

// cancelRequest stops a planning: the model call ends and what it would
// have proposed is not used.
func (h handlers) cancelRequest(w http.ResponseWriter, r *http.Request) {
	p, req, ok := h.requestNode(w, r)
	if !ok {
		return
	}
	if req.Attrs["status"] != policy.StatusPlanning {
		api.WriteError(w, http.StatusConflict, errors.New("這個需求不在規劃中"))
		return
	}
	if _, err := p.Engine.Execute(r.Context(), events.ActorUser, []engine.Command{command(engine.UpdateNode, req.Revision, map[string]any{"id": req.ID, "attrs": map[string]any{"status": requestCanceled}})}); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	if run, ok := planning.Load(req.ID); ok {
		run.(*planRun).cancel()
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// retryRequest plans a failed request again, as it was sent.
func (h handlers) retryRequest(w http.ResponseWriter, r *http.Request) {
	p, req, ok := h.requestNode(w, r)
	if !ok {
		return
	}
	if req.Attrs["status"] != policy.StatusFailed {
		api.WriteError(w, http.StatusConflict, errors.New("只有沒有成功的需求可以重新送出"))
		return
	}
	if _, err := p.Engine.Execute(r.Context(), events.ActorUser, []engine.Command{command(engine.UpdateNode, req.Revision, map[string]any{"id": req.ID, "attrs": map[string]any{
		"status": policy.StatusPlanning, "error": nil, "errorCode": nil, "planningSince": now(),
	}})}); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	h.plan(r.PathValue("pid"), requestInput(r.Context(), p, req))
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// dropRequest removes a failed request from the work list.
func (h handlers) dropRequest(w http.ResponseWriter, r *http.Request) {
	p, req, ok := h.requestNode(w, r)
	if !ok {
		return
	}
	if req.Attrs["status"] != policy.StatusFailed && req.Attrs["status"] != statusAnswered {
		api.WriteError(w, http.StatusConflict, errors.New("只有沒有成功的需求可以移除"))
		return
	}
	if _, err := p.Engine.Execute(r.Context(), events.ActorUser, []engine.Command{command(engine.UpdateNode, req.Revision, map[string]any{"id": req.ID, "attrs": map[string]any{"status": requestDropped}})}); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// requestInput is what the planner is given for a request: its words, scope and pictures.
func requestInput(ctx context.Context, p build.Project, req graph.Node) plan.Input {
	text, _ := req.Attrs["text"].(string)
	start, _ := req.Attrs["start"].(string)
	in := plan.Input{RequestID: req.ID, Text: text, Start: start, Images: loadImages(ctx, p, req.Attrs["images"])}
	switch scope := req.Attrs["scope"].(type) {
	case []string:
		in.Scope = append(in.Scope, scope...)
	case []any:
		for _, s := range scope {
			if id, ok := s.(string); ok {
				in.Scope = append(in.Scope, id)
			}
		}
	}
	if raw, err := json.Marshal(req.Attrs["seeds"]); err == nil {
		json.Unmarshal(raw, &in.Seeds)
	}
	for _, s := range supplementsOf(req) {
		in.Answers = append(in.Answers, plan.Answer{Question: docs.SupplementQuestion, Answer: s})
	}
	return in
}

// answeredAll: 「現在施作」 whose planner questions are all answered is
// planned again with the answers and goes on by itself; the click was the
// approval. A queued request waits for 「依回答重新提案」.
func (h handlers) answeredAll(ctx context.Context, pid string, p build.Project, q map[string]any) error {
	csID, _ := q["changeSet"].(string)
	cs, ok := p.Engine.Projection().Detail(csID)
	if !ok || cs.Node.Attrs["status"] != policy.StatusWaiting {
		return nil
	}
	reqID, _ := cs.Node.Attrs["request"].(string)
	req, ok := p.Engine.Projection().Detail(reqID)
	if !ok || req.Node.Attrs["build"] != true {
		return nil
	}
	if _, open := build.Answers(p.Engine, csID); open > 0 {
		return nil
	}
	return h.replanWith(ctx, pid, p, csID, nil)
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }
