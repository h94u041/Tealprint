package aiconfig_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/capabilities/secret/memory"
	"tealprint/internal/aiconfig"
	"tealprint/internal/api"
	"tealprint/internal/llm"
)

type noProjects struct{}

func (noProjects) List() []api.ProjectInfo { return nil }
func (noProjects) Create(context.Context, string, string) (api.ProjectInfo, error) {
	return api.ProjectInfo{}, errors.New("no")
}
func (noProjects) Runtime(context.Context, string) (api.Runtime, error) {
	return api.Runtime{}, errors.New("no")
}

type fake struct{}

func (fake) Kind() string         { return "anthropic" }
func (fake) DefaultModel() string { return "claude-opus-5-5" }
func (fake) Complete(_ context.Context, cfg llm.Config, _ llm.Request) (llm.Response, error) {
	if cfg.APIKey != "sk-good" {
		return llm.Response{}, errors.New("401 authentication_error")
	}
	return llm.Response{Text: "OK", Model: cfg.Model}, nil
}

func TestSettingsRoutes(t *testing.T) {
	g, err := llm.NewGateway(filepath.Join(t.TempDir(), "llm.json"), memory.New(), fake{})
	if err != nil {
		t.Fatal(err)
	}
	s := api.New(noProjects{}, "user")
	aiconfig.Mount(s, g)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	builder := s.IssueToken("claude-code", "p1")

	call := func(method, path, token string, body any) (int, string) {
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		req, _ := http.NewRequest(method, srv.URL+path, &buf)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out := new(bytes.Buffer)
		out.ReadFrom(resp.Body)
		return resp.StatusCode, out.String()
	}

	if code, _ := call("GET", "/v1/settings/llm", builder, nil); code != http.StatusForbidden {
		t.Fatalf("builder read settings: %d", code)
	}
	if code, _ := call("PUT", "/v1/settings/llm/providers/claude", builder, map[string]any{"kind": "anthropic", "apiKey": "x"}); code != http.StatusForbidden {
		t.Fatalf("builder set key: %d", code)
	}
	code, body := call("PUT", "/v1/settings/llm/providers/claude", "user", map[string]any{"kind": "anthropic", "apiKey": "sk-bad"})
	if code != http.StatusOK || strings.Contains(body, "sk-bad") {
		t.Fatalf("put: %d %s", code, body)
	}
	if _, body := call("POST", "/v1/settings/llm/providers/claude/test", "user", nil); !strings.Contains(body, `"ok":false`) {
		t.Fatalf("bad key test: %s", body)
	}
	call("PUT", "/v1/settings/llm/providers/claude", "user", map[string]any{"kind": "anthropic", "apiKey": "sk-good"})
	if _, body := call("POST", "/v1/settings/llm/providers/claude/test", "user", nil); !strings.Contains(body, `"ok":true`) {
		t.Fatalf("good key test: %s", body)
	}
	_, body = call("GET", "/v1/settings/llm", "user", nil)
	if strings.Contains(body, "sk-good") || !strings.Contains(body, `"hasKey":true`) {
		t.Fatalf("view: %s", body)
	}
}
