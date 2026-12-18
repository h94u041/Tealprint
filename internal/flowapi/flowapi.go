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
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/h94u041/tig"
	"tealprint/internal/api"
	"tealprint/internal/build"
	dg "tealprint/internal/diagnose"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/llm"
	"tealprint/internal/memory"
	"tealprint/internal/plan"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/search"
	"tealprint/internal/verify"
)

// Deps are what the routes need from the core.
type Deps struct {
	Project func(ctx context.Context, projectID string) (build.Project, error)
	// Files lists the project's source files for the planner.
	Files   func(ctx context.Context, projectID string) ([]string, error)
	Planner plan.Completer
	// Talk puts a project's model calls on its conversations (one per block
	// and one for the project, kept by services like Claude Code); nil: the
	// planner is called directly.
	Talk   func(p build.Project) plan.Completer
	Runner *build.Runner
	Safety policy.SafetyNet
	// Background outlives requests; planning and construction run in it.
	Background context.Context
	// RequireProjectDoc: construction waits until the project has its working
	// document (spec 7: clarify, write it down, then work).
	RequireProjectDoc bool
	// Search is the retrieval; nil: planning and conversations carry no
	// retrieved context and the search route is not there.
	Search *search.Pool
	// Verify runs verifications (spec 28); nil: a manager of its own.
	Verify *verify.Manager
	// AI checks what calling an AI needs on this computer (spec 5.14); nil:
	// troubleshooting does not look at it.
	AI func(ctx context.Context) []dg.Finding
}

// Mount registers the routes.
func Mount(s *api.Server, d Deps) {
	if d.Verify == nil {
		d.Verify = verify.NewManager()
	}
	h := handlers{d: d, sent: newSent(), reports: dg.NewCache()}
	s.SetPicture(
		func(r *http.Request, sk projection.Skeleton) projection.Skeleton {
			p, err := d.Project(r.Context(), r.PathValue("pid"))
			if err != nil {
				return sk
			}
			return build.SkeletonOf(r.Context(), p, sk)
		},
		func(r *http.Request, id string) (projection.NodeDetail, bool) {
			p, err := d.Project(r.Context(), r.PathValue("pid"))
			if err != nil {
				return projection.NodeDetail{}, false
			}
			return build.NodeOf(r.Context(), p, id)
		},
	)
	h.mountFiles(s)
	h.mountVerify(s)
	h.mountActions(s)
	h.mountDocs(s)
	h.mountRemove(s)
	h.mountPolicy(s)
	h.mountChat(s)
	h.mountGlossary(s)
	h.mountReminders(s)
	h.mountTig(s)
	h.mountTrouble(s)
	h.mountHistory(s)
	h.mountRequests(s)
	h.mountLive(s)
	s.Handle("GET /v1/projects/{pid}/blocks/{id}/rollback", api.ProjectScoped, h.rollbackPlan)
	s.Handle("POST /v1/projects/{pid}/blocks/{id}/rollback", api.ProjectUserOnly, h.rollback)
	s.Handle("POST /v1/projects/{pid}/requests", api.ProjectUserOnly, h.newRequest)
	s.Handle("GET /v1/projects/{pid}/flow", api.ProjectScoped, h.flow)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/approve", api.ProjectUserOnly, h.approve)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/reject", api.ProjectUserOnly, h.decideAndLearn(build.Reject, "changeset", false))
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/confirm", api.ProjectUserOnly, h.confirmResult)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/commit", api.ProjectUserOnly, h.commit)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/undo", api.ProjectUserOnly, h.undo)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/stop", api.ProjectUserOnly, h.stop)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/messages", api.ProjectUserOnly, h.say)
	s.Handle("PUT /v1/projects/{pid}/changesets/{id}/session", api.ProjectUserOnly, h.tune)
	s.Handle("GET /v1/projects/{pid}/changesets/{id}/usage", api.ProjectScoped, h.usage)
	s.Handle("GET /v1/projects/{pid}/usage", api.ProjectScoped, h.usage)
	s.Handle("GET /v1/projects/{pid}/decisions", api.ProjectScoped, h.decisions)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/replan", api.ProjectUserOnly, h.replan)
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/base", api.ProjectUserOnly, h.setBase)
	s.Handle("POST /v1/projects/{pid}/questions/{id}/answer", api.ProjectUserOnly, h.answer)
	s.Handle("GET /v1/projects/{pid}/memory", api.ProjectScoped, h.memory)
	s.Handle("POST /v1/projects/{pid}/memory", api.ProjectUserOnly, h.addMemory)
	s.Handle("POST /v1/projects/{pid}/memory/{id}/object", api.ProjectUserOnly, h.object)
	s.Handle("GET /v1/projects/{pid}/policy", api.ProjectScoped, h.policy)
	s.Handle("GET /v1/projects/{pid}/actions", api.ProjectScoped, h.actions)
	if d.Search != nil {
		s.Handle("GET /v1/projects/{pid}/search", api.ProjectScoped, h.search)
	}
	s.Handle("GET /v1/projects/{pid}/blocks/{id}/marks", api.ProjectScoped, h.marks)
	s.Handle("GET /v1/projects/{pid}/blocks/{id}/parameters", api.ProjectScoped, h.parameters)
	s.Handle("POST /v1/projects/{pid}/blocks/{id}/parameters", api.ProjectUserOnly, h.addParameter)
	s.Handle("PUT /v1/projects/{pid}/parameters/{id}", api.ProjectUserOnly, h.setParameter)
	s.Handle("DELETE /v1/projects/{pid}/parameters/{id}", api.ProjectUserOnly, h.removeParameter)
	s.Handle("POST /v1/projects/{pid}/marks/{seq}/label", api.ProjectUserOnly, h.label)
	s.Handle("GET /v1/projects/{pid}/marks/{seq}/revert", api.ProjectScoped, h.revertCheck)
	s.Handle("POST /v1/projects/{pid}/marks/{seq}/revert", api.ProjectUserOnly, h.revert)
	s.Handle("GET /v1/projects/{pid}/objects/{hash}", api.ProjectUserOnly, h.storedObject)
}

