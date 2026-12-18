package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/h94u041/tig"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/memory"
	"tealprint/internal/plan"
	"tealprint/internal/policy"
)

// 候選池: what a construction leaves does not touch the project. It stays a tree
// until someone accepts it; only then its files come in and its commits and marks
// are written, so the ledger says what is in the project and nothing that was
// turned down. A construction stands on the project, on another candidate, or is an
// alternative to another (plan.Base, proposed at planning, yours to change when you
// approve).

var (
	// ErrMergeConflict means the project changed the same files since the
	// construction started. It carries the files.
	ErrMergeConflict = errors.New("合併衝突")
	// ErrParentFirst: it stands on a candidate nobody has accepted.
	ErrParentFirst = errors.New("要先接受它接著的施工")
	// ErrBaseGone: what it stands on was taken back.
	ErrBaseGone = errors.New("它接著的施工被撤回了")
	// ErrChosenOther: another alternative was chosen.
	ErrChosenOther = errors.New("已經選了另一個替代方案")
)

// Accepter is who says a construction goes in.
type Accepter struct{ By, Via, Actor string }

// AcceptedByYou is you, directly.
var AcceptedByYou = Accepter{By: tig.ByHuman, Via: tig.ViaDirect, Actor: events.ActorUser}

// AcceptedByPolicy is the level you set for the confirmation point: no one looked.
var AcceptedByPolicy = Accepter{By: tig.ByTool, Via: ViaPolicy, Actor: events.ActorTealPrint}

// AcceptedBySmooth is 暢通 answering in your place.
var AcceptedBySmooth = Accepter{By: tig.ByAI, Via: ViaSmooth, Actor: events.ActorTealPrint}

var projectLocks sync.Map

// projectLock is held while the project's own files and snapshots change.
func projectLock(id string) *sync.Mutex {
	l, _ := projectLocks.LoadOrStore(id, &sync.Mutex{})
	return l.(*sync.Mutex)
}

// IsCandidate says whether a finished construction is still out of the project.
func IsCandidate(cs *graph.Node) bool {
	return cs.Attrs["candidate"] == true && cs.Attrs["merged"] != true
}

// ownFiles leaves out what a workspace links instead of holding.
func ownFiles(paths []string) []string {
	out := []string{}
	for _, f := range paths {
		dep := false
		for _, part := range strings.Split(f, "/") {
			dep = dep || slices.Contains(depDirs, part)
		}
		if !dep {
			out = append(out, f)
		}
	}
	return out
}

// groundOf is what a construction starts from: the candidate it stands on as that
// one left it, the same ground as its alternative, or the project as it is now.
func groundOf(ctx context.Context, p Project, csID string) (Snapshot, error) {
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return Snapshot{}, err
	}
	base := plan.BaseOf(cs)
	for range 8 { // an alternative may stand where another stands
		other, ok := p.Engine.Projection().Detail(base.On)
		if !ok {
			break
		}
		switch base.Kind {
		case plan.BaseCandidate:
			if IsCandidate(&other.Node) {
				if tree := str(other.Node.Attrs["tigAfter"]); tree != "" {
					return Snapshot{Tree: tree}, nil
				}
				if snap, err := snapshotOf(ctx, p, &other.Node); err == nil {
					return snap, nil
				}
			}
		case plan.BaseAlternative:
			if plan.InPool(&other.Node) {
				if snap, err := snapshotOf(ctx, p, &other.Node); err == nil {
					return snap, nil
				}
				base = plan.BaseOf(&other.Node) // not started: where it will start
				continue
			}
		}
		break
	}
	return Snap(ctx, p, tig.ReasonBefore, "")
}

// snapshotOf is the snapshot a construction started from.
func snapshotOf(ctx context.Context, p Project, cs *graph.Node) (Snapshot, error) {
	var snap Snapshot
	hash := str(cs.Attrs["snapshot"])
	if hash == "" {
		return snap, errors.New("no snapshot")
	}
	raw, err := p.Objects.GetObject(ctx, hash)
	if err != nil {
		return snap, err
	}
	return snap, json.Unmarshal(raw, &snap)
}

// baseGone says whether what a construction stands on was taken back.
func baseGone(p Project, cs *graph.Node) (string, bool) {
	base := plan.BaseOf(cs)
	if base.Kind != plan.BaseCandidate {
		return "", false
	}
	other, ok := p.Engine.Projection().Detail(base.On)
	if !ok {
		return base.Goal, true
	}
	switch other.Node.Attrs["status"] {
	case policy.StatusUndone, policy.StatusRejected, policy.StatusSuperseded:
		return str(other.Node.Attrs["goal"]), true
	}
	return "", false
}

