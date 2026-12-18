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
	"strings"
	"time"
	"unicode/utf8"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/llm"
	"tealprint/internal/mcpsrc"
	"tealprint/internal/plan"
	"tealprint/internal/store"
	"tealprint/internal/verify"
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
	// About is what a block is: its sentences, commits and files (spec 32).
	About func(ctx context.Context, block string) string
	// Related finds what in the project is related to a message (retrieval);
	// nil: nothing is added.
	Related func(ctx context.Context, text string) string
	// Extra is what the caller adds to the context (a verification's last run).
	Extra string
	// Sources are the project's MCP servers plugged in as reference (U8).
	Sources []mcpsrc.Source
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
//
// The object is a block, or a verification (驗證對話, spec 28): what it
// checks, its construction and the blocks it covers go with every turn.
func Say(ctx context.Context, env Env, block, text string) error {
	d, ok := env.Engine.Projection().Detail(block)
	verification := ok && d.Node.Type == "Verification"
	if !verification && (env.About == nil || env.About(ctx, block) == "") {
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
	tools := blockTools
	if verification {
		system, err = verificationContext(ctx, env, d.Node)
		tools = verificationTools
	}
	if err != nil {
		return err
	}
	// The project's MCP sources: more to read before answering (U8).
	sources := mcpsrc.Connect(ctx, env.Root, env.Sources, true) // planning only looks
	defer sources.Close()
	if more := sources.Tools(); len(more) > 0 {
		tools = append(append([]llm.Tool{}, tools...), more...)
		system += "\n## MCP 來源\n專案接了外部的 MCP 來源（工具名稱以 mcp__ 開頭），需要時可以查它們作為參照。\n"
	}
	if env.Extra != "" {
		system += "\n" + env.Extra + "\n"
	}
	if env.Related != nil {
		if rel := env.Related(ctx, text); rel != "" {
			system += "\n## 和這段話相關的內容（全文檢索找到的，供參考）\n" + rel
		}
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
		req := llm.Request{Task: llm.TaskChat, System: system, Messages: msgs, MaxTokens: 8000, Effort: "medium", Tools: tools,
			Conversation: &llm.Conversation{Object: block}}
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
			if sources.Has(c.Name) {
				out, err := sources.Call(ctx, c)
				if err != nil {
					results = append(results, llm.ToolResult{CallID: c.ID, Content: err.Error(), IsError: true})
				} else {
					results = append(results, llm.ToolResult{CallID: c.ID, Content: clipSource(out)})
				}
				continue
			}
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
	if env.About != nil {
		b.WriteString(env.About(ctx, block))
	}
	return b.String(), nil
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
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
- 提到文檔（工作文檔、積木文檔）裡的內容時，用「」照原文引用那幾個字或那一節的標題，使用者可以點過去看文檔那裡。
- 回答簡潔，用繁體中文。

` + verify.ButtonRules

var blockTools = []llm.Tool{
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

// verificationTools are the same, but a proposal starts from the
// verification instead of being locked to a block.
var verificationTools = func() []llm.Tool {
	out := append([]llm.Tool{}, blockTools[:len(blockTools)-1]...)
	p := blockTools[len(blockTools)-1]
	p.Description = "提出一個以這個驗證為起點的需求（例如修正驗證發現的問題）。它留在對話裡，使用者按「送出」才會規劃與施工。"
	return append(out, p)
}()

const verificationSystem = `你是 TealPrint 的工程師，正在和使用者進行「驗證對話」：這個對話的對象是下面這個驗證——施工完成後，使用者親自檢查成果的方式。幫使用者看懂它：怎麼執行、去哪裡看、看到什麼才算對、背後是怎麼做到的（實現原理），以及沒有通過時可能是哪裡出問題。

規則：
- 需要看程式碼時用 read_file、list_files、search（只能讀，只能在專案資料夾裡，不能碰 .git）。說明實現原理時，先讀相關的程式碼再說，指出檔案與函式。
- 你不能直接改檔或執行指令。要修正或改動時用 propose：寫出一個清楚的需求，它會留在對話裡等使用者按「送出」，之後照一般流程規劃、確認、施工。
- 提到文檔（工作文檔、積木文檔）裡的內容時，用「」照原文引用那幾個字或那一節的標題，使用者可以點過去看文檔那裡。
- 回答簡潔，用繁體中文。

` + verify.ButtonRules

// verificationContext is a verification conversation's system prompt: the
// verification, its construction, and the blocks it checks with their marks.
func verificationContext(ctx context.Context, env Env, v graph.Node) (string, error) {
	var b strings.Builder
	b.WriteString(verificationSystem)
	a := v.Attrs
	fmt.Fprintf(&b, "\n\n## 這個對話的對象：驗證「%s」\n", str(a["title"]))
	kinds := map[string]string{"command": "指令（跑完看成功或失敗）", "service": "服務（啟動後持續執行）", "steps": "照著操作的步驟"}
	fmt.Fprintf(&b, "- 種類：%s\n- 去哪裡看：%s\n", orDash(kinds[str(a["kind"])]), orDash(str(a["where"])))
	if c := str(a["command"]); c != "" {
		fmt.Fprintf(&b, "- 指令：%s\n", c)
	}
	if o := str(a["open"]); o != "" {
		fmt.Fprintf(&b, "- 打開：%s\n", o)
	}
	if p := str(a["principle"]); p != "" {
		fmt.Fprintf(&b, "- 施工者寫的實現原理：%s\n", p)
	}
	if steps, _ := a["steps"].([]any); len(steps) > 0 {
		b.WriteString("- 步驟：\n")
		for i, s := range steps {
			m, _ := s.(map[string]any)
			fmt.Fprintf(&b, "  %d. %s → 應該看到：%s\n", i+1, str(m["do"]), orDash(str(m["expect"])))
		}
	}
	blocks := anyStrs(a["blocks"])
	env.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		cs, ok := g.Node(str(a["changeSet"]))
		if !ok {
			return
		}
		ca := cs.Attrs
		fmt.Fprintf(&b, "\n## 它屬於的施工：%s\n", str(ca["goal"]))
		for _, d := range anyStrs(ca["doneWhen"]) {
			fmt.Fprintf(&b, "- 完成條件：%s\n", d)
		}
		for _, d := range anyStrs(ca["verifyHow"]) {
			fmt.Fprintf(&b, "- 提案寫的驗證方式：%s\n", d)
		}
		if res, _ := ca["result"].(map[string]any); res != nil && str(res["summary"]) != "" {
			fmt.Fprintf(&b, "- 施工者的說明：%s\n", clip(str(res["summary"]), 4<<10))
		}
		if len(blocks) == 0 { // no blocks named: the ones the construction changed
			items, _ := ca["items"].([]any)
			for _, it := range items {
				if m, _ := it.(map[string]any); m != nil && str(m["block"]) != "" {
					blocks = append(blocks, str(m["block"]))
				}
			}
		}
	})
	for i, id := range blocks {
		if i == 3 {
			fmt.Fprintf(&b, "\n（另外還有 %d 個積木，需要時用 list_files、search 看）\n", len(blocks)-i)
			break
		}
		part, err := context0(ctx, Env{Engine: env.Engine, Objects: env.Objects, Root: env.Root, About: env.About}, id)
		if err != nil {
			return "", err
		}
		// Only the block's part, without the block conversation's rules.
		if _, after, ok := strings.Cut(part, "\n\n## 這個對話的對象："); ok {
			fmt.Fprintf(&b, "\n## 它檢查的積木：%s", after)
		}
	}
	return b.String(), nil
}

func anyStrs(v any) []string {
	var out []string
	switch xs := v.(type) {
	case []string:
		out = append(out, xs...)
	case []any:
		for _, x := range xs {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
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
	if rel == ".tig" || strings.HasPrefix(rel, ".tig"+string(filepath.Separator)) {
		return "", errors.New("不能碰 .tig")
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
		if e.Name() == ".git" || e.Name() == ".tig" {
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
			case ".git", ".tig", "node_modules", "dist", "bin":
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

// clipSource keeps what an MCP source returned within what a turn can hold.
func clipSource(s string) string {
	const max = 30000
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n…（後面省略）"
}
