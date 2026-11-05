package llm_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"tealprint/capabilities/secret/memory"
	"tealprint/internal/llm"
)

// ears is a fake provider that can transcribe: it says which model and key it got.
type ears struct{ echo }

func (ears) Transcribe(_ context.Context, cfg llm.Config, audio []byte, _ string) (string, error) {
	return cfg.Model + "|" + cfg.APIKey + "|" + string(audio), nil
}

// F9 (U3): speech goes to a provider with a key that can transcribe; without
// one, ErrNoTranscriber says an API key is needed.
func TestTranscribeChoosesAProvider(t *testing.T) {
	ctx := context.Background()
	g, err := llm.NewGateway(filepath.Join(t.TempDir(), "llm.json"), memory.New(), echo{"anthropic"}, ears{echo{"openai-compatible"}})
	if err != nil {
		t.Fatal(err)
	}
	g.PutProvider(llm.ProviderSettings{Name: "claude", Kind: "anthropic"}, ptr("sk-1"))
	if g.CanTranscribe() {
		t.Fatal("Anthropic takes no audio")
	}
	if _, err := g.Transcribe(ctx, []byte("hi"), "audio/webm"); !errors.Is(err, llm.ErrNoTranscriber) {
		t.Fatalf("err = %v", err)
	}

	g.PutProvider(llm.ProviderSettings{Name: "router", Kind: "openai-compatible", BaseURL: "https://openrouter.ai/api/v1"}, ptr("or-2"))
	g.PutProvider(llm.ProviderSettings{Name: "nokey", Kind: "openai-compatible", BaseURL: "https://api.groq.com/openai/v1"}, nil)
	if got, err := g.Transcribe(ctx, []byte("hi"), "audio/webm"); err != nil || got != "|or-2|hi" {
		t.Fatalf("the only one with a key: %q %v", got, err)
	}
	g.PutProvider(llm.ProviderSettings{Name: "openai", Kind: "openai-compatible", BaseURL: "https://api.openai.com/v1"}, ptr("oa-3"))
	if got, _ := g.Transcribe(ctx, []byte("hi"), "audio/webm"); got != "|oa-3|hi" {
		t.Fatalf("a relay comes last: %q", got)
	}
	g.SetRoute(llm.TaskTranscribe, llm.Route{Provider: "router", Model: "whisper-x"})
	if got, _ := g.Transcribe(ctx, []byte("hi"), "audio/webm"); got != "whisper-x|or-2|hi" {
		t.Fatalf("routed: %q", got)
	}
	if _, err := g.Transcribe(ctx, nil, "audio/webm"); err == nil {
		t.Fatal("no audio")
	}
}
