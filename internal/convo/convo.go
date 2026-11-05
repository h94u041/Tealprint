// Package convo keeps TealPrint's conversations with a service that holds
// them (Claude Code through a subscription): one per block, and one for the
// project (C4, C6).
//
// Every model call is about an object — a block, or the project. The keeper
// in front of the gateway finds that object's conversation and continues
// it, and brings what changed since its last turn:
//   - a block's: its new construction marks and its confirmed constructions
//     (goal, done-when, result) not brought yet (C5, C10);
//   - the project's: what the block conversations said since (C11).
//
// Every turn is on the record (AIConversation): what was sent, what was
// brought, the reply, the tools it used and the usage — so the conversation
// is seen in TealPrint, and its session can be resumed in Claude Code (C3).
// Services that keep no conversation (an API) are not affected.
package convo

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"tealprint/internal/blocks"
	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/llm"
)

// EventType is the record of one turn.
const EventType = "AIConversation"

// Limits of what is brought into a turn.
const (
	maxMarks         = 30
	maxConstructions = 10
	maxSummaries     = 30
	summaryLen       = 300
)

// ContextBudget is how large a conversation may grow before its next turn
// starts a new one (item 3): every turn, and every tool step in it, reads the
// whole conversation again. orgtree's one conversation reached 758,000
// tokens. Claude Code compacts its own at about this size.
const ContextBudget = 150_000

// handoffTurns is how many of the last turns a new conversation is told about.
const handoffTurns = 8

// Turn is one turn of an object's conversation.
type Turn struct {
	Seq     int64     `json:"seq"`
	At      time.Time `json:"at"`
	Object  string    `json:"object"` // the block; "" is the project
	Session string    `json:"session"`
	Label   string    `json:"label"`
	Sent    string    `json:"sent,omitempty"`    // TealPrint's new message
	Brought string    `json:"brought,omitempty"` // what changed since the last turn
	Reply   string    `json:"reply,omitempty"`
	// Gist is what a structured reply says, for people (not stored).
	Gist  string    `json:"gist,omitempty"`
	Tools []string  `json:"tools,omitempty"` // tools it called in this step
	Usage llm.Usage `json:"usage"`
	Model string    `json:"model,omitempty"`
	Error string    `json:"error,omitempty"`
	// What was brought, so the next turn brings only what is new.
	Constructions []string `json:"constructions,omitempty"`
	MarkSeq       int64    `json:"markSeq,omitempty"`
	Upto          int64    `json:"upto,omitempty"` // project: block turns up to here
}

// Turns reads the conversations, oldest first; all objects when all is set.
func Turns(ctx context.Context, log events.Log, object string, all bool) ([]Turn, error) {
	var out []Turn
	err := log.Read(ctx, 0, func(e events.Event) error {
		if e.Type != EventType {
			return nil
		}
		var t Turn
		if json.Unmarshal(e.Payload, &t) != nil || (!all && t.Object != object) {
			return nil
		}
		t.Seq, t.At = e.Seq, e.At
		if g := gist(t.Reply); g != t.Reply {
			t.Gist = g
		}
		out = append(out, t)
		return nil
	})
	return out, err
}

// Keeper puts a project's model calls on their objects' conversations.
type Keeper struct {
	Engine  *engine.Engine
	Root    string // the project folder (Claude Code keeps sessions by folder)
	Project string // the project's name, for the conversations' labels
	// Picture is the blocks as they are now (worked out from tig).
	Picture func(ctx context.Context) blocks.Picture
}

// Wrap returns a completer whose calls go on the conversation of the object
// each request names (req.Conversation.Object; none: the project).
func (k Keeper) Wrap(inner llm.Completer) llm.Completer { return &keeping{k: k, inner: inner} }

// For returns a completer for one object, whatever the requests name.
func (k Keeper) For(object string, inner llm.Completer) llm.Completer {
	return &keeping{k: k, inner: inner, fixed: true, object: object}
}

type keeping struct {
	k      Keeper
	inner  llm.Completer
	fixed  bool
	object string
}

