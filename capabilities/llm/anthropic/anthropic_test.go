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

// recorder is a tap that keeps the pieces it gets.
type recorder struct{ got []llm.Piece }

func (r *recorder) Begin(llm.Call)          {}
func (r *recorder) Piece(p llm.Piece)       { r.got = append(r.got, p) }
func (r *recorder) End(llm.Response, error) {}

// The tail (spec 23): every stream event as it came, and the reply token by token.
func TestTheStreamGoesToTheTail(t *testing.T) {
	var seen map[string]any
	srv := server(t, "end_turn", &seen)
	tap := &recorder{}
	_, err := anthropic.New().Complete(llm.WithTap(context.Background(), tap), llm.Config{BaseURL: srv.URL, Model: anthropic.DefaultModel, APIKey: "sk-test"},
		llm.Request{Messages: []llm.Message{{Role: "user", Text: "hi"}}, MaxTokens: 100})
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for _, p := range tap.got {
		if p.Raw == "" || strings.Contains(p.Raw, "sk-test") {
			t.Errorf("raw = %q", p.Raw)
		}
		if p.Kind == llm.PieceText {
			text.WriteString(p.Text)
		}
	}
	if len(tap.got) != 7 || text.String() != `{"ok":true}` {
		t.Fatalf("%d pieces, reply %q", len(tap.got), text.String())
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

func TestToolRoundTrip(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(event string, data map[string]any) {
			raw, _ := json.Marshal(data)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
		}
		send("message_start", map[string]any{"type": "message_start", "message": map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-opus-5-5", "content": []any{},
			"usage": map[string]any{"input_tokens": 3, "output_tokens": 0},
		}})
		send("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "thinking", "thinking": "", "signature": ""}})
		send("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "signature_delta", "signature": "sig-1"}})
		send("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
		send("content_block_start", map[string]any{"type": "content_block_start", "index": 1, "content_block": map[string]any{"type": "tool_use", "id": "call_1", "name": "read_file", "input": map[string]any{}}})
		send("content_block_delta", map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]any{"type": "input_json_delta", "partial_json": `{"path":`}})
		send("content_block_delta", map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]any{"type": "input_json_delta", "partial_json": `"a.go"}`}})
		send("content_block_stop", map[string]any{"type": "content_block_stop", "index": 1})
		send("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "tool_use", "stop_sequence": nil, "stop_details": nil}, "usage": map[string]any{"output_tokens": 9}})
		send("message_stop", map[string]any{"type": "message_stop"})
	}))
	defer srv.Close()
	cfg := llm.Config{BaseURL: srv.URL, Model: anthropic.DefaultModel, APIKey: "sk-test"}
	tools := []llm.Tool{{Name: "read_file", Description: "read", Schema: map[string]any{
		"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}, "required": []string{"path"},
	}}}
	msgs := []llm.Message{{Role: "user", Text: "look at a.go"}}
	resp, err := anthropic.New().Complete(context.Background(), cfg, llm.Request{Messages: msgs, MaxTokens: 100, Tools: tools})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "read_file" || string(resp.ToolCalls[0].Input) != `{"path":"a.go"}` {
		t.Fatalf("tool calls = %+v", resp.ToolCalls)
	}
	tool := bodies[0]["tools"].([]any)[0].(map[string]any)
	if tool["name"] != "read_file" || tool["input_schema"].(map[string]any)["required"].([]any)[0] != "path" {
		t.Fatalf("tool sent = %v", tool)
	}

	msgs = append(msgs,
		llm.Message{Role: "assistant", ToolCalls: resp.ToolCalls, Native: resp.Native},
		llm.Message{Role: "user", Results: []llm.ToolResult{{CallID: "call_1", Content: "package a"}}},
	)
	if _, err := anthropic.New().Complete(context.Background(), cfg, llm.Request{Messages: msgs, MaxTokens: 100, Tools: tools}); err != nil {
		t.Fatal(err)
	}
	sent := bodies[1]["messages"].([]any)
	assistant := sent[1].(map[string]any)["content"].([]any)
	if assistant[0].(map[string]any)["type"] != "thinking" || assistant[0].(map[string]any)["signature"] != "sig-1" {
		t.Errorf("the thinking block did not come back unchanged: %v", assistant)
	}
	result := sent[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	if result["type"] != "tool_result" || result["tool_use_id"] != "call_1" {
		t.Errorf("tool result = %v", result)
	}
}

func TestImagesAndCaching(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(event string, data map[string]any) {
			raw, _ := json.Marshal(data)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
		}
		send("message_start", map[string]any{"type": "message_start", "message": map[string]any{"id": "m", "type": "message", "role": "assistant", "model": "claude-opus-5-5", "content": []any{},
			"usage": map[string]any{"input_tokens": 10, "output_tokens": 0, "cache_read_input_tokens": 900, "cache_creation_input_tokens": 50}}})
		send("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil, "stop_details": nil}, "usage": map[string]any{"output_tokens": 3}})
		send("message_stop", map[string]any{"type": "message_stop"})
	}))
	defer srv.Close()
	png := llm.Image{MediaType: "image/png", Data: []byte{0x89, 'P', 'N', 'G'}}
	resp, err := anthropic.New().Complete(context.Background(), llm.Config{BaseURL: srv.URL, Model: anthropic.DefaultModel, APIKey: "k"}, llm.Request{
		System: "sys", MaxTokens: 100,
		Tools: []llm.Tool{{Name: "read_file", Schema: map[string]any{"type": "object", "properties": map[string]any{}}}},
		Messages: []llm.Message{
			{Role: "user", Text: "看這張圖", Images: []llm.Image{png}},
			{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read_file", Input: json.RawMessage(`{}`)}}},
			{Role: "user", Results: []llm.ToolResult{{CallID: "c1", Content: "logo.png", Images: []llm.Image{png}}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Usage.CacheRead != 900 || resp.Usage.CacheWrite != 50 {
		t.Errorf("usage = %+v", resp.Usage)
	}
	if body["cache_control"] == nil {
		t.Error("an agent loop must cache the conversation")
	}
	if sys := body["system"].([]any)[0].(map[string]any); sys["cache_control"] == nil {
		t.Error("the system prompt must be cached")
	}
	msgs := body["messages"].([]any)
	first := msgs[0].(map[string]any)["content"].([]any)[0].(map[string]any)
	if first["type"] != "image" || first["source"].(map[string]any)["media_type"] != "image/png" {
		t.Errorf("user image = %v", first)
	}
	result := msgs[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	inner := result["content"].([]any)
	if result["type"] != "tool_result" || len(inner) != 2 || inner[1].(map[string]any)["type"] != "image" {
		t.Errorf("tool result with an image = %v", result)
	}
}
