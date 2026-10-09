// Package openaicompat is an LLM Provider capability for services that speak
// the OpenAI-compatible chat completions protocol, such as OpenRouter or a
// local Ollama (spec 11).
package openaicompat

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"tealprint/internal/llm"
)

// DefaultBaseURL is OpenRouter.
const DefaultBaseURL = "https://openrouter.ai/api/v1"

// Provider calls /chat/completions.
type Provider struct{ HTTP *http.Client }

// New returns the provider.
func New() *Provider { return &Provider{HTTP: &http.Client{Timeout: 10 * time.Minute}} }

// Kind implements llm.Provider.
func (*Provider) Kind() string { return "openai-compatible" }

// DefaultModel implements llm.Provider. OpenAI-compatible services have no
// common default; the model must be configured.
func (*Provider) DefaultModel() string { return "" }

type chatMessage struct {
	Role       string     `json:"role"`
	Content    any        `json:"content"` // a string, parts with images, or null
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

func text(s string) any { return s }

// withImages is a user message's content: its text and pictures as parts.
func withImages(t string, images []llm.Image) any {
	if len(images) == 0 {
		return t
	}
	var parts []map[string]any
	if t != "" {
		parts = append(parts, map[string]any{"type": "text", "text": t})
	}
	for _, img := range images {
		parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{
			"url": "data:" + img.MediaType + ";base64," + base64.StdEncoding.EncodeToString(img.Data),
		}})
	}
	return parts
}

// messages converts the conversation; tool results become "tool" messages.
func messages(req llm.Request) []chatMessage {
	var out []chatMessage
	if req.System != "" {
		out = append(out, chatMessage{Role: "system", Content: text(req.System)})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case "assistant":
			msg := chatMessage{Role: "assistant"}
			if m.Text != "" || len(m.ToolCalls) == 0 {
				msg.Content = text(m.Text)
			}
			for _, c := range m.ToolCalls {
				tc := toolCall{ID: c.ID, Type: "function"}
				tc.Function.Name, tc.Function.Arguments = c.Name, string(c.Input)
				msg.ToolCalls = append(msg.ToolCalls, tc)
			}
			out = append(out, msg)
		default:
			var pictures []llm.Image
			for _, r := range m.Results {
				content := r.Content
				if r.IsError {
					content = "ERROR: " + content
				}
				out = append(out, chatMessage{Role: "tool", ToolCallID: r.CallID, Content: text(content)})
				pictures = append(pictures, r.Images...)
			}
			// Tool messages carry text only: pictures a tool returned follow as a user message.
			if len(pictures) > 0 {
				out = append(out, chatMessage{Role: "user", Content: withImages("（上面工具讀到的圖片）", pictures)})
			}
			if m.Text != "" || len(m.Images) > 0 || len(m.Results) == 0 {
				out = append(out, chatMessage{Role: m.Role, Content: withImages(m.Text, m.Images)})
			}
		}
	}
	return out
}

// Complete implements llm.Provider.
func (p *Provider) Complete(ctx context.Context, cfg llm.Config, req llm.Request) (llm.Response, error) {
	if cfg.Model == "" {
		return llm.Response{}, fmt.Errorf("openai-compatible: no model configured")
	}
	base := strings.TrimSuffix(cfg.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	body := map[string]any{"model": cfg.Model, "messages": messages(req)}
	// OpenAI's own API only takes max_completion_tokens on current models.
	if strings.Contains(base, "api.openai.com") {
		body["max_completion_tokens"] = req.MaxTokens
	} else {
		body["max_tokens"] = req.MaxTokens
	}
	if len(req.Tools) > 0 {
		var tools []map[string]any
		for _, t := range req.Tools {
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
				"name": t.Name, "description": t.Description, "parameters": t.Schema,
			}})
		}
		body["tools"] = tools
	}
	if req.Schema != nil {
		body["response_format"] = map[string]any{
			"type":        "json_schema",
			"json_schema": map[string]any{"name": "result", "schema": req.Schema, "strict": true},
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return llm.Response{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return llm.Response{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	resp, err := p.HTTP.Do(httpReq)
	if err != nil {
		return llm.Response{RawRequest: raw}, fmt.Errorf("openai-compatible: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return llm.Response{RawRequest: raw}, err
	}
	out := llm.Response{RawRequest: raw, RawResponse: data}
	if resp.StatusCode/100 != 2 {
		msg := strings.TrimSpace(string(data))
		if f := llm.HTTPFailure(resp.StatusCode, msg); f != nil {
			return out, fmt.Errorf("%w (%d): %s", f, resp.StatusCode, msg)
		}
		return out, fmt.Errorf("openai-compatible: %d: %s", resp.StatusCode, msg)
	}
	var parsed struct {
		Model   string `json:"model"`
		Choices []struct {
			Message      chatMessage `json:"message"`
			FinishReason string      `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens        int64 `json:"prompt_tokens"`
			CompletionTokens    int64 `json:"completion_tokens"`
			PromptTokensDetails struct {
				CachedTokens int64 `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return out, fmt.Errorf("openai-compatible: bad response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return out, fmt.Errorf("openai-compatible: response has no choices")
	}
	if c, ok := parsed.Choices[0].Message.Content.(string); ok {
		out.Text = c
	}
	for _, tc := range parsed.Choices[0].Message.ToolCalls {
		input := json.RawMessage(tc.Function.Arguments)
		if !json.Valid(input) {
			input = json.RawMessage("{}")
		}
		out.ToolCalls = append(out.ToolCalls, llm.ToolCall{ID: tc.ID, Name: tc.Function.Name, Input: input})
	}
	out.Model = parsed.Model
	out.StopReason = parsed.Choices[0].FinishReason
	out.Usage = llm.Usage{InputTokens: parsed.Usage.PromptTokens - parsed.Usage.PromptTokensDetails.CachedTokens, OutputTokens: parsed.Usage.CompletionTokens,
		CacheRead: parsed.Usage.PromptTokensDetails.CachedTokens}
	return out, nil
}
