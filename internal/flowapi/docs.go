package flowapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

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
	s.Handle("GET /v1/projects/{pid}/docs/{id}", api.ProjectScoped, h.docOne)
	s.Handle("POST /v1/projects/{pid}/docs/project/ask", api.ProjectUserOnly, h.askProjectDoc)
	s.Handle("POST /v1/projects/{pid}/docs/{id}/write", api.ProjectUserOnly, h.writeDoc)
	s.Handle("POST /v1/projects/{pid}/docs/{id}/supplement", api.ProjectUserOnly, h.supplementDoc)
	s.Handle("PUT /v1/projects/{pid}/docs/{id}", api.ProjectUserOnly, h.saveDoc)
	s.Handle("GET /v1/projects/{pid}/docs/{id}/versions", api.ProjectScoped, h.docVersions)
}

// Questions about documents and their options.
const (
	kindDoc         = "doc"
	kindDocChanged  = "doc_changed"
	answerBuildDoc  = "依照修改提出施工"
	answerKeepDoc   = "只記下來"
	errNoProjectDoc = "這個專案還沒有工作文檔：先在「開始施工前」完成工作文檔的問答，TealPrint 才會開始施工（spec 7：先釐清，再施工）"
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
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Path      string `json:"path"`
	Status    string `json:"status"`
	Version   int    `json:"version"`
	Summary   string `json:"summary,omitempty"`
	Error     string `json:"error,omitempty"`
	ChangeSet string `json:"changeSet,omitempty"`
	// Content is the document as TealPrint keeps it: only for one document, or
	// a list asked for with ?content=1 (a list is read often; texts are big).
	Content string `json:"content,omitempty"`
	// Text is the file as it is in the folder now (what tig's line numbers
	// count), only for one document.
	Text string `json:"text,omitempty"`
}

// documentNodes are the project's documents as they are now.
func documentNodes(p build.Project) []graph.Node {
	var nodes []graph.Node
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Document" {
				nodes = append(nodes, *n)
			}
		}
	})
	return nodes
}

func viewOf(n graph.Node) docView {
	v, _ := n.Attrs["version"].(float64)
	return docView{
		ID: n.ID, Name: str(n.Attrs["name"]), Kind: str(n.Attrs["kind"]), Path: str(n.Attrs["path"]),
		Status: str(n.Attrs["status"]), Version: int(v), Summary: str(n.Attrs["summary"]), Error: str(n.Attrs["error"]),
		ChangeSet: str(n.Attrs["changeSet"]),
	}
}

func (h handlers) docList(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	h.syncDocs(r.Context(), p)
	withContent := r.URL.Query().Get("content") == "1"
	out := []docView{}
	for _, n := range documentNodes(p) {
		v := viewOf(n)
		if withContent {
			v.Content = docs.Content(r.Context(), p.Objects, &n)
		}
		out = append(out, v)
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"documents": out, "required": h.d.RequireProjectDoc})
}

// docOne is one document with its text: what it is kept as, and the file as it is now.
func (h handlers) docOne(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	h.syncDocs(r.Context(), p)
	id := r.PathValue("id")
	for _, n := range documentNodes(p) {
		if n.ID != id {
			continue
		}
		v := viewOf(n)
		v.Content = docs.Content(r.Context(), p.Objects, &n)
		if v.Path != "" {
			if data, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(v.Path))); err == nil {
				v.Text = string(data)
			}
		}
		api.WriteJSON(w, http.StatusOK, v)
		return
	}
	api.WriteError(w, http.StatusNotFound, fmt.Errorf("找不到這份文檔（%s）：可能還沒寫，或已經搬走", id))
}

func str(v any) string { s, _ := v.(string); return s }

func (h handlers) env(ctx context.Context, pid string, p build.Project) docs.Env {
	env := docs.Env{Engine: p.Engine, Objects: p.Objects, Root: p.Root, LLM: h.model(p)}
	if h.d.Files != nil {
		env.Files, _ = h.d.Files(ctx, pid)
	}
	return env
}