type handlers struct {
	d Deps
	// sent: the requests just made, to tell a repeated click from a new one.
	sent *sent
	// reports: the troubleshooting reports just shown, so a fix is one they offered.
	reports *dg.Cache
}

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
		// Queue is 「加入佇列」: the proposal always waits for your approval,
		// whatever the asking level.
		Queue bool `json:"queue"`
		// Anchor is a function or block you marked in the code: where the
		// request starts, not its limit (spec 28).
		Anchor *anchor `json:"anchor"`
		// Seeds are sentences, hashids and files you pointed at in the document
		// viewer: they start the set (spec 32).
		Seeds tig.SetInput `json:"seeds"`
		// Verify is asking on the verification page to see a result: what becomes of it
		// shows there, even while there is nothing to press yet.
		Verify bool `json:"verify"`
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
		if !build.HasBlock(r.Context(), p, b) {
			api.WriteError(w, http.StatusBadRequest, errors.New("scope must name blocks"))
			return
		}
	}
	images, err := decodeImages(req.Images)
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	if req.Build && len(req.Scope)+len(req.Seeds.Sentences)+len(req.Seeds.Commits)+len(req.Seeds.Files) == 0 {
		api.WriteError(w, http.StatusBadRequest, errors.New("施工 needs what it is for (a block, sentences or files)"))
		return
	}
	if req.Build && req.Queue {
		api.WriteError(w, http.StatusBadRequest, errors.New("build and queue are two different choices"))
		return
	}
	var start *requestStart
	if req.Anchor != nil {
		if start, err = codeStart(p, *req.Anchor); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
	}
	// A second click on the same request is not a second request.
	key := requestKey(r.PathValue("pid"), req.Text, slices.Concat(req.Scope, req.Seeds.Sentences, req.Seeds.Commits, req.Seeds.Files), req.Build, req.Queue)
	if req.Anchor == nil && len(images) == 0 {
		if same, wait := h.sent.claim(key, time.Now(), func(id string) bool { return going(p, id) }); same != "" || wait {
			if same == "" {
				api.WriteError(w, http.StatusConflict, errors.New("同樣的需求正在送出"))
				return
			}
			api.WriteJSON(w, http.StatusOK, map[string]any{"request": same, "duplicate": true})
			return
		}
	}
	id, err := h.requestSeeded(r.Context(), r.PathValue("pid"), p, req.Text, req.Scope, req.Seeds, images, req.Build, req.Queue, start, req.Verify)
	if req.Anchor == nil && len(images) == 0 {
		h.sent.made(key, id, time.Now())
	}
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]string{"request": id})
}

