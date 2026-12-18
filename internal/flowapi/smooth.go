package flowapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sort"

	"tealprint/internal/api"

	"tealprint/internal/build"
	"tealprint/internal/graph"
	"tealprint/internal/policy"
)

// 暢通 (W1): with the project's switch on, the AI answers a proposal's
// questions (the proposal is then planned again with them and comes back
// here), decides whether it starts, and confirms a finished result. Each
// decision is recorded (build.RecordDecision) and told on the proposal.

const (
	smoothGo   = "開始施工"
	smoothHold = "先不要，留給使用者決定"
)

// smooth takes a planned proposal on in 暢通 mode. It reports whether it did;
// false leaves it to the usual levels.
func (h handlers) smooth(ctx context.Context, pid string, p build.Project, csID string) bool {
	if p.Decide == nil {
		return false
	}
	d, ok := p.Engine.Projection().Detail(csID)
	if !ok {
		return false
	}
	switch d.Node.Attrs["status"] {
	case policy.StatusWaiting:
		for _, q := range openQuestions(p, csID) {
			dec, ok := build.DecideQuestion(ctx, p, build.PointPlan, q.ID)
			if !ok {
				note(ctx, p, csID, "notice", "暢通模式：AI 沒辦法回答「"+str(q.Attrs["text"])+"」，留給你回答。")
				return true
			}
			if err := h.afterAnswer(ctx, pid, p, q.Attrs, dec.Answer); err != nil {
				log.Printf("暢通 %s: %v", csID, err)
				return true
			}
		}
		// Planned again with the answers (a 施工 request already was, by answeredAll).
		if cur, ok := p.Engine.Projection().Detail(csID); ok && cur.Node.Attrs["status"] == policy.StatusWaiting {
			if err := h.replanWith(ctx, pid, p, csID, nil); err != nil {
				log.Printf("暢通 %s: plan again: %v", csID, err)
			}
		}
		return true
	case policy.StatusProposed:
		if !h.needsBuild(p, csID) {
			return false
		}
		a := build.DecisionAsk{Point: build.PointApprove, ChangeSet: csID, Text: "這個提案要開始施工嗎？", Options: []string{smoothGo, smoothHold}, Context: summary(d.Node)}
		dec, err := p.Decide(ctx, a)
		if err != nil {
			note(ctx, p, csID, "notice", "暢通模式：AI 沒辦法判斷要不要施工，留給你批准。")
			return true
		}
		build.RecordDecision(ctx, p.Engine, a, dec)
		if dec.Answer != smoothGo {
			note(ctx, p, csID, "notice", "暢通模式：AI 判斷先不要施工，留給你決定（"+dec.Reason+"）")
			return true
		}
		note(ctx, p, csID, "notice", "暢通模式：AI 判斷開始施工（"+dec.Reason+"）；可以停止，也可以撤回。")
		note(ctx, p, csID, "autoApproved", "true")
		h.approveAndBuild(ctx, pid, p, csID)
		return true
	}
	return false
}

// smoothAsk has the AI answer what a construction asks before it starts (W1:
// a question while building), each answer acted on as the user's would be.
func (h handlers) smoothAsk(ctx context.Context, pid string, p build.Project, csID string) {
	if p.Decide == nil {
		return
	}
	for _, q := range openQuestions(p, csID) {
		dec, ok := build.DecideQuestion(ctx, p, build.PointAsk, q.ID)
		if !ok {
			return
		}
		if err := h.afterAnswer(ctx, pid, p, q.Attrs, dec.Answer); err != nil {
			log.Printf("暢通 %s: %v", csID, err)
			return
		}
	}
}

// smoothResult confirms a finished construction in 暢通 mode. It reports whether it did.
func (h handlers) smoothResult(ctx context.Context, p build.Project, csID string) bool {
	if p.Decide == nil {
		return false
	}
	d, ok := p.Engine.Projection().Detail(csID)
	if !ok || d.Node.Attrs["status"] != policy.StatusBuilt {
		return false
	}
	if err := build.ConfirmAs(ctx, p, csID, build.AcceptedBySmooth); err != nil {
		if errors.Is(err, build.ErrMergeConflict) {
			h.askConflict(ctx, p.ID, p, csID, err)
			return true
		}
		log.Printf("暢通 confirm %s: %v", csID, err)
		return false
	}
	build.RecordDecision(ctx, p.Engine, build.DecisionAsk{Point: build.PointResult, ChangeSet: csID, Text: "施工完成，要確認結果嗎？", Context: summary(d.Node)},
		build.Decision{Answer: "確認結果", Reason: "施工者完成了施工並通過了檢查；暢通模式下自動確認，可以撤回。"})
	note(ctx, p, csID, "notice", "暢通模式：施工完成，結果自動確認；可以撤回。")
	return true
}

// openQuestions are a ChangeSet's open questions, in the order they were asked.
func openQuestions(p build.Project, csID string) []graph.Node {
	var out []graph.Node
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, e := range g.Edges() {
			if e.Type != "asks_about" || e.To != csID {
				continue
			}
			if n, ok := g.Node(e.From); ok && n.Type == "Question" && n.Attrs["status"] == "open" {
				out = append(out, *n)
			}
		}
	})
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// summary is what a decision knows of a proposal: its goal and what it will do.
func summary(n graph.Node) string {
	s := "目標：" + str(n.Attrs["goal"])
	for _, it := range listOf(n.Attrs["newSentences"]) {
		s += "\n- " + str(it["text"])
	}
	if n.Attrs["major"] == true || n.Attrs["risk"] == "high" {
		s += "\n（重大或高風險）"
	}
	return s
}

// decisions lists what the AI decided in the user's place, newest first.
func (h handlers) decisions(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	list, err := build.ReadDecisions(r.Context(), p.Engine.Log())
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	if list == nil {
		list = []build.DecisionRecord{}
	}
	api.WriteJSON(w, http.StatusOK, list)
}
