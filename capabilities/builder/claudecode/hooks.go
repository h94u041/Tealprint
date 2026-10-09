package claudecode

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"tealprint/internal/build"
)

// SecretHeader carries the secret that ties a hook call to this construction.
const SecretHeader = "X-TealPrint-Hook"

// hooks is the local endpoint Claude Code's hooks and tools reach during one
// construction: TealPrint judges every tool call here, with the same rules as
// for the built-in builder.
type hooks struct {
	url    string
	secret string
	srv    *http.Server
	job    build.Job
	report func(build.Action)
	root   string

	mu     sync.Mutex
	stops  int      // times finishing was refused
	writes []string // files its own file tools changed (a reminder to mark them)
}

func startHooks(ctx context.Context, job build.Job, report func(build.Action)) (*hooks, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 24)
	rand.Read(buf)
	root, err := filepath.Abs(job.Root)
	if err != nil {
		return nil, err
	}
	h := &hooks{url: "http://" + ln.Addr().String(), secret: hex.EncodeToString(buf), job: job, report: report, root: root}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /hook", h.guard(h.hook))
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return h.tools() }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	mux.Handle("/mcp", h.guard(mcpHandler.ServeHTTP))
	h.srv = &http.Server{Handler: mux, BaseContext: func(net.Listener) context.Context { return ctx }}
	go h.srv.Serve(ln)
	return h, nil
}

func (h *hooks) close() {
	c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	h.srv.Shutdown(c)
}

