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
	"maps"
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
	// RequireProjectDoc: construction waits until the project has its working
	// document (spec 7: clarify, write it down, then work).
	RequireProjectDoc bool
}

// Mount registers the routes.
func Mount(s *api.Server, d Deps) {
	h := handlers{d}
	h.mountDocs(s)
	h.mountPolicy(s)
	h.mountChat(s)
	s.Handle("GET /v1/projects/{pid}/batches", api.ProjectScoped, h.batches)
	s.Handle("GET /v1/projects/{pid}/blocks/{id}/rollback", api.ProjectScoped, h.rollbackPlan)
	s.Handle("POST /v1/projects/{pid}/blocks/{id}/rollback", api.ProjectUserOnly, h.rollback)
	s.Handle("PUT /v1/projects/{pid}/blocks/{id}/conformance", api.ProjectUserOnly, h.conformance)
	s.Handle("POST /v1/projects/{pid}/requests", api.ProjectUserOnly, h.newRequest)
	s.Handle("GET /v1/projects/{pid}/flow", api.ProjectScoped, h.flow)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/approve", api.ProjectUserOnly, h.approve)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/reject", api.ProjectUserOnly, h.decideAndLearn(build.Reject, "changeset", false))
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/confirm", api.ProjectUserOnly, h.decideAndLearn(build.Confirm, "result", true))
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
		} else if err == nil && ok {
			h.autoApprove(ctx, pid, p, cs)
		}
	}()
}

// buildNow handles the proposal of a "施工" request (spec 13.1): the click
// was the approval. Questions are answered first (the re-plan comes back
// here). Beyond the block (D9):
//   - major or high risk: plan again for this block alone; what goes beyond
//     becomes dashed blocks, and after building TealPrint asks whether to keep
//     them as this request's scope;
//   - reaching other features: a question (go on / this block only / cancel).
//
// TealPrint learns per situation (LearnFrom) and stops asking once learned,
// leaving a notice instead.
func (h handlers) buildNow(ctx context.Context, pid string, p build.Project, csID string) {
	d, ok := p.Engine.Projection().Detail(csID)
	if !ok || d.Node.Attrs["status"] != policy.StatusProposed {
		return
	}
	attrs := d.Node.Attrs
	reqID, _ := attrs["request"].(string)
	req, _ := p.Engine.Projection().Detail(reqID)
	narrowed := req.Node.Attrs["narrowed"] == true
	var learnedOutside, learnedMajor bool
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		learnedOutside = build.Learned(g, build.SituationBuildOutside)
		learnedMajor = build.Learned(g, build.SituationBuildMajor)
	})
	note := func(text string) {
		if cur, ok := p.Engine.Projection().Detail(csID); ok {
			p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, cur.Node.Revision, map[string]any{"id": csID, "attrs": map[string]any{"held": nil, "notice": text}})})
		}
	}
	hold := func(text string) {
		if cur, ok := p.Engine.Projection().Detail(csID); ok {
			p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, cur.Node.Revision, map[string]any{"id": csID, "attrs": map[string]any{"held": text}})})
		}
	}

	if attrs["major"] == true || attrs["risk"] == "high" {
		if narrowed {
			hold("從積木按了「施工」，但縮小到這個積木後，仍然是大幅修改或風險高，需要你批准。")
			return
		}
		// Build the block alone first; what goes beyond becomes dashed blocks.
		if err := h.replanWith(ctx, pid, p, csID, []plan.Answer{{Question: "這次施工的範圍", Answer: narrowAnswer}}, true); err != nil {
			log.Printf("施工 %s: %v", csID, err)
		}
		return
	}
	if outside := outsideNames(attrs); len(outside) > 0 {
		reasons := minorReasons(attrs)
		switch {
		case learnedOutside:
			note("依照你過去的選擇，牽涉其他功能（" + strings.Join(outside, "、") + "）也照樣施工，這次沒有問你。可以撤回這次施工；在工程記憶把這條標成不對，就會恢復詢問。")
		case len(reasons) > 0:
			// The planner judged every change outside the block small: it tells instead of asking.
			note("AI 判斷牽涉其他功能（" + strings.Join(outside, "、") + "）的部分很小，沒有問你：" + strings.Join(reasons, "；") + "。可以撤回這次施工。")
		default:
			h.ask(ctx, p, csID, kindBuildOutside,
				"這次施工會動到鎖定範圍以外的功能："+strings.Join(outside, "、")+"。要怎麼做？",
				[]string{answerGoOn, answerThisOnly, answerCancel}, nil)
			return
		}
	}
	if !h.approveAndBuild(ctx, pid, p, csID) || !narrowed {
		return
	}
	// The dashed blocks this narrowed request proposed: this request's scope.
	created := createdDashed(p, csID)
	if len(created) == 0 {
		return
	}
	names := blockNames(p, created)
	if learnedMajor {
		note("AI 另外提出了 " + strings.Join(names, "、") + "（虛線積木），這是這次需求的施工範圍。依照你過去的選擇保留了，這次沒有問你。")
		return
	}
	h.ask(ctx, p, csID, kindBuildScope,
		"這次的修改原本是大幅修改或高風險，所以先只完成了這個積木。AI 另外提出的 "+strings.Join(names, "、")+" 是這次需求的施工範圍（虛線，還沒施工）。要保留嗎？",
		[]string{answerKeep, answerRemove}, created)
}