// clashes are the files a candidate changed that the project also changed since it
// started, to something else.
func clashes(ctx context.Context, p Project, snap Snapshot, after string, changed []string) ([]string, error) {
	theirs, err := p.Tig().Changed(ctx, snap.Tree)
	if err != nil {
		return nil, err
	}
	other := map[string]bool{}
	for _, c := range theirs {
		other[c.Path] = true
	}
	var out []string
	for _, rel := range changed {
		if !other[rel] {
			continue
		}
		mine, exists := p.Tig().Content(ctx, after, rel)
		now, rerr := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(rel)))
		if (exists && rerr == nil && bytes.Equal(mine, now)) || (!exists && errors.Is(rerr, os.ErrNotExist)) {
			continue // the same change
		}
		out = append(out, rel)
	}
	return out, nil
}

// MergeConflictFiles says which files are in the way, from an ErrMergeConflict.
func MergeConflictFiles(err error) []string {
	var c conflict
	if errors.As(err, &c) {
		return c.files
	}
	return nil
}

type conflict struct{ files []string }

func (c conflict) Error() string {
	return ErrMergeConflict.Error() + "：施工期間專案裡的 " + strings.Join(c.files, "、") + " 也被改了"
}
func (conflict) Is(target error) bool { return target == ErrMergeConflict }

// Merge brings a candidate into the project and writes its commits and marks: what
// the project has changed meanwhile stays, and a file both changed is not touched
// unless overwrite says so. It does not decide the construction is right: that is
// Confirm. A construction already in does nothing.
func Merge(ctx context.Context, p Project, csID string, overwrite bool) error {
	l := projectLock(p.ID)
	l.Lock()
	defer l.Unlock()
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return err
	}
	if !IsCandidate(cs) {
		return nil
	}
	result, _ := cs.Attrs["result"].(map[string]any)
	changed := strs(result["changedFiles"])
	after := str(cs.Attrs["tigAfter"])
	if after == "" {
		changed = nil
	}
	snap, err := snapshotOf(ctx, p, cs)
	if err != nil {
		return fmt.Errorf("這次施工的快照讀不到：%w", err)
	}
	if len(changed) > 0 && !overwrite {
		clash, err := clashes(ctx, p, snap, after, changed)
		if err != nil {
			return err
		}
		if len(clash) > 0 {
			return conflict{clash}
		}
	}
	pre, err := Snap(ctx, p, tig.ReasonBefore, "")
	if err != nil {
		return err
	}
	post := pre
	if len(changed) > 0 {
		if err := p.Tig().Restore(ctx, after, changed); err != nil {
			return err
		}
		if post, err = Snap(ctx, p, tig.ReasonAfter, events.ActorAgent); err != nil {
			return err
		}
	}
	if err := AdvanceBaseline(ctx, p, changed, "施工接受"); err != nil {
		log.Printf("baseline after %s: %v", csID, err)
	}
	raw, err := json.Marshal(pre)
	if err != nil {
		return err
	}
	preHash, err := p.Objects.PutObject(ctx, raw)
	if err != nil {
		return err
	}
	if result == nil {
		result = map[string]any{}
	}
	result["snapshot"] = preHash

	var report Binding
	if rawBinding, err := json.Marshal(cs.Attrs["binding"]); err == nil {
		json.Unmarshal(rawBinding, &report)
	}
	if p.Joined() && (len(changed) > 0 || len(report.Marks) > 0) {
		actor := str(cs.Attrs["builderActor"])
		if actor == "" {
			actor = events.ActorAgent
		}
		refs, marked, terr := writeCommits(ctx, p, csID, actor, pre, post, changed, report)
		result["commits"], result["docsMarked"] = refs, marked
		if terr != nil {
			log.Printf("tig after %s: %v", csID, terr)
			result["tigError"] = terr.Error()
		}
	}
	ForgetPicture(p)
	// How far the code is from the design: tig's own report (spec 31).
	if a, err := p.Tig().Analyze(ctx, ""); err == nil {
		terms, _ := result["terms"].([]any)
		result["drift"] = DriftSummary{Errors: len(a.Report.Broken), Warnings: len(a.Report.Stale) + len(terms)}
	}
	closeCandidate(p, csID)
	cur, err := changeSet(p.Engine, csID)
	if err != nil {
		return err
	}
	_, err = p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, cur.Revision, map[string]any{"id": csID, "attrs": map[string]any{
		"merged": true, "snapshot": preHash, "tigAfter": post.Tree, "result": result,
	}})})
	if err == nil {
		WriteFootprint(ctx, p, csID)
	}
	return err
}