func (h *hooks) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(SecretHeader) != h.secret {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// HookInput is what Claude Code hands a hook.
type HookInput struct {
	Event          string          `json:"hook_event_name"`
	Tool           string          `json:"tool_name"`
	Input          json.RawMessage `json:"tool_input"`
	StopHookActive bool            `json:"stop_hook_active"`
}

func (h *hooks) hook(w http.ResponseWriter, r *http.Request) {
	var in HookInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad hook input", http.StatusBadRequest)
		return
	}
	var out any
	switch in.Event {
	case "PreToolUse":
		ok, reason := h.judge(r.Context(), in.Tool, in.Input)
		decision := "allow"
		if !ok {
			decision = "deny"
		}
		out = map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PreToolUse", "permissionDecision": decision, "permissionDecisionReason": reason}}
	case "PostToolUse":
		out = h.afterTool(in.Tool, in.Input)
	case "Stop":
		out = h.stop(r.Context())
	default:
		out = map[string]any{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

// fileTools are Claude Code's tools that touch files, and the field naming the file.
var fileTools = map[string]string{
	"Read": "file_path", "Write": "file_path", "Edit": "file_path", "MultiEdit": "file_path",
	"NotebookEdit": "notebook_path", "NotebookRead": "notebook_path", "Glob": "path", "Grep": "path", "LS": "path",
}

// writeTools change files.
var writeTools = map[string]bool{"Write": true, "Edit": true, "MultiEdit": true, "NotebookEdit": true}

// judge decides a tool call with TealPrint's rules: commands by the hands
// rules (which may ask the user and wait), files inside the project only.
func (h *hooks) judge(ctx context.Context, tool string, input json.RawMessage) (bool, string) {
	var m map[string]any
	json.Unmarshal(input, &m)
	switch {
	case tool == "Bash":
		command, _ := m["command"].(string)
		return h.permit(ctx, command)
	case fileTools[tool] != "":
		p, _ := m[fileTools[tool]].(string)
		if p == "" {
			return true, "專案資料夾"
		}
		if _, err := h.inside(p); err != nil {
			return false, err.Error()
		}
		return true, "在專案裡"
	case strings.HasPrefix(tool, "mcp__tealprint"):
		return true, "TealPrint 的工具"
	case tool == "TodoWrite" || tool == "Task" || tool == "ExitPlanMode":
		return true, "不改變東西的工具"
	case tool == "WebFetch" || tool == "WebSearch":
		target, _ := m["url"].(string)
		if target == "" {
			target, _ = m["query"].(string)
		}
		// Going on the network is a command like any other: the hands rules decide (they ask).
		return h.permit(ctx, "curl "+target)
	}
	// Anything else is a command TealPrint does not know: the rules decide (they ask).
	return h.permit(ctx, tool+" "+summarize(input))
}

func (h *hooks) permit(ctx context.Context, command string) (bool, string) {
	if h.job.Permit == nil {
		return false, "TealPrint 沒有提供判定，一律拒絕"
	}
	p := h.job.Permit(ctx, command)
	if p.Reason == "" {
		p.Reason = map[bool]string{true: "TealPrint 允許", false: "TealPrint 拒絕"}[p.OK]
	}
	return p.OK, p.Reason
}

// inside resolves a path in the project: no way out (no "..", no links or
// junctions leading out), and never into .git.
func (h *hooks) inside(p string) (string, error) {
	full := p
	if !filepath.IsAbs(full) {
		full = filepath.Join(h.root, full)
	}
	full = filepath.Clean(full)
	rel, err := filepath.Rel(h.root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%s 在專案資料夾以外，TealPrint 不允許", p)
	}
	rel = filepath.ToSlash(rel)
	if rel == ".git" || strings.HasPrefix(rel, ".git/") {
		return "", errors.New("不能碰 .git（Git 由 TealPrint 管理）")
	}
	// Links and junctions: the part that exists must still be in the project.
	realRoot, err := filepath.EvalSymlinks(h.root)
	if err != nil {
		realRoot = h.root
	}
	for cur := full; ; cur = filepath.Dir(cur) {
		if _, err := os.Lstat(cur); err == nil {
			real, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", fmt.Errorf("%s 無法確認位置，TealPrint 不允許", p)
			}
			r, err := filepath.Rel(realRoot, real)
			if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
				return "", fmt.Errorf("%s 經由連結指到專案以外，TealPrint 不允許", p)
			}
			break
		}
		if cur == filepath.Dir(cur) || cur == h.root {
			break
		}
	}
	if rel == "." {
		return "", nil
	}
	return rel, nil
}

// afterTool hands over what the user said, and reminds to mark changed files.
func (h *hooks) afterTool(tool string, input json.RawMessage) any {
	var notes []string
	if writeTools[tool] {
		var m map[string]any
		json.Unmarshal(input, &m)
		if p, _ := m[fileTools[tool]].(string); p != "" {
			if rel, err := h.inside(p); err == nil && rel != "" {
				notes = append(notes, "記得用 mcp__"+HandsServer+"__mark 把 "+rel+" 的改動標記到積木。")
			}
		}
	}
	if said := h.said(); said != "" {
		notes = append(notes, said)
	}
	if len(notes) == 0 {
		return map[string]any{}
	}
	return map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PostToolUse", "additionalContext": strings.Join(notes, "\n")}}
}

// said is what the user said since the last turn, as text.
func (h *hooks) said() string {
	if h.job.Inbox == nil {
		return ""
	}
	var lines []string
	for _, m := range h.job.Inbox() {
		t := strings.TrimSpace(m.Text)
		if len(m.Images) > 0 {
			t += fmt.Sprintf("（附了 %d 張圖，在 TealPrint 的對話紀錄裡）", len(m.Images))
		}
		if t != "" {
			lines = append(lines, "使用者在施工中說："+t)
		}
	}
	return strings.Join(lines, "\n")
}

// stop refuses to finish while changes are unmarked or the user just spoke.
func (h *hooks) stop(ctx context.Context) any {
	h.mu.Lock()
	defer h.mu.Unlock()
	var reasons []string
	if h.job.Unmarked != nil {
		if files := h.job.Unmarked(ctx); len(files) > 0 {
			reasons = append(reasons, "這些改動還沒標記到積木："+strings.Join(files, "、")+"。請用 mcp__"+HandsServer+"__mark 標記（每個改動都要標記，這是 TealPrint 的鐵則）。")
		}
	}
	if said := h.said(); said != "" {
		reasons = append(reasons, said)
	}
	// A builder that keeps failing the same check would loop forever; TealPrint
	// lists what is still unmarked in the result instead.
	if len(reasons) == 0 || h.stops >= 5 {
		return map[string]any{}
	}
	h.stops++
	return map[string]any{"decision": "block", "reason": strings.Join(reasons, "\n")}
}

type markInput struct {
	Paths  []string `json:"paths" jsonschema:"改動的檔案路徑（專案裡的相對路徑）"`
	Blocks []string `json:"blocks" jsonschema:"這些改動屬於哪些積木（積木 id）；被幾個功能包含就全部標上"`
	Label  string   `json:"label,omitempty" jsonschema:"用一句白話說明這個改動做了什麼（給使用者看）"`
	Note   string   `json:"note,omitempty" jsonschema:"說明（選填）"`
}

type askUserInput struct {
	Text    string   `json:"text" jsonschema:"要問使用者的問題"`
	Options []string `json:"options" jsonschema:"選項（使用者也可以自己輸入）"`
}

type mismatchInput struct {
	Block    string `json:"block" jsonschema:"積木 id"`
	Reason   string `json:"reason,omitempty" jsonschema:"哪裡不符合工作文檔"`
	Conforms bool   `json:"conforms,omitempty" jsonschema:"已經符合：取消標記"`
}

func result(text string, isErr bool) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}, IsError: isErr}, nil, nil
}