// What a narrowed re-plan is told.
const narrowAnswer = "只完成鎖定的積木本身，範圍盡量小；超出這個積木、或屬於大幅修改的部分不要施工，改列成新的功能積木（newBlocks，status 用 planned），讓使用者確認。"

// Questions about 施工 beyond the block and about external changes, and their options.
const (
	kindExternal     = "external"
	answerRecord     = "記下來（是這個積木的改動）"
	answerRollback   = "改錯了，回滾成 TealPrint 上次留下的樣子"
	kindBuildOutside = "build_outside"
	kindBuildScope   = "build_scope"
	answerGoOn       = "照樣施工（包含這些功能）"
	answerThisOnly   = "只做這個積木（其他的改成虛線積木）"
	answerCancel     = "取消"
	answerKeep       = "保留，之後再施工"
	answerRemove     = "不要，移除這些虛線積木"
)

// ask puts a question on a ChangeSet (optionally about blocks).
func (h handlers) ask(ctx context.Context, p build.Project, csID, kind, text string, options, blocks []string) {
	qid := ids.New()
	attrs := map[string]any{"kind": kind, "text": text, "options": options, "status": "open", "changeSet": csID}
	if len(blocks) > 0 {
		attrs["blocks"] = blocks
	}
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{
		command(engine.CreateNode, 0, map[string]any{"id": qid, "type": "Question", "attrs": attrs}),
		command(engine.CreateEdge, 0, map[string]any{"type": "asks_about", "from": qid, "to": csID}),
	}); err != nil {
		log.Printf("ask %s: %v", csID, err)
	}
}

// approveAndBuild approves a proposal for the user (their click or answer) and starts building.
func (h handlers) approveAndBuild(ctx context.Context, pid string, p build.Project, csID string) bool {
	if h.needsBuild(p, csID) && h.docMissing(ctx, p) {
		if cur, ok := p.Engine.Projection().Detail(csID); ok {
			p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, cur.Node.Revision, map[string]any{"id": csID, "attrs": map[string]any{"held": errNoProjectDoc}})})
		}
		return false
	}
	needsBuild, err := build.Approve(ctx, p.Engine, csID)
	if err != nil {
		log.Printf("施工 %s: %v", csID, err)
		return false
	}
	h.writeRequestDoc(ctx, p, csID)
	if needsBuild {
		h.startBuild(ctx, pid, p, csID)
	}
	return true
}