func (c *keeping) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	object := c.object
	if !c.fixed && req.Conversation != nil {
		object = req.Conversation.Object
	}
	k := c.k
	turns, err := Turns(ctx, k.Engine.Log(), "", true)
	if err != nil {
		return llm.Response{}, err
	}
	conv := &llm.Conversation{Object: object, Dir: k.Root, Label: k.label(object)}
	var mine []Turn
	for _, t := range turns {
		if t.Object == object {
			mine = append(mine, t)
		}
	}
	if n := len(mine); n > 0 {
		conv.Session = mine[n-1].Session
	}
	// A tool round goes on in the same run: nothing new is sent or brought.
	step := len(req.Messages) > 0 && len(req.Messages[len(req.Messages)-1].Results) > 0
	var b brought
	if !step {
		b = k.since(ctx, object, mine, turns)
		// Grown too large: a new conversation, told what the last turns were.
		if conv.Session != "" && contextOf(mine) > ContextBudget {
			conv.Session = ""
			b.text = handoff(mine) + b.text
		}
		conv.Resume = b.text
	}
	req.Conversation = conv
	resp, err := c.inner.Complete(ctx, req)
	if err != nil && conv.Session != "" && !step && strings.Contains(strings.ToLower(err.Error()), "no conversation found") {
		// Claude Code no longer has it (deleted): start it again.
		conv.Session = ""
		resp, err = c.inner.Complete(ctx, req)
	}
	if resp.Session == "" {
		return resp, err // a service that keeps no conversation
	}
	t := Turn{Object: object, Session: resp.Session, Label: conv.Label, Reply: resp.Text, Usage: resp.Usage, Model: resp.Model}
	if !step {
		t.Sent, t.Brought = lastUserText(req.Messages), b.text
		t.Constructions, t.MarkSeq, t.Upto = b.constructions, b.markSeq, b.upto
	}
	for _, call := range resp.ToolCalls {
		t.Tools = append(t.Tools, call.Name)
	}
	if err != nil {
		t.Error = err.Error()
	}
	raw, _ := json.Marshal(t)
	k.Engine.Record(context.WithoutCancel(ctx), []events.Draft{{ID: ids.New(), Type: EventType, Stream: events.StreamAction, Actor: events.ActorClaudeCode, Payload: raw}})
	return resp, err
}

func (k Keeper) label(object string) string {
	name := "專案"
	if cs := build.ConstructionOf(object); cs != "" {
		name = "施工"
		k.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
			if n, ok := g.Node(cs); ok {
				name = "施工「" + str(n.Attrs["name"]) + "」"
			}
		})
	} else if object != "" {
		name = "積木"
		if b, ok := k.picture(context.Background()).Block(object); ok {
			name = "積木「" + b.Name + "」"
		}
	}
	return "TealPrint · " + k.Project + " · " + name
}

// Label is the name of an object's conversation ("": the project's).
func (k Keeper) Label(object string) string { return k.label(object) }

// Session is the object's conversation, if it has one.
func (k Keeper) Session(ctx context.Context, object string) (string, error) {
	turns, err := Turns(ctx, k.Engine.Log(), object, false)
	if err != nil || len(turns) == 0 {
		return "", err
	}
	return turns[len(turns)-1].Session, nil
}

// Record puts a turn TealPrint did not make through the keeper — an agent
// command the user ran (R2) — on the object's conversation. What the last
// turn brought is carried, so the next turn does not bring it again.
func (k Keeper) Record(ctx context.Context, object string, t Turn) error {
	turns, err := Turns(ctx, k.Engine.Log(), object, false)
	if err != nil {
		return err
	}
	if n := len(turns); n > 0 {
		last := turns[n-1]
		t.Constructions, t.MarkSeq, t.Upto = last.Constructions, last.MarkSeq, last.Upto
	}
	t.Object = object
	if t.Label == "" {
		t.Label = k.label(object)
	}
	raw, _ := json.Marshal(t)
	_, err = k.Engine.Record(context.WithoutCancel(ctx), []events.Draft{{ID: ids.New(), Type: EventType, Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw}})
	return err
}

type brought struct {
	text          string
	constructions []string
	markSeq       int64
	upto          int64
}

