// Package flowapi is the API for the construction loop (spec 7): requests,
// proposals, questions, approval, construction results, memory and policy.
// Every decision here is the user's; the AI side runs in the background and
// reports through events.
package flowapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"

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
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/stop", api.ProjectUserOnly, h.stop)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/messages", api.ProjectUserOnly, h.say)
	s.Handle("PUT /v1/projects/{pid}/changesets/{id}/session", api.ProjectUserOnly, h.tune)
	s.Handle("GET /v1/projects/{pid}/changesets/{id}/usage", api.ProjectScoped, h.usage)
	s.Handle("GET /v1/projects/{pid}/usage", api.ProjectScoped, h.usage)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/replan", api.ProjectUserOnly, h.replan)
	s.Handle("POST /v1/projects/{pid}/questions/{id}/answer", api.ProjectUserOnly, h.answer)
	s.Handle("GET /v1/projects/{pid}/memory", api.ProjectScoped, h.memory)
	s.Handle("POST /v1/projects/{pid}/memory", api.ProjectUserOnly, h.addMemory)
	s.Handle("POST /v1/projects/{pid}/memory/{id}/object", api.ProjectUserOnly, h.object)
	s.Handle("GET /v1/projects/{pid}/policy", api.ProjectScoped, h.policy)
	s.Handle("GET /v1/projects/{pid}/actions", api.ProjectScoped, h.actions)
	s.Handle("POST /v1/projects/{pid}/drift/adopt", api.ProjectUserOnly, h.adopt)
	s.Handle("POST /v1/projects/{pid}/blocks/{id}/resolve", api.ProjectUserOnly, h.resolve)
	s.Handle("GET /v1/projects/{pid}/blocks/{id}/marks", api.ProjectScoped, h.marks)
	s.Handle("GET /v1/projects/{pid}/blocks/{id}/history", api.ProjectScoped, h.history)
	s.Handle("GET /v1/projects/{pid}/blocks/{id}/parameters", api.ProjectScoped, h.parameters)
	s.Handle("POST /v1/projects/{pid}/blocks/{id}/parameters", api.ProjectUserOnly, h.addParameter)
	s.Handle("PUT /v1/projects/{pid}/parameters/{id}", api.ProjectUserOnly, h.setParameter)
	s.Handle("DELETE /v1/projects/{pid}/parameters/{id}", api.ProjectUserOnly, h.removeParameter)
	s.Handle("POST /v1/projects/{pid}/marks/{seq}/blocks", api.ProjectUserOnly, h.markAgain)
	s.Handle("POST /v1/projects/{pid}/marks/{seq}/label", api.ProjectUserOnly, h.label)
	s.Handle("GET /v1/projects/{pid}/marks/{seq}/revert", api.ProjectScoped, h.revertCheck)
	s.Handle("POST /v1/projects/{pid}/marks/{seq}/revert", api.ProjectUserOnly, h.revert)
	s.Handle("GET /v1/projects/{pid}/blocks/{id}/removal", api.ProjectScoped, h.removal)
	s.Handle("POST /v1/projects/{pid}/blocks/{id}/remove", api.ProjectUserOnly, h.remove)
	s.Handle("GET /v1/projects/{pid}/objects/{hash}", api.ProjectUserOnly, h.storedObject)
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
		// Scope locks the request to blocks: the AI works on them only.
		Scope []string `json:"scope"`
		// Images go with the request.
		Images []imageIn `json:"images"`
		// Build is "施工" on a block: the click is the approval, so a clean
		// proposal starts at once (spec 13.1). It needs a scope.
		Build bool `json:"build"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil || req.Text == "" {
		api.WriteError(w, http.StatusBadRequest, errors.New("text is required"))
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	for _, b := range req.Scope {
		if d, ok := p.Engine.Projection().Detail(b); !ok || d.Node.Type != "Block" {
			api.WriteError(w, http.StatusBadRequest, errors.New("scope must name blocks"))
			return
		}
	}
	images, err := decodeImages(req.Images)
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	if req.Build && len(req.Scope) == 0 {
		api.WriteError(w, http.StatusBadRequest, errors.New("施工 needs the block it is for (scope)"))
		return
	}
	id, err := h.requestFull(r.Context(), r.PathValue("pid"), p, req.Text, req.Scope, images, req.Build)
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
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
		d, ok := p.Engine.Projection().Detail(in.RequestID)
		if ok {
			p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, d.Node.Revision, map[string]any{"id": in.RequestID, "attrs": attrs})})
		}
		if err == nil && ok && d.Node.Attrs["build"] == true {
			h.buildNow(ctx, pid, p, cs)
		}
	}()
}

// buildNow approves a "施工" request's proposal when it is clean: the user's
// click was the approval. Questions are answered first (the re-plan comes
// back here); a proposal that reaches outside the block, is a major change or
// is high risk waits for an explicit approval, with the reason on it.
func (h handlers) buildNow(ctx context.Context, pid string, p build.Project, csID string) {
	d, ok := p.Engine.Projection().Detail(csID)
	if !ok || d.Node.Attrs["status"] != policy.StatusProposed {
		return
	}
	if held := heldReason(d.Node.Attrs); held != "" {
		p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, d.Node.Revision, map[string]any{"id": csID, "attrs": map[string]any{"held": held}})})
		return
	}
	needsBuild, err := build.Approve(ctx, p.Engine, csID)
	if err != nil {
		log.Printf("施工 %s: %v", csID, err)
		return
	}
	if needsBuild {
		h.build(pid, csID)
	}
}

// heldReason says why a "施工" proposal still needs an explicit approval ("" if it does not).
func heldReason(attrs map[string]any) string {
	if attrs["major"] == true {
		return "這是大幅修改，需要你批准"
	}
	if attrs["risk"] == "high" {
		return "風險高，需要你批准"
	}
	items, _ := attrs["items"].([]any)
	for _, it := range items {
		if m, ok := it.(map[string]any); ok && m["outside"] == true {
			return "牽涉這個積木以外的功能，需要你批准"
		}
	}
	return ""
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
	in := plan.Input{RequestID: reqID, Text: req.Node.Attrs["text"].(string), Images: loadImages(r.Context(), p, req.Node.Attrs["images"])}
	if scope, ok := req.Node.Attrs["scope"].([]any); ok {
		for _, s := range scope {
			if id, ok := s.(string); ok {
				in.Scope = append(in.Scope, id)
			}
		}
	}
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
	// A removal question acts on the answer: keep, move the shared parts, or ask the AI.
	if d, found := p.Engine.Projection().Detail(r.PathValue("id")); found && d.Node.Attrs["kind"] == "removal" {
		text, err := build.AnswerRemoval(r.Context(), p, r.PathValue("id"), req.Answer)
		if err != nil {
			api.WriteError(w, status(err), err)
			return
		}
		out := map[string]any{"ok": true}
		if text != "" {
			id, err := h.request(r.Context(), r.PathValue("pid"), p, text)
			if err != nil {
				api.WriteError(w, status(err), err)
				return
			}
			out["request"] = id
		}
		api.WriteJSON(w, http.StatusOK, out)
		return
	}
	if err := build.Answer(r.Context(), p.Engine, r.PathValue("id"), req.Answer); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// request records the user's words as a Request and starts planning it.
func (h handlers) request(ctx context.Context, pid string, p build.Project, text string) (string, error) {
	return h.requestIn(ctx, pid, p, text, nil)
}

// requestIn is a request locked to blocks (none: the whole project).
func (h handlers) requestIn(ctx context.Context, pid string, p build.Project, text string, scope []string) (string, error) {
	return h.requestWith(ctx, pid, p, text, scope, nil)
}

// requestWith is a request with pictures; they are kept as objects.
func (h handlers) requestWith(ctx context.Context, pid string, p build.Project, text string, scope []string, images []llm.Image) (string, error) {
	return h.requestFull(ctx, pid, p, text, scope, images, false)
}

// requestFull also marks a "施工" request (buildNow approves its clean proposal).
func (h handlers) requestFull(ctx context.Context, pid string, p build.Project, text string, scope []string, images []llm.Image, buildIt bool) (string, error) {
	id := ids.New()
	attrs := map[string]any{"name": text, "text": text, "status": "planning"}
	if buildIt {
		attrs["build"] = true
	}
	if len(scope) > 0 {
		attrs["scope"] = scope
	}
	if len(images) > 0 {
		var kept []map[string]string
		for i := range images {
			hash, err := p.Objects.PutObject(ctx, images[i].Data)
			if err != nil {
				return "", err
			}
			images[i].Object = hash
			kept = append(kept, map[string]string{"object": hash, "mediaType": images[i].MediaType})
		}
		attrs["images"] = kept
	}
	if _, err := p.Engine.Execute(ctx, events.ActorUser, []engine.Command{
		command(engine.CreateNode, 0, map[string]any{"id": id, "type": "Request", "attrs": attrs}),
	}); err != nil {
		return "", err
	}
	h.plan(pid, plan.Input{RequestID: id, Text: text, Scope: scope, Images: images})
	return id, nil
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

// markView is one construction mark as a block shows it.
type markView struct {
	build.MarkRecord
	At   string `json:"at"`
	Goal string `json:"goal"`
}

// marks returns what construction really did to a block and the features in
// it: files added, changed or deleted, and commands such as installs. A mark
// can name several blocks (the change is contained by each of them).
func (h handlers) marks(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	root := r.PathValue("id")
	within := map[string]bool{root: true}
	goals := map[string]string{}
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		parents := g.Parents()
		for _, n := range g.Nodes() {
			if n.Type == "ChangeSet" {
				goals[n.ID], _ = n.Attrs["goal"].(string)
			}
			for cur, i := n.ID, 0; cur != "" && i < 64; i++ {
				if cur == root {
					within[n.ID] = true
					break
				}
				cur = parents[cur]
			}
		}
	})
	all, err := build.ReadMarks(r.Context(), p.Engine.Log())
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	out := []markView{}
	for i := len(all) - 1; i >= 0 && len(out) < 500; i-- { // newest first
		m := all[i]
		for _, b := range m.Blocks {
			if within[b] {
				out = append(out, markView{MarkRecord: m, At: m.At.Local().Format("2006-01-02 15:04"), Goal: goals[m.ChangeSet]})
				break
			}
		}
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// markAgain is the user marking an existing change with more blocks.
func (h handlers) markAgain(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Blocks []string `json:"blocks"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Blocks) == 0 {
		api.WriteError(w, http.StatusBadRequest, errors.New("blocks is required"))
		return
	}
	seq, err := strconv.ParseInt(r.PathValue("seq"), 10, 64)
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if err := build.AddMarkBlocks(r.Context(), p, seq, req.Blocks); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// removal previews what removing a block would take from other features.
func (h handlers) removal(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	shared, err := build.RemovalCheck(r.Context(), p, r.PathValue("id"))
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"shared": shared})
}