// startBuild starts an approved construction once the changes made outside
// TealPrint since it last left the code are confirmed (spec 9, R7): one
// question per block. Once TealPrint has learned (positive feedback), it
// records them by itself and says so; they can be rolled back.
func (h handlers) startBuild(ctx context.Context, pid string, p build.Project, csID string) {
	h.confirmProvisional(ctx, p, csID) // construction goes on on top of them
	h.syncDocs(ctx, p)                 // document edits are the documents' versions, not external code changes
	build.Adopt(ctx, p)                // new files get a block before they are attributed
	hash, changes, err := build.ExternalChanges(ctx, p)
	if err != nil {
		log.Printf("external changes before %s: %v", csID, err)
	}
	if err != nil || len(changes) == 0 {
		h.build(pid, csID)
		return
	}
	var learned bool
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) { learned = build.Learned(g, build.SituationExternal) })
	if learned {
		if err := build.RecordExternal(ctx, p, hash, changes, "依照你過去的選擇自動記下"); err != nil {
			log.Printf("record external changes: %v", err)
		}
		files := make([]string, 0, len(changes))
		for _, c := range changes {
			files = append(files, c.Path)
		}
		if cur, ok := p.Engine.Projection().Detail(csID); ok {
			p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, cur.Node.Revision, map[string]any{"id": csID, "attrs": map[string]any{
				"notice": "施工前發現 " + strconv.Itoa(len(changes)) + " 個在 TealPrint 以外的修改（" + strings.Join(files, "、") + "），依照你過去的選擇記成「外部修改」，這次沒有問你。每一筆都可以在積木的施工標記裡回滾；在工程記憶把這條標成不對，就會恢復詢問。",
			}})})
		}
		h.build(pid, csID)
		return
	}
	// One question per block; the construction waits for the answers.
	byBlock := map[string][]build.ExternalChange{}
	var order []string
	for _, c := range changes {
		if _, ok := byBlock[c.Block]; !ok {
			order = append(order, c.Block)
		}
		byBlock[c.Block] = append(byBlock[c.Block], c)
	}
	for _, b := range order {
		name := "沒有歸屬的檔案"
		if d, ok := p.Engine.Projection().Detail(b); ok {
			if n, _ := d.Node.Attrs["name"].(string); n != "" {
				name = "「" + n + "」"
			}
		}
		var lines []string
		for _, c := range byBlock[b] {
			lines = append(lines, externalLine(c))
		}
		qid := ids.New()
		if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{
			command(engine.CreateNode, 0, map[string]any{"id": qid, "type": "Question", "attrs": map[string]any{
				"kind": kindExternal, "status": "open", "changeSet": csID, "block": b, "snapshot": hash, "changes": byBlock[b],
				"text":    "施工前發現" + name + "有 " + strconv.Itoa(len(byBlock[b])) + " 個在 TealPrint 以外的修改：" + strings.Join(lines, "；") + "。",
				"options": []string{answerRecord, answerRollback},
			}}),
			command(engine.CreateEdge, 0, map[string]any{"type": "asks_about", "from": qid, "to": csID}),
		}); err != nil {
			log.Printf("ask about external changes: %v", err)
		}
	}
	if cur, ok := p.Engine.Projection().Detail(csID); ok {
		p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, cur.Node.Revision, map[string]any{"id": csID, "attrs": map[string]any{
			"waitingExternal": true, "held": "施工前要先確認在 TealPrint 以外的修改（每個積木一題），回答完就開始施工。",
		}})})
	}
}

func externalLine(c build.ExternalChange) string {
	switch c.Op {
	case build.OpAdd:
		return "新增 " + c.Path
	case build.OpDelete:
		return "刪除 " + c.Path
	}
	return "修改 " + c.Path + "（+" + strconv.Itoa(c.Added) + " −" + strconv.Itoa(c.Gone) + " 行）"
}

