package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/h94u041/tig"
	"tealprint/internal/docs"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/memory"
	"tealprint/internal/policy"
)

// ErrState means the ChangeSet is not in a state that allows the operation.
var ErrState = errors.New("build: not allowed in the current state")

func command(typ string, rev int, payload any) engine.Command {
	raw, _ := json.Marshal(payload)
	return engine.Command{Type: typ, ExpectedRevision: rev, Payload: raw}
}

func changeSet(en *engine.Engine, id string) (*graph.Node, error) {
	d, ok := en.Projection().Detail(id)
	if !ok || d.Node.Type != "ChangeSet" {
		return nil, fmt.Errorf("unknown ChangeSet %s", id)
	}
	return &d.Node, nil
}

// Approve is the user's approval. New blocks from the proposal are created
// now; a proposal with no code changes is complete at this point. It reports
// whether construction should start.
func Approve(ctx context.Context, p Project, csID string) (bool, error) {
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return false, err
	}
	if cs.Attrs["status"] != policy.StatusProposed {
		return false, fmt.Errorf("%w: the ChangeSet is %v (open questions must be answered and re-planned first)", ErrState, cs.Attrs["status"])
	}
	sentences := list(cs.Attrs["newSentences"])
	needsBuild := NeedsBuild(cs)
	status := policy.StatusApproved
	if !needsBuild {
		status = policy.StatusDone
	}
	if _, err := p.Engine.Execute(ctx, events.ActorUser, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{
		"status": status, "approvedAt": time.Now().UTC().Format(time.RFC3339Nano),
	}})}); err != nil {
		return false, err
	}
	// The intent goes into the design now, dashed until it is built (spec 32).
	var add []docs.Sentence
	for _, s := range sentences {
		add = append(add, docs.Sentence{Text: str(s["text"]), Under: str(s["under"])})
	}
	if err := docs.AddSentences(ctx, p.Engine, p.Objects, p.Root, add, events.ActorTealPrint, "施工的意圖寫進文檔"); err != nil {
		return needsBuild, fmt.Errorf("把意圖寫進文檔：%w", err)
	}
	// Approving them is agreeing with them: each is a confirmed intent, by you,
	// or by 暢通 that answers for you. Writing it is TealPrint's own doing, not a
	// change made outside it.
	if len(add) > 0 {
		if err := markApproved(ctx, p, add); err != nil {
			log.Printf("施工的意圖寫進文檔：%v", err)
		}
	}
	ForgetPicture(p)
	return needsBuild, nil
}

func markApproved(ctx context.Context, p Project, add []docs.Sentence) error {
	if !p.Joined() {
		return AdvanceBaseline(ctx, p, []string{docs.MainDoc(p.Root)}, "施工的意圖寫進文檔")
	}
	by, via, actor := tig.ByHuman, tig.ViaPlanner, events.ActorUser
	if p.Decide != nil {
		by, via, actor = tig.ByAI, tig.ViaSmooth, events.ActorTealPrint
	}
	repo := p.Tig()
	var problems []error
	for _, s := range add {
		if _, err := repo.Mark(ctx, tig.MarkInput{Sentence: s.Text, Under: s.Under, State: tig.IntentConfirmed, By: by, Via: via, Actor: actor}); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(append(problems, recordMarked(ctx, p, []string{docs.MainDoc(p.Root)}, actor, "施工的意圖寫進文檔"))...)
}

// NeedsBuild says whether a proposal has anything to construct: new sentences
// or something in its set.
func NeedsBuild(cs *graph.Node) bool {
	return len(list(cs.Attrs["newSentences"]))+len(list(cs.Attrs["items"]))+len(setFiles(cs)) > 0
}

// setFiles are the files of a construction's set.
func setFiles(n *graph.Node) []string {
	set, _ := n.Attrs["set"].(map[string]any)
	return strs(set["files"])
}

// Reject is the user turning a proposal down.
func Reject(ctx context.Context, en *engine.Engine, csID string) error {
	cs, err := changeSet(en, csID)
	if err != nil {
		return err
	}
	switch cs.Attrs["status"] {
	case policy.StatusProposed, policy.StatusWaiting:
	default:
		return fmt.Errorf("%w: only a proposal can be rejected (it is %v)", ErrState, cs.Attrs["status"])
	}
	_, err = en.Execute(ctx, events.ActorUser, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{"status": policy.StatusRejected}})})
	return err
}

// Withdraw takes back an approved construction that has not started (it
// waits for the one being built): when its turn comes it does not run.
func Withdraw(ctx context.Context, en *engine.Engine, csID string) error {
	cs, err := changeSet(en, csID)
	if err != nil {
		return err
	}
	if cs.Attrs["status"] != policy.StatusApproved {
		return fmt.Errorf("%w: only a construction waiting its turn can be withdrawn (it is %v)", ErrState, cs.Attrs["status"])
	}
	_, err = en.Execute(ctx, events.ActorUser, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{
		"status": policy.StatusRejected, "notice": "排隊中取消了，沒有開始施工。",
	}})})
	return err
}

