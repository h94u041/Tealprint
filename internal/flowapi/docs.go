package flowapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/docs"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/plan"
)

// Working documents (spec 7): TealPrint clarifies by questions and writes the
// project document before it works; the user can edit it, and an edit can
// become a construction.

func (h handlers) mountDocs(s *api.Server) {
	s.Handle("GET /v1/projects/{pid}/docs", api.ProjectScoped, h.docList)
	s.Handle("POST /v1/projects/{pid}/docs/project/ask", api.ProjectUserOnly, h.askProjectDoc)
	s.Handle("POST /v1/projects/{pid}/docs/{id}/write", api.ProjectUserOnly, h.writeDoc)
	s.Handle("PUT /v1/projects/{pid}/docs/{id}", api.ProjectUserOnly, h.saveDoc)
	s.Handle("GET /v1/projects/{pid}/docs/{id}/versions", api.ProjectScoped, h.docVersions)
	s.Handle("GET /v1/projects/{pid}/blocks/{id}/docs", api.ProjectScoped, h.blockDocs)
	s.Handle("POST /v1/projects/{pid}/blocks/{id}/compare-doc", api.ProjectUserOnly, h.compareDoc)
}

// blockDocs are the documents a comparison of the block reads, and the last comparison.
func (h handlers) blockDocs(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	h.syncDocs(r.Context(), p)
	id := r.PathValue("id")
	d, found := p.Engine.Projection().Detail(id)
	if !found || d.Node.Type != "Block" {
		api.WriteError(w, http.StatusNotFound, errors.New("找不到這個積木"))
		return
	}
	sources := docs.Sources(r.Context(), h.env(r.Context(), r.PathValue("pid"), p), id)
	if sources == nil {
		sources = []docs.Source{}
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"sources": sources, "check": d.Node.Attrs["docCheck"]})
}

// compareDoc is the 比對文檔 button (E4/E8): one model call; the result and
// the provisional 不符文檔 mark land on the block.
func (h handlers) compareDoc(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	h.syncDocs(r.Context(), p)
	// The model call goes on even if the page is closed; the result is on the block.
	ctx := h.d.Background
	check, err := docs.Compare(ctx, h.env(ctx, r.PathValue("pid"), p), r.PathValue("id"))
	if check.Wrote {
		if dd, ok := p.Engine.Projection().Detail(check.BlockDoc); ok {
			build.AdvanceBaseline(ctx, p, []string{str(dd.Node.Attrs["path"])}, "寫積木文檔")
		}
	}
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, check)
}

// Questions about documents and their options.
const (
	kindDoc         = "doc"
	kindDocChanged  = "doc_changed"
	answerBuildDoc  = "依照修改提出施工"
	answerKeepDoc   = "只記下來"
	errNoProjectDoc = "這個專案還沒有工作文檔：先在「專案」完成工作文檔的問答，TealPrint 才會開始施工（spec 7：先釐清，再施工）"
)

// docMissing reports whether construction must wait for the project document.
// A document already in the folder (written by someone else, or cloned) is
// taken in first.
func (h handlers) docMissing(ctx context.Context, p build.Project) bool {
	if !h.d.RequireProjectDoc {
		return false
	}
	h.syncDocs(ctx, p)
	written := false
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) { written = docs.Written(g) })
	return !written
}

type docView struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Path      string   `json:"path"`
	Status    string   `json:"status"`
	Version   int      `json:"version"`
	Summary   string   `json:"summary,omitempty"`
	Error     string   `json:"error,omitempty"`
	ChangeSet string   `json:"changeSet,omitempty"`
	Blocks    []string `json:"blocks"`
	Content   string   `json:"content"`
}

