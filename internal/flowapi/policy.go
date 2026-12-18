package flowapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"sort"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/policy"
)

// Confirmation levels in force (spec 5.2, E10–E13): a proposal starts by
// itself when its level allows; a result stays provisional when it is not
// major; anything touching the Focus is asked about. The user's answers move
// the levels, and the settings screen shows and puts them back.

func (h handlers) mountPolicy(s *api.Server) {
	s.Handle("PUT /v1/projects/{pid}/policy/{point}", api.ProjectUserOnly, h.setPolicy)
	s.Handle("POST /v1/projects/{pid}/policy/{point}/reset", api.ProjectUserOnly, h.resetPolicy)
	s.Handle("GET /v1/projects/{pid}/focus", api.ProjectScoped, h.focus)
	s.Handle("POST /v1/projects/{pid}/focus/{block}", api.ProjectUserOnly, h.touchFocus)
}

// note puts a notice on a ChangeSet (TealPrint did something without asking, or learned).
func note(ctx context.Context, p build.Project, csID, key, text string) {
	if d, ok := p.Engine.Projection().Detail(csID); ok {
		p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, d.Node.Revision, map[string]any{"id": csID, "attrs": map[string]any{key: text}})})
	}
}

// touchesFocus reports whether a ChangeSet changes a block in Focus (F6: its level goes one step up).
func (h handlers) touchesFocus(ctx context.Context, p build.Project, csID string) bool {
	d, ok := p.Engine.Projection().Detail(csID)
	if !ok {
		return false
	}
	scores, err := build.FocusScores(ctx, p.Engine.Log())
	if err != nil {
		log.Printf("focus: %v", err)
		return true // when unsure, ask
	}
	return build.TouchesFocus(ctx, p, build.FocusOf(scores), &d.Node)
}

func strsOf(v any) []string {
	arr, _ := v.([]any)
	var out []string
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func listOf(v any) []map[string]any {
	arr, _ := v.([]any)
	var out []map[string]any
	for _, x := range arr {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// autoApprove starts a clean proposal by itself when the level of
// "changeset" allows it; it never does for one that touches the Focus.
func (h handlers) autoApprove(ctx context.Context, pid string, p build.Project, csID string) {
	d, ok := p.Engine.Projection().Detail(csID)
	if !ok || d.Node.Attrs["status"] != policy.StatusProposed || !h.needsBuild(p, csID) {
		return
	}
	level := build.Level(ctx, p.Engine.Log(), h.d.Safety, "changeset")
	major := d.Node.Attrs["major"] == true || d.Node.Attrs["risk"] == "high"
	focus := h.touchesFocus(ctx, p, csID)
	if focus {
		level = build.Stricter(level)
	}
	if level == policy.Always || level == policy.AlwaysLocked || (level == policy.IfMajor && major) {
		if focus {
			note(ctx, p, csID, "held", "這個提案碰到你目前關注的積木（Focus），提問程度提高一級成「"+build.LevelText(level)+"」，所以先問你")
		}
		return
	}
	text := "依照提問程度「" + build.LevelText(level) + "」，這個不重大的提案自動開始施工；可以停止，也可以撤回。"
	if major {
		text = "依照提問程度「" + build.LevelText(level) + "」，這個提案自動開始施工；可以停止，也可以撤回。"
	}
	if focus {
		text = "這個提案碰到 Focus，提問程度提高一級後是「" + build.LevelText(level) + "」，所以自動開始施工；可以停止，也可以撤回。"
	}
	note(ctx, p, csID, "notice", text)
	note(ctx, p, csID, "autoApproved", "true")
	h.approveAndBuild(ctx, pid, p, csID)
}

// learnPolicy records the user's answer at an asked point; a level it moved is told on the ChangeSet.
func (h handlers) learnPolicy(ctx context.Context, p build.Project, csID, point string, approved bool) {
	change, err := build.PolicyFeedback(ctx, p.Engine, h.d.Safety, point, approved)
	if err != nil {
		log.Printf("policy feedback: %v", err)
		return
	}
	if change != nil && csID != "" {
		note(ctx, p, csID, "policyChange", "提問程度調為「"+build.LevelText(policy.Level(change.Level))+"」（"+change.Reason+"）；可以在工程記憶的確認點設定恢復。")
	}
}

// afterBuild applies the "result" level: a result that is not major and
// touches no Focus stays provisional (later construction makes it definite),
// or is confirmed right away when the level says not to ask.
func (h handlers) afterBuild(ctx context.Context, p build.Project, csID string) {
	d, ok := p.Engine.Projection().Detail(csID)
	if !ok || d.Node.Attrs["status"] != policy.StatusBuilt {
		return
	}
	level := build.Level(ctx, p.Engine.Log(), h.d.Safety, "result")
	major := d.Node.Attrs["major"] == true || d.Node.Attrs["risk"] == "high"
	if h.touchesFocus(ctx, p, csID) {
		level = build.Stricter(level)
	}
	// The blocks it built are now what you are looking at (F1); judged before, so the result is not compared with itself.
	defer h.touchBuilt(ctx, p, d.Node)
	if h.smoothResult(ctx, p, csID) {
		return
	}
	if level == policy.Always || level == policy.AlwaysLocked || (level == policy.IfMajor && major) {
		return
	}
	if level == policy.IfMajor {
		// Not big enough to ask about: it goes in now and you can still take it back.
		if err := build.Merge(ctx, p, csID, false); err != nil {
			if errors.Is(err, build.ErrMergeConflict) {
				h.askConflict(ctx, p.ID, p, csID, err)
			} else {
				log.Printf("merge %s: %v", csID, err)
			}
			return
		}
		note(ctx, p, csID, "provisionalResult", "不重大的結果先以暫定呈現：之後的施工沿用了就轉成確定；也可以現在確認或撤回。")
		return
	}
	if err := build.ConfirmAs(ctx, p, csID, build.AcceptedByPolicy); err != nil {
		if errors.Is(err, build.ErrMergeConflict) {
			h.askConflict(ctx, p.ID, p, csID, err)
		} else {
			log.Printf("confirm %s by the level: %v", csID, err)
		}
		return
	}
	note(ctx, p, csID, "notice", "依照確認點「施工結果」的等級「"+build.LevelText(level)+"」，結果自動確認；可以撤回。")
}

// touchBuilt records the blocks a construction changed as attention.
func (h handlers) touchBuilt(ctx context.Context, p build.Project, cs graph.Node) {
	var blocks []string
	res, _ := cs.Attrs["result"].(map[string]any)
	for _, b := range build.OwnersOf(ctx, p, strsOf(res["changedFiles"])) {
		if !slices.Contains(blocks, b) {
			blocks = append(blocks, b)
		}
	}
	sort.Strings(blocks)
	if err := build.TouchFocus(ctx, p.Engine, events.ActorTealPrint, build.TouchBuilt, blocks); err != nil {
		log.Printf("focus: %v", err)
	}
}

// touchSetting records a manual setting on blocks as attention (F1).
func (h handlers) touchSetting(ctx context.Context, p build.Project, blocks ...string) {
	if err := build.TouchFocus(ctx, p.Engine, events.ActorUser, build.TouchSetting, blocks); err != nil {
		log.Printf("focus: %v", err)
	}
}

// paramBlocks are the blocks a parameter configures.
func paramBlocks(ctx context.Context, p build.Project, param string) []string {
	d, ok := p.Engine.Projection().Detail(param)
	if !ok {
		return nil
	}
	path, _ := d.Node.Attrs["path"].(string)
	if b := build.OwnersOf(ctx, p, []string{path})[path]; b != "" {
		return []string{b}
	}
	return nil
}

// markBlocks are the blocks a mark is on.
func markBlocks(ctx context.Context, p build.Project, seq int64) []string {
	marks, err := build.ReadMarks(ctx, p.Engine.Log())
	if err != nil {
		return nil
	}
	for _, m := range marks {
		if m.Seq == seq {
			if b := build.OwnersOf(ctx, p, []string{m.Path()})[m.Path()]; b != "" {
				return []string{b}
			}
			return nil
		}
	}
	return nil
}

// confirmProvisional makes provisional results definite: construction goes
// on on top of them (positive feedback, spec 5.5).
func (h handlers) confirmProvisional(ctx context.Context, p build.Project, except string) {
	var ids []string
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "ChangeSet" && n.ID != except && n.Attrs["status"] == policy.StatusBuilt && n.Attrs["provisionalResult"] != nil {
				ids = append(ids, n.ID)
			}
		}
	})
	sort.Strings(ids)
	for _, id := range ids {
		if err := build.ConfirmAs(ctx, p, id, build.AcceptedByPolicy); err != nil {
			log.Printf("confirm provisional %s: %v", id, err)
			continue
		}
	}
}

