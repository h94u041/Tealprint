package flowapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"tealprint/internal/engine"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/llm"
	"tealprint/internal/plan"

	"github.com/h94u041/tig"
	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/docs"
	"tealprint/internal/events"
)

// tig: the snapshot history, a manual scan (a key moment), joining, and the
// commits the sentences of the design name (spec 31).
func (h handlers) mountTig(s *api.Server) {
	s.Handle("GET /v1/projects/{pid}/tig", api.ProjectScoped, h.tigStatus)
	s.Handle("POST /v1/projects/{pid}/tig/join", api.ProjectUserOnly, h.tigJoin)
	s.Handle("PATCH /v1/projects/{pid}/tig", api.ProjectUserOnly, h.tigSetRoot)
	s.Handle("GET /v1/projects/{pid}/tig/log", api.ProjectScoped, h.tigLog)
	s.Handle("POST /v1/projects/{pid}/tig/scan", api.ProjectUserOnly, h.tigScan)
	s.Handle("GET /v1/projects/{pid}/tig/commits", api.ProjectScoped, h.tigCommits)
	s.Handle("GET /v1/projects/{pid}/tig/commits/{ref}", api.ProjectScoped, h.tigCommit)
	s.Handle("GET /v1/projects/{pid}/tig/blocks/{id}/commits", api.ProjectScoped, h.tigBlockCommits)
	s.Handle("GET /v1/projects/{pid}/tig/check", api.ProjectScoped, h.tigCheck)
	s.Handle("GET /v1/projects/{pid}/tig/relations", api.ProjectScoped, h.tigRelations)
	s.Handle("POST /v1/projects/{pid}/tig/set", api.ProjectScoped, h.tigSet)
	s.Handle("POST /v1/projects/{pid}/tig/analyze", api.ProjectUserOnly, h.tigAnalyze)
	s.Handle("GET /v1/projects/{pid}/tig/show", api.ProjectScoped, h.tigShow)
	s.Handle("GET /v1/projects/{pid}/tig/intents", api.ProjectScoped, h.tigIntents)
	s.Handle("GET /v1/projects/{pid}/tig/intents/{ref}/log", api.ProjectScoped, h.tigIntentLog)
	s.Handle("GET /v1/projects/{pid}/tig/docgraph", api.ProjectScoped, h.tigDocGraph)
	s.Handle("POST /v1/projects/{pid}/tig/relate", api.ProjectUserOnly, h.tigRelate)
	s.Handle("POST /v1/projects/{pid}/tig/sync", api.ProjectUserOnly, h.tigSync)
	s.Handle("POST /v1/projects/{pid}/tig/intent", api.ProjectUserOnly, h.tigIntent)
	s.Handle("POST /v1/projects/{pid}/tig/accept", api.ProjectUserOnly, h.tigAccept)
	s.Handle("POST /v1/projects/{pid}/tig/link", api.ProjectUserOnly, h.tigLink)
	s.Handle("POST /v1/projects/{pid}/tig/force-init", api.ProjectUserOnly, h.tigForceInit)
}