// replanWith replaces a proposal with a new plan of the same request, with
// the answers given so far and more. narrow marks a request planned for the
// block alone (it is not narrowed twice).
func (h handlers) replanWith(ctx context.Context, pid string, p build.Project, csID string, more []plan.Answer, narrow bool) error {
	d, ok := p.Engine.Projection().Detail(csID)
	if !ok || d.Node.Type != "ChangeSet" {
		return errors.New("unknown ChangeSet")
	}
	reqID, _ := d.Node.Attrs["request"].(string)
	req, ok := p.Engine.Projection().Detail(reqID)
	if !ok {
		return errors.New("the request of this ChangeSet is gone")
	}
	answers, _ := build.Answers(p.Engine, csID)
	if err := build.Supersede(ctx, p.Engine, csID); err != nil {
		return err
	}
	in := plan.Input{RequestID: reqID, Text: req.Node.Attrs["text"].(string), Images: loadImages(ctx, p, req.Node.Attrs["images"])}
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
	in.Answers = append(in.Answers, more...)
	reqAttrs := map[string]any{"status": "planning"}
	if narrow {
		reqAttrs["narrowed"] = true
	}
	if _, err := p.Engine.Execute(ctx, events.ActorUser, []engine.Command{command(engine.UpdateNode, req.Node.Revision, map[string]any{"id": reqID, "attrs": reqAttrs})}); err != nil {
		return err
	}
	h.plan(pid, in)
	return nil
}

func outsideNames(attrs map[string]any) []string {
	var out []string
	items, _ := attrs["items"].([]any)
	for _, it := range items {
		if m, ok := it.(map[string]any); ok && m["outside"] == true {
			name, _ := m["name"].(string)
			if name == "" {
				name, _ = m["block"].(string)
			}
			out = append(out, name)
		}
	}
	return out
}

// rollbackPlan says what rolling a block back involves (spec 8).
func (h handlers) rollbackPlan(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	plan, err := build.PlanRollback(r.Context(), p, r.PathValue("id"))
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, plan)
}

// rollback takes a block's changes back: directly, or handed to the AI as
// a 施工 request locked to the block (the user's click is the approval; the
// usual rules for going beyond the block apply).
func (h handlers) rollback(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"` // "direct" or "ai"
		build.RollbackChoice
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if _, building := h.d.Runner.Active(r.PathValue("pid")); building {
		api.WriteError(w, http.StatusConflict, errors.New("施工進行中，結束後再回滾"))
		return
	}
	id := r.PathValue("id")
	if req.Mode == "ai" {
		plan, err := build.PlanRollback(r.Context(), p, id)
		if err != nil {
			api.WriteError(w, status(err), err)
			return
		}
		reqID, err := h.requestFull(r.Context(), r.PathValue("pid"), p, build.RollbackRequest(plan, req.RollbackChoice), []string{id}, nil, true)
		if err != nil {
			api.WriteError(w, status(err), err)
			return
		}
		api.WriteJSON(w, http.StatusOK, map[string]string{"request": reqID})
		return
	}
	res, err := build.RollbackDirect(r.Context(), p, id, req.RollbackChoice)
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, res)
}