// Confirm is you accepting a construction: it goes into the project if it has not,
// its commits stand, and the memories used get positive feedback (spec 6).
func Confirm(ctx context.Context, p Project, csID string) error {
	return ConfirmAs(ctx, p, csID, AcceptedByYou)
}

// ConfirmAs is accepting it by someone in particular.
func ConfirmAs(ctx context.Context, p Project, csID string, who Accepter) error {
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return err
	}
	switch status := cs.Attrs["status"]; {
	case status == policy.StatusBuilt:
	case status == policy.StatusFailed && IsCandidate(cs) && str(cs.Attrs["tigAfter"]) != "": // what it got done, knowingly
	default:
		return fmt.Errorf("%w: only a finished construction can be confirmed (it is %v)", ErrState, status)
	}
	if IsCandidate(cs) {
		if err := readyToGoIn(p, cs); err != nil {
			return err
		}
	}
	if err := Merge(ctx, p, csID, false); err != nil {
		return err
	}
	cs, err = changeSet(p.Engine, csID)
	if err != nil {
		return err
	}
	if err := acceptCommits(ctx, p, cs, who); err != nil {
		log.Printf("tig: accept %s: %v", csID, err)
	}
	cmds := []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{"status": policy.StatusConfirmed}})}
	if _, err := p.Engine.Execute(ctx, events.ActorUser, cmds); err != nil {
		return err
	}
	var feedback []engine.Command
	levels := PromotionLevels(ctx, p.Engine)
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) { feedback = memory.Feedback(g, strs(cs.Attrs["memoryUsed"]), levels) })
	if len(feedback) > 0 {
		if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, feedback); err != nil {
			return fmt.Errorf("confirmed, but recording memory feedback failed: %w", err)
		}
	}
	dropAlternatives(ctx, p, csID)
	WriteFootprint(ctx, p, csID)
	return nil
}

// readyToGoIn checks what a candidate stands on.
func readyToGoIn(p Project, cs *graph.Node) error {
	if goal, gone := baseGone(p, cs); gone {
		return fmt.Errorf("%w：「%s」", ErrBaseGone, goal)
	}
	base := plan.BaseOf(cs)
	if base.Kind == plan.BaseCandidate {
		if other, ok := p.Engine.Projection().Detail(base.On); ok && (IsCandidate(&other.Node) || plan.InPool(&other.Node)) {
			return fmt.Errorf("%w：「%s」", ErrParentFirst, str(other.Node.Attrs["goal"]))
		}
	}
	for _, other := range alternativesOf(p, cs) {
		if other.Attrs["status"] == policy.StatusConfirmed {
			return fmt.Errorf("%w：「%s」", ErrChosenOther, str(other.Attrs["goal"]))
		}
	}
	return nil
}

// alternativesOf are the constructions that are alternatives of this one, directly
// or through the one they all name.
func alternativesOf(p Project, cs *graph.Node) []*graph.Node {
	root := cs.ID
	if b := plan.BaseOf(cs); b.Kind == plan.BaseAlternative {
		root = b.On
	}
	var out []*graph.Node
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type != "ChangeSet" || n.ID == cs.ID {
				continue
			}
			b := plan.BaseOf(n)
			if n.ID == root || (b.Kind == plan.BaseAlternative && b.On == root) {
				out = append(out, n)
			}
		}
	})
	return out
}

// dropAlternatives takes away what was not chosen.
func dropAlternatives(ctx context.Context, p Project, csID string) {
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return
	}
	goal := str(cs.Attrs["goal"])
	for _, other := range alternativesOf(p, cs) {
		var err error
		switch status := other.Attrs["status"]; {
		case IsCandidate(other) && (status == policy.StatusBuilt || status == policy.StatusFailed):
			err = discard(ctx, p, other, "選了另一個替代方案「"+goal+"」")
		case status == policy.StatusApproved:
			err = Withdraw(ctx, p.Engine, other.ID)
		case status == policy.StatusProposed, status == policy.StatusWaiting:
			err = Reject(ctx, p.Engine, other.ID)
		}
		if err != nil {
			log.Printf("替代方案 %s: %v", other.ID, err)
		}
	}
}

