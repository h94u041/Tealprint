// Package anthropic is the Claude LLM Provider capability, built on the
// official Anthropic Go SDK (spec 11).
package anthropic

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	sdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/shared/constant"

	"tealprint/internal/llm"
)

// DefaultModel is Claude Opus 5.5.
const DefaultModel = "claude-opus-5-5"

// fallbackBeta enables server-side refusal fallback with "default" routing.
const fallbackBeta = "server-side-fallback-2026-07-01"

// Provider calls the Claude API.
type Provider struct{}

// New returns the provider.
func New() *Provider { return &Provider{} }

// Kind implements llm.Provider.
func (*Provider) Kind() string { return "anthropic" }

// DefaultModel implements llm.Provider.
func (*Provider) DefaultModel() string { return DefaultModel }

// Complete implements llm.Provider.
func (*Provider) Complete(ctx context.Context, cfg llm.Config, req llm.Request) (llm.Response, error) {
	opts := []option.RequestOption{option.WithAPIKey(cfg.APIKey)}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	client := sdk.NewClient(opts...)

	effort := req.Effort
	if effort == "" {
		effort = "medium" // set explicitly: Opus 5.5 defaults to medium, other models to high
	}
	params := sdk.BetaMessageNewParams{
		Model:        sdk.Model(cfg.Model),
		MaxTokens:    req.MaxTokens,
		OutputConfig: sdk.BetaOutputConfigParam{Effort: sdk.BetaOutputConfigEffort(effort)},
	}
	if hasFallback(cfg.Model) {
		// A safety refusal is re-served by a fallback model inside the same call.
		params.Fallbacks = sdk.BetaFallbacksParamUnion{OfDefault: constant.ValueOf[constant.Default]()}
		params.Betas = []sdk.AnthropicBeta{fallbackBeta}
	}
	if req.System != "" {
		params.System = []sdk.BetaTextBlockParam{{Text: req.System}}
		if len(req.Tools) > 0 {
			// An agent loop resends the same system prompt and tools every turn:
			// cache them (explicit point), and the growing conversation (automatic).
			params.System[0].CacheControl = sdk.NewBetaCacheControlEphemeralParam()
			params.CacheControl = sdk.NewBetaCacheControlEphemeralParam()
		}
	}
	if req.Schema != nil {
		params.OutputConfig.Format = sdk.BetaJSONOutputFormatParam{Schema: req.Schema}
	}
	for _, t := range req.Tools {
		schema := sdk.BetaToolInputSchemaParam{Properties: t.Schema["properties"], ExtraFields: map[string]any{}}
		if req, ok := t.Schema["required"].([]string); ok {
			schema.Required = req
		}
		for k, v := range t.Schema {
			if k != "properties" && k != "required" && k != "type" {
				schema.ExtraFields[k] = v
			}
		}
		params.Tools = append(params.Tools, sdk.BetaToolUnionParam{OfTool: &sdk.BetaToolParam{
			Name: t.Name, Description: sdk.String(t.Description), InputSchema: schema,
		}})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case "user":
			var blocks []sdk.BetaContentBlockParamUnion
			for _, r := range m.Results {
				blocks = append(blocks, toolResult(r))
			}
			for _, img := range m.Images {
				blocks = append(blocks, sdk.NewBetaImageBlock(base64Image(img)))
			}
			if m.Text != "" {
				blocks = append(blocks, sdk.NewBetaTextBlock(m.Text))
			}
			params.Messages = append(params.Messages, sdk.NewBetaUserMessage(blocks...))
		case "assistant":
			// Our own earlier turn goes back exactly as it came, thinking included.
			if native, ok := m.Native.(sdk.BetaMessageParam); ok {
				params.Messages = append(params.Messages, native)
				continue
			}
			var blocks []sdk.BetaContentBlockParamUnion
			if m.Text != "" {
				blocks = append(blocks, sdk.NewBetaTextBlock(m.Text))
			}
			for _, c := range m.ToolCalls {
				blocks = append(blocks, sdk.NewBetaToolUseBlock(c.ID, c.Input, c.Name))
			}
			params.Messages = append(params.Messages, sdk.BetaMessageParam{Role: sdk.BetaMessageParamRoleAssistant, Content: blocks})
		default:
			return llm.Response{}, fmt.Errorf("anthropic: unknown role %q", m.Role)
		}
	}
	rawReq, _ := json.Marshal(params)

	// Streamed and accumulated: planning asks for large outputs, and a long
	// non-streaming request risks HTTP timeouts.
	stream := client.Beta.Messages.NewStreaming(ctx, params)
	msg := sdk.BetaMessage{}
	tap := llm.TapOf(ctx)
	for stream.Next() {
		tap.Piece(piece(stream.Current()))
		if err := msg.Accumulate(stream.Current()); err != nil {
			stream.Close()
			return llm.Response{RawRequest: rawReq}, fmt.Errorf("anthropic: %w", err)
		}
	}
	if err := stream.Err(); err != nil {
		var apiErr *sdk.Error
		if errors.As(err, &apiErr) {
			if f := llm.HTTPFailure(apiErr.StatusCode, err.Error()); f != nil {
				return llm.Response{RawRequest: rawReq}, fmt.Errorf("%w (anthropic %d): %v", f, apiErr.StatusCode, err)
			}
			return llm.Response{RawRequest: rawReq}, fmt.Errorf("anthropic: %d %s: %w", apiErr.StatusCode, apiErr.Type(), err)
		}
		return llm.Response{RawRequest: rawReq}, fmt.Errorf("anthropic: %w", err)
	}

	resp := llm.Response{
		Model:      string(msg.Model),
		StopReason: string(msg.StopReason),
		Usage: llm.Usage{InputTokens: msg.Usage.InputTokens, OutputTokens: msg.Usage.OutputTokens,
			CacheRead: msg.Usage.CacheReadInputTokens, CacheWrite: msg.Usage.CacheCreationInputTokens},
		RawRequest:  rawReq,
		RawResponse: []byte(msg.RawJSON()),
	}
	// Check the stop reason before reading content.
	if msg.StopReason == "refusal" {
		return resp, fmt.Errorf("%w (%s)", llm.ErrRefused, msg.StopDetails.Category)
	}
	var text strings.Builder
	for _, block := range msg.Content {
		switch block.Type {
		case "text":
			text.WriteString(block.Text)
		case "tool_use":
			input := block.Input
			if !json.Valid(input) {
				input = json.RawMessage("{}")
			}
			resp.ToolCalls = append(resp.ToolCalls, llm.ToolCall{ID: block.ID, Name: block.Name, Input: input})
		}
	}
	resp.Text = text.String()
	resp.Native = msg.ToParam()
	if msg.StopReason == "max_tokens" && req.Schema != nil {
		return resp, errors.New("anthropic: output was cut off at max_tokens; the JSON is incomplete")
	}
	return resp, nil
}