// since is what changed for an object since its last turn.
func (k Keeper) since(ctx context.Context, object string, mine, all []Turn) brought {
	var b brought
	var out strings.Builder
	if build.ConstructionOf(object) != "" {
		return b // a construction starts from its own task
	}
	if object == "" {
		// The project: what the block conversations said since its last turn.
		for _, t := range mine {
			b.upto = max(b.upto, t.Upto)
		}
		from := b.upto
		pic := k.picture(ctx)
		names := map[string]string{}
		for _, bl := range pic.Blocks {
			names[bl.ID] = bl.Name
		}
		var lines []string
		for _, t := range all {
			if t.Object == "" || build.ConstructionOf(t.Object) != "" || t.Seq <= from || t.Reply == "" {
				continue
			}
			b.upto = max(b.upto, t.Seq)
			line := fmt.Sprintf("- %s 積木「%s」：", t.At.Local().Format("01-02 15:04"), names[t.Object])
			if t.Sent != "" && !strings.Contains(t.Sent, "\n## ") { // what someone said, not a prompt TealPrint made
				line += "問「" + clip(oneLine(t.Sent), 80) + "」，"
			}
			lines = append(lines, line+"答「"+clip(oneLine(gist(t.Reply)), summaryLen)+"」")
		}
		if len(lines) > maxSummaries {
			lines = lines[len(lines)-maxSummaries:]
		}
		if len(lines) > 0 {
			out.WriteString("### 積木對話（上次之後）\n" + strings.Join(lines, "\n") + "\n")
		}
		b.text = out.String()
		return b
	}

	// A block: its new marks and its confirmed constructions not brought yet.
	had := map[string]bool{}
	for _, t := range mine {
		b.markSeq = max(b.markSeq, t.MarkSeq)
		for _, cs := range t.Constructions {
			had[cs] = true
		}
	}
	from := b.markSeq
	if marks, err := build.ReadMarks(ctx, k.Engine.Log()); err == nil {
		var lines []string
		own, _ := k.picture(ctx).Block(object)
		for _, m := range marks {
			if m.Seq <= from || !contains(own.Files, m.Path()) {
				continue
			}
			b.markSeq = max(b.markSeq, m.Seq)
			state := ""
			if m.Reverted() {
				state = "（已撤回）"
			}
			lines = append(lines, fmt.Sprintf("- %s %s%s", m.At.Local().Format("01-02 15:04"), m.Label(), state))
		}
		if len(lines) > maxMarks {
			lines = lines[len(lines)-maxMarks:]
		}
		if len(lines) > 0 {
			out.WriteString("### 施工標記（實際做過的改動）\n" + strings.Join(lines, "\n") + "\n")
		}
	}
	type done struct {
		id, text string
		at       string
	}
	var confirmed []done
	k.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type != "ChangeSet" || str(n.Attrs["status"]) != "confirmed" || had[n.ID] || !touches(n, object) {
				continue
			}
			var line strings.Builder
			fmt.Fprintf(&line, "- %s", orDash(str(n.Attrs["goal"])))
			if dw := strs(n.Attrs["doneWhen"]); len(dw) > 0 {
				fmt.Fprintf(&line, "；完成條件：%s", strings.Join(dw, "、"))
			}
			if res, ok := n.Attrs["result"].(map[string]any); ok {
				if s := str(res["summary"]); s != "" {
					fmt.Fprintf(&line, "；結果：%s", clip(oneLine(s), summaryLen))
				}
			}
			confirmed = append(confirmed, done{id: n.ID, text: line.String(), at: str(n.Attrs["finishedAt"])})
		}
	})
	sort.Slice(confirmed, func(i, j int) bool { return confirmed[i].at < confirmed[j].at })
	if len(confirmed) > maxConstructions {
		confirmed = confirmed[len(confirmed)-maxConstructions:]
	}
	if len(confirmed) > 0 {
		out.WriteString("### 已確認的施工\n")
		for _, d := range confirmed {
			out.WriteString(d.text + "\n")
			b.constructions = append(b.constructions, d.id)
		}
	}
	b.text = out.String()
	return b
}

func (k Keeper) picture(ctx context.Context) blocks.Picture {
	if k.Picture == nil {
		return blocks.Picture{}
	}
	return k.Picture(ctx)
}

// touches says whether a ChangeSet worked on a block.
func touches(n *graph.Node, block string) bool {
	items, _ := n.Attrs["items"].([]any)
	for _, raw := range items {
		if it, ok := raw.(map[string]any); ok && str(it["block"]) == block {
			return true
		}
	}
	return false
}

// gist is what a reply says: its summary or goal when it is structured.
func gist(reply string) string {
	var out map[string]any
	if !strings.HasPrefix(strings.TrimSpace(reply), "{") || json.Unmarshal([]byte(reply), &out) != nil {
		return reply
	}
	for _, k := range []string{"summary", "goal"} {
		if s := str(out[k]); s != "" {
			return s
		}
	}
	if md := str(out["markdown"]); md != "" {
		return "寫了文檔：" + strings.TrimLeft(strings.SplitN(strings.TrimSpace(md), "\n", 2)[0], "# ")
	}
	return "（結構化的回覆）"
}

func lastUserText(msgs []llm.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" && strings.TrimSpace(msgs[i].Text) != "" {
			return msgs[i].Text
		}
	}
	return ""
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func str(v any) string { s, _ := v.(string); return s }

func strs(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		var out []string
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

// contextOf is how large the conversation was at its last call: what that
// call read, cached or not.
func contextOf(mine []Turn) int64 {
	for i := len(mine) - 1; i >= 0; i-- {
		u := mine[i].Usage
		if n := u.InputTokens + u.CacheRead + u.CacheWrite; n > 0 {
			return n
		}
	}
	return 0
}

// handoff tells a new conversation what the last turns of the old one were.
func handoff(mine []Turn) string {
	var lines []string
	for i := len(mine) - 1; i >= 0 && len(lines) < handoffTurns; i-- {
		t := mine[i]
		if t.Sent == "" && t.Reply == "" {
			continue // a tool step
		}
		line := "- " + t.At.Local().Format("01-02 15:04") + " "
		if t.Sent != "" {
			line += "問「" + clip(oneLine(t.Sent), 120) + "」"
		}
		if t.Reply != "" {
			line += "答「" + clip(oneLine(gist(t.Reply)), summaryLen) + "」"
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	slices.Reverse(lines)
	return "### 前一段對話太長，換成新的對話接續；最後幾輪是\n" + strings.Join(lines, "\n") + "\n專案的工作文檔與積木圖仍是依據，需要時用工具查。\n"
}