// tigShow answers any reference: intent, line, work or event.
func (h handlers) tigShow(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	v, err := p.Tig().Show(r.Context(), r.URL.Query().Get("ref"))
	if err != nil {
		api.WriteError(w, http.StatusNotFound, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, v)
}

// intentRow is one intent as a list shows it.
type intentRow struct {
	Short    string `json:"short"`
	Text     string `json:"text"`
	State    string `json:"state"`
	Revision int    `json:"revision"`
	Review   bool   `json:"review,omitempty"`
	Disputed bool   `json:"disputed,omitempty"`
	By       string `json:"by,omitempty"`
	Via      string `json:"via,omitempty"`
}

// tigIntents is every intent the ledger holds, whatever became of it: one that
// no longer stands has no line in a document, so the relations do not show it.
func (h handlers) tigIntents(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	out := []intentRow{}
	if p.Joined() {
		l, err := p.Tig().Ledger(r.Context())
		if err != nil {
			api.WriteError(w, http.StatusInternalServerError, err)
			return
		}
		for _, i := range l.Intents() {
			out = append(out, intentRow{Short: i.Short, Text: i.Text, State: i.State, Revision: i.Revision, Review: i.Review, Disputed: len(i.Forks) > 0, By: i.By, Via: i.Via})
		}
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// tigIntentLog is everything that happened to an intent, oldest first.
func (h handlers) tigIntentLog(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	l, err := p.Tig().Ledger(r.Context())
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	i, err := l.Intent(r.PathValue("ref"))
	if err != nil {
		api.WriteError(w, http.StatusNotFound, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, i)
}

// tigRelate is your decision on what two intents have to do with each other.
func (h handlers) tigRelate(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	var req build.RelationDecision
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	e, err := build.DecideRelation(r.Context(), p, req, events.ActorUser)
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, e)
}

// docGraphDoc is one document of the project as the map of documents shows it.
type docGraphDoc struct {
	Path     string `json:"path"`
	Title    string `json:"title"`
	Main     bool   `json:"main,omitempty"`
	Inferred bool   `json:"inferred,omitempty"`
	// Orphan: no document links to it, so the chain does not read it.
	Orphan bool `json:"orphan,omitempty"`
	// Files is how many project files and folders its text links to.
	Files int `json:"files,omitempty"`
}

// docGraphLink is one document's text linking to another.
type docGraphLink struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Under is the headings the links are written under.
	Under []string `json:"under,omitempty"`
}

// docGraphMissing is a link to something that does not exist.
type docGraphMissing struct {
	Path    string `json:"path"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

// tigDocGraph is what the documents themselves say about each other: only links
// that are written down. What can be worked out from blocks and intents the
// screens work out, and they say it was worked out.
func (h handlers) tigDocGraph(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	out := struct {
		Docs    []docGraphDoc     `json:"docs"`
		Links   []docGraphLink    `json:"links"`
		Missing []docGraphMissing `json:"missing"`
	}{Docs: []docGraphDoc{}, Links: []docGraphLink{}, Missing: []docGraphMissing{}}
	if p.Joined() {
		a, err := p.Tig().Analyze(r.Context(), "")
		if err != nil {
			// A project whose main document is not written yet has no chain.
			api.WriteJSON(w, http.StatusOK, out)
			return
		}
		c := a.Chain
		titleOf := func(doc string) string {
			// The document is a block with no title; its first heading is what it calls itself.
			for _, h := range c.Children[c.DocBlock[doc]] {
				if b := c.Blocks[h]; b != nil && b.Title != "" {
					return b.Title
				}
			}
			return path.Base(doc)
		}
		files := map[string]int{}
		links := map[[2]string]*docGraphLink{}
		var order [][2]string
		for _, hash := range c.Order {
			b := c.Blocks[hash]
			files[b.Path] += len(c.Refs[hash])
			for _, to := range c.Details[hash] {
				key := [2]string{b.Path, to}
				l := links[key]
				if l == nil {
					l = &docGraphLink{From: b.Path, To: to}
					links[key] = l
					order = append(order, key)
				}
				if b.Title != "" && !slices.Contains(l.Under, b.Title) {
					l.Under = append(l.Under, b.Title)
				}
			}
		}
		for _, d := range c.Docs {
			out.Docs = append(out.Docs, docGraphDoc{Path: d, Title: titleOf(d), Main: d == c.Root, Files: files[d]})
		}
		if c.Inferred != "" && len(c.InferredBlocks) > 0 {
			out.Docs = append(out.Docs, docGraphDoc{Path: c.Inferred, Title: "推測文檔", Inferred: true})
		}
		for _, o := range c.Orphans {
			out.Docs = append(out.Docs, docGraphDoc{Path: o, Title: path.Base(o), Orphan: true})
		}
		for _, key := range order {
			out.Links = append(out.Links, *links[key])
		}
		for _, m := range c.Missing {
			out.Missing = append(out.Missing, docGraphMissing{Path: m.Path, Line: m.Line, Message: m.Message})
		}
	}
	api.WriteJSON(w, http.StatusOK, out)
}

func (h handlers) tigSync(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	res, err := build.SyncLines(r.Context(), p, events.ActorUser, "同步文檔的行標記")
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, res)
}

// tigIntent is your decision on a sentence's intent.
func (h handlers) tigIntent(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	var req build.IntentDecision
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	i, err := build.DecideIntent(r.Context(), p, req, events.ActorUser)
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, i)
}

// tigAccept is your decision on a commit that is still a candidate.
func (h handlers) tigAccept(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	var req build.WorkDecision
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	a, err := build.DecideWork(r.Context(), p, req, events.ActorUser)
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, a)
}

func (h handlers) tigStatus(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	st, err := build.StatusOfTig(r.Context(), p)
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, st)
}

func (h handlers) tigJoin(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	var req struct {
		Force bool `json:"force"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	st, err := build.JoinTig(r.Context(), p, req.Force, events.ActorUser)
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, st)
}

// relationSentence is a sentence with the blocks it is in.
type relationSentence struct {
	tig.Sentence
	Blocks []string `json:"blocks"`
}

// relationBlock is a block as the document viewer links to it.
type relationBlock struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Dashed bool   `json:"dashed"`
	// Commits are the commits that built it, short IDs oldest first.
	Commits []string `json:"commits,omitempty"`
}

