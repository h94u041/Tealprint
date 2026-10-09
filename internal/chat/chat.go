// Package chat is the block conversation (積木對話, E9): a conversation like
// any other — analyze, propose, construct — whose object is one block. The
// block's marks and label go with every turn, so the model knows what this
// conversation is about. The model can read the project (read-only, the same
// path rules as the builder) and propose a request; a proposal waits in the
// conversation until you send it, and then goes through the usual proposal
// and confirmation levels. Everything said is on the record.
package chat

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"tealprint/internal/build"
	"tealprint/internal/docs"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/llm"
	"tealprint/internal/plan"
	"tealprint/internal/store"
)

// EventType is the record of one message.
const EventType = "BlockChat"

// Roles of messages.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleProposal  = "proposal" // a request the model proposes; you send it
	RoleSent      = "sent"     // you sent a proposal (it links the request)
	RoleError     = "error"
)

// Limits of one turn.
const (
	MaxRounds  = 10
	maxHistory = 24
	maxRead    = 40 << 10
	maxHits    = 60
	maxMarks   = 40
)

// Message is one message of a block conversation.
type Message struct {
	Seq      int64     `json:"seq"`
	Role     string    `json:"role"`
	Text     string    `json:"text"`
	Build    bool      `json:"build,omitempty"`    // a proposal to build right away (the click approves)
	Request  string    `json:"request,omitempty"`  // the request a sent proposal became
	Proposal int64     `json:"proposal,omitempty"` // for "sent": which proposal
	At       time.Time `json:"at"`
}

// Env is what a conversation needs.
type Env struct {
	Engine  *engine.Engine
	Objects store.Objects
	Root    string
	LLM     plan.Completer
}

// History is a block's conversation, oldest first; sent proposals carry their request.
func History(ctx context.Context, log events.Log, block string) ([]Message, error) {
	var out []Message
	sent := map[int64]string{}
	err := log.Read(ctx, 0, func(e events.Event) error {
		if e.Type != EventType {
			return nil
		}
		var f struct {
			Block    string `json:"block"`
			Role     string `json:"role"`
			Text     string `json:"text"`
			Build    bool   `json:"build"`
			Request  string `json:"request"`
			Proposal int64  `json:"proposal"`
		}
		if json.Unmarshal(e.Payload, &f) != nil || f.Block != block {
			return nil
		}
		if f.Role == RoleSent {
			sent[f.Proposal] = f.Request
		}
		out = append(out, Message{Seq: e.Seq, Role: f.Role, Text: f.Text, Build: f.Build, Request: f.Request, Proposal: f.Proposal, At: e.At})
		return nil
	})
	for i := range out {
		if out[i].Role == RoleProposal {
			out[i].Request = sent[out[i].Seq]
		}
	}
	return out, err
}

// Record keeps one message on the record.
func Record(ctx context.Context, en *engine.Engine, block string, m Message) (int64, error) {
	actor := events.ActorTealPrint
	if m.Role == RoleUser || m.Role == RoleSent {
		actor = events.ActorUser
	}
	raw, _ := json.Marshal(map[string]any{"block": block, "role": m.Role, "text": m.Text, "build": m.Build, "request": m.Request, "proposal": m.Proposal})
	evs, err := en.Record(ctx, []events.Draft{{ID: ids.New(), Type: EventType, Stream: events.StreamAction, Actor: actor, Payload: raw}})
	if err != nil || len(evs) == 0 {
		return 0, err
	}
	return evs[0].Seq, nil
}

// Proposal finds a proposal not sent yet.
func Proposal(ctx context.Context, log events.Log, block string, seq int64) (Message, error) {
	hist, err := History(ctx, log, block)
	if err != nil {
		return Message{}, err
	}
	for _, m := range hist {
		if m.Seq == seq && m.Role == RoleProposal {
			if m.Request != "" {
				return m, errors.New("這個提議已經送出了")
			}
			return m, nil
		}
	}
	return Message{}, errors.New("找不到這個提議")
}

