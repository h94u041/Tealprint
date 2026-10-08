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
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
)

// Deps are what the endpoint needs from the core.
type Deps struct {
	Project func(ctx context.Context, projectID string) (build.Project, error)
	Active  func(projectID string) (string, bool)
}

// Mount serves MCP at /v1/projects/{pid}/mcp, behind the API's token check.
func Mount(s *api.Server, deps Deps) {
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return newServer(r.PathValue("pid"), api.ActorOf(r), deps)
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	s.Handle("/v1/projects/{pid}/mcp", api.ProjectScoped, handler.ServeHTTP)
}

type askInput struct {
	Text    string   `json:"text" jsonschema:"問題，或缺少的東西"`
	Options []string `json:"options" jsonschema:"可能的選項或做法"`
}

type definitionInput struct {
	Term    string `json:"term" jsonschema:"名詞"`
	Meaning string `json:"meaning" jsonschema:"它在這個專案裡的意思"`
}

type noteInput struct {
	Text   string   `json:"text" jsonschema:"值得記住的工程事實"`
	Blocks []string `json:"blocks,omitempty" jsonschema:"相關積木的 id（可省略）"`
}

type progressInput struct {
	Message string `json:"message" jsonschema:"做了什麼"`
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

	mcp.AddTool(s, &mcp.Tool{Name: "get_task_context", Description: "取得這次施工的完整任務：要改的積木、完成條件、必須遵守的記憶與名詞。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			p, err := project(ctx)
			if err != nil {
				return failure(err)
			}
			cs, ok := deps.Active(pid)
			if !ok {
				return failure(fmt.Errorf("目前沒有進行中的施工"))
			}
			task, _, _ := build.TaskPrompt(p, cs)
			return text(task), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "list_blocks", Description: "列出積木圖：每個功能積木的 id、名稱、狀態、上層與對應的程式碼。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			p, err := project(ctx)
			if err != nil {
				return failure(err)
			}
			var lines []string
			p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
				statuses, parents := g.Statuses(), g.Parents()
				code := map[string][]string{}
				for _, e := range g.Edges() {
					if e.Type == "binds" {
						if a, ok := g.Node(e.To); ok {
							code[e.From] = append(code[e.From], fmt.Sprint(a.Attrs["path"]))
						}
					}
				}
				for _, n := range g.Nodes() {
					if n.Type != "Block" {
						continue
					}
					line := fmt.Sprintf("%s\t%v\t%s", n.ID, n.Attrs["name"], statuses[n.ID])
					if p := parents[n.ID]; p != "" {
						line += "\t上層 " + p
					}
					if c := code[n.ID]; len(c) > 0 {
						line += "\t程式碼 " + strings.Join(c, ", ")
					}
					lines = append(lines, line)
				}
			})
			sort.Strings(lines)
			return text(strings.Join(lines, "\n")), nil, nil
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
						lines = append(lines, fmt.Sprintf("%v%s：%v", n.Attrs["name"], state, n.Attrs["meaning"]))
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
			cs, active := deps.Active(pid)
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
			cmd := command(engine.CreateNode, 0, map[string]any{"type": "Definition", "attrs": map[string]any{"name": in.Term, "meaning": in.Meaning}})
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
			for _, b := range in.Blocks {
				cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "about", "from": nid, "to": b}))
			}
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
			cs, _ := deps.Active(pid)
			raw, _ := json.Marshal(map[string]any{"changeSet": cs, "message": in.Message})
			p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "BuilderReported", Stream: events.StreamAction, Actor: actor, Payload: raw}})
			return text("收到。"), nil, nil
		})
	return s
}

func command(typ string, rev int, payload any) engine.Command {
	raw, _ := json.Marshal(payload)
	return engine.Command{Type: typ, ExpectedRevision: rev, Payload: raw}
}
