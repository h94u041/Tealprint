// Package anthropic is the Claude LLM Provider capability, built on the
// official Anthropic Go SDK (spec 11).
package anthropic

import (
	"context"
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
		// A safety refusal is re-served by a fallback model inside the same call.
	}
	if hasFallback(cfg.Model) {
		// A safety refusal is re-served by a fallback model inside the same call.
		params.Fallbacks = sdk.BetaFallbacksParamUnion{OfDefault: constant.ValueOf[constant.Default]()}
		params.Betas = []sdk.AnthropicBeta{fallbackBeta}
	}
	if req.System != "" {
		params.System = []sdk.BetaTextBlockParam{{Text: req.System}}
	}
	if req.Schema != nil {
		params.OutputConfig.Format = sdk.BetaJSONOutputFormatParam{Schema: req.Schema}
	}
	for _, m := range req.Messages {
		switch m.Role {
		case "user":
			params.Messages = append(params.Messages, sdk.NewBetaUserMessage(sdk.NewBetaTextBlock(m.Text)))
		case "assistant":
			params.Messages = append(params.Messages, sdk.BetaMessageParam{
				Role:    sdk.BetaMessageParamRoleAssistant,
				Content: []sdk.BetaContentBlockParamUnion{sdk.NewBetaTextBlock(m.Text)},
			})
		default:
			return llm.Response{}, fmt.Errorf("anthropic: unknown role %q", m.Role)
		}
	}
	rawReq, _ := json.Marshal(params)

	// Streamed and accumulated: planning asks for large outputs, and a long
	// non-streaming request risks HTTP timeouts.
	stream := client.Beta.Messages.NewStreaming(ctx, params)
	msg := sdk.BetaMessage{}
	for stream.Next() {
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
		Model:       string(msg.Model),
		StopReason:  string(msg.StopReason),
		Usage:       llm.Usage{InputTokens: msg.Usage.InputTokens, OutputTokens: msg.Usage.OutputTokens},
		RawRequest:  rawReq,
		RawResponse: []byte(msg.RawJSON()),
	}
	// Check the stop reason before reading content.
	if msg.StopReason == "refusal" {
		return resp, fmt.Errorf("%w (%s)", llm.ErrRefused, msg.StopDetails.Category)
	}
	var text strings.Builder
	for _, block := range msg.Content {
		if t, ok := block.AsAny().(sdk.BetaTextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	resp.Text = text.String()
	if msg.StopReason == "max_tokens" && req.Schema != nil {
		return resp, errors.New("anthropic: output was cut off at max_tokens; the JSON is incomplete")
	}
	return resp, nil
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