// askProjectDoc starts the questions in the background (a model call, on the
// document's tail so the wait can be followed, spec 25).
func (h handlers) askProjectDoc(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	pid := r.PathValue("pid")
	docID, err := docs.Start(r.Context(), p.Engine, p.Root)
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	go func() {
		ctx := withTail(h.d.Background, p, docID, stageAsk)
		if _, err := docs.Ask(ctx, h.env(ctx, pid, p)); err != nil {
			log.Printf("working document questions: %v", err)
		}
	}()
	api.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "document": docID})
}

// supplementDoc is something the user adds while waiting (spec 25): used
// this time. Added while the questions are prepared or open, it goes into
// the writing; while writing, the document is written again after; to a
// document at rest, it is written again now.
func (h handlers) supplementDoc(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil || strings.TrimSpace(req.Text) == "" {
		api.WriteError(w, http.StatusBadRequest, errors.New("text is required"))
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	docID := r.PathValue("id")
	d, found := p.Engine.Projection().Detail(docID)
	if !found || d.Node.Type != "Document" {
		api.WriteError(w, http.StatusNotFound, errors.New("unknown document"))
		return
	}
	if err := docs.Supplement(r.Context(), p.Engine, docID, strings.TrimSpace(req.Text)); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	_, open := docs.Questions(p.Engine, docID)
	_, running := writing.Load(docID)
	switch {
	case running || d.Node.Attrs["status"] == docs.StatusWriting:
		h.writeInBackground(r.PathValue("pid"), p, docID) // the running write goes again
	case d.Node.Attrs["status"] == docs.StatusAsking || open > 0:
		// Used when the answers are in.
	default:
		h.writeInBackground(r.PathValue("pid"), p, docID)
	}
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

// writing are the documents being written; the flag asks the running write
// to go again (a supplement came in, spec 25).
var writing sync.Map // document id -> *atomic.Bool

// maxRewrites bounds the writes one run does for supplements coming in.
const maxRewrites = 3

// writeInBackground writes a document (a model call, on its tail); the file
// it writes is TealPrint's, so the baseline moves forward for it. One write
// runs per document: asked again while it runs, it writes once more after.
func (h handlers) writeInBackground(pid string, p build.Project, docID string) {
	again := &atomic.Bool{}
	if v, running := writing.LoadOrStore(docID, again); running {
		v.(*atomic.Bool).Store(true)
		return
	}
	go func() {
		defer writing.Delete(docID)
		ctx := withTail(h.d.Background, p, docID, stageWriteDoc)
		for i := 0; i <= maxRewrites; i++ {
			again.Store(false)
			if err := docs.Write(ctx, h.env(ctx, pid, p), docID); err != nil {
				log.Printf("write working document: %v", err)
				return
			}
			if d, ok := p.Engine.Projection().Detail(docID); ok {
				build.AdvanceBaseline(ctx, p, []string{str(d.Node.Attrs["path"])}, "寫工作文檔")
			}
			if !again.Load() {
				return
			}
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
	// Edited lines get new marks, and the intents on them follow.
	if res, err := build.SyncLines(r.Context(), p, events.ActorUser, "文檔改過，換上新的行標記"); err != nil {
		log.Printf("sync lines of %s: %v", p.ID, err)
	} else if len(res.Docs) > 0 {
		v++
	}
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
	if err := docs.TakeIn(ctx, p.Engine, p.Objects, p.Root, build.DocumentsOf(ctx, p)); err != nil {
		log.Printf("take in documents of %s: %v", p.ID, err)
	}
	if len(edits) > 0 {
		if _, err := build.SyncLines(ctx, p, events.ActorUser, "文檔改過，換上新的行標記"); err != nil {
			log.Printf("sync lines of %s: %v", p.ID, err)
		}
	}
	for _, e := range edits {
		build.AdvanceBaseline(ctx, p, []string{e.Path}, "記下工作文檔的修改")
		if e.MarksOnly || e.Kind == docs.KindActions {
			continue
		}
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
		_, err := h.requestIn(ctx, pid, p, text, nil)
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