// remove removes a block, or asks first (a removal question) when changes in
// it are contained by other features.
func (h handlers) remove(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if _, busy := h.d.Runner.Active(r.PathValue("pid")); busy {
		api.WriteError(w, http.StatusConflict, errors.New("施工進行中，結束後再移除積木"))
		return
	}
	q, shared, err := build.RequestRemoval(r.Context(), p, r.PathValue("id"))
	if err != nil {
		code := status(err)
		if errors.Is(err, build.ErrResolution) {
			code = http.StatusBadRequest
		}
		api.WriteError(w, code, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"removed": q == "", "question": q, "shared": shared})
}

// storedObject returns a stored object as text (a mark's diff or output).
func (h handlers) storedObject(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	data, err := p.Objects.GetObject(r.Context(), r.PathValue("hash"))
	if err != nil {
		api.WriteError(w, http.StatusNotFound, err)
		return
	}
	// Pictures are shown as pictures; everything else is text.
	if kind := http.DetectContentType(data); strings.HasPrefix(kind, "image/") {
		w.Header().Set("Content-Type", kind)
	} else {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	w.Write(data)
}

// stop is the user stopping the builder mid-construction (the agent's hands
// are the user's to stop at any time).
func (h handlers) stop(w http.ResponseWriter, r *http.Request) {
	if cs, busy := h.d.Runner.Active(r.PathValue("pid")); !busy || cs != r.PathValue("id") {
		api.WriteError(w, http.StatusConflict, errors.New("這個提案沒有在施工"))
		return
	}
	h.d.Runner.Stop(r.PathValue("pid"))
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func markSeq(w http.ResponseWriter, r *http.Request) (int64, bool) {
	seq, err := strconv.ParseInt(r.PathValue("seq"), 10, 64)
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return 0, false
	}
	return seq, true
}

// label is the user naming a change in their own words (Update).
func (h handlers) label(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label string `json:"label"`
		Note  string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	seq, ok := markSeq(w, r)
	if !ok {
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if err := build.LabelMark(r.Context(), p, seq, req.Label, req.Note); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// revertCheck says what taking a change back would involve.
func (h handlers) revertCheck(w http.ResponseWriter, r *http.Request) {
	seq, ok := markSeq(w, r)
	if !ok {
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	c, _, err := build.CheckRevert(r.Context(), p, seq)
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, c)
}

// revert takes one change back (Delete). When it affects more than that
// change, the answer is 409 with what it affects until the user confirms.
func (h handlers) revert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Confirm bool `json:"confirm"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	seq, ok := markSeq(w, r)
	if !ok {
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if _, busy := h.d.Runner.Active(r.PathValue("pid")); busy {
		api.WriteError(w, http.StatusConflict, errors.New("施工進行中，結束後再撤回改動"))
		return
	}
	c, err := build.RevertMark(r.Context(), p, seq, req.Confirm)
	switch {
	case errors.Is(err, build.ErrNeedsConfirm):
		api.WriteJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "check": c})
	case errors.Is(err, build.ErrResolution):
		api.WriteError(w, http.StatusBadRequest, err)
	case err != nil:
		api.WriteError(w, status(err), err)
	default:
		api.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "check": c})
	}
}

// parameters lists a block's adjustable settings with their values in the code now.
func (h handlers) parameters(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	api.WriteJSON(w, http.StatusOK, build.Parameters(p, r.PathValue("id")))
}

// addParameter is the user declaring a setting by pointing at its line.
func (h handlers) addParameter(w http.ResponseWriter, r *http.Request) {
	var d build.ParameterDecl
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&d); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	id, err := build.DeclareParameter(r.Context(), p, events.ActorUser, r.PathValue("id"), d)
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]string{"id": id})
}

// setParameter is the user changing a setting: the code changes, on record.
func (h handlers) setParameter(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if _, busy := h.d.Runner.Active(r.PathValue("pid")); busy {
		api.WriteError(w, http.StatusConflict, errors.New("施工進行中，結束後再調整參數"))
		return
	}
	v, err := build.SetParameter(r.Context(), p, r.PathValue("id"), req.Value)
	if err != nil {
		code := status(err)
		if errors.Is(err, build.ErrResolution) {
			code = http.StatusBadRequest
		}
		api.WriteError(w, code, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]string{"value": v})
}

// removeParameter takes a setting off the block; the code stays as it is.
func (h handlers) removeParameter(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if err := build.RemoveParameter(r.Context(), p, r.PathValue("id")); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// history is a block's change history as a graph: lanes and entries.
func (h handlers) history(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	hist, err := build.BlockHistory(r.Context(), p, r.PathValue("id"))
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, hist)
}

// imageIn is a picture sent by the user (base64).
type imageIn struct {
	MediaType string `json:"mediaType"`
	Data      string `json:"data"`
}

// maxImage is the largest picture the user can send (models take about 5 MB).
const maxImage = 5 << 20

func decodeImages(in []imageIn) ([]llm.Image, error) {
	var out []llm.Image
	for _, img := range in {
		ok := false
		for _, t := range llm.ImageTypes {
			ok = ok || t == img.MediaType
		}
		if !ok {
			return nil, fmt.Errorf("圖片只能是 PNG、JPEG、GIF 或 WebP")
		}
		data, err := base64.StdEncoding.DecodeString(img.Data)
		if err != nil {
			return nil, fmt.Errorf("圖片資料有誤：%w", err)
		}
		if len(data) > maxImage {
			return nil, fmt.Errorf("圖片太大（%d KB，最多 %d KB）", len(data)>>10, maxImage>>10)
		}
		out = append(out, llm.Image{MediaType: img.MediaType, Data: data})
	}
	return out, nil
}

// loadImages reads pictures kept with a request.
func loadImages(ctx context.Context, p build.Project, v any) []llm.Image {
	list, _ := v.([]any)
	var out []llm.Image
	for _, item := range list {
		m, _ := item.(map[string]any)
		hash, _ := m["object"].(string)
		kind, _ := m["mediaType"].(string)
		if data, err := p.Objects.GetObject(ctx, hash); err == nil {
			out = append(out, llm.Image{MediaType: kind, Data: data, Object: hash})
		}
	}
	return out
}

// say is the user talking to the builder while it works (text and pictures).
func (h handlers) say(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text   string    `json:"text"`
		Images []imageIn `json:"images"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(&req); err != nil || (strings.TrimSpace(req.Text) == "" && len(req.Images) == 0) {
		api.WriteError(w, http.StatusBadRequest, errors.New("要有文字或圖片"))
		return
	}
	images, err := decodeImages(req.Images)
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if err := h.d.Runner.Say(r.Context(), p, r.PathValue("id"), strings.TrimSpace(req.Text), images); err != nil {
		code := status(err)
		if errors.Is(err, build.ErrNotRunning) {
			code = http.StatusConflict
		}
		api.WriteError(w, code, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// tune changes a construction's effort or model (before it starts, or while it runs).
func (h handlers) tune(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Effort string `json:"effort"`
		Model  string `json:"model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if err := build.Tune(r.Context(), h.d.Runner, p, r.PathValue("id"), req.Effort, strings.TrimSpace(req.Model)); err != nil {
		code := status(err)
		if errors.Is(err, build.ErrResolution) {
			code = http.StatusBadRequest
		}
		api.WriteError(w, code, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// usage sums the model calls of one construction (its planning included) or of the project.
func (h handlers) usage(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	u, err := build.SumUsage(r.Context(), p, r.PathValue("id"))
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, u)
}
