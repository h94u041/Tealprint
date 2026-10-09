package build

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/policy"
)

// A project's confirmation levels (spec 5.2): the user sets them, and
// positive feedback moves them (E10). Every change is a PolicyChanged event
// with who made it and why, so the settings screen shows what was learned and
// can put a point back. The level in force is the latest change, else the
// default.

// PolicyChange is one change of a confirmation point's level.
type PolicyChange struct {
	Seq    int64     `json:"seq"`
	Point  string    `json:"point"`
	Level  string    `json:"level"`
	By     string    `json:"by"` // "user" or "memory"
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// Who changed a level.
const (
	ByUser   = "user"
	ByMemory = "memory"
)

// order of levels, strictest last.
var order = []policy.Level{policy.Never, policy.Notify, policy.IfMajor, policy.Always}

func rank(l policy.Level) int {
	for i, x := range order {
		if x == l {
			return i
		}
	}
	return len(order) - 1
}

// FeedbackToRelax is how many asked-and-approved in a row relax a point one step.
const FeedbackToRelax = 3

// PolicyState is a project's confirmation points as they stand.
type PolicyState struct {
	Points  []policy.Point `json:"points"`
	Changes []PolicyChange `json:"changes"` // newest first
}

// readPolicy reads every level change and the feedback since the last change per point.
func readPolicy(ctx context.Context, log events.Log) (changes []PolicyChange, streak map[string]int, err error) {
	streak = map[string]int{}
	err = log.Read(ctx, 0, func(e events.Event) error {
		var f map[string]any
		if e.Type != "PolicyChanged" && e.Type != "PolicyFeedback" {
			return nil
		}
		if json.Unmarshal(e.Payload, &f) != nil {
			return nil
		}
		point := str(f["point"])
		if e.Type == "PolicyChanged" {
			changes = append(changes, PolicyChange{Seq: e.Seq, Point: point, Level: str(f["level"]), By: str(f["by"]), Reason: str(f["reason"]), At: e.At})
			streak[point] = 0
			return nil
		}
		if f["approved"] == true {
			streak[point]++
		} else {
			streak[point] = 0
		}
		return nil
	})
	return changes, streak, err
}

// Policy is the project's confirmation points with the levels in force.
func Policy(ctx context.Context, log events.Log, net policy.SafetyNet) (PolicyState, error) {
	changes, _, err := readPolicy(ctx, log)
	if err != nil {
		return PolicyState{}, err
	}
	points := policy.Points(net)
	latest := map[string]string{}
	for _, c := range changes {
		latest[c.Point] = c.Level
	}
	for i := range points {
		if l, ok := latest[points[i].Key]; ok && points[i].Effect != policy.AlwaysLocked && points[i].Tightened == "" {
			points[i].Effect = policy.Level(l)
		}
	}
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].Seq > changes[j].Seq })
	if changes == nil {
		changes = []PolicyChange{}
	}
	return PolicyState{Points: points, Changes: changes}, nil
}

// Level is the level in force for one point.
func Level(ctx context.Context, log events.Log, net policy.SafetyNet, point string) policy.Level {
	st, err := Policy(ctx, log, net)
	if err != nil {
		return policy.Always
	}
	for _, p := range st.Points {
		if p.Key == point {
			return p.Effect
		}
	}
	return policy.Always
}

// SetPolicy changes a point's level. Locked points cannot change; "never"
// (no question and no notice) only by the user.
func SetPolicy(ctx context.Context, en *engine.Engine, net policy.SafetyNet, point string, level policy.Level, by, reason string) error {
	var known *policy.Point
	for _, p := range policy.Points(net) {
		if p.Key == point {
			p := p
			known = &p
		}
	}
	if known == nil {
		return fmt.Errorf("%w：沒有 %s 這個確認點", ErrResolution, point)
	}
	if known.Default == policy.AlwaysLocked {
		return fmt.Errorf("%w：「%s」一定每次確認，不能調整", ErrResolution, known.Name)
	}
	if !known.Adjustable {
		return fmt.Errorf("%w：「%s」不在這裡調整（%s）", ErrResolution, known.Name, known.Governed)
	}
	if rank(level) == len(order)-1 && level != policy.Always {
		return fmt.Errorf("%w：不認得的等級 %s", ErrResolution, level)
	}
	if level == policy.Never && by != ByUser {
		return fmt.Errorf("%w：「不過問」只能由你設定", ErrResolution)
	}
	actor := events.ActorUser
	if by == ByMemory {
		actor = events.ActorTealPrint
	}
	raw, _ := json.Marshal(map[string]any{"point": point, "level": level, "by": by, "reason": reason})
	_, err := en.Record(ctx, []events.Draft{{ID: ids.New(), Type: "PolicyChanged", Stream: events.StreamAction, Actor: actor, Payload: raw}})
	return err
}