// acceptCommits makes a construction's commits stand, unless they already do.
func acceptCommits(ctx context.Context, p Project, cs *graph.Node, who Accepter) error {
	if !p.Joined() {
		return nil
	}
	result, _ := cs.Attrs["result"].(map[string]any)
	refs := list(result["commits"])
	if len(refs) == 0 {
		return nil
	}
	repo := p.Tig()
	l, err := repo.Ledger(ctx)
	if err != nil {
		return err
	}
	commits, err := repo.Commits(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, ref := range refs {
		w, err := commits.Resolve(str(ref["id"]))
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if l.AcceptanceOf(w) == tig.WorkAccepted {
			continue
		}
		if _, err := repo.Accept(ctx, tig.AcceptInput{Work: w.ID, State: tig.WorkAccepted, By: who.By, Via: who.Via, Actor: who.Actor, Reason: "接受施工：" + str(cs.Attrs["goal"])}); err != nil {
			problems = append(problems, err)
		}
	}
	ForgetPicture(p)
	return errors.Join(problems...)
}

// discard takes away a candidate: nothing in the project to put back.
func discard(ctx context.Context, p Project, cs *graph.Node, why string) error {
	closeCandidate(p, cs.ID)
	attrs := map[string]any{"status": policy.StatusUndone, "discarded": true}
	if why != "" {
		attrs["notice"] = why
	}
	_, err := p.Engine.Execute(ctx, events.ActorUser, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": cs.ID, "attrs": attrs})})
	if err == nil {
		WriteFootprint(ctx, p, cs.ID)
	}
	return err
}

// Children are the finished candidates that stand on this construction.
func Children(p Project, csID string) []*graph.Node {
	var out []*graph.Node
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if b := plan.BaseOf(n); n.Type == "ChangeSet" && b.Kind == plan.BaseCandidate && b.On == csID && IsCandidate(n) && (n.Attrs["status"] == policy.StatusBuilt || n.Attrs["status"] == policy.StatusFailed) {
				out = append(out, n)
			}
		}
	})
	return out
}

// SetBase is you changing what a proposal stands on.
func SetBase(ctx context.Context, p Project, csID string, base plan.Base) error {
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return err
	}
	if s := cs.Attrs["status"]; s != policy.StatusProposed && s != policy.StatusWaiting {
		return fmt.Errorf("%w: only a proposal can move (it is %v)", ErrState, s)
	}
	switch base.Kind {
	case plan.BaseAccepted:
		base.On, base.Goal = "", ""
	case plan.BaseCandidate, plan.BaseAlternative:
		other, ok := p.Engine.Projection().Detail(base.On)
		if !ok || base.On == csID || !plan.InPool(&other.Node) {
			return fmt.Errorf("%w: 不能接在這個施工上", ErrState)
		}
		base.Goal = str(other.Node.Attrs["goal"])
	default:
		return fmt.Errorf("%w: unknown base %q", ErrState, base.Kind)
	}
	base.Why = "你選的"
	_, err = p.Engine.Execute(ctx, events.ActorUser, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{"base": base}})})
	return err
}

// candidateDir is where a candidate is opened to be tried.
func candidateDir(p Project, csID string) string {
	base := p.Cache
	if base == "" {
		base = filepath.Join(os.TempDir(), "tealprint")
	}
	return filepath.Join(base, "workspaces", csID)
}

// closeCandidate removes a candidate opened to be tried.
func closeCandidate(p Project, csID string) {
	(&workspace{dir: candidateDir(p, csID)}).close()
}

// RootOf is the folder to try a construction in: the project, or, for a candidate,
// a copy of what it left, so you can run it before it goes in.
func RootOf(ctx context.Context, p Project, csID string) (string, error) {
	cs, err := changeSet(p.Engine, csID)
	if err != nil || !IsCandidate(cs) {
		return p.Root, err
	}
	tree := str(cs.Attrs["tigAfter"])
	if tree == "" {
		return p.Root, nil
	}
	dir := candidateDir(p, csID)
	if _, err := os.Stat(dir); err == nil {
		return dir, nil
	}
	if _, _, err := openWorkspace(ctx, p, csID, Snapshot{Tree: tree}); err != nil {
		return "", err
	}
	return dir, nil
}