// Say is one turn: your message, then the model (reading the project as it
// needs) until it answers. It returns when the answer is on the record.
func Say(ctx context.Context, env Env, block, text string) error {
	d, ok := env.Engine.Projection().Detail(block)
	if !ok || d.Node.Type != "Block" {
		return errors.New("找不到這個積木")
	}
	hist, err := History(ctx, env.Engine.Log(), block)
	if err != nil {
		return err
	}
	if _, err := Record(ctx, env.Engine, block, Message{Role: RoleUser, Text: text}); err != nil {
		return err
	}
	system, err := context0(ctx, env, block)
	if err != nil {
		return err
	}
	var msgs []llm.Message
	if len(hist) > maxHistory {
		hist = hist[len(hist)-maxHistory:]
	}
	for _, m := range hist {
		switch m.Role {
		case RoleUser:
			msgs = appendTurn(msgs, "user", m.Text)
		case RoleAssistant:
			msgs = appendTurn(msgs, "assistant", m.Text)
		case RoleProposal:
			msgs = appendTurn(msgs, "assistant", "（我提議了一個需求："+m.Text+"）")
		}
	}
	msgs = appendTurn(msgs, "user", text)
	w := workspace{root: env.Root}
	for round := 0; ; round++ {
		req := llm.Request{Task: llm.TaskPlan, System: system, Messages: msgs, MaxTokens: 8000, Effort: "medium", Tools: tools}
		if round >= MaxRounds {
			req.Tools = nil // answer with what was read
		}
		resp, err := env.LLM.Complete(ctx, req)
		plan.Record(ctx, env.Engine, env.Objects, block, resp, err)
		if err != nil {
			Record(context.WithoutCancel(ctx), env.Engine, block, Message{Role: RoleError, Text: err.Error()})
			return err
		}
		msgs = append(msgs, llm.Message{Role: "assistant", Text: resp.Text, ToolCalls: resp.ToolCalls, Native: resp.Native})
		if len(resp.ToolCalls) == 0 {
			if t := strings.TrimSpace(resp.Text); t != "" {
				_, err = Record(ctx, env.Engine, block, Message{Role: RoleAssistant, Text: t})
			}
			return err
		}
		var results []llm.ToolResult
		for _, c := range resp.ToolCalls {
			out, err := w.run(c, func(text string, buildIt bool) error {
				_, err := Record(ctx, env.Engine, block, Message{Role: RoleProposal, Text: text, Build: buildIt})
				return err
			})
			if err != nil {
				results = append(results, llm.ToolResult{CallID: c.ID, Content: err.Error(), IsError: true})
				continue
			}
			results = append(results, llm.ToolResult{CallID: c.ID, Content: out})
		}
		msgs = append(msgs, llm.Message{Role: "user", Results: results})
	}
}

// appendTurn adds a text turn, joining it to the last one when the role repeats.
func appendTurn(msgs []llm.Message, role, text string) []llm.Message {
	if n := len(msgs); n > 0 && msgs[n-1].Role == role && len(msgs[n-1].ToolCalls) == 0 && len(msgs[n-1].Results) == 0 {
		msgs[n-1].Text += "\n\n" + text
		return msgs
	}
	return append(msgs, llm.Message{Role: role, Text: text})
}

func str(v any) string { s, _ := v.(string); return s }

