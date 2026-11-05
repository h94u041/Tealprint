package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/hands"
	"tealprint/internal/ids"
)

// The agent's hands are TealPrint's to control: before the builder runs a
// command it asks for a Permission. The project's hand rules decide; when they
// say "ask", the user answers a question and the builder waits.

// Permission is the answer to "may the builder run this command?".
type Permission struct {
	OK     bool   `json:"ok"`
	Class  string `json:"class"`
	Reason string `json:"reason"`
}

// Answers to a command question.
const (
	CommandAllowOnce   = "允許這一次"
	CommandAllowAlways = "允許，這個專案以後同樣的指令不再問"
	CommandDeny        = "不允許（施工者要換別的做法）"
	CommandStop        = "停止這次施工"
)

// ErrStopped is a construction the user stopped.
var ErrStopped = errors.New("使用者停止了施工")

// running is how to stop a construction that is running.
type running struct {
	project string
	cancel  context.CancelCauseFunc
}

// Stop ends a construction running in a project (csID "": every one of the
// project's). The builder's model calls and commands are cancelled; the
// result can then be undone as usual.
func (r *Runner) Stop(projectID, csID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	stopped := false
	for id, c := range r.cancels {
		if c.project == projectID && (csID == "" || id == csID) {
			c.cancel(ErrStopped)
			stopped = true
		}
	}
	return stopped
}

func (r *Runner) setCancel(projectID, csID string, cancel context.CancelCauseFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancels == nil {
		r.cancels = map[string]running{}
	}
	if cancel == nil {
		delete(r.cancels, csID)
		return
	}
	r.cancels[csID] = running{project: projectID, cancel: cancel}
}

// permit decides whether the builder may run a command, asking the user when
// the project's rules say so. Every decision is recorded.
func (r *Runner) permit(ctx context.Context, p Project, csID, line string) Permission {
	v := hands.Decide(line, handsNow(p))
	gate := func(decision, by, answer string) {
		raw, _ := json.Marshal(map[string]any{"changeSet": csID, "command": line, "decision": decision, "class": v.Class, "reason": v.Reason, "by": by, "answer": answer})
		p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "HandGate", Stream: events.StreamAction, Actor: events.ActorTealPrint, Payload: raw}})
	}
	switch v.Decision {
	case hands.Allow:
		gate(hands.Allow, "rules", "")
		return Permission{OK: true, Class: v.Class, Reason: v.Reason}
	case hands.Deny:
		gate(hands.Deny, "rules", "")
		return Permission{Class: v.Class, Reason: "TealPrint 不允許這個指令：" + v.Reason}
	}

	gate(hands.Ask, "rules", "")
	qid := ids.New()
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{
		command(engine.CreateNode, 0, map[string]any{"id": qid, "type": "Question", "attrs": map[string]any{
			"kind": "command", "changeSet": csID, "command": line, "class": v.Class, "status": "open",
			"text":    fmt.Sprintf("施工者想執行：%s（%s）。要允許嗎？", line, v.Reason),
			"options": []string{CommandAllowOnce, CommandAllowAlways, CommandDeny, CommandStop},
		}}),
		command(engine.CreateEdge, 0, map[string]any{"type": "asks_about", "from": qid, "to": csID}),
	}); err != nil {
		return Permission{Class: v.Class, Reason: "無法詢問使用者：" + err.Error()}
	}
	by := "user"
	if _, ok := DecideQuestion(ctx, p, PointCommand, qid); ok {
		by = "ai" // 暢通: the AI decided in the user's place
	} else {
		r.progress(ctx, p, csID, "ask", 0.5, "等你決定要不要讓施工者執行：「"+line+"」")
	}
	answer := waitAnswer(ctx, p.Engine, qid)
	gate(hands.Ask, by, answer)
	switch answer {
	case CommandAllowOnce:
		return Permission{OK: true, Class: v.Class, Reason: "你允許了這一次"}
	case CommandAllowAlways:
		if p.Remember != nil {
			p.Remember(line)
		}
		return Permission{OK: true, Class: v.Class, Reason: "你允許了，之後不再問"}
	case CommandStop:
		r.Stop(p.ID, csID)
		return Permission{Class: v.Class, Reason: ErrStopped.Error()}
	case "":
		return Permission{Class: v.Class, Reason: "施工已停止，沒有得到回答"}
	case CommandDeny:
		return Permission{Class: v.Class, Reason: "使用者不允許這個指令，請換別的做法；做不到就用 raise_decision_required 說明"}
	}
	return Permission{Class: v.Class, Reason: "使用者不允許這個指令，並說：" + answer}
}

// handsNow are the project's rules with the permission mode as it is now:
// the user can change it while the builder works (item 2).
func handsNow(p Project) hands.Settings {
	s := p.Hands
	if p.Mode != nil {
		s.Mode = p.Mode()
	}
	return s
}

// ReadOnly is why the builder may not change files now ("" it may).
func ReadOnly(p Project) string {
	if handsNow(p).Mode == hands.ModePlan {
		return "唯讀規劃模式：現在只能讀，不能改檔案；請先說明打算怎麼改，等使用者換模式"
	}
	return ""
}

// waitAnswer waits until the user answers a question or ctx ends ("").
func waitAnswer(ctx context.Context, en *engine.Engine, questionID string) string {
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		if d, ok := en.Projection().Detail(questionID); ok && d.Node.Attrs["status"] == "answered" {
			a, _ := d.Node.Attrs["answer"].(string)
			return a
		}
		select {
		case <-ctx.Done():
			return ""
		case <-tick.C:
		}
	}
}