func (h handlers) setPolicy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Level string `json:"level"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if err := build.SetPolicy(r.Context(), p.Engine, h.d.Safety, r.PathValue("point"), policy.Level(req.Level), build.ByUser, "你調整的"); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	h.policyState(w, r, p)
}

func (h handlers) resetPolicy(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	point := r.PathValue("point")
	var def policy.Level
	for _, x := range policy.Points(h.d.Safety) {
		if x.Key == point {
			def = x.Default
		}
	}
	if def == "" {
		api.WriteError(w, http.StatusNotFound, errors.New("沒有這個確認點"))
		return
	}
	if err := build.SetPolicy(r.Context(), p.Engine, h.d.Safety, point, def, build.ByUser, "恢復預設"); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	h.policyState(w, r, p)
}

func (h handlers) policyState(w http.ResponseWriter, r *http.Request, p build.Project) {
	st, err := build.Policy(r.Context(), p.Engine.Log(), h.d.Safety)
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"points": st.Points, "changes": st.Changes, "majorBlockCount": policy.MajorBlockCount, "feedbackThreshold": policy.FeedbackThreshold, "relaxAfter": build.FeedbackToRelax})
}

// focus lists the blocks in Focus now, highest score first.
func (h handlers) focus(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	list, err := build.FocusList(r.Context(), p)
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"blocks": list, "threshold": build.FocusThreshold})
}

// touchFocus is you opening a block, or putting it in or out of Focus yourself.
func (h handlers) touchFocus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind string `json:"kind"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	switch req.Kind {
	case build.TouchOpen, build.TouchPin, build.TouchRemove:
	default:
		api.WriteError(w, http.StatusBadRequest, errors.New("kind is open, pin or remove"))
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if err := build.TouchFocus(r.Context(), p.Engine, events.ActorUser, req.Kind, []string{r.PathValue("block")}); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	h.focus(w, r)
}
