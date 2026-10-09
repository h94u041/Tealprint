// Package agent is TealPrint's built-in coding agent (spec 7): a Builder
// capability that writes code through whichever model the user configured,
// using tools to read, edit, search and run commands inside the project, and
// the harness's own tools (over MCP) to read the blueprint and raise questions.
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"tealprint/internal/build"
	"tealprint/internal/events"
	"tealprint/internal/hands"
	"tealprint/internal/llm"
)

// Completer is the LLM Gateway.
type Completer interface {
	Complete(ctx context.Context, req llm.Request) (llm.Response, error)
}

// Builder runs the agent loop.
type Builder struct {
	LLM Completer
	// MaxTurns bounds one attempt (default 150 model calls).
	MaxTurns int
	// MaxTokens per model call (default 32000).
	MaxTokens int64
	// Shell turns a command line into argv (default: cmd /C on Windows, sh -c elsewhere).
	Shell func(command string) []string
}

// Name implements build.Builder.
func (*Builder) Name() string { return "TealPrint agent" }

// Actor is the identity its changes are recorded under.
func (*Builder) Actor() string { return events.ActorAgent }

func system() string {
	shell := "sh"
	if runtime.GOOS == "windows" {
		shell = "Windows cmd.exe"
	}
	return `你是 TealPrint 的施工者：在使用者批准的範圍內修改專案的程式碼。
TealPrint 是 AI 工程 harness：積木圖記錄每個功能與它對應的程式碼，你的每個動作都會被記錄，結果由使用者確認。

工作方式：
- 先了解再動手：用 get_task_context、list_files、read_file、search 看清楚相關程式碼與慣例。
- 只做任務要求的事；修改要符合周圍程式碼的寫法與命名。
- 修改既有檔案用 edit_file（先 read_file 確認原文）；新檔案用 write_file。
- 鐵則：每個實際改動（新增、修改、刪除檔案，安裝或卸載套件，產生程式碼等）都要用 blocks 標記屬於哪些積木，積木才看得到實際做了什麼。同一個改動被幾個功能包含（例如共用的設定、共用的套件），就把那些積木都標上：之後移除其中一個積木時，TealPrint 會知道這部分仍被其他功能使用。不確定屬於哪個積木時，用最接近的積木並在 finish 說明，或用 raise_blueprint_gap 提出。
- 你的每個指令都要先經過 TealPrint 的允許：會改 Git 歷史、碰專案以外或 TealPrint 自己的資料、讀密鑰的指令一律不允許；安裝套件、連網路、不認得的指令要使用者同意（會等使用者回答）。被拒絕時換別的做法，做不到就用 raise_decision_required 說明。
- 發現顏色、物理屬性、數值、開關等使用者會想調整的設定時，用 declare_parameter 宣告，使用者就能在積木的參數頁直接改。
- 用 run_command 建置與執行測試，確認改動能用（指令在 ` + shell + ` 執行，工作目錄是專案根目錄）。
- 需求有歧義、有好幾種合理做法時，不要自己猜：用 ask_user 以選項問使用者並等回答；需要積木圖上沒有的東西時用 raise_blueprint_gap 提出。
- 使用者可能在你施工時插話（訊息開頭是【使用者在施工中說】），以使用者說的為準。
- 不要為了讓測試通過而刪改測試，除非測試本身和這次的完成條件矛盾（這時要提出 decision）。
- 完成時呼叫 finish，用繁體中文說明做了什麼、怎麼驗證的、還有什麼沒做。`
}

