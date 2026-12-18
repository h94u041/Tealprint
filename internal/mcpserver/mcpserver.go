// Package mcpserver is the MCP endpoint builders use while constructing
// (spec 12): they read the blueprint, and when something is missing or
// unclear they raise it instead of guessing (spec 4.18, 4.19). Everything a
// builder creates here is provisional until the user confirms it.
package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/h94u041/tig"
	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/verify"
)

// Deps are what the endpoint needs from the core.
type Deps struct {
	Project func(ctx context.Context, projectID string) (build.Project, error)
	// Active is the construction a token's builder works for (several can
	// run at once), or the project's running one.
	Active func(projectID, token string) (string, bool)
	active func() (string, bool)
}

// Mount serves MCP at /v1/projects/{pid}/mcp, behind the API's token check.
func Mount(s *api.Server, deps Deps) {
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		pid, token := r.PathValue("pid"), api.TokenOf(r)
		d := deps
		d.active = func() (string, bool) { return deps.Active(pid, token) }
		return newServer(pid, api.ActorOf(r), d)
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	s.Handle("/v1/projects/{pid}/mcp", api.ProjectScoped, handler.ServeHTTP)
}

type askInput struct {
	Text    string   `json:"text" jsonschema:"問題，或缺少的東西"`
	Options []string `json:"options" jsonschema:"可能的選項或做法"`
}

type definitionInput struct {
	Term    string   `json:"term" jsonschema:"名詞"`
	Meaning string   `json:"meaning" jsonschema:"它在這個專案裡的意思"`
	Aliases []string `json:"aliases,omitempty" jsonschema:"同一個東西的其他叫法（例如英文名稱、程式碼裡的名稱）"`
}

type noteInput struct {
	Text string `json:"text" jsonschema:"值得記住的工程事實"`
}

type progressInput struct {
	Message string `json:"message" jsonschema:"做了什麼"`
}

type verificationInput struct {
	Title       string          `json:"title" jsonschema:"驗證的名稱，例如「打開遊戲看方塊能轉」"`
	Kind        string          `json:"kind" jsonschema:"command（跑完看成功或失敗）、service（啟動後持續執行，起來後在瀏覽器打開 open）、app（自己有視窗的程式）、open（不執行，只打開網址或專案裡的檔案）或 steps（使用者照著操作的步驟）"`
	Command     string          `json:"command,omitempty" jsonschema:"command、service 與 app 要執行的一行指令（在專案根目錄執行，照施工者之手的規則）"`
	Interactive bool            `json:"interactive,omitempty" jsonschema:"command 要使用者打字互動時設 true：會在獨立的命令列視窗執行"`
	Open        string          `json:"open,omitempty" jsonschema:"要打開的網址（http://localhost:5173）或專案裡的檔案；service 起來後打開，open 直接打開"`
	Where       string          `json:"where" jsonschema:"一句話告訴使用者去哪裡看、看到什麼才算對"`
	Requires    []verifyRequire `json:"requires,omitempty" jsonschema:"執行前需要先有的東西（工具、套件、瀏覽器…）；使用者點驗證時 TealPrint 會先檢查，缺了就帶使用者安裝"`
	Steps       []verifyStep    `json:"steps,omitempty" jsonschema:"steps 的操作步驟"`
	Principle   string          `json:"principle,omitempty" jsonschema:"一句話說明背後的實現原理"`
}

type verifyStep struct {
	Do     string `json:"do" jsonschema:"要做什麼"`
	Expect string `json:"expect" jsonschema:"應該看到什麼"`
}

type verifyRequire struct {
	What    string `json:"what" jsonschema:"需要什麼，例如「Node.js 18 以上」「專案的套件」"`
	Check   string `json:"check" jsonschema:"檢查有沒有的一行指令，成功（結束代碼 0）就是有，例如 node --version"`
	Install string `json:"install,omitempty" jsonschema:"安裝的一行指令，例如 npm install（可省略）"`
	How     string `json:"how,omitempty" jsonschema:"使用者自己安裝的方法或下載網址（沒有安裝指令時一定要寫）"`
}

func text(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
}