// batches are the blocks built from the same words (spec 13.1, 同批次線).
func (h handlers) batches(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	unit := r.URL.Query().Get("unit")
	if unit != build.UnitMessage {
		unit = build.UnitRequest
	}
	out, err := build.Batches(r.Context(), p.Engine, unit)
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	if out == nil {
		out = []build.Batch{}
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// conformance is the user marking a feature as not (or again) conforming to the working document.
func (h handlers) conformance(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, errors.New("reason is required (empty: conforms)"))
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if err := build.MarkConformance(r.Context(), p.Engine, events.ActorUser, r.PathValue("id"), req.Reason); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// needsBuild reports whether approving a ChangeSet starts a construction (it changes blocks).
func (h handlers) needsBuild(p build.Project, csID string) bool {
	d, ok := p.Engine.Projection().Detail(csID)
	if !ok {
		return false
	}
	items, _ := d.Node.Attrs["items"].([]any)
	return len(items) > 0
}

// openOfKind counts a ChangeSet's open questions of one kind.
func openOfKind(p build.Project, csID, kind string) (int, int) {
	total, open := 0, 0
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, e := range g.Edges() {
			if e.Type != "asks_about" || e.To != csID {
				continue
			}
			if q, ok := g.Node(e.From); ok && q.Attrs["kind"] == kind {
				total++
				if q.Attrs["status"] == "open" {
					open++
				}
			}
		}
	})
	return total, open
}

// minorReasons are the planner's reasons for not asking about the changes
// outside the block; nil unless every such change has one.
func minorReasons(attrs map[string]any) []string {
	var out []string
	items, _ := attrs["items"].([]any)
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok || m["outside"] != true {
			continue
		}
		reason, _ := m["minor"].(string)
		if reason == "" {
			return nil
		}
		out = append(out, reason)
	}
	return out
}

// createdDashed are the blocks an approved ChangeSet created that do not exist yet.
func createdDashed(p build.Project, csID string) []string {
	d, ok := p.Engine.Projection().Detail(csID)
	if !ok {
		return nil
	}
	var out []string
	created, _ := d.Node.Attrs["createdBlocks"].([]any)
	for _, c := range created {
		id, _ := c.(string)
		if b, ok := p.Engine.Projection().Detail(id); ok && b.Node.Attrs["status"] == graph.StatusPlanned {
			out = append(out, id)
		}
	}
	return out
}

func blockNames(p build.Project, blocks []string) []string {
	out := make([]string, 0, len(blocks))
	for _, id := range blocks {
		name := id
		if b, ok := p.Engine.Projection().Detail(id); ok {
			if n, _ := b.Node.Attrs["name"].(string); n != "" {
				name = "「" + n + "」"
			}
		}
		out = append(out, name)
	}
	return out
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
		h.afterBuild(h.d.Background, p, csID)
	}()
}

func (h handlers) approve(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if h.needsBuild(p, r.PathValue("id")) && h.docMissing(r.Context(), p) {
		api.WriteError(w, http.StatusConflict, errors.New(errNoProjectDoc))
		return
	}
	needsBuild, err := build.Approve(r.Context(), p.Engine, r.PathValue("id"))
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	if needsBuild {
		h.learnPolicy(r.Context(), p, r.PathValue("id"), "changeset", true)
	}
	h.writeRequestDoc(r.Context(), p, r.PathValue("id"))
	if needsBuild {
		h.startBuild(r.Context(), r.PathValue("pid"), p, r.PathValue("id"))
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"building": needsBuild})
}

