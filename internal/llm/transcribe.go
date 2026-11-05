package llm

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"tealprint/internal/secret"
)

// Speech to text for the F9 voice input (U3). Only a provider kind that can
// transcribe takes part; Anthropic's API takes no audio, so it is an
// OpenAI-compatible service with a key (OpenAI itself, Groq, a local server).

// Transcriber is a provider that turns speech into text.
type Transcriber interface {
	// Transcribe returns what was said in audio (mimeType such as "audio/webm").
	Transcribe(ctx context.Context, cfg Config, audio []byte, mimeType string) (string, error)
}

// ErrNoTranscriber is returned when no provider with a key can transcribe.
var ErrNoTranscriber = errors.New("llm: no provider with an API key can turn speech into text")

// MaxAudio is the longest recording taken (bytes), well under services' limits.
const MaxAudio = 24 << 20

// Transcribe sends audio to the provider routed for TaskTranscribe or, with
// no route, the first one with a key that can transcribe (a service that only
// relays chat, like OpenRouter, last).
func (g *Gateway) Transcribe(ctx context.Context, audio []byte, mimeType string) (string, error) {
	if len(audio) == 0 {
		return "", errors.New("llm: no audio")
	}
	if len(audio) > MaxAudio {
		return "", fmt.Errorf("llm: the recording is too long (%d MB at most)", MaxAudio>>20)
	}
	ps, model, t, err := g.transcriber()
	if err != nil {
		return "", err
	}
	key, err := g.secrets.Get(keyName(ps.Name))
	if errors.Is(err, secret.ErrNotFound) {
		return "", fmt.Errorf("%w (provider %q has no key)", ErrNoTranscriber, ps.Name)
	}
	if err != nil {
		return "", err
	}
	return t.Transcribe(ctx, Config{BaseURL: ps.BaseURL, Model: model, APIKey: string(key)}, audio, mimeType)
}

// CanTranscribe says whether F9 has a provider to send speech to.
func (g *Gateway) CanTranscribe() bool {
	_, _, _, err := g.transcriber()
	return err == nil
}

func (g *Gateway) transcriber() (ProviderSettings, string, Transcriber, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	can := func(ps ProviderSettings) (Transcriber, bool) {
		if ps.ViaClaudeCode() || !g.secrets.Has(keyName(ps.Name)) {
			return nil, false
		}
		t, ok := g.kinds[ps.Kind].(Transcriber)
		return t, ok
	}
	if r, ok := g.settings.Routes[TaskTranscribe]; ok {
		ps, found := g.find(r.Provider)
		if !found {
			return ProviderSettings{}, "", nil, ErrNoTranscriber
		}
		t, ok := can(ps)
		if !ok {
			return ProviderSettings{}, "", nil, fmt.Errorf("%w (provider %q cannot)", ErrNoTranscriber, ps.Name)
		}
		return ps, r.Model, t, nil
	}
	var relay *ProviderSettings
	for i, ps := range g.settings.Providers {
		t, ok := can(ps)
		if !ok {
			continue
		}
		if strings.Contains(ps.BaseURL, "openrouter.ai") || ps.BaseURL == "" {
			if relay == nil {
				relay = &g.settings.Providers[i]
			}
			continue
		}
		return ps, "", t, nil
	}
	if relay != nil {
		return *relay, "", g.kinds[relay.Kind].(Transcriber), nil
	}
	return ProviderSettings{}, "", nil, ErrNoTranscriber
}
