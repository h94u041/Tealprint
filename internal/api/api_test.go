package api_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/api"
	"tealprint/internal/capability"
	"tealprint/internal/engine"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

const userToken = "user-token"

// fakeProjects holds in-memory projects for the API tests.
type fakeProjects struct {
	infos    []api.ProjectInfo
	runtimes map[string]api.Runtime
}

func (f *fakeProjects) List() []api.ProjectInfo { return f.infos }

func (f *fakeProjects) Create(_ context.Context, name, root string) (api.ProjectInfo, error) {
	if root == "" {
		return api.ProjectInfo{}, errors.New("root required")
	}
	p := api.ProjectInfo{ID: name, Name: name, Root: root}
	f.add(p)
	return p, nil
}

func (f *fakeProjects) add(p api.ProjectInfo) {
	reg := types.NewRegistry()
	f.infos = append(f.infos, p)
	f.runtimes[p.ID] = api.Runtime{Engine: engine.New(memory.New(), projection.New(reg), reg, capability.NewRegistry()), Types: reg}
}

func (f *fakeProjects) Runtime(_ context.Context, id string) (api.Runtime, error) {
	rt, ok := f.runtimes[id]
	if !ok {
		return api.Runtime{}, errors.New("unknown project")
	}
	return rt, nil
}

func newServer(t *testing.T) (*httptest.Server, *api.Server) {
	t.Helper()
	projects := &fakeProjects{runtimes: map[string]api.Runtime{}}
	projects.add(api.ProjectInfo{ID: "p1", Name: "one", Root: "/one"})
	projects.add(api.ProjectInfo{ID: "p2", Name: "two", Root: "/two"})
	s := api.New(projects, userToken)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv, s
}

func do(t *testing.T, srv *httptest.Server, method, path, token string, body any) (*http.Response, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequest(method, srv.URL+path, &buf)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

func TestAuthAndSeedSkeleton(t *testing.T) {
	srv, _ := newServer(t)
	if resp, _ := do(t, srv, "GET", "/v1/projects/p1/skeleton", "", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: status %d", resp.StatusCode)
	}
	if resp, out := do(t, srv, "POST", "/v1/projects/p1/commands", userToken, map[string]any{"commands": []map[string]any{{"type": "CreateNode", "payload": map[string]any{"id": "x", "type": "Request", "attrs": map[string]any{"text": "t"}}}}}); resp.StatusCode != http.StatusOK {
		t.Fatalf("seed: %d %v", resp.StatusCode, out)
	}
	_, sk := do(t, srv, "GET", "/v1/projects/p1/skeleton", userToken, nil)
	if n := len(sk["nodes"].([]any)); n == 0 {
		t.Fatal("skeleton is empty after seeding")
	}
	_, other := do(t, srv, "GET", "/v1/projects/p2/skeleton", userToken, nil)
	if n := len(other["nodes"].([]any)); n != 0 {
		t.Fatalf("project p2 sees %d nodes of p1", n)
	}
	if _, v := do(t, srv, "GET", "/v1/projects/p1/verify", userToken, nil); v["ok"] != true {
		t.Fatalf("verify: %v", v)
	}
	if resp, _ := do(t, srv, "GET", "/v1/projects/nope/skeleton", userToken, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown project: status %d", resp.StatusCode)
	}
}

func TestBuilderTokenIsLimitedToItsProject(t *testing.T) {
	srv, _ := newServer(t)
	_, out := do(t, srv, "POST", "/v1/projects/p1/clients", userToken, map[string]string{"actor": "claude-code"})
	builder := out["token"].(string)

	create := map[string]any{"commands": []map[string]any{{"type": "CreateNode", "payload": map[string]any{"id": "x", "type": "Block", "attrs": map[string]any{"name": "extra"}}}}}
	if resp, out := do(t, srv, "POST", "/v1/projects/p1/commands", builder, create); resp.StatusCode != http.StatusOK {
		t.Fatalf("builder create: %d %v", resp.StatusCode, out)
	}
	if resp, _ := do(t, srv, "POST", "/v1/projects/p2/commands", builder, create); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("builder in another project: status %d, want 403", resp.StatusCode)
	}
	confirm := map[string]any{"commands": []map[string]any{{"type": "ConfirmNode", "expectedRevision": 1, "payload": map[string]any{"id": "x"}}}}
	if resp, _ := do(t, srv, "POST", "/v1/projects/p1/commands", builder, confirm); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("builder confirm: status %d, want 403", resp.StatusCode)
	}
	for _, path := range []string{"/v1/projects/p1/export"} {
		if resp, _ := do(t, srv, "GET", path, builder, nil); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("builder %s: status %d, want 403", path, resp.StatusCode)
		}
	}
	if resp, _ := do(t, srv, "POST", "/v1/projects/p1/clients", builder, map[string]string{"actor": "claude-code"}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("builder minting tokens: status %d, want 403", resp.StatusCode)
	}
	if resp, _ := do(t, srv, "POST", "/v1/projects", builder, map[string]string{"name": "x", "root": "/x"}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("builder creating projects: status %d, want 403", resp.StatusCode)
	}
}

