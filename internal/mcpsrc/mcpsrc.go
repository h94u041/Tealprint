// Package mcpsrc connects the MCP servers a project plugs in as sources (U8):
// for example a tig's documents and footprint served by `tigprint mcp`. Their
// tools reach the builders (Claude Code through its MCP config, the built-in
// agent) and the planning conversations, as reference.
package mcpsrc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"tealprint/internal/llm"
)

// Source is one MCP server: a URL (HTTP) or a local command (stdio).
type Source struct {
	Name string `json:"name"`
	// URL is a streamable HTTP endpoint.
	URL string `json:"url,omitempty"`
	// Command and Args start a local server that speaks MCP on stdin and
	// stdout, in the project's folder.
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	// Off keeps a source listed without using it.
	Off bool `json:"off,omitempty"`
}

var (
	nameRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)
	// toolRe is what a model may call a tool.
	toolRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
)

// Reserved are the names TealPrint's own servers use.
var Reserved = map[string]bool{"tealprint": true, "tealprint-hands": true}

// Check says what is wrong with a list of sources, if anything.
func Check(list []Source) error {
	seen := map[string]bool{}
	for _, s := range list {
		switch {
		case !nameRe.MatchString(s.Name):
			return fmt.Errorf("MCP 來源的名稱只能用英文字母、數字、- 和 _（最多 32 個字）：%q", s.Name)
		case Reserved[s.Name]:
			return fmt.Errorf("MCP 來源不能叫 %q（TealPrint 自己用）", s.Name)
		case seen[s.Name]:
			return fmt.Errorf("MCP 來源的名稱重複：%q", s.Name)
		case (s.URL == "") == (s.Command == ""):
			return fmt.Errorf("MCP 來源 %q 要填網址或指令（二選一）", s.Name)
		case s.URL != "" && !strings.HasPrefix(s.URL, "http://") && !strings.HasPrefix(s.URL, "https://"):
			return fmt.Errorf("MCP 來源 %q 的網址要以 http:// 或 https:// 開頭", s.Name)
		}
		seen[s.Name] = true
	}
	return nil
}

// On returns the sources in use.
func On(list []Source) []Source {
	var out []Source
	for _, s := range list {
		if !s.Off {
			out = append(out, s)
		}
	}
	return out
}

// ClaudeCode is the entry for Claude Code's --mcp-config: its "mcpServers" value.
func (s Source) ClaudeCode(root string) map[string]any {
	if s.URL != "" {
		return map[string]any{"type": "http", "url": s.URL}
	}
	return map[string]any{"type": "stdio", "command": s.Command, "args": append([]string{}, s.Args...), "cwd": root}
}

// Prefix starts the name of every tool from a source, so it cannot be taken
// for one of TealPrint's own: mcp__<source>__<tool>, as Claude Code names them.
func Prefix(source string) string { return "mcp__" + source + "__" }

// Set is the connected sources of one job: their tools, and calling them.
type Set struct {
	tools    []llm.Tool
	sessions map[string]*mcp.ClientSession // tool name → its server
	names    map[string]string             // tool name → the server's own name for it
	open     []*mcp.ClientSession          // every connection, closed together
	// Failed are the sources that could not be reached, and why.
	Failed []string
}

// Connect opens every source in use, in the project's folder. With lookOnly
// (planning) a tool its server marks as changing things is left out. A source that
// does not answer is left out (and said in Failed), never the whole job.
func Connect(ctx context.Context, root string, list []Source, lookOnly bool) *Set {
	set := &Set{sessions: map[string]*mcp.ClientSession{}, names: map[string]string{}}
	for _, s := range On(list) {
		if err := set.add(ctx, root, s, lookOnly); err != nil {
			set.Failed = append(set.Failed, fmt.Sprintf("%s：%v", s.Name, err))
		}
	}
	return set
}

func (set *Set) add(ctx context.Context, root string, s Source, lookOnly bool) error {
	client := mcp.NewClient(&mcp.Implementation{Name: "tealprint", Version: "1"}, nil)
	var transport mcp.Transport
	if s.URL != "" {
		transport = &mcp.StreamableClientTransport{Endpoint: s.URL}
	} else {
		cmd := exec.Command(s.Command, s.Args...)
		cmd.Dir = root
		transport = &mcp.CommandTransport{Command: cmd}
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	session, err := client.Connect(cctx, transport, nil)
	if err != nil {
		return err
	}
	set.open = append(set.open, session)
	listed, err := session.ListTools(cctx, &mcp.ListToolsParams{})
	if err != nil {
		return err
	}
	for _, t := range listed.Tools {
		if lookOnly && t.Annotations != nil && !t.Annotations.ReadOnlyHint {
			continue // it says it changes things
		}
		name := Prefix(s.Name) + t.Name
		if !toolRe.MatchString(name) {
			continue // a name a model cannot call
		}
		var schema map[string]any
		raw, _ := json.Marshal(t.InputSchema)
		json.Unmarshal(raw, &schema)
		if len(schema) == 0 {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		desc := fmt.Sprintf("（MCP 來源 %s，供參考）%s", s.Name, t.Description)
		set.tools = append(set.tools, llm.Tool{Name: name, Description: desc, Schema: schema})
		set.sessions[name] = session
		set.names[name] = t.Name
	}
	return nil
}

// Tools are the sources' tools, named with their source's prefix.
func (set *Set) Tools() []llm.Tool {
	if set == nil {
		return nil
	}
	return set.tools
}

// Has says whether a tool is one of the sources'.
func (set *Set) Has(name string) bool { return set != nil && set.sessions[name] != nil }

// Call runs a source's tool and returns its text.
func (set *Set) Call(ctx context.Context, call llm.ToolCall) (string, error) {
	session := set.sessions[call.Name]
	if session == nil {
		return "", fmt.Errorf("unknown MCP tool %q", call.Name)
	}
	var args any = map[string]any{}
	if len(call.Input) > 0 {
		args = call.Input
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: set.names[call.Name], Arguments: args})
	if err != nil {
		return "", err
	}
	var parts []string
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, t.Text)
		}
	}
	text := strings.Join(parts, "\n")
	if res.IsError {
		if text == "" {
			text = "the tool failed"
		}
		return "", errors.New(text)
	}
	return text, nil
}

// Close ends every connection (a local server stops with it).
func (set *Set) Close() {
	if set == nil {
		return
	}
	for _, s := range set.open {
		s.Close()
	}
}