// context0 is the system prompt: the rules and the block this conversation is about.
func context0(ctx context.Context, env Env, block string) (string, error) {
	var b strings.Builder
	b.WriteString(system)
	var name, parentName string
	var children, code, deps []string
	var attrs map[string]any
	var status string
	env.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		n, _ := g.Node(block)
		attrs = n.Attrs
		name = str(n.Attrs["name"])
		status = g.Statuses()[block]
		parents := g.Parents()
		if p, ok := g.Node(parents[block]); ok {
			parentName = str(p.Attrs["name"])
		}
		for _, e := range g.Edges() {
			switch {
			case e.Type == "contains" && e.From == block:
				if c, ok := g.Node(e.To); ok {
					children = append(children, str(c.Attrs["name"]))
				}
			case (e.Type == "binds" || e.Type == "shares") && e.From == block:
				if a, ok := g.Node(e.To); ok {
					p := str(a.Attrs["path"])
					if e.Type == "shares" {
						p += "（共用）"
					}
					code = append(code, p)
				}
			case e.Type == "depends_on" && e.From == block:
				if c, ok := g.Node(e.To); ok {
					deps = append(deps, str(c.Attrs["name"]))
				}
			}
		}
	})
	sort.Strings(children)
	sort.Strings(code)
	sort.Strings(deps)
	fmt.Fprintf(&b, "\n\n## 這個對話的對象：積木「%s」\n", name)
	fmt.Fprintf(&b, "- 說明：%s\n- 狀態：%s\n", orDash(str(attrs["description"])), orDash(statusText(status)))
	if parentName != "" {
		fmt.Fprintf(&b, "- 屬於：%s\n", parentName)
	}
	if len(children) > 0 {
		fmt.Fprintf(&b, "- 內部功能：%s\n", strings.Join(children, "、"))
	}
	fmt.Fprintf(&b, "- 程式碼：%s\n", orDash(strings.Join(code, "、")))
	if len(deps) > 0 {
		fmt.Fprintf(&b, "- 建立在：%s\n", strings.Join(deps, "、"))
	}
	if m := str(attrs["docMismatch"]); m != "" {
		fmt.Fprintf(&b, "- 不符文檔：%s\n", m)
	}

	// The marks: what was actually done to it (newest first).
	marks, err := build.ReadMarks(ctx, env.Engine.Log())
	if err != nil {
		return "", err
	}
	b.WriteString("\n## 這個積木的施工標記（實際做過的改動，新的在前）\n")
	n := 0
	for i := len(marks) - 1; i >= 0 && n < maxMarks; i-- {
		m := marks[i]
		for _, id := range m.Blocks {
			if id == block {
				state := ""
				if m.Reverted() {
					state = "（已撤回）"
				}
				fmt.Fprintf(&b, "- %s %s%s\n", m.At.Local().Format("2006-01-02 15:04"), m.Label(), state)
				n++
				break
			}
		}
	}
	if n == 0 {
		b.WriteString("（沒有）\n")
	}

	var own string
	env.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		if dn := docs.BlockDoc(g, block); dn != nil {
			c := *dn
			own = docs.Content(ctx, env.Objects, &c)
		}
	})
	if own != "" {
		fmt.Fprintf(&b, "\n## 積木文檔\n%s\n", clip(own, 12<<10))
	}
	for _, s := range docs.Sources(ctx, docs.Env{Engine: env.Engine, Objects: env.Objects, Root: env.Root}, block) {
		if s.Kind != docs.KindBlock {
			fmt.Fprintf(&b, "\n## 文檔裡關於它的部分：%s（%s）\n%s\n", s.Name, s.Path, s.Excerpt)
		}
	}
	return b.String(), nil
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func statusText(s string) string {
	switch s {
	case graph.StatusConstructed:
		return "已施工"
	case "partial":
		return "部分施工"
	case graph.StatusPlanned:
		return "還不存在（虛線）"
	}
	return s
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n…（後面省略）"
}

const system = `你是 TealPrint 的工程師，正在和使用者進行「積木對話」：這個對話的對象是下面這個積木（軟體裡的一個功能）。像平常的對話一樣：可以分析、回答、提出做法；使用者要改動或施工時，用 propose 工具提出需求。

規則：
- 需要看程式碼時用 read_file、list_files、search（只能讀，只能在專案資料夾裡，不能碰 .git）。先看再說，不要臆測。
- 你不能直接改檔或執行指令。要改動時用 propose：寫出一個清楚的需求（要做什麼、為什麼、怎樣算完成），鎖定在這個積木；它會留在對話裡等使用者按「送出」，之後照一般流程規劃、確認、施工。使用者明確要你直接施工時 build 設為 true（按了就是批准）。
- 牽涉其他積木時要說出來。
- 回答簡潔，用繁體中文。`

var tools = []llm.Tool{
	{Name: "read_file", Description: "讀專案裡的一個檔案（行號開頭）。", Schema: map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"path"},
		"properties": map[string]any{
			"path":   map[string]any{"type": "string", "description": "相對於專案資料夾的路徑"},
			"offset": map[string]any{"type": "integer", "description": "從第幾行開始（1 起算）"},
			"limit":  map[string]any{"type": "integer", "description": "最多幾行"},
		},
	}},
	{Name: "list_files", Description: "列出專案裡一個資料夾的內容。", Schema: map[string]any{
		"type": "object", "additionalProperties": false,
		"properties": map[string]any{"path": map[string]any{"type": "string", "description": "相對路徑；空白是專案資料夾"}},
	}},
	{Name: "search", Description: "在專案的檔案裡找一段文字（不分大小寫），列出檔案與行。", Schema: map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"text"},
		"properties": map[string]any{
			"text": map[string]any{"type": "string"},
			"path": map[string]any{"type": "string", "description": "只找這個資料夾（相對路徑）"},
		},
	}},
	{Name: "propose", Description: "提出一個鎖定在這個積木的需求。它留在對話裡，使用者按「送出」才會規劃與施工。", Schema: map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"request"},
		"properties": map[string]any{
			"request": map[string]any{"type": "string", "description": "需求：要做什麼、為什麼、怎樣算完成"},
			"build":   map[string]any{"type": "boolean", "description": "使用者明確要直接施工時為 true"},
		},
	}},
}