// plan runs the planner in the background and records how it ended on the
// Request. It can be canceled, and stops after planLimit.
func (h handlers) plan(pid string, in plan.Input) {
	bg := h.d.Background
	ctx, cancel := context.WithTimeout(bg, planLimit)
	run := &planRun{cancel: cancel}
	planning.Store(in.RequestID, run)
	go func() {
		defer func() {
			planning.CompareAndDelete(in.RequestID, run)
			cancel()
		}()
		p, err := h.d.Project(bg, pid)
		if err != nil {
			log.Printf("plan: %v", err)
			return
		}
		ctx := withTail(ctx, p, in.RequestID, stagePlan)
		if h.d.Files != nil {
			in.Files, _ = h.d.Files(ctx, pid)
		}
		// The design goes in as sentences with what tig binds them to; what the
		// request came from starts the set (spec 32). Edits become versions first,
		// so what the proposal pins is what it read.
		h.syncDocs(ctx, p)
		if _, err := build.SyncLines(ctx, p, events.ActorUser, "文檔改過，換上新的行標記"); err != nil {
			log.Printf("sync lines of %s: %v", pid, err)
		}
		in.Relations = build.Relations(ctx, p)
		in.Seeds = build.SeedsOf(ctx, p, in.Scope, in.Seeds)
		in.Related = h.related(ctx, p, in.Text, search.KindCode, search.KindDoc, search.KindMark)
		in.Manifests = plan.Manifests(p.Root)
		in.Buttons = keptButtons(p)
		cs, reply, err := plan.Propose(ctx, h.model(p), p.Engine, p.Objects, in)
		attrs := map[string]any{"status": "planned", "changeSet": cs, "error": nil, "errorCode": nil}
		if reply != nil {
			// Nothing to build: it comes back as buttons, for you to press.
			attrs = map[string]any{"status": statusAnswered, "reply": reply.Text, "actions": reply.Actions, "error": nil, "errorCode": nil}
		}
		if err != nil {
			code := llm.Code(err)
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				code, err = codeTimeout, fmt.Errorf("規劃超過 %d 分鐘沒有結果，已停止", int(planLimit.Minutes()))
			}
			attrs = map[string]any{"status": "failed", "error": err.Error(), "errorCode": code}
		}
		d, ok := p.Engine.Projection().Detail(in.RequestID)
		if ok && d.Node.Attrs["status"] == policy.StatusPlanning {
			_, werr := p.Engine.Execute(bg, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, d.Node.Revision, map[string]any{"id": in.RequestID, "attrs": attrs})})
			ok = werr == nil
		} else {
			ok = false
		}
		if !ok {
			// Canceled while planning: what came back is not used.
			if err == nil && cs != "" {
				build.Reject(bg, p.Engine, cs)
			}
			return
		}
		// Something added while planning (spec 25): planned again with it.
		if err == nil && cs != "" {
			if req, found := p.Engine.Projection().Detail(in.RequestID); found && len(supplementsOf(req.Node)) > supplementsIn(in) {
				if rerr := h.replanWith(bg, pid, p, cs, nil); rerr != nil {
					log.Printf("plan again with the supplement: %v", rerr)
				}
				return
			}
		}
		switch {
		case err != nil, reply != nil:
		case d.Node.Attrs["queue"] != true && h.smooth(bg, pid, p, cs):
			// 暢通: the AI answered or decided.
		case d.Node.Attrs["build"] == true:
			h.buildNow(bg, pid, p, cs)
		case d.Node.Attrs["queue"] == true:
			// 「加入佇列」: it waits for your approval.
		default:
			h.autoApprove(bg, pid, p, cs)
		}
	}()
}

// buildNow handles the proposal of a "施工" request (spec 13.1): the click
// was the approval. Questions are answered first (the re-plan comes back
// here). Major or high risk waits for your approval. What the construction
// changes beyond its set is recorded on the result, not asked about (spec 32).
func (h handlers) buildNow(ctx context.Context, pid string, p build.Project, csID string) {
	d, ok := p.Engine.Projection().Detail(csID)
	if !ok || d.Node.Attrs["status"] != policy.StatusProposed {
		return
	}
	attrs := d.Node.Attrs
	hold := func(text string) {
		if cur, ok := p.Engine.Projection().Detail(csID); ok {
			p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, cur.Node.Revision, map[string]any{"id": csID, "attrs": map[string]any{"held": text}})})
		}
	}

	if attrs["major"] == true || attrs["risk"] == "high" {
		hold("從積木按了「施工」，但這次是大幅修改或風險高，需要你批准。")
		return
	}
	h.approveAndBuild(ctx, pid, p, csID)
}

