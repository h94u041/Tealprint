package build

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/h94u041/tig"

	"tealprint/internal/docs"
	"tealprint/internal/graph"
	"tealprint/internal/policy"
)

// tig only records (spec 33): what a sentence means and whether it stands is
// decided here, by you.

// How something came about. tig keeps these as free text and gives them no
// meaning: they are TealPrint's own ways of working.
const (
	ViaSmooth   = "smooth"   // 暢通模式
	ViaAnalysis = "analysis" // 逆向標記's AI part
	ViaBuilder  = "builder"  // what a builder reported
	ViaPlanner  = "planner"  // a proposal you approved
	ViaPolicy   = "policy"   // the level you set for a confirmation point said not to ask
)

// SyncLines brings the ledger up to the documents, and records the documents
// whose marks it rewrote.
func SyncLines(ctx context.Context, p Project, actor, reason string) (tig.SyncResult, error) {
	if !p.Joined() {
		return tig.SyncResult{}, nil
	}
	res, err := p.Tig().Sync(ctx, actor)
	if err != nil {
		return res, err
	}
	if err := recordMarked(ctx, p, res.Docs, actor, reason); err != nil {
		return res, err
	}
	if err := docs.AdoptInferred(ctx, p.Engine, p.Objects, p.Root, actor); err != nil {
		return res, err
	}
	if len(res.Docs) > 0 || len(res.Touched) > 0 {
		ForgetPicture(p)
	}
	return res, nil
}

// IntentDecision is a decision on an intent.
type IntentDecision struct {
	Intent string `json:"intent"`
	Action string `json:"action"` // confirm, reject or retire
	Under  string `json:"under,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// RelationDecision is your decision on what two intents have to do with each
// other: it stands (confirmed) or it does not hold (rejected).
type RelationDecision struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Kind   string `json:"kind"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// DecideRelation records your decision on a relation.
func DecideRelation(ctx context.Context, p Project, d RelationDecision, actor string) (tig.RelationEvent, error) {
	if !p.Joined() {
		return tig.RelationEvent{}, fmt.Errorf("%w：專案還沒有加入 tig", ErrState)
	}
	if d.State != tig.LinkConfirmed && d.State != tig.LinkRejected {
		return tig.RelationEvent{}, fmt.Errorf("%w：關係只能確認或否決，沒有 %q", ErrState, d.State)
	}
	e, err := p.Tig().Relate(ctx, tig.RelateInput{From: d.From, To: d.To, Kind: d.Kind, State: d.State, By: tig.ByHuman, Via: tig.ViaDirect, Actor: actor, Reason: d.Reason})
	if err != nil {
		return tig.RelationEvent{}, fmt.Errorf("%w：%v", ErrState, err)
	}
	ForgetPicture(p)
	return e, nil
}

// DecideIntent confirms, rejects or retires an intent. Confirming moves a guess
// into the main document; rejecting takes it out of the inferred one.
func DecideIntent(ctx context.Context, p Project, d IntentDecision, actor string) (*tig.Intent, error) {
	if !p.Joined() {
		return nil, fmt.Errorf("%w：專案還沒有加入 tig", ErrState)
	}
	if _, err := SyncLines(ctx, p, actor, "同步文檔的行標記"); err != nil {
		return nil, err
	}
	paths := []string{docs.MainDoc(p.Root), docs.InferredDocOf(p.Root)}
	before := make([][]byte, len(paths))
	for i, path := range paths {
		before[i], _ = os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(path)))
	}
	repo := p.Tig()
	in := tig.DecideInput{Intent: d.Intent, Under: d.Under, By: tig.ByHuman, Via: tig.ViaDirect, Actor: actor, Reason: d.Reason}
	var i *tig.Intent
	var err error
	switch d.Action {
	case "confirm":
		i, err = repo.ConfirmIntent(ctx, in)
	case "reject":
		i, err = repo.RejectIntent(ctx, in)
	case "retire":
		i, err = repo.RetireIntent(ctx, in)
	default:
		return nil, fmt.Errorf("%w：意圖只能確認、否決或淘汰，沒有 %q", ErrState, d.Action)
	}
	if err != nil {
		return nil, fmt.Errorf("%w：%v", ErrState, err)
	}
	var written []string
	for n, path := range paths {
		now, _ := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(path)))
		if !bytes.Equal(before[n], now) {
			written = append(written, path)
		}
	}
	if err := recordMarked(ctx, p, written, actor, "決定一個意圖"); err != nil {
		return i, err
	}
	ForgetPicture(p)
	return i, nil
}

// LinkChoice is a decision on whether some code goes with an intent.
type LinkChoice struct {
	Intent string `json:"intent"`
	Work   string `json:"work"`
	State  string `json:"state"` // confirmed or rejected
	Reason string `json:"reason,omitempty"`
}