// Build implements build.Builder.
func (b *Builder) Build(ctx context.Context, job build.Job, on func(build.Action)) (build.Outcome, error) {
	if b.LLM == nil {
		return build.Outcome{}, fmt.Errorf("agent: no LLM configured")
	}
	maxTurns, maxTokens := b.MaxTurns, b.MaxTokens
	if maxTurns <= 0 {
		maxTurns = 150
	}
	if maxTokens <= 0 {
		maxTokens = 32000
	}
	shell := b.Shell
	if shell == nil {
		shell = defaultShell
	}
	ws := &workspace{root: job.Root, shell: shell, blocks: job.Blocks, on: on, unmarked: map[string]string{}, marked: map[string]string{},
		permit: job.Permit, env: job.Env, declare: job.Declare, conform: job.Conform}
	if ws.env == nil {
		ws.env = hands.Env()
	}

	tools := append([]llm.Tool(nil), localTools...)
	harness := map[string]bool{}
	if job.MCPURL != "" {
		session, err := connect(ctx, job)
		if err != nil {
			return build.Outcome{}, fmt.Errorf("agent: connect to the harness tools: %w", err)
		}
		defer session.Close()
		listed, err := session.ListTools(ctx, &mcp.ListToolsParams{})
		if err != nil {
			return build.Outcome{}, fmt.Errorf("agent: list harness tools: %w", err)
		}
		for _, t := range listed.Tools {
			var schema map[string]any
			raw, _ := json.Marshal(t.InputSchema)
			json.Unmarshal(raw, &schema)
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, llm.Tool{Name: t.Name, Description: t.Description, Schema: schema})
			harness[t.Name] = true
		}
		ws.harness = session
	}

	msgs := []llm.Message{{Role: "user", Text: job.Prompt + blockList(job.Blocks)}}
	// absorb puts what the user said during the work into the user turn about
	// to be sent (never into one already sent: history stays as it was).
	absorb := func() bool {
		if job.Inbox == nil {
			return false
		}
		said := job.Inbox()
		if len(said) == 0 {
			return false
		}
		last := &msgs[len(msgs)-1]
		if last.Role != "user" {
			msgs = append(msgs, llm.Message{Role: "user"})
			last = &msgs[len(msgs)-1]
		}
		for _, m := range said {
			note := "【使用者在施工中說】" + m.Text
			if last.Text != "" {
				note = last.Text + "\n\n" + note
			}
			last.Text = note
			last.Images = append(last.Images, m.Images...)
		}
		return true
	}
	for turn := 0; turn < maxTurns; turn++ {
		absorb()
		effort, model := "high", "" // coding is intelligence-sensitive
		if job.Tuning != nil {
			if e, m := job.Tuning(); e != "" || m != "" {
				if e != "" {
					effort = e
				}
				model = m
			}
		}
		resp, err := b.LLM.Complete(ctx, llm.Request{
			Task: llm.TaskBuild, System: system(), Messages: msgs, Tools: tools,
			MaxTokens: maxTokens, Effort: effort, Model: model,
		})
		if err != nil {
			return build.Outcome{}, err
		}
		u := resp.Usage
		on(build.Action{Kind: "usage", Usage: &u, Model: resp.Model})
		if t := strings.TrimSpace(resp.Text); t != "" {
			on(build.Action{Kind: "text", Summary: t, Detail: t})
		}
		msgs = append(msgs, llm.Message{Role: "assistant", Text: resp.Text, ToolCalls: resp.ToolCalls, Native: resp.Native})
		if len(resp.ToolCalls) == 0 {
			if resp.StopReason == "max_tokens" || resp.StopReason == "length" {
				msgs = append(msgs, llm.Message{Role: "user", Text: "輸出被截斷了，請繼續；完成時呼叫 finish。"})
				continue
			}
			// The user said something meanwhile: that comes first.
			if absorb() {
				continue
			}
			return build.Outcome{Summary: resp.Text}, nil
		}

		var results []llm.ToolResult
		summary, finished := "", false
		for _, call := range resp.ToolCalls {
			on(build.Action{Kind: "tool", Tool: call.Name, Summary: describe(call)})
			var (
				out    string
				images []llm.Image
				err    error
			)
			switch {
			case call.Name == "finish" && len(ws.unmarked) > 0:
				// The iron rule: nothing is left unmarked.
				err = fmt.Errorf("還有沒標記積木的變更：%s；請用 mark 標記後再結束", strings.Join(sortedKeys(ws.unmarked), "、"))
			case call.Name == "finish":
				var in struct {
					Summary string `json:"summary"`
				}
				json.Unmarshal(call.Input, &in)
				summary, finished, out = in.Summary, true, "已結束"
			case call.Name == "ask_user":
				out, err = askUser(ctx, job, call.Input)
			case call.Name == "read_file" && ws.isImage(call.Input):
				out, images, err = ws.readImage(call.Input)
			case harness[call.Name]:
				out, err = ws.callHarness(ctx, call)
			default:
				out, err = ws.run(ctx, call.Name, call.Input)
			}
			if err != nil {
				on(build.Action{Kind: "error", Tool: call.Name, Summary: err.Error(), Detail: err.Error()})
				results = append(results, llm.ToolResult{CallID: call.ID, Content: err.Error(), IsError: true})
				continue
			}
			on(build.Action{Kind: "result", Tool: call.Name, Summary: firstLine(out), Detail: out, Images: images})
			results = append(results, llm.ToolResult{CallID: call.ID, Content: out, Images: images})
		}
		msgs = append(msgs, llm.Message{Role: "user", Results: results})
		if finished {
			return build.Outcome{Summary: summary}, nil
		}
	}
	return build.Outcome{Summary: fmt.Sprintf("超過 %d 回合還沒完成，已停止", maxTurns), Failed: true}, nil
}