func TestProjectListAndCreate(t *testing.T) {
	srv, s := newServer(t)
	resp, _ := do(t, srv, "POST", "/v1/projects", userToken, map[string]string{"name": "three", "root": "/three"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create: status %d", resp.StatusCode)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/v1/projects", nil)
	req.Header.Set("Authorization", "Bearer "+s.IssueToken("claude-code", "p2"))
	r, _ := http.DefaultClient.Do(req)
	var list []api.ProjectInfo
	json.NewDecoder(r.Body).Decode(&list)
	r.Body.Close()
	if len(list) != 1 || list[0].ID != "p2" {
		t.Fatalf("builder sees %+v, want only p2", list)
	}
}

func TestStaleCommandIsConflict(t *testing.T) {
	srv, _ := newServer(t)
	create := map[string]any{"commands": []map[string]any{{"type": "CreateNode", "payload": map[string]any{"id": "x", "type": "Block", "attrs": map[string]any{}}}}}
	do(t, srv, "POST", "/v1/projects/p1/commands", userToken, create)
	update := map[string]any{"commands": []map[string]any{{"type": "UpdateNode", "expectedRevision": 5, "payload": map[string]any{"id": "x", "attrs": map[string]any{"name": "y"}}}}}
	if resp, _ := do(t, srv, "POST", "/v1/projects/p1/commands", userToken, update); resp.StatusCode != http.StatusConflict {
		t.Fatalf("stale update: status %d, want 409", resp.StatusCode)
	}
}

func TestBodyMustBeUTF8(t *testing.T) {
	srv, _ := newServer(t)
	// "名" in Big5 (a Windows code page) inside an otherwise valid command.
	body := []byte(`{"commands":[{"type":"CreateNode","payload":{"id":"x","type":"Block","attrs":{"name":"` + "\xa6\x57" + `"}}}]}`)
	req, _ := http.NewRequest("POST", srv.URL+"/v1/projects/p1/commands", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+userToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("non-UTF-8 body: status %d, want 400", resp.StatusCode)
	}
	if _, sk := do(t, srv, "GET", "/v1/projects/p1/skeleton", userToken, nil); len(sk["nodes"].([]any)) != 0 {
		t.Fatal("a non-UTF-8 command was written")
	}
	ok := map[string]any{"commands": []map[string]any{{"type": "CreateNode", "payload": map[string]any{"id": "x", "type": "Block", "attrs": map[string]any{"name": "名"}}}}}
	if resp, out := do(t, srv, "POST", "/v1/projects/p1/commands", userToken, ok); resp.StatusCode != http.StatusOK {
		t.Fatalf("UTF-8 body: %d %v", resp.StatusCode, out)
	}
}

func TestStreamPushesNewEvents(t *testing.T) {
	srv, _ := newServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/projects/p1/stream?after=0", nil)
	req.Header.Set("Authorization", "Bearer "+userToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	create := map[string]any{"commands": []map[string]any{{"type": "CreateNode", "payload": map[string]any{"type": "Block", "attrs": map[string]any{"name": "live"}}}}}
	do(t, srv, "POST", "/v1/projects/p1/commands", userToken, create)

	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "event: NodeCreated") {
			return
		}
	}
	t.Fatalf("stream ended without NodeCreated: %v", sc.Err())
}