func (h handlers) docList(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	h.syncDocs(r.Context(), p)
	var out []docView
	var nodes []graph.Node
	links := map[string][]string{}
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Document" {
				nodes = append(nodes, *n)
				links[n.ID] = docs.Blocks(g, n.ID)
			}
		}
	})
	for _, n := range nodes {
		v, _ := n.Attrs["version"].(float64)
		out = append(out, docView{
			ID: n.ID, Name: str(n.Attrs["name"]), Kind: str(n.Attrs["kind"]), Path: str(n.Attrs["path"]),
			Status: str(n.Attrs["status"]), Version: int(v), Summary: str(n.Attrs["summary"]), Error: str(n.Attrs["error"]),
			ChangeSet: str(n.Attrs["changeSet"]), Blocks: links[n.ID], Content: docs.Content(r.Context(), p.Objects, &n),
		})
	}
	if out == nil {
		out = []docView{}
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"documents": out, "required": h.d.RequireProjectDoc})
}

func str(v any) string { s, _ := v.(string); return s }

func (h handlers) env(ctx context.Context, pid string, p build.Project) docs.Env {
	env := docs.Env{Engine: p.Engine, Objects: p.Objects, Root: p.Root, LLM: h.d.Planner}
	if h.d.Files != nil {
		env.Files, _ = h.d.Files(ctx, pid)
	}
	return env
}

// askProjectDoc starts the questions in the background (a model call).
func (h handlers) askProjectDoc(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	pid := r.PathValue("pid")
	go func() {
		ctx := h.d.Background
		if _, err := docs.Ask(ctx, h.env(ctx, pid, p)); err != nil {
			log.Printf("working document questions: %v", err)
		}
	}()
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h handlers) writeDoc(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if _, open := docs.Questions(p.Engine, r.PathValue("id")); open > 0 {
		api.WriteError(w, http.StatusConflict, docs.ErrOpenQuestions)
		return
	}
	h.writeInBackground(r.PathValue("pid"), p, r.PathValue("id"))
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// writeInBackground writes a document (a model call); the file it writes is
// TealPrint's, so the baseline moves forward for it.
func (h handlers) writeInBackground(pid string, p build.Project, docID string) {
	go func() {
		ctx := h.d.Background
		if err := docs.Write(ctx, h.env(ctx, pid, p), docID); err != nil {
			log.Printf("write working document: %v", err)
			return
		}
		if d, ok := p.Engine.Projection().Detail(docID); ok {
			build.AdvanceBaseline(ctx, p, []string{str(d.Node.Attrs["path"])}, "寫工作文檔")
		}
	}()
}

// saveDoc is the user editing a document in TealPrint.
func (h handlers) saveDoc(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, errors.New("content is required"))
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	d, found := p.Engine.Projection().Detail(r.PathValue("id"))
	if !found || d.Node.Type != "Document" {
		api.WriteError(w, http.StatusNotFound, errors.New("unknown document"))
		return
	}
	before := docs.Content(r.Context(), p.Objects, &d.Node)
	v, err := docs.Save(r.Context(), p.Engine, p.Objects, p.Root, d.Node.ID, req.Content, events.ActorUser, "在 TealPrint 裡修改")
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	build.AdvanceBaseline(r.Context(), p, []string{str(d.Node.Attrs["path"])}, "修改工作文檔")
	h.askDocChanged(r.Context(), p, d.Node, before, req.Content)
	api.WriteJSON(w, http.StatusOK, map[string]int{"version": v})
}

func (h handlers) docVersions(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	vs, err := docs.Versions(r.Context(), p.Engine.Log(), r.PathValue("id"))
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	if vs == nil {
		vs = []docs.Version{}
	}
	api.WriteJSON(w, http.StatusOK, vs)
}

// syncDocs records documents edited outside TealPrint as the user's versions
// and asks whether to build from each edit.
func (h handlers) syncDocs(ctx context.Context, p build.Project) {
	edits, err := docs.Sync(ctx, p.Engine, p.Objects, p.Root)
	if err != nil {
		log.Printf("sync working documents: %v", err)
	}
	for _, e := range edits {
		build.AdvanceBaseline(ctx, p, []string{e.Path}, "記下工作文檔的修改")
		if d, ok := p.Engine.Projection().Detail(e.Document); ok {
			h.askDocChanged(ctx, p, d.Node, e.Before, e.After)
		}
	}
}

