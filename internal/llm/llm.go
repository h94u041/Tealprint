// Package llm is the LLM Gateway (spec 11): one interface in front of any
// number of providers. Each task can be routed to a different provider and
// model. API keys come from a secret store and never leave the core.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"tealprint/internal/secret"
)

// Tasks the core asks an LLM to do. Each can be routed separately.
const (
	TaskPlan   = "plan"   // Request -> ChangeSet
	TaskMemory = "memory" // memory consolidation
	TaskTerms  = "terms"  // term (definition) drift judgement
	TaskTest   = "test"   // connection test
	TaskBuild  = "build"  // the built-in coding agent
	// TaskUnderstand reads a project to explain it: the outline when it is taken
	// over, and the deep analysis of one block.
	TaskUnderstand = "understand"
	// TaskVerify reads a failed verification's output (something missing, or the
	// program's fault?) and is the independent reading of a finished construction.
	TaskVerify = "verify"
	// TaskTranscribe turns what you say (F9) into text; a route's model is the speech model.
	TaskTranscribe = "transcribe"
	// TaskChat is talking with the user about the project; without a route of
	// its own it goes where planning goes.
	TaskChat = "chat"
)

// KnownTasks lists the routable tasks for settings screens.
var KnownTasks = []string{TaskPlan, TaskBuild, TaskChat, TaskMemory, TaskTerms, TaskUnderstand, TaskVerify, TaskTranscribe}

// Message is one turn of a conversation.
type Message struct {
	Role string `json:"role"` // "user" or "assistant"
	Text string `json:"text"`
	// ToolCalls are what an assistant turn asked to run.
	ToolCalls []ToolCall `json:"toolCalls,omitempty"`
	// Results answer the previous turn's tool calls (a user turn).
	Results []ToolResult `json:"results,omitempty"`
	// Images go with the text (screenshots, designs, photos).
	Images []Image `json:"images,omitempty"`
	// Native is the provider's own form of an assistant turn, resent unchanged
	// when the same provider continues the conversation (Claude's thinking
	// blocks must come back exactly as they were).
	Native any `json:"-"`
}

// Image is a picture for the model: PNG, JPEG, GIF or WebP.
type Image struct {
	MediaType string `json:"mediaType"`
	Data      []byte `json:"-"`
	// Object is the stored copy's hash, for records and the conversation view.
	Object string `json:"object,omitempty"`
}

// ImageTypes are the picture types models accept, by file extension.
var ImageTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp"}

// Tool is a function the model may call.
type Tool struct {
	Name        string
	Description string
	// Schema is the JSON schema of the input object.
	Schema map[string]any
}

// ToolCall is the model asking to run a tool.
type ToolCall struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// ToolResult answers one ToolCall.
type ToolResult struct {
	CallID  string `json:"callId"`
	Content string `json:"content"`
	IsError bool   `json:"isError,omitempty"`
	// Images are pictures the tool returned (an image file it read).
	Images []Image `json:"images,omitempty"`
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
	// Tools the model may call; the caller runs them and continues the conversation.
	Tools []Tool
	// Model overrides the routed model for this call ("" keeps it).
	Model string
	// Conversation is the conversation the call belongs to, for services that
	// keep one (Claude Code). Services that do not ignore it.
	Conversation *Conversation
}

// Completer completes requests: the gateway, or something in front of it.
type Completer interface {
	Complete(ctx context.Context, req Request) (Response, error)
}

// Conversation is one object's ongoing conversation with a service that keeps
// conversations: a block's, or the project's.
type Conversation struct {
	Object string // the block; "" is the project
	Label  string // what the conversation is about, shown in the service's own list
	Dir    string // the project folder (Claude Code keeps sessions by folder)
	// Session continues a conversation; "" starts one.
	Session string
	// Resume is what changed since the last turn, sent ahead of the new
	// message when the conversation continues.
	Resume string
}

// Usage is token accounting for one call.
type Usage struct {
	InputTokens  int64 `json:"inputTokens"`
	OutputTokens int64 `json:"outputTokens"`
	// Prompt cache: tokens read from it (cheap) and written to it.
	CacheRead  int64 `json:"cacheRead,omitempty"`
	CacheWrite int64 `json:"cacheWrite,omitempty"`
}

