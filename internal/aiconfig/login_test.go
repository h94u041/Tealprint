package aiconfig

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/capabilities/secret/memory"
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

type compat struct{}

func (compat) Kind() string         { return "openai-compatible" }
func (compat) DefaultModel() string { return "" }
func (compat) Complete(_ context.Context, cfg llm.Config, _ llm.Request) (llm.Response, error) {
	return llm.Response{Text: cfg.APIKey}, nil
}

// OpenRouter's login: the page gets a PKCE challenge, the browser comes back
// with a code, and the core trades it (with the verifier) for a key it keeps.
func TestOpenRouterLogin(t *testing.T) {
	var challenge string
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		sum := sha256.Sum256([]byte(body["code_verifier"]))
		if body["code"] != "the-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge || body["code_challenge_method"] != "S256" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"key": "sk-or-new"})
	}))
	defer router.Close()
	openRouterURL = router.URL

	g, err := llm.NewGateway(filepath.Join(t.TempDir(), "llm.json"), memory.New(), compat{})
	if err != nil {
		t.Fatal(err)
	}
	s := api.New(noProjects{}, "user")
	Mount(s, g)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	user := s.IssueToken("user", "")

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/settings/llm/logins/openrouter", nil)
	req.Header.Set("Authorization", "Bearer "+user)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var st started
	json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	page, err := url.Parse(st.URL)
	if err != nil || page.Host != "openrouter.ai" {
		t.Fatalf("login page %q", st.URL)
	}
	challenge = page.Query().Get("code_challenge")
	back, _ := url.Parse(page.Query().Get("callback_url"))
	if challenge == "" || back.Query().Get("state") == "" || !strings.HasPrefix(back.String(), srv.URL) {
		t.Fatalf("challenge %q, back %q", challenge, back)
	}

	// A wrong state is refused, and adds nothing.
	if r, _ := http.Get(srv.URL + "/v1/oauth/openrouter/callback?state=nope&code=the-code"); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("wrong state: %d", r.StatusCode)
	}
	q := back.Query()
	q.Set("code", "the-code")
	back.RawQuery = q.Encode()
	r, err := http.Get(back.String())
	if err != nil {
		t.Fatal(err)
	}
	text, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusOK || strings.Contains(string(text), "sk-or-new") {
		t.Fatalf("callback %d: %s", r.StatusCode, text)
	}
	got, err := g.CompleteWith(context.Background(), "openrouter", llm.Request{})
	if err != nil || got.Text != "sk-or-new" {
		t.Fatalf("the key was not kept: %+v %v", got, err)
	}
	// The same link cannot be used twice.
	if r, _ := http.Get(back.String()); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("second use: %d", r.StatusCode)
	}
}