// piece is a stream event for the tail (spec 23): the event as it came, and
// the thinking, reply and tool input token by token.
func piece(ev sdk.BetaRawMessageStreamEventUnion) llm.Piece {
	p := llm.Piece{Raw: ev.RawJSON()}
	switch ev.Type {
	case "content_block_start":
		switch ev.ContentBlock.Type {
		case "thinking", "redacted_thinking":
			p.Kind = llm.PieceThinking
		case "text":
			p.Kind = llm.PieceText
		case "tool_use", "server_tool_use", "mcp_tool_use":
			p.Kind, p.Text = llm.PieceTool, ev.ContentBlock.Name+" "
		}
	case "content_block_delta":
		switch ev.Delta.Type {
		case "text_delta":
			p.Kind, p.Text, p.Delta = llm.PieceText, ev.Delta.Text, true
		case "thinking_delta":
			p.Kind, p.Text, p.Delta = llm.PieceThinking, ev.Delta.Thinking, true
		case "input_json_delta":
			p.Kind, p.Text, p.Delta = llm.PieceTool, ev.Delta.PartialJSON, true
		}
	}
	return p
}

// hasFallback reports whether the model accepts fallbacks: "default".
func hasFallback(model string) bool {
	for _, p := range []string{"claude-opus-5", "claude-fable-5", "claude-sonnet-5-5"} {
		if strings.HasPrefix(model, p) {
			return true
		}
	}
	return false
}

func base64Image(img llm.Image) sdk.BetaBase64ImageSourceParam {
	return sdk.BetaBase64ImageSourceParam{Data: base64.StdEncoding.EncodeToString(img.Data), MediaType: sdk.BetaBase64ImageSourceMediaType(img.MediaType)}
}

// toolResult is a tool's answer: its text, and any pictures it returned.
func toolResult(r llm.ToolResult) sdk.BetaContentBlockParamUnion {
	if len(r.Images) == 0 {
		return sdk.NewBetaToolResultBlock(r.CallID, r.Content, r.IsError)
	}
	block := sdk.BetaToolResultBlockParam{ToolUseID: r.CallID, IsError: sdk.Bool(r.IsError)}
	if r.Content != "" {
		block.Content = append(block.Content, sdk.BetaToolResultBlockParamContentUnion{OfText: &sdk.BetaTextBlockParam{Text: r.Content}})
	}
	for _, img := range r.Images {
		src := base64Image(img)
		block.Content = append(block.Content, sdk.BetaToolResultBlockParamContentUnion{OfImage: &sdk.BetaImageBlockParam{Source: sdk.BetaImageBlockParamSourceUnion{OfBase64: &src}}})
	}
	return sdk.BetaContentBlockParamUnion{OfToolResult: &block}
}
