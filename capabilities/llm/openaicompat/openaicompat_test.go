package openaicompat_test

import (
	"context"
	"encoding/json"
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