// askDocChanged asks whether to build from a document edit (spec 7: editing
// the document leads to construction, through the usual approval).
func (h handlers) askDocChanged(ctx context.Context, p build.Project, doc graph.Node, before, after string) {
	diff := build.LineDiff(str(doc.Attrs["path"]), before, after)
	added, removed := 0, 0
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
		case strings.HasPrefix(l, "+"):
			added++
		case strings.HasPrefix(l, "-"):
			removed++
		}
	}
	if added+removed == 0 {
		return
	}
	qid := ids.New()
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{
		command(engine.CreateNode, 0, map[string]any{"id": qid, "type": "Question", "attrs": map[string]any{
			"kind": kindDocChanged, "status": "open", "document": doc.ID, "diff": diff,
			"text":    "你修改了「" + str(doc.Attrs["name"]) + "」（+" + strconv.Itoa(added) + " −" + strconv.Itoa(removed) + " 行）。要讓 TealPrint 依照修改提出施工嗎？（提案一樣要你批准）",
			"options": []string{answerBuildDoc, answerKeepDoc},
		}}),
		command(engine.CreateEdge, 0, map[string]any{"type": "asks_about", "from": qid, "to": doc.ID}),
	}); err != nil {
		log.Printf("ask about a document edit: %v", err)
	}
}

// docAnswer acts on the answers to document questions.
func (h handlers) docAnswer(ctx context.Context, pid string, p build.Project, q map[string]any, answer string) error {
	docID := str(q["document"])
	switch q["kind"] {
	case kindDoc:
		// Answered the last question: TealPrint writes the document.
		if _, open := docs.Questions(p.Engine, docID); open == 0 {
			h.writeInBackground(pid, p, docID)
		}
	case kindDocChanged:
		if answer == answerKeepDoc {
			return nil
		}
		d, ok := p.Engine.Projection().Detail(docID)
		if !ok {
			return errors.New("the document is gone")
		}
		text := "工作文檔「" + str(d.Node.Attrs["name"]) + "」被修改了，請依照修改後的文檔提出施工。修改的地方：\n```diff\n" + str(q["diff"]) + "```"
		if answer != answerBuildDoc {
			text += "\n補充：" + answer
		}
		var scope []string
		if d.Node.Attrs["kind"] == docs.KindRequest {
			p.Engine.Projection().Read(func(g *graph.Graph, _ int64) { scope = docs.Blocks(g, docID) })
		}
		_, err := h.requestIn(ctx, pid, p, text, scope)
		return err
	}
	return nil
}

// writeRequestDoc writes the request document of an approved proposal whose
// request needed clarifying (spec 7: the second layer, when needed).
func (h handlers) writeRequestDoc(ctx context.Context, p build.Project, csID string) {
	d, ok := p.Engine.Projection().Detail(csID)
	if !ok {
		return
	}
	reqID := str(d.Node.Attrs["request"])
	var answers []plan.Answer
	var sets []string
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "ChangeSet" && n.Attrs["request"] == reqID {
				sets = append(sets, n.ID)
			}
		}
	})
	for _, id := range sets {
		as, _ := build.Answers(p.Engine, id)
		for _, a := range as {
			answers = append(answers, plan.Answer{Question: a["question"], Answer: a["answer"]})
		}
	}
	if len(answers) == 0 {
		return
	}
	docID, err := docs.WriteRequestDoc(ctx, p.Engine, p.Objects, p.Root, csID, answers)
	if err != nil {
		log.Printf("request document: %v", err)
		return
	}
	if dd, ok := p.Engine.Projection().Detail(docID); ok {
		build.AdvanceBaseline(ctx, p, []string{str(dd.Node.Attrs["path"])}, "寫需求工作文檔")
	}
}
