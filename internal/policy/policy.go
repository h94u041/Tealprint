// Package policy is the confirmation mechanism (spec 5): who may decide what,
// what counts as a major change, and how strict each confirmation point is.
package policy

import (
	"fmt"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
)

// FeedbackThreshold is how much positive feedback promotes a memory to
// long-term memory (spec 19: proposal, adjustable by memory later).
const FeedbackThreshold = 3

// MajorBlockCount: a change touching this many blocks is major (spec 5.1).
const MajorBlockCount = 5

// ChangeSet statuses.
const (
	StatusPlanning   = "planning"
	StatusWaiting    = "waiting_answers"
	StatusProposed   = "proposed"
	StatusApproved   = "approved"
	StatusRejected   = "rejected"
	StatusBuilding   = "building"
	StatusBuilt      = "built"
	StatusFailed     = "failed"
	StatusConfirmed  = "confirmed"
	StatusUndone     = "undone"
	StatusDone       = "done" // blueprint-only change applied at approval
	StatusSuperseded = "superseded"
)

// userDecisions are ChangeSet statuses only the user may set.
var userDecisions = map[string]bool{
	StatusApproved: true, StatusRejected: true, StatusConfirmed: true, StatusUndone: true, StatusDone: true, StatusSuperseded: true,
}

// MemoryTypes are the node types that make up engineering memory.
var MemoryTypes = map[string]bool{"Note": true, "Decision": true, "Constraint": true, "FutureDirection": true}

// flowTypes may be removed only by the user.
var flowTypes = map[string]bool{"Request": true, "ChangeSet": true, "Question": true}

// Guard is the engine guard: the rules a policy enforces on every change.
func Guard(actor, command string, n *graph.Node, attrs map[string]any) error {
	user := actor == events.ActorUser
	switch command {
	case engine.ConfirmEdge:
		if user {
			return nil
		}
		return fmt.Errorf("%w: only the user can confirm this", engine.ErrForbidden)

	case engine.ConfirmNode:
		if user {
			return nil
		}
		// TealPrint may promote memory that earned enough positive feedback.
		if actor == events.ActorTealPrint && MemoryTypes[n.Type] && Feedback(n) >= FeedbackThreshold && !Objected(n) {
			return nil
		}
		return fmt.Errorf("%w: only the user can confirm this", engine.ErrForbidden)

	case engine.UpdateNode:
		if user {
			return nil
		}
		if n.Type == "ChangeSet" {
			if s, ok := attrs["status"].(string); ok && userDecisions[s] {
				return fmt.Errorf("%w: only the user can set a ChangeSet to %s", engine.ErrForbidden, s)
			}
		}
		if n.Type == "Question" {
			if _, ok := attrs["answer"]; ok {
				return fmt.Errorf("%w: only the user can answer a question", engine.ErrForbidden)
			}
		}
		if _, ok := attrs["position"]; ok {
			return fmt.Errorf("%w: block positions are the user's manual settings", engine.ErrForbidden)
		}
		if _, ok := attrs["objected"]; ok {
			return fmt.Errorf("%w: only the user can object to a memory", engine.ErrForbidden)
		}
		if _, ok := attrs["removal"]; ok {
			return fmt.Errorf("%w: only the user can remove a block", engine.ErrForbidden)
		}

	case engine.RemoveNode:
		if !user && flowTypes[n.Type] {
			return fmt.Errorf("%w: only the user can remove a %s", engine.ErrForbidden, n.Type)
		}
		// A block goes only through the removal check: changes it shares with
		// other features are found first and asked about (spec 7, marks).
		// TealPrint's own provisional blocks for unowned code, its own
		// uncalibrated blocks from 檢視, and the seed's blueprint sync, are exempt.
		if n.Type == "Block" && actor != events.ActorSeed {
			origin, _ := n.Attrs["origin"].(string)
			own := actor == events.ActorTealPrint && OwnUnfolded(n)
			if origin != "unowned" && origin != "unowned-area" && !own && n.Attrs["removal"] != "checked" {
				return fmt.Errorf("%w: 移除積木要先檢查有沒有被其他功能包含的改動（請用「移除積木」）", engine.ErrForbidden)
			}
		}
	}
	return nil
}

// OwnUnfolded reports whether a block is 檢視's own suggestion (spec 30) that
// the user has not calibrated: a later 檢視 that does not keep it may take it
// away, as rolling back TealPrint's own suggestion would.
func OwnUnfolded(n *graph.Node) bool {
	return n != nil && n.Type == "Block" && n.Attrs["unfolded"] == true && n.Provisional && n.CreatedBy == events.ActorTealPrint
}

