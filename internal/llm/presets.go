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
	{Name: "openai", Label: "OpenAI（官方）", Kind: "openai-compatible", BaseURL: "https://api.openai.com/v1",
		KeyURL: "https://platform.openai.com/api-keys", BillingURL: "https://platform.openai.com/settings/organization/billing"},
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
	{ID: "openai/gpt-6-astra", Label: "GPT-6 Astra", Service: "openai", Model: "gpt-6-astra", Note: "最強、最貴"},
	{ID: "openai/gpt-6.1-sol", Label: "GPT-6.1 Sol", Service: "openai", Model: "gpt-6.1-sol", Note: "均衡"},
	{ID: "openai/gpt-6-luna", Label: "GPT-6 Luna", Service: "openai", Model: "gpt-6-luna", Note: "快速、便宜"},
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
// A provider added by hand for the same service (same kind and address, with
// a key) is reused: choosing a model never asks for a key you already gave.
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
	g.mu.RLock()
	name, found := g.serviceProvider(s)
	g.mu.RUnlock()
	if !found {
		name = s.Name
	}
	g.mu.RLock()
	old, _ := g.find(name)
	g.mu.RUnlock()
	if (apiKey == nil || *apiKey == "") && !g.usable(old) {
		return ErrNeedKey
	}
	if apiKey != nil && *apiKey == "" {
		apiKey = nil // never remove a key by choosing a model
	}
	if err := g.PutProvider(ProviderSettings{Name: name, Kind: s.Kind, BaseURL: s.BaseURL, Model: p.Model, Auth: old.Auth}, apiKey); err != nil {
		return err
	}
	return g.SetDefault(name)
}

// usable says whether a provider can be called: it has a key, or it uses the
// local Claude Code login.
func (g *Gateway) usable(ps ProviderSettings) bool {
	return ps.Name != "" && (ps.Keyless() || g.secrets.Has(keyName(ps.Name)))
}

// serviceProvider is the provider that stands for a service: the one with the
// service's name, or else the first of the same kind and address with a key.
// The caller holds g.mu.
func (g *Gateway) serviceProvider(s Service) (string, bool) {
	if _, ok := g.find(s.Name); ok {
		return s.Name, true
	}
	for _, ps := range g.settings.Providers {
		if ps.Kind == s.Kind && strings.TrimSuffix(ps.BaseURL, "/") == strings.TrimSuffix(s.BaseURL, "/") && g.usable(ps) {
			return ps.Name, true
		}
	}
	return "", false
}

// Failure codes a user can act on; clients map them to their own words.
var (
	ErrNoCredit    = errors.New("llm: the account has no credit")
	ErrBadKey      = errors.New("llm: the API key is invalid")
	ErrForbidden   = errors.New("llm: the key may not use this model")
	ErrNoModel     = errors.New("llm: the model is not available to this account")
	ErrRateLimited = errors.New("llm: rate limited")
	ErrOverloaded  = errors.New("llm: the service is overloaded")
	// ErrNotLoggedIn: a program on this computer (Claude Code, Codex, Gemini
	// CLI) that calls the service for you is not signed in. It has no API key
	// to be wrong about, so it must never read as one.
	ErrNotLoggedIn = errors.New("llm: the local program is not signed in")
)

// Code classifies an error for clients ("" when unknown).
func Code(err error) string {
	for code, e := range map[string]error{
		"no_credit": ErrNoCredit, "bad_key": ErrBadKey, "forbidden": ErrForbidden, "no_model": ErrNoModel,
		"rate_limited": ErrRateLimited, "overloaded": ErrOverloaded, "not_configured": ErrNotConfigured,
		"need_key": ErrNeedKey, "refused": ErrRefused, "not_logged_in": ErrNotLoggedIn,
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

// Price is a model's price in US dollars per million tokens.
type Price struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
}

// Prices are the presets' prices (Anthropic's price list; OpenRouter's public
// list for the others, where a cache read is counted at the input price).
var Prices = map[string]Price{
	"claude-opus-5-5":              {Input: 4, Output: 20, CacheRead: 0.20, CacheWrite: 5},
	"claude-sonnet-5-5":            {Input: 2, Output: 10, CacheRead: 0.20, CacheWrite: 2.5},
	"claude-fable-5-1":             {Input: 10, Output: 50, CacheRead: 0.25, CacheWrite: 12.5},
	"anthropic/claude-opus-5.5":    {Input: 4, Output: 20, CacheRead: 0.20, CacheWrite: 5},
	"openai/gpt-6.1-sol":           {Input: 2, Output: 10, CacheRead: 2, CacheWrite: 2},
	"google/gemini-3.8-flash":      {Input: 0.75, Output: 3.75, CacheRead: 0.75, CacheWrite: 0.75},
	"deepseek/deepseek-v4.1-flash": {Input: 0.05, Output: 1.20, CacheRead: 0.05, CacheWrite: 0.05},
	"gpt-6-astra":                  {Input: 10, Output: 50, CacheRead: 10, CacheWrite: 10},
	"gpt-6.1-sol":                  {Input: 2, Output: 10, CacheRead: 2, CacheWrite: 2},
	"gpt-6-luna":                   {Input: 0.10, Output: 0.50, CacheRead: 0.10, CacheWrite: 0.10},
}

// Cost estimates a call's price in dollars; known reports whether the model has a price.
func Cost(model string, u Usage) (dollars float64, known bool) {
	p, ok := Prices[model]
	if !ok {
		// Responses name dated versions (claude-opus-5-5-2026…): match the start.
		for id, price := range Prices {
			if strings.HasPrefix(model, id) {
				p, ok = price, true
			}
		}
	}
	if !ok {
		return 0, false
	}
	m := 1e6
	return float64(u.InputTokens)*p.Input/m + float64(u.OutputTokens)*p.Output/m +
		float64(u.CacheRead)*p.CacheRead/m + float64(u.CacheWrite)*p.CacheWrite/m, true
}
