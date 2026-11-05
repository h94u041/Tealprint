package projectapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"tealprint/internal/api"
	"tealprint/internal/events"
	"tealprint/internal/project"
	"tealprint/internal/projectapi"
)

type projects struct{ reg *project.Registry }

func (p projects) List() []api.ProjectInfo { return nil }
func (p projects) Create(context.Context, string, string) (api.ProjectInfo, error) {
	return api.ProjectInfo{}, nil
}
func (p projects) Runtime(context.Context, string) (api.Runtime, error) { return api.Runtime{}, nil }

func TestSetupRenameGitAndRemove(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	reg, _ := project.OpenRegistry(t.TempDir())
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module demo\n"), 0o644)
	p, _ := reg.Add("demo", root, "", false)
	busy := false
	s := api.New(projects{reg}, "user")
	projectapi.Mount(s, projectapi.Deps{Registry: reg, Active: func(string) bool { return busy }})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	call := func(method, path, token string, body any) (int, projectapi.View) {
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		req, _ := http.NewRequest(method, srv.URL+"/v1/projects/"+p.ID+path, &buf)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var v projectapi.View
		json.NewDecoder(resp.Body).Decode(&v)
		return resp.StatusCode, v
	}

	code, v := call("GET", "/setup", "user", nil)
	// Ready without Git: TealPrint keeps its own snapshots.
	if code != 200 || !v.Readiness.Ready || v.Readiness.GitRepo || len(v.Tests) != 3 || v.Readiness.Languages[0] != "Go" {
		t.Fatalf("setup: %d %+v", code, v)
	}
	if code, _ := call("POST", "/git", s.IssueToken(events.ActorClaudeCode, p.ID), nil); code != http.StatusForbidden {
		t.Fatalf("builder ran git init: %d", code)
	}
	if code, v = call("POST", "/git", "user", nil); code != 200 || !v.Readiness.Ready {
		t.Fatalf("git: %d %+v", code, v.Readiness)
	}
	if code, _ = call("PATCH", "", "user", map[string]any{"ignore": []string{"a/b"}}); code != 400 {
		t.Fatalf("a path was accepted as an ignored folder: %d", code)
	}
	if code, v = call("PATCH", "", "user", map[string]any{"name": "示範", "noTests": true, "ignore": []string{"tmp/"}}); code != 200 ||
		v.Project.Name != "示範" || len(v.Tests) != 0 || v.Project.Ignore[0] != "tmp" {
		t.Fatalf("update: %d %+v", code, v)
	}
	busy = true
	if code, _ = call("DELETE", "", "user", nil); code != http.StatusConflict {
		t.Fatalf("removed during construction: %d", code)
	}
	busy = false
	if code, _ = call("DELETE", "", "user", nil); code != 200 {
		t.Fatalf("remove: %d", code)
	}
	if got, _ := reg.Get(p.ID); !got.Hidden {
		t.Fatal("project still listed")
	}
}
