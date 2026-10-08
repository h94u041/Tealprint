package mcpserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/capability"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/mcpserver"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

type oneProject struct{ rt api.Runtime }

func (o oneProject) List() []api.ProjectInfo { return []api.ProjectInfo{{ID: "p"}} }
func (o oneProject) Create(context.Context, string, string) (api.ProjectInfo, error) {
	return api.ProjectInfo{}, nil
}
func (o oneProject) Runtime(context.Context, string) (api.Runtime, error) { return o.rt, nil }

type authTransport struct{ token string }

func (a authTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+a.token)
	return http.DefaultTransport.RoundTrip(r)
}

func TestBuilderToolsAreProvisionalAndScoped(t *testing.T) {
	ctx := context.Background()
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	raw, _ := json.Marshal(map[string]any{"id": "cs", "type": "ChangeSet", "attrs": map[string]any{"goal": "g", "status": "building", "items": []any{}}})
	def, _ := json.Marshal(map[string]any{"type": "Definition", "attrs": map[string]any{"name": "Block", "meaning": "功能單位"}})
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: raw}, {Type: engine.CreateNode, Payload: def}}); err != nil {
		t.Fatal(err)
	}

	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	mcpserver.Mount(s, mcpserver.Deps{
		Project: func(context.Context, string) (build.Project, error) {
			return build.Project{ID: "p", Engine: en, Objects: st}, nil
		},
		Active: func(string) (string, bool) { return "cs", true },
	})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	token := s.IssueToken(events.ActorClaudeCode, "p")

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   srv.URL + "/v1/projects/p/mcp",
		HTTPClient: &http.Client{Transport: authTransport{token}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	tools, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 8 {
		t.Fatalf("tools = %d, want 8", len(tools.Tools))
	}

	call := func(name string, args map[string]any) string {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if res.IsError {
			t.Fatalf("%s failed: %v", name, res.Content[0].(*mcp.TextContent).Text)
		}
		return res.Content[0].(*mcp.TextContent).Text
	}
	if got := call("get_definitions", nil); !strings.Contains(got, "Block：功能單位") {
		t.Errorf("definitions = %q", got)
	}
	call("raise_blueprint_gap", map[string]any{"text": "沒有 WeaponUser 的 Contract", "options": []string{"擴充 Contract", "新增積木"}})
	call("add_note", map[string]any{"text": "傷害計算要用整數"})

	var gap, note *graph.Node
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			n := *n
			switch n.Type {
			case "Question":
				gap = &n
			case "Note":
				note = &n
			}
		}
	})
	if gap == nil || !gap.Provisional || gap.Actor != events.ActorClaudeCode || gap.Attrs["changeSet"] != "cs" {
		t.Fatalf("gap = %+v", gap)
	}
	if note == nil || !note.Provisional {
		t.Fatalf("note = %+v", note)
	}

	// A token for another project cannot reach this endpoint.
	other := s.IssueToken(events.ActorClaudeCode, "q")
	req, _ := http.NewRequest("POST", srv.URL+"/v1/projects/p/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+other)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("other project's token: status %d, want 403", resp.StatusCode)
	}
}
