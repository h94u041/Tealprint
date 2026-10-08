package anthropic_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"tealprint/capabilities/llm/anthropic"
	"tealprint/internal/llm"
)

func server(t *testing.T, stopReason string, seen *map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("X-Api-Key") != "sk-test" {
			t.Errorf("x-api-key = %q", r.Header.Get("X-Api-Key"))
		}
		if !strings.Contains(r.Header.Get("Anthropic-Beta"), "server-side-fallback-2026-07-01") {
			t.Errorf("anthropic-beta = %q", r.Header.Get("Anthropic-Beta"))
		}
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, seen)
		// The provider streams; answer with the SSE events of one message.
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(event string, data map[string]any) {
			raw, _ := json.Marshal(data)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
		}
		send("message_start", map[string]any{"type": "message_start", "message": map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-opus-5-5", "content": []any{},
			"usage": map[string]any{"input_tokens": 12, "output_tokens": 0},
		}})
		var details any
		if stopReason == "refusal" {
			details = map[string]any{"type": "refusal", "category": "cyber", "explanation": "x"}
		} else {
			send("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
			send("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": `{"ok":`}})
			send("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": `true}`}})
			send("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
		}
		send("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stopReason, "stop_sequence": nil, "stop_details": details}, "usage": map[string]any{"output_tokens": 5}})
		send("message_stop", map[string]any{"type": "message_stop"})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRequestShapeAndParsing(t *testing.T) {
	var seen map[string]any
	srv := server(t, "end_turn", &seen)
	p := anthropic.New()
	resp, err := p.Complete(context.Background(), llm.Config{BaseURL: srv.URL, Model: anthropic.DefaultModel, APIKey: "sk-test"}, llm.Request{
		System:    "sys",
		Messages:  []llm.Message{{Role: "user", Text: "hi"}},
		MaxTokens: 1000,
		Schema:    map[string]any{"type": "object", "properties": map[string]any{"ok": map[string]any{"type": "boolean"}}, "required": []string{"ok"}, "additionalProperties": false},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != `{"ok":true}` || resp.Usage.InputTokens != 12 || resp.Usage.OutputTokens != 5 || resp.Model != "claude-opus-5-5" {
		t.Fatalf("resp = %+v", resp)
	}
	if seen["model"] != "claude-opus-5-5" || seen["max_tokens"] != float64(1000) {
		t.Errorf("model/max_tokens = %v/%v", seen["model"], seen["max_tokens"])
	}
	oc, _ := seen["output_config"].(map[string]any)
	if oc["effort"] != "medium" {
		t.Errorf("effort = %v, want medium set explicitly", oc["effort"])
	}
	if f, _ := oc["format"].(map[string]any); f["type"] != "json_schema" || f["schema"] == nil {
		t.Errorf("format = %v", oc["format"])
	}
	if seen["fallbacks"] != "default" {
		t.Errorf("fallbacks = %v, want \"default\"", seen["fallbacks"])
	}
	if _, has := seen["thinking"]; has {
		t.Error("thinking must be left unset on Opus 5.5")
	}
	if strings.Contains(string(resp.RawRequest), "sk-test") {
		t.Error("raw request contains the API key")
	}
}

func TestRefusalIsAnError(t *testing.T) {
	var seen map[string]any
	srv := server(t, "refusal", &seen)
	_, err := anthropic.New().Complete(context.Background(), llm.Config{BaseURL: srv.URL, Model: anthropic.DefaultModel, APIKey: "sk-test"},
		llm.Request{Messages: []llm.Message{{Role: "user", Text: "x"}}, MaxTokens: 100})
	if !errors.Is(err, llm.ErrRefused) || !strings.Contains(err.Error(), "cyber") {
		t.Fatalf("err = %v, want ErrRefused with category", err)
	}
}

func TestNoCreditIsClassified(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits."}}`))
	}))
	defer srv.Close()
	_, err := anthropic.New().Complete(context.Background(), llm.Config{BaseURL: srv.URL, Model: anthropic.DefaultModel, APIKey: "sk-test"},
		llm.Request{Messages: []llm.Message{{Role: "user", Text: "x"}}, MaxTokens: 100})
	if llm.Code(err) != "no_credit" {
		t.Fatalf("err = %v, code %q", err, llm.Code(err))
	}
}