// DecideLink records your decision on a correspondence. Saying the code goes with
// a sentence is also saying the sentence is right, so one nobody has agreed with
// becomes confirmed, and moves out of the inferred document. A guess whose only
// code you turned down has nothing left to it, and goes.
func DecideLink(ctx context.Context, p Project, d LinkChoice, actor string) error {
	if !p.Joined() {
		return fmt.Errorf("%w：專案還沒有加入 tig", ErrState)
	}
	if d.State != tig.LinkConfirmed && d.State != tig.LinkRejected {
		return fmt.Errorf("%w：對應只能確認或否決，沒有 %q", ErrState, d.State)
	}
	if _, err := SyncLines(ctx, p, actor, "同步文檔的行標記"); err != nil {
		return err
	}
	repo := p.Tig()
	if d.State == tig.LinkConfirmed {
		v, err := repo.Show(ctx, d.Intent)
		if err != nil {
			return fmt.Errorf("%w：%v", ErrState, err)
		}
		if v.Intent != nil && (v.Intent.State != tig.IntentConfirmed || v.Intent.Sync == tig.SyncReview) {
			if _, err := DecideIntent(ctx, p, IntentDecision{Intent: d.Intent, Action: "confirm", Reason: d.Reason}, actor); err != nil {
				return err
			}
		}
	}
	if _, err := repo.DecideLink(ctx, tig.LinkDecision{Intent: d.Intent, Work: d.Work, State: d.State, By: tig.ByHuman, Via: tig.ViaDirect, Actor: actor, Reason: d.Reason}); err != nil {
		return fmt.Errorf("%w：%v", ErrState, err)
	}
	if d.State == tig.LinkRejected {
		v, err := repo.Show(ctx, d.Intent)
		if err != nil {
			return fmt.Errorf("%w：%v", ErrState, err)
		}
		if i := v.Intent; i != nil && i.State == tig.IntentProposed && len(i.Works) == 0 && len(i.Places) > 0 && i.Places[0].Path == docs.InferredDocOf(p.Root) {
			if _, err := DecideIntent(ctx, p, IntentDecision{Intent: d.Intent, Action: "reject", Reason: d.Reason}, actor); err != nil {
				return err
			}
		}
	}
	ForgetPicture(p)
	return nil
}

// WorkDecision is a decision on a commit. Rejecting only records it: undoing
// the code is a rollback.
type WorkDecision struct {
	Work   string `json:"work"`
	State  string `json:"state"` // accepted or rejected
	Reason string `json:"reason,omitempty"`
}

// DecideWork accepts or rejects a commit.
func DecideWork(ctx context.Context, p Project, d WorkDecision, actor string) (tig.Acceptance, error) {
	if !p.Joined() {
		return tig.Acceptance{}, fmt.Errorf("%w：專案還沒有加入 tig", ErrState)
	}
	a, err := p.Tig().Accept(ctx, tig.AcceptInput{Work: d.Work, State: d.State, By: tig.ByHuman, Via: tig.ViaDirect, Actor: actor, Reason: d.Reason})
	if err != nil {
		return a, fmt.Errorf("%w：%v", ErrState, err)
	}
	ForgetPicture(p)
	if d.State == tig.WorkAccepted {
		if err := confirmIfAllAccepted(ctx, p, a.Work); err != nil {
			log.Printf("tig: 接受 %s 之後確認施工：%v", d.Work, err)
		}
	}
	return a, nil
}

// confirmIfAllAccepted is for a result already in the project: you accepted its
// commits one by one in the documents, and that is accepting the result. A candidate
// has no commits yet, so accepting one goes through the card.
func confirmIfAllAccepted(ctx context.Context, p Project, work string) error {
	repo := p.Tig()
	commits, err := repo.Commits(ctx)
	if err != nil {
		return err
	}
	l, err := repo.Ledger(ctx)
	if err != nil {
		return err
	}
	var owner string
	done := false
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type != "ChangeSet" || n.Attrs["status"] != policy.StatusBuilt || n.Attrs["merged"] != true {
				continue
			}
			result, _ := n.Attrs["result"].(map[string]any)
			refs := list(result["commits"])
			all, ours := len(refs) > 0, false
			for _, ref := range refs {
				w, err := commits.Resolve(str(ref["id"]))
				if err != nil {
					all = false
					continue
				}
				ours = ours || w.ID == work
				all = all && l.AcceptanceOf(w) == tig.WorkAccepted
			}
			if ours {
				owner, done = n.ID, all
				return
			}
		}
	})
	if !done {
		return nil
	}
	return Confirm(ctx, p, owner)
}
