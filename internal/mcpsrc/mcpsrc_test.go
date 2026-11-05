package mcpsrc_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"tealprint/internal/llm"
	"tealprint/internal/mcpsrc"
)

func TestCheck(t *testing.T) {
	ok := []mcpsrc.Source{{Name: "tig", Command: "tigprint", Args: []string{"mcp"}}, {Name: "docs", URL: "https://example.com/mcp"}}
	if err := mcpsrc.Check(ok); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]mcpsrc.Source{
		{{Name: "有空 白", URL: "https://x"}},
		{{Name: "tealprint", URL: "https://x"}},
		{{Name: "a", URL: "https://x"}, {Name: "a", Command: "x"}},
		{{Name: "a"}},
		{{Name: "a", URL: "https://x", Command: "x"}},
		{{Name: "a", URL: "file:///etc/passwd"}},
	} {
		if mcpsrc.Check(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if e := ok[0].ClaudeCode("/p"); e["type"] != "stdio" || e["cwd"] != "/p" {
		t.Fatalf("stdio entry %v", e)
	}
	if e := ok[1].ClaudeCode("/p"); e["type"] != "http" || e["url"] != "https://example.com/mcp" {
		t.Fatalf("http entry %v", e)
	}
}

// A source's tools come prefixed with its name and can be called; a source
// that does not answer is left out and said.
func TestConnectAndCall(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "fake-tig", Version: "1"}, nil)
	type in struct {
		Words string `json:"words"`
	}
	type out struct {
		Found string `json:"found"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "search", Description: "find blocks"}, func(_ context.Context, _ *mcp.CallToolRequest, a in) (*mcp.CallToolResult, out, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "found " + a.Words}}}, out{Found: a.Words}, nil
	})
	// A tool that says it changes things: builders get it, planning does not.
	mcp.AddTool(server, &mcp.Tool{Name: "start_work", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(_ context.Context, _ *mcp.CallToolRequest, a in) (*mcp.CallToolResult, out, error) {
		return nil, out{}, nil
	})
	srv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	defer srv.Close()

	ctx := context.Background()
	both := mcpsrc.Connect(ctx, t.TempDir(), []mcpsrc.Source{{Name: "tig", URL: srv.URL}}, false)
	if len(both.Tools()) != 2 {
		t.Fatalf("builders get every tool: %+v", both.Tools())
	}
	both.Close()

	set := mcpsrc.Connect(ctx, t.TempDir(), []mcpsrc.Source{
		{Name: "tig", URL: srv.URL},
		{Name: "gone", URL: "http://127.0.0.1:1/mcp"},
		{Name: "off", URL: srv.URL, Off: true},
	}, true)
	defer set.Close()
	if len(set.Failed) != 1 || !strings.HasPrefix(set.Failed[0], "gone") {
		t.Fatalf("failed: %v", set.Failed)
	}
	tools := set.Tools()
	if len(tools) != 1 || tools[0].Name != "mcp__tig__search" || !strings.Contains(tools[0].Description, "find blocks") {
		t.Fatalf("tools: %+v", tools)
	}
	if !set.Has("mcp__tig__search") || set.Has("search") {
		t.Fatal("Has")
	}
	got, err := set.Call(ctx, llm.ToolCall{Name: "mcp__tig__search", Input: json.RawMessage(`{"words":"turning"}`)})
	if err != nil || !strings.Contains(got, "found turning") {
		t.Fatalf("call: %q %v", got, err)
	}
}

// A real local source: tig's own server (`tigprint mcp`) over stdio, in a
// folder with a tig. Runs only when TEALPRINT_TIGPRINT names the binary.
func TestStdioTig(t *testing.T) {
	exe := os.Getenv("TEALPRINT_TIGPRINT")
	if exe == "" {
		t.Skip("set TEALPRINT_TIGPRINT to a tigprint binary")
	}
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "README.md"), []byte("# Demo\n\nA demo.\n"), 0o644)
	if out, err := exec.Command(exe, "-C", root, "init").CombinedOutput(); err != nil {
		t.Fatalf("init: %v %s", err, out)
	}
	ctx := context.Background()
	set := mcpsrc.Connect(ctx, root, []mcpsrc.Source{{Name: "tig", Command: exe, Args: []string{"mcp"}}}, true)
	defer set.Close()
	if len(set.Failed) > 0 || !set.Has("mcp__tig__overview") {
		t.Fatalf("failed %v, tools %d", set.Failed, len(set.Tools()))
	}
	got, err := set.Call(ctx, llm.ToolCall{Name: "mcp__tig__overview"})
	if err != nil || !strings.Contains(got, "Demo") {
		t.Fatalf("overview: %q %v", got, err)
	}
}