// Questions about 施工 beyond the block and about external changes, and their options.
const (
	kindExternal    = "external"
	kindStalePins   = "stale_pins"
	kindConflict    = "merge_conflict"
	kindBaseGone    = "base_gone"
	answerOverwrite = "用這次施工的版本蓋過去"
	answerUndoThis  = "丟棄這次施工"
	answerPinLater  = "先不要"
	answerPinPlan   = "重新規劃"
	answerRecord    = "記下來（是這個積木的改動）"
	answerRollback  = "改錯了，回滾成 TealPrint 上次留下的樣子"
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
	if h.heldByStalePins(ctx, pid, p, csID) {
		return false
	}
	if h.needsBuild(p, csID) && h.docMissing(ctx, p) {
		if cur, ok := p.Engine.Projection().Detail(csID); ok {
			p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, cur.Node.Revision, map[string]any{"id": csID, "attrs": map[string]any{"held": errNoProjectDoc}})})
		}
		return false
	}
	needsBuild, err := build.Approve(ctx, p, csID)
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
		if n := build.BlockName(ctx, p, b); n != "" {
			name = "「" + n + "」"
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
	h.smoothAsk(ctx, pid, p, csID)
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
// the answers given so far and more.
func (h handlers) replanWith(ctx context.Context, pid string, p build.Project, csID string, more []plan.Answer) error {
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
	in := requestInput(ctx, p, req.Node)
	for _, a := range answers {
		in.Answers = append(in.Answers, plan.Answer{Question: a["question"], Answer: a["answer"]})
	}
	in.Answers = append(in.Answers, more...)
	reqAttrs := map[string]any{"status": "planning", "planningSince": now()}
	if _, err := p.Engine.Execute(ctx, events.ActorUser, []engine.Command{command(engine.UpdateNode, req.Node.Revision, map[string]any{"id": reqID, "attrs": reqAttrs})}); err != nil {
		return err
	}
	h.plan(pid, in)
	return nil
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
		reqID, err := h.requestFull(r.Context(), r.PathValue("pid"), p, build.RollbackRequest(plan, req.RollbackChoice), []string{id}, nil, true, false, nil)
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

// needsBuild reports whether approving a ChangeSet starts a construction (it changes blocks).
func (h handlers) needsBuild(p build.Project, csID string) bool {
	d, ok := p.Engine.Projection().Detail(csID)
	if !ok {
		return false
	}
	return build.NeedsBuild(&d.Node)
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

func (h handlers) build(pid, csID string) {
	go func() {
		p, err := h.d.Project(h.d.Background, pid)
		if err != nil {
			log.Printf("build: %v", err)
			return
		}
		if err := h.d.Runner.Build(withTail(h.d.Background, p, csID, stageBuild), p, csID); err != nil {
			if errors.Is(err, build.ErrStalePins) {
				if !h.heldByStalePins(h.d.Background, pid, p, csID) {
					h.build(pid, csID) // it has been set right in the meantime
				}
				return
			}
			log.Printf("build %s: %v", csID, err)
		}
		h.afterBuild(h.d.Background, p, csID)
	}()
}

// heldByStalePins asks what to do when what a construction was planned on has
// changed, and reports whether it has to wait for the answer. 暢通 goes on with the
// new words and says so.
func (h handlers) heldByStalePins(ctx context.Context, pid string, p build.Project, csID string) bool {
	stale, err := build.StalePins(ctx, p, csID)
	if err != nil {
		log.Printf("施工 %s 的依據：%v", csID, err)
		return false
	}
	if len(stale) == 0 {
		return false
	}
	if p.Decide != nil {
		if err := build.RepinSmooth(ctx, p, csID, stale); err != nil {
			log.Printf("暢通 %s: %v", csID, err)
			return true
		}
		return false
	}
	if _, open := openOfKind(p, csID, kindStalePins); open == 0 {
		h.ask(ctx, p, csID, kindStalePins, "這個提案依據的文句改過了："+build.StaleWords(stale)+"\n\n要怎麼做？", []string{build.AnswerPinNow, answerPinPlan, answerPinLater}, nil)
	}
	note(ctx, p, csID, "held", "依據的文句改過了，回答之後才會開始。")
	return true
}

// askConflict asks what to do when a candidate and the project changed the same files.
func (h handlers) askConflict(ctx context.Context, pid string, p build.Project, csID string, err error) {
	if _, open := openOfKind(p, csID, kindConflict); open > 0 {
		return
	}
	h.ask(ctx, p, csID, kindConflict, "這次施工進不了專案："+strings.Join(build.MergeConflictFiles(err), "、")+" 在施工期間也被改了。要怎麼做？", []string{answerPinPlan, answerOverwrite, answerPinLater}, nil)
	h.smoothAsk(ctx, pid, p, csID)
}

// askBaseGone asks about a finished candidate whose ground was taken back.
func (h handlers) askBaseGone(ctx context.Context, pid string, p build.Project, csID string) {
	h.ask(ctx, p, csID, kindBaseGone, "這次施工接著的施工被撤回了，它不能再進專案。要怎麼做？", []string{answerPinPlan, answerUndoThis, answerPinLater}, nil)
	h.smoothAsk(ctx, pid, p, csID)
}

// groundAnswer acts on the answer about a candidate that cannot go in as it is.
func (h handlers) groundAnswer(ctx context.Context, pid string, p build.Project, csID, answer string) error {
	switch answer {
	case answerPinLater:
		return nil
	case answerUndoThis:
		children := build.Children(p, csID)
		if err := build.Undo(ctx, p, csID); err != nil {
			return err
		}
		for _, c := range children {
			h.askBaseGone(ctx, pid, p, c.ID)
		}
		return nil
	case answerOverwrite:
		if err := build.Merge(ctx, p, csID, true); err != nil {
			return err
		}
		return build.Confirm(ctx, p, csID)
	}
	return h.replanWith(ctx, pid, p, csID, nil)
}

// pinAnswer acts on the answer to what changed under a construction.
func (h handlers) pinAnswer(ctx context.Context, pid string, p build.Project, csID, answer string) error {
	cs, ok := p.Engine.Projection().Detail(csID)
	if !ok {
		return errors.New("unknown ChangeSet")
	}
	approved := cs.Node.Attrs["status"] == policy.StatusApproved
	switch answer {
	case build.AnswerPinNow:
		h.syncDocs(ctx, p) // the edits are the documents' versions before the marks follow them
		if err := build.Repin(ctx, p, csID, events.ActorUser, answer); err != nil {
			return err
		}
		if approved {
			h.startBuild(ctx, pid, p, csID)
			return nil
		}
		h.approveAndBuild(ctx, pid, p, csID)
		return nil
	case answerPinLater:
		if approved {
			return build.Withdraw(ctx, p.Engine, csID)
		}
		note(ctx, p, csID, "held", "") // approving it again asks again
		return nil
	}
	return h.replanWith(ctx, pid, p, csID, nil) // this question and answer go with the others
}

func (h handlers) approve(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if d, found := p.Engine.Projection().Detail(r.PathValue("id")); found && d.Node.Attrs["status"] == policy.StatusProposed && h.heldByStalePins(r.Context(), r.PathValue("pid"), p, r.PathValue("id")) {
		api.WriteJSON(w, http.StatusOK, map[string]bool{"building": false, "stale": true})
		return
	}
	if h.needsBuild(p, r.PathValue("id")) && h.docMissing(r.Context(), p) {
		api.WriteError(w, http.StatusConflict, errors.New(errNoProjectDoc))
		return
	}
	needsBuild, err := build.Approve(r.Context(), p, r.PathValue("id"))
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
	// What stands on it has to know.
	children := build.Children(p, r.PathValue("id"))
	if err := build.Undo(r.Context(), p, r.PathValue("id")); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	for _, c := range children {
		h.askBaseGone(r.Context(), r.PathValue("pid"), p, c.ID)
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

// setBase is you changing what a proposal stands on.
func (h handlers) setBase(w http.ResponseWriter, r *http.Request) {
	var base plan.Base
	if err := json.NewDecoder(r.Body).Decode(&base); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if err := build.SetBase(r.Context(), p, r.PathValue("id"), base); err != nil {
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
	if d.Node.Attrs["status"] != policy.StatusWaiting {
		api.WriteError(w, http.StatusConflict, errors.New("這個提案不在等你回答（可能已經依回答重新規劃了）"))
		return
	}
	if _, open := build.Answers(p.Engine, csID); open > 0 {
		api.WriteError(w, http.StatusConflict, errors.New("還有問題沒有回答"))
		return
	}
	if err := h.replanWith(r.Context(), r.PathValue("pid"), p, csID, nil); err != nil {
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
	q, found := p.Engine.Projection().Detail(r.PathValue("id"))
	if err := build.Answer(r.Context(), p.Engine, r.PathValue("id"), req.Answer); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	if found && q.Node.Attrs["status"] == "open" {
		if err := h.afterAnswer(r.Context(), r.PathValue("pid"), p, q.Node.Attrs, req.Answer); err != nil {
			api.WriteError(w, status(err), err)
			return
		}
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// afterAnswer acts on an answer, the user's or the AI's in 暢通 mode.
func (h handlers) afterAnswer(ctx context.Context, pid string, p build.Project, q map[string]any, answer string) error {
	if err := h.buildAnswer(ctx, pid, p, q, answer); err != nil {
		return err
	}
	if err := h.docAnswer(ctx, pid, p, q, answer); err != nil {
		return err
	}
	return h.answeredAll(ctx, pid, p, q)
}

// buildAnswer acts on the answer to a question about 施工 beyond the block,
// and learns from it (D9).
func (h handlers) buildAnswer(ctx context.Context, pid string, p build.Project, q map[string]any, answer string) error {
	csID, _ := q["changeSet"].(string)
	switch q["kind"] {
	case kindStalePins:
		return h.pinAnswer(ctx, pid, p, csID, answer)
	case kindConflict, kindBaseGone:
		return h.groundAnswer(ctx, pid, p, csID, answer)
	case kindForceInit:
		if answer == answerForce {
			if _, err := build.JoinTig(ctx, p, true, events.ActorUser); err != nil {
				return err
			}
		}
	case kindAnalyze:
		go1 := answer == answerAnalyze
		if err := build.LearnFrom(ctx, p.Engine, build.SituationAnalyze, go1); err != nil {
			return err
		}
		if go1 {
			h.analyze(p)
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
	return h.requestFull(ctx, pid, p, text, scope, images, false, false, nil)
}

// requestFull also marks a "施工" request (buildNow approves its clean
// proposal) or a queued one (it waits for approval), and where it starts
// (spec 28: code you marked, or a verification that did not pass).
func (h handlers) requestFull(ctx context.Context, pid string, p build.Project, text string, scope []string, images []llm.Image, buildIt, queue bool, start *requestStart) (string, error) {
	return h.requestSeeded(ctx, pid, p, text, scope, tig.SetInput{}, images, buildIt, queue, start, false)
}

// requestSeeded is a request starting from what you pointed at.
func (h handlers) requestSeeded(ctx context.Context, pid string, p build.Project, text string, scope []string, seeds tig.SetInput, images []llm.Image, buildIt, queue bool, start *requestStart, verifying bool) (string, error) {
	id := ids.New()
	attrs := map[string]any{"name": text, "text": text, "status": "planning", "planningSince": now()}
	if verifying {
		attrs["verify"] = true
	}
	in := plan.Input{RequestID: id, Text: text, Scope: scope, Seeds: seeds}
	if len(seeds.Sentences)+len(seeds.Commits)+len(seeds.Files) > 0 {
		attrs["seeds"] = seeds
	}
	if start != nil {
		attrs["anchor"], attrs["start"] = start.Anchor, start.Text
		in.Start = start.Text
	}
	if buildIt {
		attrs["build"] = true
	}
	if queue {
		attrs["queue"] = true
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
	in.Images = images
	h.plan(pid, in)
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
			if k, ok := key[n.Type]; ok && n.Attrs["removed"] != true {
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
	// Git is only where a confirmed construction can be exported to.
	// tails: the items listed with an interaction with the AI to read (spec 23).
	listed := map[string]bool{}
	for _, k := range []string{"requests", "changeSets"} {
		for _, n := range out[k] {
			listed[n.ID] = true
		}
	}
	withAI := []string{}
	for _, s := range tailed(r.Context(), p) {
		if listed[s] {
			withAI = append(withAI, s)
		}
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"requests": out["requests"], "changeSets": out["changeSets"], "questions": out["questions"], "git": build.IsGitRepo(r.Context(), p.Root),
		"tails": withAI})
}

// commit exports a confirmed construction to Git as one commit: only the
// files it changed, with its goal as the message.
func (h handlers) commit(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	d, found := p.Engine.Projection().Detail(r.PathValue("id"))
	if !found || d.Node.Type != "ChangeSet" {
		api.WriteError(w, http.StatusNotFound, errors.New("unknown ChangeSet"))
		return
	}
	a := d.Node.Attrs
	if a["status"] != policy.StatusConfirmed {
		api.WriteError(w, http.StatusConflict, errors.New("只有確認過的施工可以輸出成 commit"))
		return
	}
	if c, _ := a["commit"].(string); c != "" {
		api.WriteError(w, http.StatusConflict, fmt.Errorf("已經輸出過（%s）", c[:min(7, len(c))]))
		return
	}
	result, _ := a["result"].(map[string]any)
	var files []string
	if list, ok := result["changedFiles"].([]any); ok {
		for _, f := range list {
			if s, ok := f.(string); ok {
				files = append(files, s)
			}
		}
	}
	goal, _ := a["goal"].(string)
	hash, err := build.Commit(r.Context(), p.Root, files, goal)
	if err != nil {
		api.WriteError(w, http.StatusConflict, err)
		return
	}
	if _, err := p.Engine.Execute(r.Context(), events.ActorUser, []engine.Command{command(engine.UpdateNode, d.Node.Revision, map[string]any{"id": d.Node.ID, "attrs": map[string]any{"commit": hash}})}); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]string{"commit": hash})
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
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Text == "" {
		api.WriteError(w, http.StatusBadRequest, errors.New("type and text are required"))
		return
	}
	if _, known := memoryLinks[req.Type]; !known {
		api.WriteError(w, http.StatusBadRequest, errors.New("type must be Note, Decision, Constraint or FutureDirection"))
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	id := ids.New()
	cmds := []engine.Command{command(engine.CreateNode, 0, map[string]any{"id": id, "type": req.Type, "attrs": map[string]any{"text": req.Text, "name": req.Text}})}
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
	within := map[string]bool{}
	pic, _ := build.PictureOf(r.Context(), p)
	if b, ok := pic.Block(r.PathValue("id")); ok {
		for _, f := range b.Files {
			within[f] = true
		}
	}
	goals := map[string]string{}
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "ChangeSet" {
				goals[n.ID], _ = n.Attrs["goal"].(string)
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
		if within[m.Path()] {
			out = append(out, markView{MarkRecord: m, At: m.At.Local().Format("2006-01-02 15:04"), Goal: goals[m.ChangeSet]})
		}
	}
	api.WriteJSON(w, http.StatusOK, out)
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
	if !h.d.Runner.Building(r.PathValue("pid"), r.PathValue("id")) {
		// Waiting its turn behind another: taken back at once (item 9).
		if p, ok := h.project(w, r); ok {
			if d, found := p.Engine.Projection().Detail(r.PathValue("id")); found && d.Node.Attrs["status"] == policy.StatusApproved {
				if err := build.Withdraw(r.Context(), p.Engine, r.PathValue("id")); err != nil {
					api.WriteError(w, status(err), err)
					return
				}
				api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true, "withdrawn": true})
				return
			}
			api.WriteError(w, http.StatusConflict, errors.New("這個提案沒有在施工"))
		}
		return
	}
	h.d.Runner.Stop(r.PathValue("pid"), r.PathValue("id"))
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
	h.touchSetting(r.Context(), p, markBlocks(r.Context(), p, seq)...)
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
	api.WriteJSON(w, http.StatusOK, build.Parameters(r.Context(), p, r.PathValue("id")))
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
	id, err := build.DeclareParameter(r.Context(), p, events.ActorUser, d)
	if err == nil {
		h.touchSetting(r.Context(), p, r.PathValue("id"))
	}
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
	if err == nil {
		h.touchSetting(r.Context(), p, paramBlocks(r.Context(), p, r.PathValue("id"))...)
	}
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

// confirmResult is the user confirming what a construction left.
func (h handlers) confirmResult(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if err := build.Confirm(r.Context(), p, id); err != nil {
		if errors.Is(err, build.ErrMergeConflict) {
			h.askConflict(r.Context(), r.PathValue("pid"), p, id, err)
			api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": false, "conflict": true})
			return
		}
		api.WriteError(w, status(err), err)
		return
	}
	h.learnPolicy(r.Context(), p, id, "result", true)
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