// tigRelations is everything the document viewer shows: the documents as they
// are, every sentence, what it is bound to and which blocks that makes (spec 32).
func (h handlers) tigRelations(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	pic, rel := build.PictureOf(r.Context(), p)
	inBlock := map[string][]string{}
	// A document's text is not here: it is read often and the texts are big.
	// One document comes with its text from GET docs/{id}.
	out := struct {
		Root      string             `json:"root"`
		Sentences []relationSentence `json:"sentences"`
		Commits   []tig.CommitLink   `json:"commits"`
		Blocks    []relationBlock    `json:"blocks"`
	}{Root: docs.MainDoc(p.Root), Sentences: []relationSentence{}, Commits: []tig.CommitLink{}, Blocks: []relationBlock{}}
	for _, b := range pic.Blocks {
		out.Blocks = append(out.Blocks, relationBlock{ID: b.ID, Name: b.Name, Kind: b.Kind, Dashed: b.Dashed(), Commits: b.Commits})
		for _, s := range b.Sentences {
			key := s.Path + "#" + strconv.Itoa(s.Line)
			inBlock[key] = append(inBlock[key], b.ID)
		}
	}
	if rel != nil {
		out.Commits = rel.Commits
		for _, s := range rel.Sentences {
			out.Sentences = append(out.Sentences, relationSentence{Sentence: s, Blocks: inBlock[s.Path+"#"+strconv.Itoa(s.Line)]})
		}
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// Asking before 逆向標記's AI part spends tokens, and before saying it all at once.
const (
	kindAnalyze     = "tig_analyze"
	answerAnalyze   = "讓 AI 讀"
	answerNoAnalyze = "先不要"
	kindForceInit   = "tig_force_init"
	answerForce     = "全部算成一個"
)

// tigAnalyze is 逆向標記. You pressed for it, so the program's part runs now: it costs
// nothing. The AI's part goes only over what the program could not place, and it
// asks first, until you have said yes enough times.
func (h handlers) tigAnalyze(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	report, err := build.ReverseMark(r.Context(), p, events.ActorTealPrint)
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	found := "程式比對完了：找到 " + strconv.Itoa(report.Proposed) + " 組對應，到「文檔」逐項確認，確認之後才算已對照。"
	out := map[string]any{"proposed": report.Proposed, "openLines": report.OpenLines, "openFiles": report.OpenFiles, "started": false}
	question := map[string]any{"kind": "notice", "status": "open", "text": found + "沒有檔案剩下要讓 AI 讀了。", "options": []string{"知道了"}}
	if report.OpenFiles > 0 {
		var learned bool
		p.Engine.Projection().Read(func(g *graph.Graph, _ int64) { learned = build.Learned(g, build.SituationAnalyze) })
		if learned {
			h.analyze(p)
			out["started"] = true
			api.WriteJSON(w, http.StatusOK, out)
			return
		}
		question = map[string]any{
			"kind": kindAnalyze, "status": "open",
			"text":    found + "還有 " + strconv.Itoa(report.OpenLines) + " 句文句和 " + strconv.Itoa(report.OpenFiles) + " 個檔案找不到線索。要讓 AI 讀嗎？它會讀這些文句、檔案清單和每個資料夾幾個檔案的開頭（大約數萬 token），結果一樣只是提議，要你確認。",
			"options": []string{answerAnalyze, answerNoAnalyze},
		}
	}
	q := ids.New()
	if _, err := p.Engine.Execute(r.Context(), events.ActorTealPrint, []engine.Command{command(engine.CreateNode, 0, map[string]any{"id": q, "type": "Question", "attrs": question})}); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	out["question"] = q
	api.WriteJSON(w, http.StatusOK, out)
}

// analyze runs the AI's part of 逆向標記 in the background and tells how it went.
func (h handlers) analyze(p build.Project) {
	ctx := h.d.Background
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		id := ids.New()
		report, err := build.Analyze(ctx, p, func(ctx context.Context, req llm.Request) (llm.Response, error) {
			resp, err := h.d.Planner.Complete(ctx, req)
			plan.Record(ctx, p.Engine, p.Objects, id, resp, err)
			return resp, err
		}, events.ActorTealPrint)
		text := "AI 讀完了：提議 " + strconv.Itoa(report.Matched) + " 句文句對到程式，另外寫了 " + strconv.Itoa(report.Added) + " 句文檔沒講到的程式（在推測文檔）。到「文檔」逐項確認。" + leftOver(report.Left)
		if err != nil {
			text = "AI 的逆向標記沒有全部成功（已提議 " + strconv.Itoa(report.Total()) + " 組）：" + err.Error()
		} else if report.Total() == 0 {
			text = "AI 沒有提議任何對應：沒有剩下的檔案，或它看不出來。"
		}
		p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.CreateNode, 0, map[string]any{"type": "Question", "attrs": map[string]any{
			"kind": "notice", "status": "open", "text": text, "options": []string{"知道了"},
		}})})
	}()
}