// decideAndLearn is a decision that is also feedback for a confirmation point.
func (h handlers) decideAndLearn(fn func(context.Context, *engine.Engine, string) error, point string, approved bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := h.project(w, r)
		if !ok {
			return
		}
		if err := fn(r.Context(), p.Engine, r.PathValue("id")); err != nil {
			api.WriteError(w, status(err), err)
			return
		}
		h.learnPolicy(r.Context(), p, r.PathValue("id"), point, approved)
		api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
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
	// Taking back a construction that started (or was confirmed) without asking tightens that level.
	if d, ok := p.Engine.Projection().Detail(r.PathValue("id")); ok {
		if d.Node.Attrs["autoApproved"] != nil {
			h.learnPolicy(r.Context(), p, r.PathValue("id"), "changeset", false)
		}
		if d.Node.Attrs["provisionalResult"] != nil {
			h.learnPolicy(r.Context(), p, r.PathValue("id"), "result", false)
		}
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
	if _, open := build.Answers(p.Engine, csID); open > 0 {
		api.WriteError(w, http.StatusConflict, errors.New("還有問題沒有回答"))
		return
	}
	if err := h.replanWith(r.Context(), r.PathValue("pid"), p, csID, nil, false); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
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
	q, found := p.Engine.Projection().Detail(r.PathValue("id"))
	if err := build.Answer(r.Context(), p.Engine, r.PathValue("id"), req.Answer); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	if found && q.Node.Attrs["status"] == "open" {
		if err := h.buildAnswer(r.Context(), r.PathValue("pid"), p, q.Node.Attrs, req.Answer); err != nil {
			api.WriteError(w, status(err), err)
			return
		}
		if err := h.docAnswer(r.Context(), r.PathValue("pid"), p, q.Node.Attrs, req.Answer); err != nil {
			api.WriteError(w, status(err), err)
			return
		}
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// buildAnswer acts on the answer to a question about 施工 beyond the block,
// and learns from it (D9).
func (h handlers) buildAnswer(ctx context.Context, pid string, p build.Project, q map[string]any, answer string) error {
	csID, _ := q["changeSet"].(string)
	switch q["kind"] {
	case kindBuildOutside:
		wentOn := answer == answerGoOn
		if err := build.LearnFrom(ctx, p.Engine, build.SituationBuildOutside, wentOn); err != nil {
			return err
		}
		switch answer {
		case answerGoOn:
			h.approveAndBuild(ctx, pid, p, csID)
		case answerThisOnly:
			return h.replanWith(ctx, pid, p, csID, []plan.Answer{{Question: "這次施工的範圍", Answer: narrowAnswer}}, true)
		case answerCancel:
			return build.Reject(ctx, p.Engine, csID)
		default:
			// Your own words: plan again with them.
			return h.replanWith(ctx, pid, p, csID, nil, false)
		}
	case kindExternal:
		var changes []build.ExternalChange
		raw, _ := json.Marshal(q["changes"])
		json.Unmarshal(raw, &changes)
		hash, _ := q["snapshot"].(string)
		recorded := answer != answerRollback
		if err := build.LearnFrom(ctx, p.Engine, build.SituationExternal, answer == answerRecord); err != nil {
			return err
		}
		if recorded {
			note := ""
			if answer != answerRecord {
				note = answer // your own words go with the change
			}
			if err := build.RecordExternal(ctx, p, hash, changes, note); err != nil {
				return err
			}
		} else {
			paths := make([]string, 0, len(changes))
			for _, c := range changes {
				paths = append(paths, c.Path)
			}
			if err := build.RollbackExternal(ctx, p, hash, paths); err != nil {
				return err
			}
		}
		// The construction waited for these answers.
		if _, open := openOfKind(p, csID, kindExternal); open == 0 {
			if cs, ok := p.Engine.Projection().Detail(csID); ok && cs.Node.Attrs["waitingExternal"] == true {
				p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, cs.Node.Revision, map[string]any{"id": csID, "attrs": map[string]any{"waitingExternal": nil, "held": nil}})})
				h.build(pid, csID)
			}
		}
	case kindBuildScope:
		keep := answer != answerRemove
		if err := build.LearnFrom(ctx, p.Engine, build.SituationBuildMajor, keep && answer == answerKeep); err != nil {
			return err
		}
		if !keep {
			blocks, _ := q["blocks"].([]any)
			var ids []string
			for _, b := range blocks {
				if id, ok := b.(string); ok {
					ids = append(ids, id)
				}
			}
			return build.RemoveDashed(ctx, p.Engine, ids)
		}
	}
	return nil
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
				// A copy: the projection updates attrs in place after the lock is released.
				out[k] = append(out[k], flowNode{ID: n.ID, Type: n.Type, Attrs: maps.Clone(n.Attrs), Revision: n.Revision, Actor: n.Actor, Provisional: n.Provisional})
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
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	h.policyState(w, r, p)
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