// describe is the one-line record of a tool call for the action stream.
func describe(call llm.ToolCall) string {
	var in map[string]any
	json.Unmarshal(call.Input, &in)
	for _, k := range []string{"command", "path", "pattern", "text", "summary", "message"} {
		if v, ok := in[k].(string); ok && v != "" {
			return v
		}
	}
	if _, ok := in["path"]; ok || call.Name == "list_files" {
		return "（專案根目錄）"
	}
	return string(call.Input)
}

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// connect opens the harness's MCP endpoint with the job's builder token.
func connect(ctx context.Context, job build.Job) (*mcp.ClientSession, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "tealprint-agent", Version: "1"}, nil)
	return client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   job.MCPURL,
		HTTPClient: &http.Client{Transport: bearer{job.MCPToken}},
	}, nil)
}

func (w *workspace) callHarness(ctx context.Context, call llm.ToolCall) (string, error) {
	res, err := w.harness.CallTool(ctx, &mcp.CallToolParams{Name: call.Name, Arguments: call.Input})
	if err != nil {
		return "", err
	}
	var parts []string
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, t.Text)
		}
	}
	text := clip(strings.Join(parts, "\n"))
	if res.IsError {
		return "", fmt.Errorf("%s", text)
	}
	return text, nil
}

// blockList tells the agent which blocks it can mark changes with.
func blockList(blocks []build.BlockRef) string {
	if len(blocks) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n## 可以標記的積木（blocks 填 id）\n")
	for _, r := range blocks {
		scope := ""
		if r.InScope {
			scope = "【這次的範圍】"
		}
		name := r.Name
		if r.Area != "" {
			name = r.Area + " › " + r.Name
		}
		fmt.Fprintf(&b, "- %s %s%s", r.ID, scope, name)
		if len(r.Paths) > 0 {
			fmt.Fprintf(&b, "（%s）", strings.Join(r.Paths, "、"))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// askUser is the ask_user tool: a question with options; it waits for the answer.
func askUser(ctx context.Context, job build.Job, input json.RawMessage) (string, error) {
	var q build.Ask
	if err := json.Unmarshal(input, &q); err != nil || strings.TrimSpace(q.Text) == "" {
		return "", fmt.Errorf("ask_user 要有 text")
	}
	if job.Ask == nil {
		return "", fmt.Errorf("這次施工沒有使用者可以問，請自行做最保守的選擇並在 finish 說明")
	}
	answer, err := job.Ask(ctx, q)
	if err != nil {
		return "", err
	}
	return "使用者回答：" + answer, nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	if len(line) > 200 {
		line = line[:200] + "…"
	}
	return line
}
