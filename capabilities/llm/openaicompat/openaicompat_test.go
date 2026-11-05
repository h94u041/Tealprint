package openaicompat_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"tealprint/capabilities/llm/openaicompat"
	"tealprint/internal/llm"
)

func TestChatCompletions(t *testing.T) {
	var seen map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer or-key" {
			t.Errorf("path %s auth %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		json.NewDecoder(r.Body).Decode(&seen)
		json.NewEncoder(w).Encode(map[string]any{
			"model":   "some/model",
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "hello"}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 7, "completion_tokens": 2},
		})
	}))
	defer srv.Close()

	resp, err := openaicompat.New().Complete(context.Background(),
		llm.Config{BaseURL: srv.URL + "/api/v1/", Model: "some/model", APIKey: "or-key"},
		llm.Request{System: "sys", Messages: []llm.Message{{Role: "user", Text: "hi"}}, MaxTokens: 50, Schema: map[string]any{"type": "object"}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "hello" || resp.Usage.InputTokens != 7 || resp.Usage.OutputTokens != 2 || resp.StopReason != "stop" {
		t.Fatalf("resp = %+v", resp)
	}
	msgs := seen["messages"].([]any)
	if len(msgs) != 2 || msgs[0].(map[string]any)["role"] != "system" {
		t.Fatalf("messages = %v", msgs)
	}
	if rf, _ := seen["response_format"].(map[string]any); rf["type"] != "json_schema" {
		t.Fatalf("response_format = %v", seen["response_format"])
	}
}

// recorder is a tap that keeps the pieces it gets.
type recorder struct{ got []llm.Piece }

func (r *recorder) Begin(llm.Call)          {}
func (r *recorder) Piece(p llm.Piece)       { r.got = append(r.got, p) }
func (r *recorder) End(llm.Response, error) {}

// Streamed (spec 23): the reasoning, the reply and the tool calls go to the
// tail token by token; the answer is the same as a whole one.
func TestStreamingGoesToTheTail(t *testing.T) {
	var seen map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&seen)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, c := range []string{
			`{"model":"m","choices":[{"delta":{"reasoning":"想一"}}]}`,
			`{"model":"m","choices":[{"delta":{"reasoning":"下"}}]}`,
			`{"model":"m","choices":[{"delta":{"content":"hel"}}]}`,
			`{"model":"m","choices":[{"delta":{"content":"lo"}}]}`,
			`{"model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"read_file","arguments":""}}]}}]}`,
			`{"model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"path\":"}}]}}]}`,
			`{"model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a.go\"}"}}]},"finish_reason":"tool_calls"}]}`,
			`{"model":"m","choices":[],"usage":{"prompt_tokens":9,"completion_tokens":4}}`,
			`[DONE]`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", c)
		}
	}))
	defer srv.Close()
	tap := &recorder{}
	resp, err := openaicompat.New().Complete(llm.WithTap(context.Background(), tap), llm.Config{BaseURL: srv.URL, Model: "m", APIKey: "k"},
		llm.Request{Messages: []llm.Message{{Role: "user", Text: "hi"}}, MaxTokens: 50})
	if err != nil {
		t.Fatal(err)
	}
	if seen["stream"] != true {
		t.Errorf("not asked to stream: %v", seen)
	}
	if resp.Text != "hello" || resp.StopReason != "tool_calls" || resp.Usage.InputTokens != 9 || resp.Usage.OutputTokens != 4 || len(resp.ToolCalls) != 1 ||
		resp.ToolCalls[0].ID != "c1" || string(resp.ToolCalls[0].Input) != `{"path":"a.go"}` {
		t.Fatalf("resp = %+v", resp)
	}
	joined := map[string]string{}
	starts := 0
	for _, p := range tap.got {
		joined[p.Kind] += p.Text
		if p.Kind != "" && !p.Delta {
			starts++
		}
	}
	if joined[llm.PieceThinking] != "想一下" || joined[llm.PieceText] != "hello" || joined[llm.PieceTool] != `read_file {"path":"a.go"}` || starts != 3 {
		t.Fatalf("tail = %v (%d starts)", joined, starts)
	}
	if len(tap.got) != 9 { // one per chunk
		t.Errorf("%d pieces", len(tap.got))
	}
}

func TestErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"bad key"}`, http.StatusUnauthorized)
	}))
	defer srv.Close()
	if _, err := openaicompat.New().Complete(context.Background(), llm.Config{BaseURL: srv.URL, Model: "m", APIKey: "x"},
		llm.Request{Messages: []llm.Message{{Role: "user", Text: "hi"}}, MaxTokens: 5}); err == nil {
		t.Fatal("401 not reported")
	}
}

func TestToolCalls(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		w.Write([]byte(`{"model":"m","choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,
			"tool_calls":[{"id":"c1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.go\"}"}}]}}],
			"usage":{"prompt_tokens":1,"completion_tokens":2}}`))
	}))
	defer srv.Close()
	p := openaicompat.New()
	cfg := llm.Config{BaseURL: srv.URL, Model: "m", APIKey: "k"}
	tools := []llm.Tool{{Name: "read_file", Description: "read", Schema: map[string]any{"type": "object", "properties": map[string]any{}}}}
	msgs := []llm.Message{{Role: "user", Text: "hi"}}
	resp, err := p.Complete(context.Background(), cfg, llm.Request{Messages: msgs, Tools: tools, MaxTokens: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "c1" || string(resp.ToolCalls[0].Input) != `{"path":"a.go"}` {
		t.Fatalf("tool calls = %+v", resp.ToolCalls)
	}
	msgs = append(msgs,
		llm.Message{Role: "assistant", ToolCalls: resp.ToolCalls},
		llm.Message{Role: "user", Results: []llm.ToolResult{{CallID: "c1", Content: "package a"}}},
	)
	if _, err := p.Complete(context.Background(), cfg, llm.Request{Messages: msgs, Tools: tools, MaxTokens: 50}); err != nil {
		t.Fatal(err)
	}
	sent := bodies[1]["messages"].([]any)
	if a := sent[1].(map[string]any); a["tool_calls"] == nil || a["content"] != nil {
		t.Errorf("assistant turn = %v", a)
	}
	if tm := sent[2].(map[string]any); tm["role"] != "tool" || tm["tool_call_id"] != "c1" || tm["content"] != "package a" {
		t.Errorf("tool message = %v", tm)
	}
	if bodies[0]["max_tokens"] != float64(50) || bodies[0]["tools"] == nil {
		t.Errorf("request = %v", bodies[0])
	}
}
