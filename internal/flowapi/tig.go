package flowapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
	s.Handle("POST /v1/projects/{pid}/tig/sync", api.ProjectUserOnly, h.tigSync)
	s.Handle("POST /v1/projects/{pid}/tig/intent", api.ProjectUserOnly, h.tigIntent)
	s.Handle("POST /v1/projects/{pid}/tig/accept", api.ProjectUserOnly, h.tigAccept)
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
		Baseline bool `json:"baseline"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	st, err := build.JoinTig(r.Context(), p, req.Baseline, events.ActorUser)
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
	out := struct {
		Root      string             `json:"root"`
		Docs      map[string]string  `json:"docs"`
		Sentences []relationSentence `json:"sentences"`
		Commits   []tig.CommitLink   `json:"commits"`
		Blocks    []relationBlock    `json:"blocks"`
	}{Root: docs.MainDoc(p.Root), Docs: map[string]string{}, Sentences: []relationSentence{}, Commits: []tig.CommitLink{}, Blocks: []relationBlock{}}
	for _, b := range pic.Blocks {
		out.Blocks = append(out.Blocks, relationBlock{ID: b.ID, Name: b.Name, Kind: b.Kind, Dashed: b.Dashed()})
		for _, s := range b.Sentences {
			key := s.Path + "#" + strconv.Itoa(s.Line)
			inBlock[key] = append(inBlock[key], b.ID)
		}
	}
	paths := []string{out.Root}
	if rel != nil {
		out.Commits = rel.Commits
		for _, s := range rel.Sentences {
			out.Sentences = append(out.Sentences, relationSentence{Sentence: s, Blocks: inBlock[s.Path+"#"+strconv.Itoa(s.Line)]})
			if !slices.Contains(paths, s.Path) {
				paths = append(paths, s.Path)
			}
		}
	}
	for _, path := range paths {
		if data, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(path))); err == nil {
			out.Docs[path] = string(data)
		}
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// Asking before 分析拆解 spends tokens.
const (
	kindAnalyze     = "tig_analyze"
	answerAnalyze   = "開始分析"
	answerNoAnalyze = "先不要"
)

// tigAnalyze is 分析拆解: it asks first, until you have said yes enough times.
func (h handlers) tigAnalyze(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	var learned bool
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) { learned = build.Learned(g, build.SituationAnalyze) })
	if learned {
		h.analyze(p)
		api.WriteJSON(w, http.StatusOK, map[string]any{"started": true})
		return
	}
	q := ids.New()
	if _, err := p.Engine.Execute(r.Context(), events.ActorTealPrint, []engine.Command{command(engine.CreateNode, 0, map[string]any{"id": q, "type": "Question", "attrs": map[string]any{
		"kind": kindAnalyze, "status": "open",
		"text":    "要讓 AI 分析拆解嗎？它會讀還沒對照的檔案清單和每個資料夾幾個檔案的開頭（大約數萬 token），把程式寫成文句並對上 hashid。寫進主文檔之後，你可以直接修改文句。",
		"options": []string{answerAnalyze, answerNoAnalyze},
	}})}); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"question": q, "started": false})
}

// analyze runs 分析拆解 in the background and tells how it went.
func (h handlers) analyze(p build.Project) {
	ctx := h.d.Background
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		id := ids.New()
		n, err := build.Analyze(ctx, p, func(ctx context.Context, req llm.Request) (llm.Response, error) {
			resp, err := h.d.Planner.Complete(ctx, req)
			plan.Record(ctx, p.Engine, p.Objects, id, resp, err)
			return resp, err
		}, events.ActorTealPrint)
		text := "分析拆解完成：寫了 " + strconv.Itoa(n) + " 組文句與 hashid。到「文檔」看對照；文句不對可以直接改。"
		if err != nil {
			text = "分析拆解沒有全部成功（已寫 " + strconv.Itoa(n) + " 組）：" + err.Error()
		} else if n == 0 {
			text = "分析拆解沒有寫下任何東西：沒有還沒對照的程式，或 AI 沒有給出可用的分組。"
		}
		p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.CreateNode, 0, map[string]any{"type": "Question", "attrs": map[string]any{
			"kind": "notice", "status": "open", "text": text, "options": []string{"知道了"},
		}})})
	}()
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
	ID       string       `json:"id"`
	Short    string       `json:"short"`
	Intent   string       `json:"intent"`
	Result   string       `json:"result"`
	Actor    string       `json:"actor,omitempty"`
	At       string       `json:"at"`
	Files    []string     `json:"files,omitempty"`
	Marks    []tig.Mark   `json:"marks,omitempty"`
	Blocks   []blockRef   `json:"blocks,omitempty"`
	Steps    []commitStep `json:"steps,omitempty"`
	Children []commitOut  `json:"children,omitempty"`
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
