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
	"tealprint/internal/ids"
	"tealprint/internal/llm"
)

// 暢通 (W1): with the project's 暢通 switch on, the AI decides in the
// user's place what would have been asked — the planner's questions, the
// approval of a proposal, the builder's questions, commands that install or
// go online, and the confirmation of a result. Commands the rules refuse are
// still refused. Every decision is recorded (AIDecided) for the user to read.

// Decision points.
const (
	PointPlan    = "plan"    // a planner's question
	PointApprove = "approve" // a proposal starts
	PointAsk     = "ask"     // the builder's question
	PointCommand = "command" // a command the rules would ask about
	PointResult  = "result"  // a result is confirmed
)

// DecisionAsk is what the AI is to decide.
type DecisionAsk struct {
	Point     string   `json:"point"`
	ChangeSet string   `json:"changeSet,omitempty"`
	Question  string   `json:"question,omitempty"` // the Question node, when there is one
	Text      string   `json:"text"`
	Options   []string `json:"options,omitempty"`
	// Context is what the AI knows of the construction: its goal and plan.
	Context string `json:"-"`
}

// Decision is what the AI chose, and why.
type Decision struct {
	Answer string `json:"answer"`
	Reason string `json:"reason"`
}

// Decider decides in the user's place; nil (in Project) means asking the user.
type Decider func(ctx context.Context, a DecisionAsk) (Decision, error)

// DecisionRecord is an AIDecided event read back.
type DecisionRecord struct {
	Seq int64     `json:"seq"`
	At  time.Time `json:"at"`
	DecisionAsk
	Decision
}

const decideSystem = `你是 TealPrint 的施工判斷者。使用者打開了「暢通模式」：原本要問使用者的事，由你代替使用者決定，使用者事後會看你的決定與理由。

規則：
- 以使用者的需求、工作文檔和這次施工的目標為準，選最能完成需求、風險最低的做法。
- 有選項時，answer 必須是其中一個選項的原文。
- 指令許可：只有完成這次施工需要、來源可靠（官方套件庫、專案已用的工具）時才允許一次；不明或有風險就不允許。
- reason：一兩句話說為什麼，讓使用者事後看得懂。
- 用繁體中文。`

// AIDecider decides with a model.
func AIDecider(c llm.Completer) Decider {
	return func(ctx context.Context, a DecisionAsk) (Decision, error) {
		answer := map[string]any{"type": "string"}
		if len(a.Options) > 0 {
			answer["enum"] = a.Options
		}
		var b strings.Builder
		if a.Context != "" {
			fmt.Fprintf(&b, "## 這次施工\n%s\n\n", a.Context)
		}
		fmt.Fprintf(&b, "## 要你決定的事（%s）\n%s\n", PointText(a.Point), a.Text)
		if len(a.Options) > 0 {
			fmt.Fprintf(&b, "\n選項：\n- %s\n", strings.Join(a.Options, "\n- "))
		}
		resp, err := c.Complete(ctx, llm.Request{
			Task: llm.TaskPlan, System: decideSystem, MaxTokens: 2000, Effort: "low",
			Messages: []llm.Message{{Role: "user", Text: b.String()}},
			Schema: map[string]any{"type": "object", "additionalProperties": false, "required": []string{"answer", "reason"},
				"properties": map[string]any{"answer": answer, "reason": map[string]any{"type": "string"}}},
		})
		if err != nil {
			return Decision{}, err
		}
		var d Decision
		if err := json.Unmarshal([]byte(resp.Text), &d); err != nil {
			return Decision{}, fmt.Errorf("AI 的決定讀不懂：%w", err)
		}
		if len(a.Options) > 0 && !slices.Contains(a.Options, d.Answer) {
			return Decision{}, fmt.Errorf("AI 選了不在選項裡的答案：%q", d.Answer)
		}
		return d, nil
	}
}

// PointText names a decision point for the user.
func PointText(point string) string {
	switch point {
	case PointPlan:
		return "規劃的問題"
	case PointApprove:
		return "提案開始施工"
	case PointAsk:
		return "施工中的提問"
	case PointCommand:
		return "指令許可"
	case PointResult:
		return "確認施工結果"
	}
	return point
}

// RecordDecision keeps a decision the AI made in the user's place.
func RecordDecision(ctx context.Context, en *engine.Engine, a DecisionAsk, d Decision) error {
	raw, _ := json.Marshal(struct {
		DecisionAsk
		Decision
	}{a, d})
	_, err := en.Record(ctx, []events.Draft{{ID: ids.New(), Type: "AIDecided", Stream: events.StreamAction, Actor: events.ActorTealPrint, Payload: raw}})
	return err
}

// ReadDecisions reads the AI's decisions, newest first.
func ReadDecisions(ctx context.Context, log events.Log) ([]DecisionRecord, error) {
	var out []DecisionRecord
	err := log.Read(ctx, 0, func(e events.Event) error {
		if e.Type != "AIDecided" {
			return nil
		}
		var r DecisionRecord
		if json.Unmarshal(e.Payload, &r) == nil {
			r.Seq, r.At = e.Seq, e.At
			out = append(out, r)
		}
		return nil
	})
	slices.Reverse(out)
	return out, err
}

// DecideQuestion has the AI answer an open question in the user's place:
// the answer is given as the user's (the switch is the user's permission)
// and the decision recorded. It reports false when the AI could not decide;
// the question then stays for the user.
func DecideQuestion(ctx context.Context, p Project, point, qid string) (Decision, bool) {
	if p.Decide == nil {
		return Decision{}, false
	}
	d, ok := p.Engine.Projection().Detail(qid)
	if !ok || d.Node.Attrs["status"] != "open" {
		return Decision{}, false
	}
	csID := str(d.Node.Attrs["changeSet"])
	a := DecisionAsk{Point: point, ChangeSet: csID, Question: qid, Text: str(d.Node.Attrs["text"]), Options: strs(d.Node.Attrs["options"]), Context: csContext(p, csID)}
	if point == PointCommand {
		a.Options = []string{CommandAllowOnce, CommandDeny} // never for good, never stopping
	}
	dec, err := p.Decide(ctx, a)
	if err != nil {
		RecordDecision(ctx, p.Engine, a, Decision{Reason: "AI 沒辦法決定，留給你回答：" + err.Error()})
		return Decision{}, false
	}
	if err := Answer(ctx, p.Engine, qid, dec.Answer); err != nil {
		return Decision{}, false
	}
	RecordDecision(ctx, p.Engine, a, dec)
	return dec, true
}

// csContext is what a decision knows of its construction.
func csContext(p Project, csID string) string {
	d, ok := p.Engine.Projection().Detail(csID)
	if !ok {
		return ""
	}
	var b strings.Builder
	if g := str(d.Node.Attrs["goal"]); g != "" {
		fmt.Fprintf(&b, "目標：%s\n", g)
	}
	if r := str(d.Node.Attrs["request"]); r != "" {
		if rq, ok := p.Engine.Projection().Detail(r); ok {
			fmt.Fprintf(&b, "使用者的需求：%s\n", str(rq.Node.Attrs["text"]))
		}
	}
	for _, s := range list(d.Node.Attrs["newSentences"]) {
		fmt.Fprintf(&b, "- %s\n", str(s["text"]))
	}
	return b.String()
}
