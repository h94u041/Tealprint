package build

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/plan"
	"tealprint/internal/policy"
)

// 施工鍊 (item 4, spec 32): a construction waits for an earlier approved one
// whose set shares files with its own: the same files are never built by two
// at once. The rest go at once, as many as the project builds. Approval order
// makes the chain acyclic: a construction only ever waits for one approved
// before it.

// Prereq is a construction another one waits for, and why.
type Prereq struct {
	ID   string `json:"id"`
	Goal string `json:"goal"`
	Why  string `json:"why"`
	// Failed: it did not succeed; the waiting one goes on when it is redone or undone.
	Failed bool `json:"failed,omitempty"`
}

// pending are the statuses of a construction that has not finished.
func pending(status string) bool {
	return status == policy.StatusApproved || status == policy.StatusBuilding
}

// before says whether construction a was approved before b.
func before(a, b *graph.Node) bool {
	ta, tb := str(a.Attrs["approvedAt"]), str(b.Attrs["approvedAt"])
	if ta != "" && tb != "" && ta != tb {
		return ta < tb
	}
	return a.ID < b.ID // ids grow with time
}

// Prerequisites are the unfinished (or failed) constructions csID waits for.
func Prerequisites(g *graph.Graph, csID string) []Prereq {
	me, ok := g.Node(csID)
	if !ok {
		return nil
	}
	mine := setFiles(me)
	base := plan.BaseOf(me)
	var out []Prereq
	for _, other := range g.Nodes() {
		if other.Type != "ChangeSet" || other.ID == csID || !before(other, me) {
			continue
		}
		status := str(other.Attrs["status"])
		failed := status == policy.StatusFailed
		if !pending(status) && !failed {
			continue
		}
		// What it stands on decides, when it says: the one it goes on top of, and
		// nothing else. Saying nothing (from before there was a pool) goes by the files.
		if base.Kind != "" {
			if base.Kind == plan.BaseCandidate && base.On == other.ID {
				out = append(out, Prereq{ID: other.ID, Goal: str(other.Attrs["goal"]), Why: "這次接在它上面", Failed: failed})
			}
			continue
		}
		var shared []string
		for _, f := range setFiles(other) {
			if slices.Contains(mine, f) {
				shared = append(shared, f)
			}
		}
		if len(shared) == 0 {
			continue
		}
		why := "同樣改到 " + strings.Join(shared[:min(3, len(shared))], "、")
		if len(shared) > 3 {
			why += fmt.Sprintf(" 等 %d 個檔案", len(shared))
		}
		why += "，不同時施工"
		out = append(out, Prereq{ID: other.ID, Goal: str(other.Attrs["goal"]), Why: why, Failed: failed})
	}
	return out
}

// chainWait is how long a waiting construction looks again by itself.
var chainWait = 2 * time.Second

// waitTurn holds a construction until nothing it needs is unfinished and
// there is a place for it (並行施工). While it waits its ChangeSet says for what
// (waitingFor, or waitingSlot: how many are building at once), for the screen. It
// returns false when the construction is no longer approved (withdrawn) or ctx ends.
func (r *Runner) waitTurn(ctx context.Context, p Project, csID string) bool {
	shown := ""
	defer func() {
		if shown != "" {
			r.setWaiting(context.WithoutCancel(ctx), p, csID, nil, 0)
		}
	}()
	for {
		var pre []Prereq
		status := ""
		p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
			if n, ok := g.Node(csID); ok {
				status = str(n.Attrs["status"])
			}
			pre = Prerequisites(g, csID)
		})
		if status != policy.StatusApproved {
			return false
		}
		full := 0
		if len(pre) == 0 {
			var free bool
			if free, full = r.take(p); free {
				return true
			}
		}
		if key := fmt.Sprint(pre, full); key != shown {
			shown = key
			r.setWaiting(ctx, p, csID, pre, full)
		}
		select {
		case <-ctx.Done():
			return false
		case <-r.wake(p.ID):
		case <-time.After(chainWait):
		}
	}
}

func (r *Runner) setWaiting(ctx context.Context, p Project, csID string, pre []Prereq, full int) {
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return
	}
	var v, slot any = pre, full
	if len(pre) == 0 {
		v = nil
	}
	if full == 0 {
		slot = nil
	}
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{"waitingFor": v, "waitingSlot": slot}})}); err != nil {
		return
	}
	if full > 0 {
		r.progress(ctx, p, csID, "chain", 0, fmt.Sprintf("等空的施工位置：同時施工 %d 個已滿", full))
	}
	if len(pre) > 0 {
		var goals []string
		for _, x := range pre {
			goals = append(goals, "「"+x.Goal+"」")
		}
		raw, _ := json.Marshal(map[string]any{"changeSet": csID, "waitingFor": pre})
		p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "ChainWaiting", Stream: events.StreamAction, Actor: events.ActorTealPrint, Payload: raw}})
		r.progress(ctx, p, csID, "chain", 0, "等前置完成："+strings.Join(goals, "、"))
	}
}

// wake is closed when a construction of the project ends: the waiting ones look again.
func (r *Runner) wake(projectID string) <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.wakes == nil {
		r.wakes = map[string]chan struct{}{}
	}
	if r.wakes[projectID] == nil {
		r.wakes[projectID] = make(chan struct{})
	}
	return r.wakes[projectID]
}

// woken tells the waiting constructions of a project to look again.
func (r *Runner) woken(projectID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ch := r.wakes[projectID]; ch != nil {
		close(ch)
		delete(r.wakes, projectID)
	}
}