func failure(err error) (*mcp.CallToolResult, any, error) {
	r := text(err.Error())
	r.IsError = true
	return r, nil, nil
}

func newServer(pid, actor string, deps Deps) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "tealprint", Version: "1"}, nil)
	project := func(ctx context.Context) (build.Project, error) { return deps.Project(ctx, pid) }

	mcp.AddTool(s, &mcp.Tool{Name: "get_task_context", Description: "取得這次施工的完整任務：這次的集合（文句、hashid、檔案）、完成條件、必須遵守的記憶與名詞。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			p, err := project(ctx)
			if err != nil {
				return failure(err)
			}
			cs, ok := deps.active()
			if !ok {
				return failure(fmt.Errorf("目前沒有進行中的施工"))
			}
			task, _ := build.TaskPrompt(p, cs)
			return text(task), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "relation_set", Description: "從文句、hashid 或檔案出發，查它們對到的文句、hashid 與檔案（往外一步）。需要集合以外的關聯時用它，不用通讀專案。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, in tig.SetInput) (*mcp.CallToolResult, any, error) {
			p, err := project(ctx)
			if err != nil {
				return failure(err)
			}
			rel := build.Relations(ctx, p)
			if rel == nil {
				return text("主文檔還沒有內容，還沒有關聯。"), nil, nil
			}
			raw, err := json.MarshalIndent(rel.Set(in), "", "  ")
			if err != nil {
				return failure(err)
			}
			return text(string(raw)), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "get_definitions", Description: "取得名詞表。只用這些名詞的這個意思；需要新名詞時用 propose_definition。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			p, err := project(ctx)
			if err != nil {
				return failure(err)
			}
			var lines []string
			p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
				for _, n := range g.Nodes() {
					if n.Type == "Definition" {
						state := ""
						if n.Provisional {
							state = "（提案中）"
						}
						alias := ""
						if as, _ := n.Attrs["aliases"].([]any); len(as) > 0 {
							alias = fmt.Sprintf("（別名：%v）", as)
						}
						lines = append(lines, fmt.Sprintf("%v%s：%v%s", n.Attrs["name"], state, n.Attrs["meaning"], alias))
					}
				}
			})
			if len(lines) == 0 {
				return text("（名詞表是空的）"), nil, nil
			}
			return text(strings.Join(lines, "\n")), nil, nil
		})

	ask := func(kind string) func(context.Context, *mcp.CallToolRequest, askInput) (*mcp.CallToolResult, any, error) {
		return func(ctx context.Context, _ *mcp.CallToolRequest, in askInput) (*mcp.CallToolResult, any, error) {
			p, err := project(ctx)
			if err != nil {
				return failure(err)
			}
			qid := ids.New()
			attrs := map[string]any{"kind": kind, "text": in.Text, "options": in.Options, "status": "open"}
			cs, active := deps.active()
			if active {
				attrs["changeSet"] = cs
			}
			cmds := []engine.Command{command(engine.CreateNode, 0, map[string]any{"id": qid, "type": "Question", "attrs": attrs})}
			if active {
				cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "asks_about", "from": qid, "to": cs}))
			}
			if _, err := p.Engine.Execute(ctx, actor, cmds); err != nil {
				return failure(err)
			}
			return text("已經提出，使用者會在 TealPrint 裡回答。這個問題的答案確定之前，不要自行決定；先做不受影響的部分。"), nil, nil
		}
	}
	mcp.AddTool(s, &mcp.Tool{Name: "raise_blueprint_gap", Description: "積木圖缺少需要的東西時使用：說明缺什麼，列出可能的做法。不要自己發明新的抽象。"}, ask("gap"))
	mcp.AddTool(s, &mcp.Tool{Name: "raise_decision_required", Description: "需求有不只一種合理理解時使用：說明歧義並列出選項，由使用者決定。"}, ask("decision"))

	mcp.AddTool(s, &mcp.Tool{Name: "propose_definition", Description: "需要一個名詞表裡沒有的名詞時，先提出它的定義（使用者確認前是暫定）。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, in definitionInput) (*mcp.CallToolResult, any, error) {
			p, err := project(ctx)
			if err != nil {
				return failure(err)
			}
			cmd := command(engine.CreateNode, 0, map[string]any{"type": "Definition", "attrs": map[string]any{"name": in.Term, "meaning": in.Meaning, "aliases": in.Aliases}})
			if _, err := p.Engine.Execute(ctx, actor, []engine.Command{cmd}); err != nil {
				return failure(err)
			}
			return text("已提出，使用者確認前是暫定。"), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "add_note", Description: "記下值得記住的工程事實（會成為待確認的記憶，被沿用且沒有異議才晉升）。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, in noteInput) (*mcp.CallToolResult, any, error) {
			p, err := project(ctx)
			if err != nil {
				return failure(err)
			}
			nid := ids.New()
			cmds := []engine.Command{command(engine.CreateNode, 0, map[string]any{"id": nid, "type": "Note", "attrs": map[string]any{"text": in.Text}})}
			if _, err := p.Engine.Execute(ctx, actor, cmds); err != nil {
				return failure(err)
			}
			return text("已記下（待確認）。"), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "report_progress", Description: "簡短回報做了什麼。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, in progressInput) (*mcp.CallToolResult, any, error) {
			p, err := project(ctx)
			if err != nil {
				return failure(err)
			}
			cs, _ := deps.active()
			raw, _ := json.Marshal(map[string]any{"changeSet": cs, "message": in.Message})
			p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "BuilderReported", Stream: events.StreamAction, Actor: actor, Payload: raw}})
			return text("收到。"), nil, nil
		})

	// A verification (spec 28): how you check what was just built yourself.
	// It belongs to the construction going on; its command is checked against
	// the hands rules now, and again (asking you if needed) when you run it.
	mcp.AddTool(s, &mcp.Tool{Name: "add_verification", Description: "留下一個使用者可以親自驗證的方式：跑一個指令、啟動服務並打開網址或畫面、啟動自己有視窗的程式、打開檔案或網址、或照著操作的步驟。使用者會在 TealPrint 的「驗證」分頁一鍵執行，結果就在那一頁看（網頁、輸出、檔案）；服務由 TealPrint 啟動與管理，不要自己啟動要一直跑的程式。需要先安裝的東西寫在 requires。做出可以驗證的東西時使用。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, in verificationInput) (*mcp.CallToolResult, any, error) {
			p, err := project(ctx)
			if err != nil {
				return failure(err)
			}
			cs, ok := deps.active()
			if !ok {
				return failure(fmt.Errorf("目前沒有進行中的施工；驗證要在施工時留下"))
			}
			spec := verify.Spec{Title: in.Title, Kind: in.Kind, Command: strings.TrimSpace(in.Command), Interactive: in.Interactive, Open: strings.TrimSpace(in.Open),
				Where: in.Where, Principle: in.Principle}
			for _, st := range in.Steps {
				spec.Steps = append(spec.Steps, verify.Step{Do: st.Do, Expect: st.Expect})
			}
			for _, r := range in.Requires {
				spec.Requires = append(spec.Requires, verify.Require{What: strings.TrimSpace(r.What), Check: strings.TrimSpace(r.Check),
					Install: strings.TrimSpace(r.Install), How: strings.TrimSpace(r.How)})
			}
			if err := verify.Check(spec, p.Hands); err != nil {
				return failure(err)
			}
			raw, _ := json.Marshal(spec)
			var attrs map[string]any
			json.Unmarshal(raw, &attrs)
			attrs["name"], attrs["changeSet"] = spec.Title, cs
			vid := ids.New()
			if _, err := p.Engine.Execute(ctx, actor, []engine.Command{
				command(engine.CreateNode, 0, map[string]any{"id": vid, "type": "Verification", "attrs": attrs}),
				command(engine.CreateEdge, 0, map[string]any{"type": "verifies", "from": vid, "to": cs}),
			}); err != nil {
				return failure(err)
			}
			return text("已留下。使用者會在「驗證」分頁一鍵執行；指令照施工者之手的規則，需要時會先問使用者。"), nil, nil
		})
	return s
}

func command(typ string, rev int, payload any) engine.Command {
	raw, _ := json.Marshal(payload)
	return engine.Command{Type: typ, ExpectedRevision: rev, Payload: raw}
}