// Response is a provider-neutral completion result.
type Response struct {
	Text       string `json:"text"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	StopReason string `json:"stopReason"`
	Usage      Usage  `json:"usage"`
	// ToolCalls the model wants run before it continues.
	ToolCalls []ToolCall `json:"toolCalls,omitempty"`
	// Native is the provider's own form of this turn (see Message.Native).
	Native any `json:"-"`
	// Session is the conversation the call went on (services that keep one).
	Session string `json:"session,omitempty"`
	// Billing is BillingSubscription when the call was paid by a subscription
	// (no API price applies); "" is the API's price list.
	Billing string `json:"billing,omitempty"`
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
	// Auth is how the service is paid: "" an API key; AuthSubscription a
	// Claude subscription token; AuthClaudeLogin the local Claude Code login.
	// Both subscription ways go through Claude Code (KindClaudeCode).
	Auth string `json:"auth,omitempty"`
}

// Ways to pay for an Anthropic service besides an API key. A subscription is
// only used through Claude Code itself, never sent to the API directly.
const (
	AuthAPIKey       = "api_key" // only in requests: back to an API key
	AuthSubscription = "subscription"
	AuthClaudeLogin  = "claude_login"
	// AuthLocal needs no key: a model on this computer (Ollama, LM Studio)
	// or a local CLI with its own login (the Gemini CLI).
	AuthLocal = "local"
	// KindClaudeCode is the provider that asks the local Claude Code.
	KindClaudeCode = "claude-code"
	// KindGeminiCLI is the provider that asks the local Gemini CLI (W8).
	KindGeminiCLI = "gemini-cli"
	// KindCodexCLI is the provider that asks the local Codex CLI (a ChatGPT plan).
	KindCodexCLI = "codex-cli"
	// SubscriptionPrefix starts the token `claude setup-token` makes.
	SubscriptionPrefix = "sk-ant-oat"
	// BillingSubscription marks calls a subscription paid for.
	BillingSubscription = "subscription"
)

// ViaClaudeCode says whether a provider's calls go through Claude Code.
func (ps ProviderSettings) ViaClaudeCode() bool {
	return ps.Auth == AuthSubscription || ps.Auth == AuthClaudeLogin
}

// Keyless says whether a provider is called without a stored key.
func (ps ProviderSettings) Keyless() bool {
	return ps.Auth == AuthClaudeLogin || ps.Auth == AuthLocal || ps.Kind == KindGeminiCLI || ps.Kind == KindCodexCLI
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
	// Combos are named sets of routes the user saved, to switch at once.
	Combos map[string]map[string]Route `json:"combos,omitempty"`
}

// ProviderView is what clients see: never the key, only whether one is set.
type ProviderView struct {
	ProviderSettings
	HasKey bool `json:"hasKey"`
	// Service is the preset service this provider stands for, if any.
	Service string `json:"service,omitempty"`
}

// View is the settings as shown to clients.
type View struct {
	Providers []ProviderView              `json:"providers"`
	Default   string                      `json:"default,omitempty"`
	Routes    map[string]Route            `json:"routes"`
	Kinds     []string                    `json:"kinds"`
	Services  []Service                   `json:"services"`
	Presets   []Preset                    `json:"presets"`
	Tasks     []string                    `json:"tasks"`
	Combos    map[string]map[string]Route `json:"combos"`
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
	stands := map[string]string{} // provider -> service
	for _, svc := range Services {
		if name, ok := g.serviceProvider(svc); ok {
			stands[name] = svc.Name
		}
	}
	for _, p := range g.settings.Providers {
		v.Providers = append(v.Providers, ProviderView{ProviderSettings: p, HasKey: g.secrets.Has(keyName(p.Name)), Service: stands[p.Name]})
	}
	for k, r := range g.settings.Routes {
		v.Routes[k] = r
	}
	v.Combos = map[string]map[string]Route{}
	for name, c := range g.settings.Combos {
		v.Combos[name] = maps.Clone(c)
	}
	for k := range g.kinds {
		if k != KindClaudeCode { // a way to pay, not a kind of service
			v.Kinds = append(v.Kinds, k)
		}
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
	if _, ok := g.kinds[ps.Kind]; !ok || ps.Kind == KindClaudeCode {
		return fmt.Errorf("llm: unknown provider kind %q", ps.Kind)
	}
	// How it is paid: a pasted key says it (a subscription token starts with
	// SubscriptionPrefix); otherwise what was asked, or what it was.
	switch {
	case apiKey != nil && *apiKey != "":
		ps.Auth = ""
		if strings.HasPrefix(strings.TrimSpace(*apiKey), SubscriptionPrefix) {
			ps.Auth = AuthSubscription
		}
	case ps.Auth == AuthAPIKey:
		ps.Auth = ""
	case ps.Auth == "":
		g.mu.RLock()
		old, _ := g.find(ps.Name)
		g.mu.RUnlock()
		ps.Auth = old.Auth
	}
	if ps.ViaClaudeCode() && ps.Kind != "anthropic" {
		return fmt.Errorf("llm: a Claude subscription only works for the Anthropic service")
	}
	if _, ok := g.kinds[KindClaudeCode]; ps.ViaClaudeCode() && !ok {
		return fmt.Errorf("llm: Claude Code is not available")
	}
	if ps.Auth == AuthSubscription && (apiKey == nil || *apiKey == "") && !g.secrets.Has(keyName(ps.Name)) {
		return ErrNeedKey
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

// SaveCombo keeps the routes as they are now under a name.
func (g *Gateway) SaveCombo(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("llm: a combo needs a name")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.settings.Combos == nil {
		g.settings.Combos = map[string]map[string]Route{}
	}
	g.settings.Combos[name] = maps.Clone(g.settings.Routes)
	return g.save()
}

// UseCombo puts a saved combo's routes in place; routes to providers no
// longer there are left out.
func (g *Gateway) UseCombo(name string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.settings.Combos[name]
	if !ok {
		return fmt.Errorf("llm: unknown combo %q", name)
	}
	routes := map[string]Route{}
	for task, r := range c {
		if _, ok := g.find(r.Provider); ok {
			routes[task] = r
		}
	}
	g.settings.Routes = routes
	return g.save()
}

// DeleteCombo forgets a saved combo.
func (g *Gateway) DeleteCombo(name string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.settings.Combos, name)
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

// routeFor is where a task's calls go: its route, 對話 where 規劃 goes until
// it has its own, else the default service. g.mu is held.
func (g *Gateway) routeFor(task string) Route {
	route, ok := g.settings.Routes[task]
	if !ok && task == TaskChat {
		route, ok = g.settings.Routes[TaskPlan]
	}
	if !ok {
		route = Route{Provider: g.settings.Default}
	}
	return route
}

// ClaudeCodeModel is the model chosen for a task when its calls go through
// Claude Code (the route's, else the service's own); "" when none is chosen
// or the task goes elsewhere. For what runs Claude Code itself (the Claude
// Code builder), so it gets the same model as everything else.
func (g *Gateway) ClaudeCodeModel(task string) string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	route := g.routeFor(task)
	ps, found := g.find(route.Provider)
	if !found || !(ps.Kind == KindClaudeCode || ps.ViaClaudeCode()) {
		return ""
	}
	if route.Model != "" {
		return route.Model
	}
	return ps.Model
}

// Complete sends req to the provider routed for req.Task (or the default).
func (g *Gateway) Complete(ctx context.Context, req Request) (Response, error) {
	g.mu.RLock()
	route := g.routeFor(req.Task)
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

// call runs a call on the context's tap: begun with what is sent, ended
// with how it went (spec 23).
func (g *Gateway) call(ctx context.Context, ps ProviderSettings, model string, req Request) (Response, error) {
	tap := TapOf(ctx)
	if f, ok := tap.(Forker); ok {
		tap = f.Fork()
		ctx = WithTap(ctx, tap)
	}
	kind := ps.Kind
	if ps.ViaClaudeCode() {
		kind = KindClaudeCode // a subscription is only used through Claude Code
	}
	p, ok := g.kinds[kind]
	if !ok {
		return Response{}, fmt.Errorf("llm: provider kind %q is not installed", kind)
	}
	if req.Model != "" {
		model = req.Model
	}
	if model == "" {
		model = ps.Model
	}
	// Claude Code gets the model you chose (the route's, the call's, or the
	// service's own) as --model; with none, its own default (its settings), never
	// one TealPrint picks for you.
	if model == "" && kind != KindClaudeCode {
		model = p.DefaultModel()
	}
	tap.Begin(Call{Task: req.Task, Provider: ps.Name, Model: model, Sent: Sent(req)})
	resp, err := g.callProvider(ctx, ps, p, model, req)
	tap.End(resp, err)
	return resp, err
}

func (g *Gateway) callProvider(ctx context.Context, ps ProviderSettings, p Provider, model string, req Request) (Response, error) {
	var key []byte
	if !ps.Keyless() { // Claude Code's own login, a local model or CLI need no key
		var err error
		key, err = g.secrets.Get(keyName(ps.Name))
		if errors.Is(err, secret.ErrNotFound) {
			return Response{}, fmt.Errorf("%w (provider %q has no key)", ErrNotConfigured, ps.Name)
		}
		if err != nil {
			return Response{}, err
		}
	}
	if req.MaxTokens == 0 {
		req.MaxTokens = 16000
	}
	resp, err := p.Complete(ctx, Config{BaseURL: ps.BaseURL, Model: model, APIKey: string(key)}, req)
	resp.Provider = ps.Name
	return resp, err
}
