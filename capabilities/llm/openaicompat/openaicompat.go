// Package openaicompat is an LLM Provider capability for services that speak
// the OpenAI-compatible chat completions protocol, such as OpenRouter or a
// local Ollama (spec 11).
package openaicompat

import (
	"bytes"
	"context"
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
	Role    string `json:"role"`
	Content string `json:"content"`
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
	body := map[string]any{"model": cfg.Model, "max_tokens": req.MaxTokens}
	var msgs []chatMessage
	if req.System != "" {
		msgs = append(msgs, chatMessage{"system", req.System})
	}
	for _, m := range req.Messages {
		msgs = append(msgs, chatMessage{m.Role, m.Text})
	}
	body["messages"] = msgs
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
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return out, fmt.Errorf("openai-compatible: bad response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return out, fmt.Errorf("openai-compatible: response has no choices")
	}
	out.Text = parsed.Choices[0].Message.Content
	out.Model = parsed.Model
	out.StopReason = parsed.Choices[0].FinishReason
	out.Usage = llm.Usage{InputTokens: parsed.Usage.PromptTokens, OutputTokens: parsed.Usage.CompletionTokens}
	return out, nil
}
