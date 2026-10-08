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