// Feedback is a memory's positive feedback count.
func Feedback(n *graph.Node) int {
	v, _ := n.Attrs["feedback"].(float64)
	return int(v)
}

// Objected reports whether the user marked a memory as wrong since its last reset.
func Objected(n *graph.Node) bool {
	v, _ := n.Attrs["objected"].(bool)
	return v
}

// Degree of a change to one block (spec 13.1 colors).
const (
	DegreeSmall   = "small"   // 🔵
	DegreeNotable = "notable" // 🟡
	DegreeMajor   = "major"   // 🔴
)

// Major reports whether a change is major (spec 5.1): any 🔴, a Contract
// change, or MajorBlockCount or more blocks.
func Major(degrees []string, touchesContract bool) bool {
	if touchesContract || len(degrees) >= MajorBlockCount {
		return true
	}
	for _, d := range degrees {
		if d == DegreeMajor {
			return true
		}
	}
	return false
}

// Level is how strict a confirmation point is.
type Level string

const (
	Never        Level = "never"        // 不過問
	Notify       Level = "notify"       // 事後提示
	IfMajor      Level = "if_major"     // 重大才確認
	Always       Level = "always"       // 每次確認
	AlwaysLocked Level = "always_fixed" // 每次確認，記憶不能放寬
)

// Point is one confirmation point with its default (spec 5.2).
type Point struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Default   Level  `json:"default"`
	Effect    Level  `json:"effective"`
	Tightened string `json:"tightened,omitempty"` // why the effective level is stricter
	// Adjustable: the level here is what the flow reads, so you (and the
	// answers you give) can move it. Other points are decided elsewhere;
	// Governed says where.
	Adjustable bool   `json:"adjustable,omitempty"`
	Governed   string `json:"governed,omitempty"`
}

// SafetyNet says which safety features exist; missing ones tighten the policy.
type SafetyNet struct {
	BlockRollback bool // spec 8
}

var defaults = []Point{
	{Key: "changeset", Name: "ChangeSet（施工前）", Default: IfMajor, Adjustable: true},
	{Key: "result", Name: "施工結果", Default: IfMajor, Adjustable: true},
	{Key: "out_of_scope", Name: "越界修改", Default: Notify, Governed: "施工超出界線時先問你；你的回答依情況種類學習"},
	{Key: "external", Name: "外部修改的歸屬", Default: Always, Governed: "施工前每個積木問一題；你的回答依情況種類學習"},
	{Key: "rollback", Name: "回滾（含依賴範圍）", Default: AlwaysLocked},
	{Key: "remove_shared", Name: "移除含共用改動的積木", Default: AlwaysLocked},
	{Key: "focus", Name: "會影響 Focus 的改動", Governed: "比當時的提問程度提高一級（例如重大才問時，碰到 Focus 的提案每次問）"},
	{Key: "ai_note", Name: "AI 筆記晉升", Default: Never, Adjustable: true},
	{Key: "fact", Name: "工程事實晉升", Default: IfMajor, Adjustable: true},
	{Key: "schedule", Name: "排程判斷（平行化）", Default: Notify, Governed: "平行施工本身還不存在（每個專案一次一個施工）"},
	{Key: "commands", Name: "施工者執行指令", Default: IfMajor, Governed: "依專案設定的施工者權限：危險的一律拒絕，安裝、網路、不認得的指令問你"},
	{Key: "retry", Name: "實作錯誤自動重試", Default: Notify, Adjustable: true},
	{Key: "background", Name: "背景工作（常駐時）", Default: Always, Governed: "常駐模式本身還不存在（積木圖上的虛線）"},
	{Key: "migration", Name: "匯入、版本遷移、穩定版升級", Default: Always, Governed: "都是你按了才會進行，本身就是每次問"},
}

// Points returns every confirmation point with its effective level.
func Points(net SafetyNet) []Point {
	out := make([]Point, len(defaults))
	for i, p := range defaults {
		p.Effect = p.Default
		// Relaxing rests on "every change is traceable and can be rolled back";
		// without block rollback, construction asks every time (spec 5.2).
		if !net.BlockRollback && (p.Key == "changeset" || p.Key == "result") {
			p.Effect = Always
			p.Tightened = "單一積木回滾還沒完成，安全網不足，所以每次確認"
		}
		out[i] = p
	}
	return out
}

// Effective returns the level of one point.
func Effective(key string, net SafetyNet) Level {
	for _, p := range Points(net) {
		if p.Key == key {
			return p.Effect
		}
	}
	return Always
}

// MustAsk reports whether a point needs the user's confirmation for a change.
func MustAsk(key string, net SafetyNet, major bool) bool {
	switch Effective(key, net) {
	case Always, AlwaysLocked:
		return true
	case IfMajor:
		return major
	}
	return false
}
