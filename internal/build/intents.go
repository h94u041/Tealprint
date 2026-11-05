package build

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/h94u041/tig"

	"tealprint/internal/docs"
)

// tig only records (spec 33): what a sentence means and whether it stands is
// decided here, by you.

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
	return a, nil
}
