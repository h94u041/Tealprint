package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/llm"
)

type replies struct {
	turns []llm.Response
	seen  []llm.Request
}

func (r *replies) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	r.seen = append(r.seen, req)
	if len(r.turns) == 0 {
		return llm.Response{Text: "（沒有了）"}, nil
	}
	resp := r.turns[0]
	r.turns = r.turns[1:]
	return resp, nil
}

func use(id, name string, input map[string]any) llm.Response {
	raw, _ := json.Marshal(input)
	return llm.Response{ToolCalls: []llm.ToolCall{{ID: id, Name: name, Input: raw}}}
}

// Reading a page and searching go through TealPrint's permission first, and
// come back as text.
func TestWebFetchAndSearch(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/html/" {
			if r.URL.Query().Get("q") != "three.js 安裝" {
				t.Errorf("query %q", r.URL.Query().Get("q"))
			}
			w.Write([]byte(`<div class="result"><a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fthreejs.org%2Fdocs%2F&amp;rut=x">three.js <b>docs</b></a>
<a class="result__snippet" href="#">How to <b>install</b> three.js</a></div>`))
			return
		}
		w.Write([]byte(`<html><head><title>x</title><style>p{}</style></head><body><script>alert(1)</script><h1>安裝</h1><p>npm install three &amp; vite</p></body></html>`))
	}))
	defer site.Close()
	searchURL = site.URL + "/html/"

	var asked []string
	allowNet := true
	w := &workspace{root: t.TempDir(), permit: func(_ context.Context, command string) build.Permission {
		asked = append(asked, command)
		return build.Permission{OK: allowNet, Reason: "使用者不允許連網路"}
	}}
	ctx := context.Background()

	page, err := w.webFetch(ctx, json.RawMessage(`{"url":"`+site.URL+`/docs"}`))
	if err != nil || !strings.Contains(page, "安裝") || !strings.Contains(page, "npm install three & vite") || strings.Contains(page, "alert") || strings.Contains(page, "p{}") {
		t.Fatalf("page = %q, %v", page, err)
	}
	found, err := w.webSearch(ctx, json.RawMessage(`{"query":"three.js 安裝"}`))
	if err != nil || !strings.Contains(found, "three.js docs") || !strings.Contains(found, "https://threejs.org/docs/") || !strings.Contains(found, "How to install three.js") {
		t.Fatalf("search = %q, %v", found, err)
	}
	if len(asked) != 2 || !strings.HasPrefix(asked[0], "curl "+site.URL) {
		t.Fatalf("asked %q", asked)
	}

	allowNet = false
	if _, err := w.webFetch(ctx, json.RawMessage(`{"url":"`+site.URL+`/docs"}`)); err == nil || !strings.Contains(err.Error(), "不允許") {
		t.Fatalf("a refused fetch went out: %v", err)
	}
	if _, err := w.webFetch(ctx, json.RawMessage(`{"url":"file:///etc/passwd"}`)); err == nil {
		t.Fatal("a file URL was read")
	}
}

// A subagent reads, cannot change anything, and only its conclusion returns.
func TestTaskSubagent(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "game.js"), []byte("const speed = 9.8;\n"), 0o644)
	m := &replies{turns: []llm.Response{
		use("1", "read_file", map[string]any{"path": "game.js"}),
		use("2", "write_file", map[string]any{"path": "game.js", "content": "x"}),
		use("3", "report", map[string]any{"conclusion": "速度在 game.js 第 1 行：9.8"}),
	}}
	b := &Builder{LLM: m}
	w := &workspace{root: root, shell: defaultShell, marked: map[string]string{}}
	var actions []build.Action
	out, err := b.task(context.Background(), w, json.RawMessage(`{"description":"找速度","prompt":"速度設定在哪裡？"}`), func(a build.Action) { actions = append(actions, a) })
	if err != nil || !strings.Contains(out, "game.js 第 1 行") || !strings.Contains(out, "子代理「找速度」") {
		t.Fatalf("out = %q, %v", out, err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "game.js")); string(data) != "const speed = 9.8;\n" {
		t.Fatalf("the subagent changed a file: %q", data)
	}
	// It saw the file, and was told it cannot write.
	second := m.seen[1].Messages
	if r := second[len(second)-1].Results[0]; !strings.Contains(r.Content, "9.8") {
		t.Fatalf("read result %+v", r)
	}
	third := m.seen[2].Messages
	if r := third[len(third)-1].Results[0]; !r.IsError || !strings.Contains(r.Content, "只能讀") {
		t.Fatalf("write result %+v", r)
	}
	for _, tool := range m.seen[0].Tools {
		if tool.Name == "write_file" || tool.Name == "run_command" || tool.Name == "task" {
			t.Fatalf("the subagent was offered %s", tool.Name)
		}
	}
	if len(actions) == 0 {
		t.Fatal("the subagent's steps were not shown")
	}
}
