// Package llm is the LLM Gateway (spec 11): one interface in front of any
// number of providers. Each task can be routed to a different provider and
// model. API keys come from a secret store and never leave the core.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"tealprint/internal/secret"
)

// Tasks the core asks an LLM to do. Each can be routed separately.
const (
	TaskPlan   = "plan"   // Request -> ChangeSet
	TaskMemory = "memory" // memory consolidation
	TaskTerms  = "terms"  // term (definition) drift judgement
	TaskTest   = "test"   // connection test
)

// KnownTasks lists the routable tasks for settings screens.
var KnownTasks = []string{TaskPlan, TaskMemory, TaskTerms}

// Message is one turn of a conversation.
type Message struct {
	Role string `json:"role"` // "user" or "assistant"
	Text string `json:"text"`
}

// Request is a provider-neutral completion request.
type Request struct {
	Task      string
	System    string
	Messages  []Message
	MaxTokens int64
	// Effort is low, medium, high, xhigh or max; empty uses the provider default.
	Effort string
	// Schema, when set, asks for JSON output matching this JSON schema.
	Schema map[string]any
}

// Usage is token accounting for one call.
type Usage struct {
	InputTokens  int64 `json:"inputTokens"`
	OutputTokens int64 `json:"outputTokens"`
}

// Response is a provider-neutral completion result.
type Response struct {
	Text       string `json:"text"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	StopReason string `json:"stopReason"`
	Usage      Usage  `json:"usage"`
	// RawRequest and RawResponse are the wire bodies, kept for the
	// distillation record (spec 6). They never contain the API key.
	RawRequest  []byte `json:"-"`
	RawResponse []byte `json:"-"`
}

// ErrRefused means the model declined the request for safety reasons.
var ErrRefused = errors.New("llm: the model declined this request")

// ErrNotConfigured means no usable provider is set up for the task.
var ErrNotConfigured = errors.New("llm: no provider with an API key is configured")

// Config is what a provider needs for one call.
type Config struct {
	BaseURL string
	Model   string
	APIKey  string
}

// Provider is an LLM Provider capability.
type Provider interface {
	Kind() string
	DefaultModel() string
	Complete(ctx context.Context, cfg Config, req Request) (Response, error)
}

// ProviderSettings is a configured provider; the key is stored separately.
type ProviderSettings struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	BaseURL string `json:"baseURL,omitempty"`
	Model   string `json:"model,omitempty"`
}

// Route sends a task to a provider, optionally with a different model.
type Route struct {
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
}

// Settings are persisted as JSON next to the project list.
type Settings struct {
	Providers []ProviderSettings `json:"providers"`
	Default   string             `json:"default,omitempty"`
	Routes    map[string]Route   `json:"routes,omitempty"`
}

// ProviderView is what clients see: never the key, only whether one is set.
type ProviderView struct {
	ProviderSettings
	HasKey bool `json:"hasKey"`
}

// View is the settings as shown to clients.
type View struct {
	Providers []ProviderView   `json:"providers"`
	Default   string           `json:"default,omitempty"`
	Routes    map[string]Route `json:"routes"`
	Kinds     []string         `json:"kinds"`
	Services  []Service        `json:"services"`
	Presets   []Preset         `json:"presets"`
	Tasks     []string         `json:"tasks"`
}

// Gateway routes requests to providers.
type Gateway struct {
	kinds   map[string]Provider
	secrets secret.Store
	path    string

	mu       sync.RWMutex
	settings Settings
}

// NewGateway loads settings from path (missing file: empty settings).
func NewGateway(path string, secrets secret.Store, providers ...Provider) (*Gateway, error) {
	g := &Gateway{kinds: map[string]Provider{}, secrets: secrets, path: path}
	for _, p := range providers {
		g.kinds[p.Kind()] = p
	}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(data, &g.settings); err != nil {
			return nil, fmt.Errorf("llm: %s: %w", path, err)
		}
	}
	if g.settings.Routes == nil {
		g.settings.Routes = map[string]Route{}
	}
	return g, nil
}

func keyName(provider string) string { return "llm-" + provider }

// View returns the settings without keys.
func (g *Gateway) View() View {
	g.mu.RLock()
	defer g.mu.RUnlock()
	v := View{Default: g.settings.Default, Routes: map[string]Route{}, Tasks: KnownTasks, Services: Services, Presets: Presets}
	for _, p := range g.settings.Providers {
		v.Providers = append(v.Providers, ProviderView{ProviderSettings: p, HasKey: g.secrets.Has(keyName(p.Name))})
	}
	for k, r := range g.settings.Routes {
		v.Routes[k] = r
	}
	for k := range g.kinds {
		v.Kinds = append(v.Kinds, k)
	}
	sort.Strings(v.Kinds)
	if v.Providers == nil {
		v.Providers = []ProviderView{}
	}
	return v
}

// PutProvider adds or updates a provider. A nil apiKey keeps the stored key.
func (g *Gateway) PutProvider(ps ProviderSettings, apiKey *string) error {
	if err := secret.CheckName(ps.Name); err != nil {
		return fmt.Errorf("llm: provider name must be lowercase letters, digits, '.', '_' or '-'")
	}
	if _, ok := g.kinds[ps.Kind]; !ok {
		return fmt.Errorf("llm: unknown provider kind %q", ps.Kind)
	}
	if apiKey != nil {
		if *apiKey == "" {
			if err := g.secrets.Delete(keyName(ps.Name)); err != nil {
				return err
			}
		} else if err := g.secrets.Set(keyName(ps.Name), []byte(*apiKey)); err != nil {
			return err
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	replaced := false
	for i, p := range g.settings.Providers {
		if p.Name == ps.Name {
			g.settings.Providers[i] = ps
			replaced = true
		}
	}
	if !replaced {
		g.settings.Providers = append(g.settings.Providers, ps)
	}
	if g.settings.Default == "" {
		g.settings.Default = ps.Name
	}
	return g.save()
}

// DeleteProvider removes a provider, its key and routes to it.
func (g *Gateway) DeleteProvider(name string) error {
	if err := g.secrets.Delete(keyName(name)); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	kept := g.settings.Providers[:0]
	for _, p := range g.settings.Providers {
		if p.Name != name {
			kept = append(kept, p)
		}
	}
	g.settings.Providers = kept
	for task, r := range g.settings.Routes {
		if r.Provider == name {
			delete(g.settings.Routes, task)
		}
	}
	if g.settings.Default == name {
		g.settings.Default = ""
		if len(kept) > 0 {
			g.settings.Default = kept[0].Name
		}
	}
	return g.save()
}

// SetDefault chooses the provider for tasks without a route.
func (g *Gateway) SetDefault(name string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.find(name); !ok {
		return fmt.Errorf("llm: unknown provider %q", name)
	}
	g.settings.Default = name
	return g.save()
}

// SetRoute routes a task; an empty provider removes the route.
func (g *Gateway) SetRoute(task string, r Route) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if r.Provider == "" {
		delete(g.settings.Routes, task)
		return g.save()
	}
	if _, ok := g.find(r.Provider); !ok {
		return fmt.Errorf("llm: unknown provider %q", r.Provider)
	}
	g.settings.Routes[task] = r
	return g.save()
}

func (g *Gateway) find(name string) (ProviderSettings, bool) {
	for _, p := range g.settings.Providers {
		if p.Name == name {
			return p, true
		}
	}
	return ProviderSettings{}, false
}

func (g *Gateway) save() error {
	if err := os.MkdirAll(filepath.Dir(g.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(g.settings, "", "  ")
	if err != nil {
		return err
	}
	tmp := g.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, g.path)
}

// Complete sends req to the provider routed for req.Task (or the default).
func (g *Gateway) Complete(ctx context.Context, req Request) (Response, error) {
	g.mu.RLock()
	route, ok := g.settings.Routes[req.Task]
	if !ok {
		route = Route{Provider: g.settings.Default}
	}
	ps, found := g.find(route.Provider)
	g.mu.RUnlock()
	if !found {
		return Response{}, ErrNotConfigured
	}
	return g.call(ctx, ps, route.Model, req)
}

// CompleteWith sends req to a named provider, ignoring routes (used for tests of a key).
func (g *Gateway) CompleteWith(ctx context.Context, provider string, req Request) (Response, error) {
	g.mu.RLock()
	ps, found := g.find(provider)
	g.mu.RUnlock()
	if !found {
		return Response{}, fmt.Errorf("llm: unknown provider %q", provider)
	}
	return g.call(ctx, ps, "", req)
}

func (g *Gateway) call(ctx context.Context, ps ProviderSettings, model string, req Request) (Response, error) {
	p, ok := g.kinds[ps.Kind]
	if !ok {
		return Response{}, fmt.Errorf("llm: provider kind %q is not installed", ps.Kind)
	}
	key, err := g.secrets.Get(keyName(ps.Name))
	if errors.Is(err, secret.ErrNotFound) {
		return Response{}, fmt.Errorf("%w (provider %q has no key)", ErrNotConfigured, ps.Name)
	}
	if err != nil {
		return Response{}, err
	}
	if model == "" {
		model = ps.Model
	}
	if model == "" {
		model = p.DefaultModel()
	}
	if req.MaxTokens == 0 {
		req.MaxTokens = 16000
	}
	resp, err := p.Complete(ctx, Config{BaseURL: ps.BaseURL, Model: model, APIKey: string(key)}, req)
	resp.Provider = ps.Name
	return resp, err
}