// PolicyFeedback records the user's answer at an asked confirmation point and
// moves the level: approvals in a row relax it one step (never past
// "notify": not asking must still tell), a refusal or an undo tightens it one
// step. It returns the change made, if any.
func PolicyFeedback(ctx context.Context, en *engine.Engine, net policy.SafetyNet, point string, approved bool) (*PolicyChange, error) {
	raw, _ := json.Marshal(map[string]any{"point": point, "approved": approved})
	if _, err := en.Record(ctx, []events.Draft{{ID: ids.New(), Type: "PolicyFeedback", Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw}}); err != nil {
		return nil, err
	}
	_, streak, err := readPolicy(ctx, en.Log())
	if err != nil {
		return nil, err
	}
	now := Level(ctx, en.Log(), net, point)
	if now == policy.AlwaysLocked {
		return nil, nil
	}
	var next policy.Level
	var reason string
	switch {
	case approved && streak[point] >= FeedbackToRelax && rank(now) > rank(policy.Notify):
		next = order[rank(now)-1]
		reason = fmt.Sprintf("你連續 %d 次直接同意", streak[point])
	case !approved && rank(now) < rank(policy.Always):
		next = order[rank(now)+1]
		reason = "你拒絕或撤回了"
	default:
		return nil, nil
	}
	if err := SetPolicy(ctx, en, net, point, next, ByMemory, reason); err != nil {
		return nil, err
	}
	return &PolicyChange{Point: point, Level: string(next), By: ByMemory, Reason: reason}, nil
}

// LevelText is a level in words.
func LevelText(l policy.Level) string {
	switch l {
	case policy.Never:
		return "不過問"
	case policy.Notify:
		return "事後提示"
	case policy.IfMajor:
		return "重大才問"
	}
	return "每次問"
}

// FocusSize is how many recent constructions and pointings make up the Focus (spec 5.4).
const FocusSize = 5

// Focus are the blocks the user is paying attention to now (spec 5.4, E13):
// the ones the last constructions built and the ones the user pointed at
// (requests locked to them, 施工 on them). It is temporary: only the most
// recent few count.
func Focus(g *graph.Graph) map[string]bool { return FocusExcept(g, "") }

// FocusExcept is the Focus as it was before one ChangeSet (to judge that ChangeSet itself).
func FocusExcept(g *graph.Graph, except string) map[string]bool {
	// The ChangeSet and the request it answers do not count for themselves.
	exceptReq := ""
	if n, ok := g.Node(except); ok {
		exceptReq = str(n.Attrs["request"])
	}
	type entry struct {
		id     string
		blocks []string
	}
	var entries []entry
	for _, n := range g.Nodes() {
		switch n.Type {
		case "Request":
			if n.ID == exceptReq {
				continue
			}
			if scope := strs(n.Attrs["scope"]); len(scope) > 0 {
				entries = append(entries, entry{n.ID, scope})
			}
		case "ChangeSet":
			if n.ID == except {
				continue
			}
			st := str(n.Attrs["status"])
			if st != policy.StatusBuilt && st != policy.StatusConfirmed {
				continue
			}
			var blocks []string
			for _, it := range list(n.Attrs["items"]) {
				blocks = append(blocks, str(it["block"]))
			}
			blocks = append(blocks, strs(n.Attrs["createdBlocks"])...)
			entries = append(entries, entry{n.ID, blocks})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].id > entries[j].id }) // UUIDv7: newest first
	out := map[string]bool{}
	for i, e := range entries {
		if i >= FocusSize {
			break
		}
		for _, b := range e.blocks {
			if n, ok := g.Node(b); ok && n.Type == "Block" {
				out[b] = true
			}
		}
	}
	return out
}

// TouchesFocus reports whether a proposal changes a block in Focus (before that proposal).
func TouchesFocus(g *graph.Graph, csID string, items []map[string]any) bool {
	focus := FocusExcept(g, csID)
	parents := g.Parents()
	for _, it := range items {
		for cur, i := str(it["block"]), 0; cur != "" && i < 32; cur, i = parents[cur], i+1 {
			if focus[cur] {
				return true
			}
		}
	}
	return false
}