// leftOver says which files the AI read and said nothing about.
func leftOver(files []string) string {
	if len(files) == 0 {
		return ""
	}
	shown := files
	if len(shown) > 5 {
		shown = shown[:5]
	}
	text := "它沒有提到 " + strconv.Itoa(len(files)) + " 個檔案：" + strings.Join(shown, "、")
	if len(files) > len(shown) {
		text += " 等"
	}
	return text + "。"
}

// tigForceInit asks before saying it all at once: every line of the documents gets
// written to.
func (h handlers) tigForceInit(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	q := ids.New()
	if _, err := p.Engine.Execute(r.Context(), events.ActorTealPrint, []engine.Command{command(engine.CreateNode, 0, map[string]any{"id": q, "type": "Question", "attrs": map[string]any{
		"kind": kindForceInit, "status": "open",
		"text":    "要把現有的程式全部算成同一個 hashid 嗎？文檔的每一行都會寫上行標記並連到它，檔案也不會再顯示成還沒對照。這不會告訴你哪一句對到哪個檔案；想知道的話，之後還可以用逆向標記。",
		"options": []string{answerForce, answerNoAnalyze},
	}})}); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"question": q})
}

// tigLink is your decision on whether some code goes with a sentence.
func (h handlers) tigLink(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	var d build.LinkChoice
	if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	if err := build.DecideLink(r.Context(), p, d, events.ActorUser); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// tigSet is the set a selection leads to: what construction would be handed.
func (h handlers) tigSet(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	var in tig.SetInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	set := tig.Set{Files: in.Files}
	if _, rel := build.PictureOf(r.Context(), p); rel != nil {
		set = rel.Set(in)
	}
	api.WriteJSON(w, http.StatusOK, set)
}

func (h handlers) tigSetRoot(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	var req struct {
		Root string `json:"root"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	if err := build.SetMainDoc(r.Context(), p, req.Root); err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, build.ErrState) {
			code = http.StatusBadRequest
		}
		api.WriteError(w, code, err)
		return
	}
	st, err := build.StatusOfTig(r.Context(), p)
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, st)
}

// tigEntry is a snapshot with what changed since the one before it.
type tigEntry struct {
	tig.Snapshot
	Parent  string       `json:"parent,omitempty"`
	Changes []tig.Change `json:"changes"`
}

func (h handlers) tigLog(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	repo := p.Tig()
	snaps, err := repo.Log(r.Context(), 50)
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	out := []tigEntry{}
	for _, s := range snaps {
		e := tigEntry{Snapshot: s, Parent: s.Parent(), Changes: []tig.Change{}}
		after, err := tig.ReadTree(r.Context(), repo.Objects, s.Tree)
		if err == nil {
			before := map[string]tig.Entry{}
			if s.Parent() != "" {
				if parent, err := tig.Load(r.Context(), repo.Objects, s.Parent()); err == nil {
					before, _ = tig.ReadTree(r.Context(), repo.Objects, parent.Tree)
				}
			}
			if cs := tig.Diff(before, after); cs != nil {
				e.Changes = cs
			}
		}
		out = append(out, e)
	}
	api.WriteJSON(w, http.StatusOK, out)
}

func (h handlers) tigScan(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	s, changed, err := p.Tig().Take(r.Context(), tig.ReasonScan, events.ActorUser)
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"snapshot": s, "changed": changed})
}

// blockRef is a block a commit reached: what the picture links to, because a
// commit is never one line of code.
type blockRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Parent is the block it sits in, for showing one block with its small ones.
	Parent string `json:"parent,omitempty"`
}

// commitStep is one thing done in a commit, with the files an edit changed.
type commitStep struct {
	Kind    string       `json:"kind"`
	Note    string       `json:"note,omitempty"`
	Command string       `json:"command,omitempty"`
	Exit    *int         `json:"exit,omitempty"`
	Before  string       `json:"before,omitempty"`
	After   string       `json:"after,omitempty"`
	Changes []tig.Change `json:"changes,omitempty"`
}

// commitOut is a commit as the screens show it.
type commitOut struct {
	ID     string `json:"id"`
	Short  string `json:"short"`
	Intent string `json:"intent"`
	Result string `json:"result"`
	// Acceptance is candidate, accepted or rejected.
	Acceptance string       `json:"acceptance,omitempty"`
	Actor      string       `json:"actor,omitempty"`
	At         string       `json:"at"`
	Files      []string     `json:"files,omitempty"`
	Marks      []tig.Mark   `json:"marks,omitempty"`
	Blocks     []blockRef   `json:"blocks,omitempty"`
	Steps      []commitStep `json:"steps,omitempty"`
	Children   []commitOut  `json:"children,omitempty"`
}

const extraBlockField = "x-block"

// analysis reads the chain. A project whose main document is not written yet
// has commits and no chain, which is not an error for the commit screens.
func analysis(ctx context.Context, repo *tig.Repo) *tig.Analysis {
	a, err := repo.Analyze(ctx, "")
	if err != nil {
		return nil
	}
	return a
}

// blocksOf are the blocks of commits (a fold: of what it folds).
func blocksOf(ctx context.Context, p build.Project, commits *tig.Commits, w tig.Work) []blockRef {
	pic, _ := build.PictureOf(ctx, p)
	out := []blockRef{}
	for _, b := range pic.Of(commits.Short(w.ID), "") {
		out = append(out, blockRef{ID: b.ID, Name: b.Name})
	}
	return out
}

func commitView(ctx context.Context, p build.Project, repo *tig.Repo, a *tig.Analysis, commits *tig.Commits, w tig.Work, deep bool) commitOut {
	out := commitOut{ID: w.ID, Short: commits.Short(w.ID), Intent: w.Intent, Result: w.Result, Actor: w.Actor, At: w.At.Local().Format("2006-01-02 15:04")}
	if a != nil {
		if v, err := a.Commit(w.ID); err == nil {
			out.Files, out.Marks = v.Files, v.Marks
		}
		if a.Ledger != nil {
			out.Acceptance = a.Ledger.AcceptanceOf(w)
		}
	}
	out.Blocks = blocksOf(ctx, p, commits, w)
	if !deep {
		return out
	}
	for _, id := range w.Steps {
		s, err := tig.LoadStep(ctx, repo.Objects, id)
		if err != nil {
			continue
		}
		st := commitStep{Kind: s.Kind, Note: s.Note, Command: s.Command, Exit: s.Exit, Before: s.Before, After: s.After}
		if s.Kind == tig.StepEdit && s.Before != "" && s.After != "" {
			st.Changes, _ = tig.DiffTrees(ctx, repo.Objects, s.Before, s.After)
		}
		out.Steps = append(out.Steps, st)
	}
	for _, k := range w.Children {
		if kw, err := commits.Resolve(k); err == nil {
			out.Children = append(out.Children, commitView(ctx, p, repo, a, commits, kw, true))
		}
	}
	return out
}

func (h handlers) tigCommits(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	out := []commitOut{}
	if p.Joined() {
		repo := p.Tig()
		commits, err := repo.Commits(r.Context())
		if err != nil {
			api.WriteError(w, http.StatusInternalServerError, err)
			return
		}
		a := analysis(r.Context(), repo)
		all := commits.All()
		slices.Reverse(all)
		for _, c := range all {
			out = append(out, commitView(r.Context(), p, repo, a, commits, c, false))
		}
	}
	api.WriteJSON(w, http.StatusOK, out)
}

func (h handlers) tigCommit(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if !p.Joined() {
		api.WriteError(w, http.StatusNotFound, errors.New("這個專案還沒有加入 tig"))
		return
	}
	repo := p.Tig()
	commits, err := repo.Commits(r.Context())
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	c, err := commits.Resolve(r.PathValue("ref"))
	if err != nil {
		api.WriteError(w, http.StatusNotFound, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, commitView(r.Context(), p, repo, analysis(r.Context(), repo), commits, c, true))
}

// tigBlockCommits is a block's line of commits: the ones that reached it or
// the blocks inside it, newest first.
func (h handlers) tigBlockCommits(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	out := []commitOut{}
	if p.Joined() {
		repo := p.Tig()
		commits, err := repo.Commits(r.Context())
		if err != nil {
			api.WriteError(w, http.StatusInternalServerError, err)
			return
		}
		a := analysis(r.Context(), repo)
		pic, _ := build.PictureOf(r.Context(), p)
		if b, ok := pic.Block(r.PathValue("id")); ok {
			all := commits.All()
			slices.Reverse(all)
			for _, c := range all {
				if slices.Contains(b.Commits, commits.Short(c.ID)) {
					out = append(out, commitView(r.Context(), p, repo, a, commits, c, false))
				}
			}
		}
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// tigCheck is whether the code has drifted from the design: tig's report.
func (h handlers) tigCheck(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if !p.Joined() {
		api.WriteJSON(w, http.StatusOK, tig.Report{})
		return
	}
	a, err := p.Tig().Analyze(r.Context(), "")
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, a.Report)
}