// tools are this construction's own tools: marking, asking the user, and the
// not-conforming mark — the same ones the built-in builder has.
func (h *hooks) tools() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: HandsServer, Version: "1"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "mark", Description: "把檔案的改動標記到積木。每個實際改動都必須標記；同一個改動被幾個功能包含，就把它們都標上。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, in markInput) (*mcp.CallToolResult, any, error) {
			msg, err := h.mark(in)
			if err != nil {
				return result(err.Error(), true)
			}
			return result(msg, false)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "ask_user", Description: "需要使用者決定時，用選項問；施工會暫停到使用者回答。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, in askUserInput) (*mcp.CallToolResult, any, error) {
			if h.job.Ask == nil {
				return result("這次施工不能問使用者", true)
			}
			answer, err := h.job.Ask(ctx, build.Ask{Text: in.Text, Options: in.Options})
			if err != nil {
				return result(err.Error(), true)
			}
			return result("使用者回答："+answer, false)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "doc_mismatch", Description: "標記某個功能還不符合工作文檔並寫出哪裡不符；做到符合後用 conforms=true 取消。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, in mismatchInput) (*mcp.CallToolResult, any, error) {
			if h.job.Conform == nil {
				return result("這次施工不能標記文檔符合與否", true)
			}
			reason := in.Reason
			if in.Conforms {
				reason = ""
			} else if strings.TrimSpace(reason) == "" {
				return result("請寫出哪裡不符合文檔", true)
			}
			if err := h.job.Conform(ctx, in.Block, reason); err != nil {
				return result(err.Error(), true)
			}
			return result("已記下", false)
		})
	return s
}

// mark records the changes to files as marks on blocks: what changed since
// the construction began (a diff, the new content, or what was deleted).
func (h *hooks) mark(in markInput) (string, error) {
	if len(in.Paths) == 0 || len(in.Blocks) == 0 {
		return "", errors.New("請給檔案路徑與積木 id")
	}
	known := map[string]bool{}
	for _, b := range h.job.Blocks {
		known[b.ID] = true
	}
	for _, b := range in.Blocks {
		if len(known) > 0 && !known[b] {
			return "", fmt.Errorf("沒有 id 是 %s 的積木（積木 id 在任務裡）", b)
		}
	}
	var done []string
	for _, p := range in.Paths {
		rel, err := h.inside(p)
		if err != nil {
			return "", err
		}
		if rel == "" {
			return "", errors.New("請標記檔案，不是整個專案")
		}
		var before []byte
		existed := false
		if h.job.Before != nil {
			before, existed = h.job.Before(rel)
		}
		after, err := os.ReadFile(filepath.Join(h.root, filepath.FromSlash(rel)))
		exists := err == nil
		m := &build.Mark{Path: rel, Label: in.Label, Note: in.Note}
		switch {
		case !existed && exists:
			m.Op, m.Detail = build.OpAdd, string(after)
		case existed && !exists:
			m.Op, m.Detail = build.OpDelete, string(before)
		case existed && exists:
			if bytes.Equal(before, after) {
				return "", fmt.Errorf("%s 這次施工沒有改動", rel)
			}
			m.Op, m.Detail = build.OpModify, build.LineDiff(rel, string(before), string(after))
		default:
			return "", fmt.Errorf("%s 不存在", rel)
		}
		h.report(build.Action{Kind: "mark", Blocks: in.Blocks, Mark: m})
		done = append(done, rel)
	}
	return "已標記：" + strings.Join(done, "、"), nil
}

// RunHook is the hook client Claude Code runs ("<core> builder-hook <url> <secret>"):
// it hands the hook input to TealPrint and prints the decision. When TealPrint
// cannot be reached, the tool call is refused (exit 2): no decision, no action.
func RunHook(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, "TealPrint：hook 缺少位址，已拒絕")
		return 2
	}
	body, err := io.ReadAll(stdin)
	if err != nil {
		fmt.Fprintln(stderr, "TealPrint：讀不到 hook 的輸入，已拒絕")
		return 2
	}
	req, err := http.NewRequest("POST", strings.TrimSuffix(args[0], "/")+"/hook", bytes.NewReader(body))
	if err != nil {
		fmt.Fprintln(stderr, "TealPrint：", err)
		return 2
	}
	req.Header.Set(SecretHeader, args[1])
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 24 * time.Hour}).Do(req)
	if err != nil {
		fmt.Fprintln(stderr, "TealPrint 無法判定這個動作，已拒絕：", err)
		return 2
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(stderr, "TealPrint 拒絕了這個動作：", strings.TrimSpace(string(out)))
		return 2
	}
	stdout.Write(out)
	return 0
}