// workspace is the model's read-only view of the project.
type workspace struct{ root string }

func (w workspace) run(c llm.ToolCall, propose func(text string, build bool) error) (string, error) {
	var in struct {
		Path    string `json:"path"`
		Offset  int    `json:"offset"`
		Limit   int    `json:"limit"`
		Text    string `json:"text"`
		Request string `json:"request"`
		Build   bool   `json:"build"`
	}
	if len(c.Input) > 0 {
		if err := json.Unmarshal(c.Input, &in); err != nil {
			return "", fmt.Errorf("輸入不是有效的 JSON：%w", err)
		}
	}
	switch c.Name {
	case "read_file":
		return w.read(in.Path, in.Offset, in.Limit)
	case "list_files":
		return w.list(in.Path)
	case "search":
		return w.search(in.Text, in.Path)
	case "propose":
		if strings.TrimSpace(in.Request) == "" {
			return "", errors.New("request 不能是空的")
		}
		if err := propose(strings.TrimSpace(in.Request), in.Build); err != nil {
			return "", err
		}
		return "已經放在對話裡，等使用者按「送出」。", nil
	}
	return "", fmt.Errorf("沒有 %s 這個工具", c.Name)
}

// resolve turns a model-given path into one inside the project, or fails
// (the builder's rules: not outside, not .git, never through a link).
func (w workspace) resolve(p string) (string, error) {
	p = strings.TrimSpace(p)
	if filepath.IsAbs(p) || filepath.VolumeName(p) != "" {
		return "", fmt.Errorf("%s：請用相對於專案資料夾的路徑", p)
	}
	full := filepath.Clean(filepath.Join(w.root, filepath.FromSlash(p)))
	rel, err := filepath.Rel(w.root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s 不在專案資料夾裡", p)
	}
	if rel == ".git" || strings.HasPrefix(rel, ".git"+string(filepath.Separator)) {
		return "", errors.New("不能碰 .git")
	}
	cur := w.root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "." || part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			break
		}
		if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return "", fmt.Errorf("%s 經過連結或目錄連接點，不允許", p)
		}
	}
	return full, nil
}

func (w workspace) rel(full string) string {
	r, _ := filepath.Rel(w.root, full)
	return filepath.ToSlash(r)
}

func (w workspace) read(path string, offset, limit int) (string, error) {
	full, err := w.resolve(path)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "", fmt.Errorf("讀不到 %s：%w", path, err)
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("%s 不是文字檔", path)
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if offset < 1 {
		offset = 1
	}
	if limit <= 0 {
		limit = 400
	}
	var b strings.Builder
	for i := offset - 1; i < len(lines) && i < offset-1+limit; i++ {
		fmt.Fprintf(&b, "%d\t%s\n", i+1, lines[i])
		if b.Len() > maxRead {
			b.WriteString("…（太長，請用 offset 讀後面）\n")
			break
		}
	}
	if b.Len() == 0 {
		return "（沒有內容）", nil
	}
	return b.String(), nil
}

func (w workspace) list(path string) (string, error) {
	full, err := w.resolve(path)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, e := range entries {
		if e.Name() == ".git" {
			continue
		}
		if e.IsDir() {
			fmt.Fprintf(&b, "%s/\n", e.Name())
		} else {
			fmt.Fprintf(&b, "%s\n", e.Name())
		}
	}
	return orDash(b.String()), nil
}

func (w workspace) search(text, path string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", errors.New("text 不能是空的")
	}
	full, err := w.resolve(path)
	if err != nil {
		return "", err
	}
	want := strings.ToLower(text)
	var b strings.Builder
	hits := 0
	filepath.WalkDir(full, func(p string, d fs.DirEntry, err error) error {
		if err != nil || hits >= maxHits {
			return filepath.SkipDir
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist", "bin":
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for line := 1; sc.Scan(); line++ {
			t := sc.Text()
			if !utf8.ValidString(t) {
				return nil
			}
			if strings.Contains(strings.ToLower(t), want) {
				fmt.Fprintf(&b, "%s:%d: %s\n", w.rel(p), line, strings.TrimSpace(clip(t, 200)))
				if hits++; hits >= maxHits {
					b.WriteString("…（還有更多，請縮小範圍）\n")
					return filepath.SkipDir
				}
			}
		}
		return nil
	})
	if hits == 0 {
		return "沒有找到。", nil
	}
	return b.String(), nil
}