// Answer is the user answering a question.
func Answer(ctx context.Context, en *engine.Engine, questionID, answer string) error {
	d, ok := en.Projection().Detail(questionID)
	if !ok || d.Node.Type != "Question" {
		return fmt.Errorf("unknown question %s", questionID)
	}
	var cmds []engine.Command
	cmds = append(cmds, command(engine.UpdateNode, d.Node.Revision, map[string]any{"id": questionID, "attrs": map[string]any{"answer": answer, "status": "answered"}}))
	// Answering a promotion question decides the memory right away.
	if d.Node.Attrs["kind"] == "promote" && answer == "成為長期記憶" {
		for _, e := range d.Outgoing {
			if e.Type == "asks_about" {
				if m, ok := en.Projection().Detail(e.To); ok && m.Node.Provisional {
					cmds = append(cmds, command(engine.ConfirmNode, m.Node.Revision, map[string]any{"id": e.To}))
				}
			}
		}
	}
	_, err := en.Execute(ctx, events.ActorUser, cmds)
	return err
}

// Answers collects a ChangeSet's answered questions for a re-plan.
func Answers(en *engine.Engine, csID string) (answers []map[string]string, open int) {
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, e := range g.Edges() {
			if e.Type != "asks_about" || e.To != csID {
				continue
			}
			q, ok := g.Node(e.From)
			if !ok {
				continue
			}
			if a, _ := q.Attrs["answer"].(string); a != "" {
				answers = append(answers, map[string]string{"question": fmt.Sprint(q.Attrs["text"]), "answer": a})
			} else {
				open++
			}
		}
	})
	return answers, open
}

// Supersede marks an old proposal replaced by a re-plan.
func Supersede(ctx context.Context, en *engine.Engine, csID string) error {
	cs, err := changeSet(en, csID)
	if err != nil {
		return err
	}
	_, err = en.Execute(ctx, events.ActorUser, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{"status": policy.StatusSuperseded}})})
	return err
}

// Confirm is the user accepting a construction result: the blocks get their
// new status and the memories used get positive feedback (spec 6).
func Confirm(ctx context.Context, en *engine.Engine, csID string) error {
	cs, err := changeSet(en, csID)
	if err != nil {
		return err
	}
	if cs.Attrs["status"] != policy.StatusBuilt {
		return fmt.Errorf("%w: only a finished construction can be confirmed (it is %v)", ErrState, cs.Attrs["status"])
	}
	cmds := []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{"status": policy.StatusConfirmed}})}
	if _, err := en.Execute(ctx, events.ActorUser, cmds); err != nil {
		return err
	}
	var feedback []engine.Command
	levels := PromotionLevels(ctx, en)
	en.Projection().Read(func(g *graph.Graph, _ int64) { feedback = memory.Feedback(g, strs(cs.Attrs["memoryUsed"]), levels) })
	if len(feedback) > 0 {
		if _, err := en.Execute(ctx, events.ActorTealPrint, feedback); err != nil {
			return fmt.Errorf("confirmed, but recording memory feedback failed: %w", err)
		}
	}
	return nil
}

// Undo puts every file the construction changed back to how it was before
// (ChangeSet-level rollback; spec 7, v1 construction).
func Undo(ctx context.Context, p Project, csID string) error {
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return err
	}
	switch cs.Attrs["status"] {
	case policy.StatusBuilt, policy.StatusFailed:
	default:
		return fmt.Errorf("%w: only a finished construction can be undone (it is %v)", ErrState, cs.Attrs["status"])
	}
	result, _ := cs.Attrs["result"].(map[string]any)
	hash, _ := cs.Attrs["snapshot"].(string)
	if hash == "" {
		return fmt.Errorf("%w: no snapshot was taken, nothing to undo", ErrState)
	}
	raw, err := p.Objects.GetObject(ctx, hash)
	if err != nil {
		return err
	}
	var snap Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	changed := strs(result["changedFiles"])
	if len(changed) == 0 {
		// The construction may have failed before its changes were listed.
		if changed, err = Changed(ctx, p, snap); err != nil {
			return err
		}
	}
	pre, err := Snap(ctx, p, tig.ReasonUpdate, events.ActorUser)
	if err != nil {
		return err
	}
	if err := Restore(ctx, p, snap, changed); err != nil {
		return err
	}
	_, err = p.Engine.Execute(ctx, events.ActorUser, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{"status": policy.StatusUndone, "undoneFiles": changed}})})
	if err != nil {
		return err
	}
	if err := undoCommits(ctx, p, csID, pre, events.ActorUser); err != nil {
		log.Printf("tig: undo %s: %v", csID, err)
	}
	return AdvanceBaseline(ctx, p, changed, "撤回施工")
}

// derivedNew is a new block's status: it exists when it names code that exists.
func derivedNew(nb map[string]any) string {
	if len(strs(nb["files"])) > 0 {
		return graph.StatusConstructed
	}
	return graph.StatusPlanned
}
