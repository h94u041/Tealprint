package llm

import (
	"errors"
	"fmt"
	"strings"
)

// Service is an LLM service the user signs up for; one API key per service.
type Service struct {
	Name       string `json:"name"` // provider name in the settings
	Label      string `json:"label"`
	Kind       string `json:"kind"`
	BaseURL    string `json:"baseURL,omitempty"`
	KeyURL     string `json:"keyURL"`
	BillingURL string `json:"billingURL"`
}

// Preset is a ready-made model choice: pick it and paste the service's key.
type Preset struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Service string `json:"service"`
	Model   string `json:"model"`
	Note    string `json:"note"`
}

// Services are the services presets use.
var Services = []Service{
	{Name: "anthropic", Label: "Anthropic（官方）", Kind: "anthropic",
		KeyURL: "https://console.anthropic.com/settings/keys", BillingURL: "https://console.anthropic.com/settings/billing"},
	{Name: "openrouter", Label: "OpenRouter（一個 key 用多家模型）", Kind: "openai-compatible", BaseURL: "https://openrouter.ai/api/v1",
		KeyURL: "https://openrouter.ai/settings/keys", BillingURL: "https://openrouter.ai/settings/credits"},
}

// Presets only list models that support strict JSON-schema output, which planning needs.
var Presets = []Preset{
	{ID: "anthropic/opus-5.5", Label: "Claude Opus 5.5", Service: "anthropic", Model: "claude-opus-5-5", Note: "最適合規劃（預設）"},
	{ID: "anthropic/sonnet-5.5", Label: "Claude Sonnet 5.5", Service: "anthropic", Model: "claude-sonnet-5-5", Note: "較快、較省"},
	{ID: "anthropic/fable-5.1", Label: "Claude Fable 5.1", Service: "anthropic", Model: "claude-fable-5-1", Note: "最強、最貴"},
	{ID: "openrouter/claude-opus-5.5", Label: "Claude Opus 5.5", Service: "openrouter", Model: "anthropic/claude-opus-5.5", Note: "經由 OpenRouter"},
	{ID: "openrouter/gpt-6.1-sol", Label: "GPT-6.1 Sol", Service: "openrouter", Model: "openai/gpt-6.1-sol", Note: "OpenAI"},
	{ID: "openrouter/gemini-3.8-flash", Label: "Gemini 3.8 Flash", Service: "openrouter", Model: "google/gemini-3.8-flash", Note: "Google，便宜快速"},
	{ID: "openrouter/deepseek-v4.1-flash", Label: "DeepSeek V4.1 Flash", Service: "openrouter", Model: "deepseek/deepseek-v4.1-flash", Note: "最便宜"},
}

// ErrNeedKey means a preset was chosen but its service has no key yet.
var ErrNeedKey = errors.New("llm: this service needs an API key")

func findService(name string) (Service, bool) {
	for _, s := range Services {
		if s.Name == name {
			return s, true
		}
	}
	return Service{}, false
}

// UsePreset makes a preset the default model. A nil apiKey keeps the stored key.
func (g *Gateway) UsePreset(id string, apiKey *string) error {
	var p *Preset
	for i := range Presets {
		if Presets[i].ID == id {
			p = &Presets[i]
		}
	}
	if p == nil {
		return fmt.Errorf("llm: unknown preset %q", id)
	}
	s, _ := findService(p.Service)
	if (apiKey == nil || *apiKey == "") && !g.secrets.Has(keyName(s.Name)) {
		return ErrNeedKey
	}
	if apiKey != nil && *apiKey == "" {
		apiKey = nil // never remove a key by choosing a model
	}
	if err := g.PutProvider(ProviderSettings{Name: s.Name, Kind: s.Kind, BaseURL: s.BaseURL, Model: p.Model}, apiKey); err != nil {
		return err
	}
	return g.SetDefault(s.Name)
}

// Failure codes a user can act on; clients map them to their own words.
var (
	ErrNoCredit    = errors.New("llm: the account has no credit")
	ErrBadKey      = errors.New("llm: the API key is invalid")
	ErrForbidden   = errors.New("llm: the key may not use this model")
	ErrNoModel     = errors.New("llm: the model is not available to this account")
	ErrRateLimited = errors.New("llm: rate limited")
	ErrOverloaded  = errors.New("llm: the service is overloaded")
)

// Code classifies an error for clients ("" when unknown).
func Code(err error) string {
	for code, e := range map[string]error{
		"no_credit": ErrNoCredit, "bad_key": ErrBadKey, "forbidden": ErrForbidden, "no_model": ErrNoModel,
		"rate_limited": ErrRateLimited, "overloaded": ErrOverloaded, "not_configured": ErrNotConfigured,
		"need_key": ErrNeedKey, "refused": ErrRefused,
	} {
		if errors.Is(err, e) {
			return code
		}
	}
	return ""
}

// HTTPFailure maps a provider's HTTP status (and message) to a failure, or nil.
func HTTPFailure(status int, message string) error {
	switch {
	case status == 402, containsFold(message, "credit balance is too low"), containsFold(message, "insufficient credits"):
		return ErrNoCredit
	case status == 401:
		return ErrBadKey
	case status == 403:
		return ErrForbidden
	case status == 404:
		return ErrNoModel
	case status == 429:
		return ErrRateLimited
	case status == 529, status == 503:
		return ErrOverloaded
	}
	return nil
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), sub)
}
