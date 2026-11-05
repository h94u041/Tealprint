package flowapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/capabilities/search/fts"
	"tealprint/capabilities/store/memory"
	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/capability"
	"tealprint/internal/engine"
	"tealprint/internal/flowapi"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/search"
	"tealprint/internal/types"
)

// The glossary with aliases, and finding a term by its alias.
func TestGlossaryAndSearch(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "crit.go"), []byte("package game\n\n// 會心一擊的倍率\nconst CritMultiplier = 2\n"), 0o644)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st, Cache: t.TempDir()}
	pool := &search.Pool{Open: fts.Open}
	defer pool.Close()
	flowapi.Mount(s, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Background: context.Background(),
		Search:     pool,
	})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	call := func(method, path string, body any, out any) int {
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		req, _ := http.NewRequest(method, srv.URL+"/v1/projects/p"+path, &buf)
		req.Header.Set("Authorization", "Bearer user")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if out != nil {
			json.NewDecoder(resp.Body).Decode(out)
		}
		return resp.StatusCode
	}
	type term struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Aliases     []string `json:"aliases"`
		Provisional bool     `json:"provisional"`
		Revision    int      `json:"revision"`
	}
	var list []term
	if code := call("POST", "/glossary", map[string]any{"name": "暴擊", "meaning": "傷害乘上倍率的一擊", "aliases": []string{" crit ", "會心一擊", "crit", "暴擊"}}, &list); code != 200 {
		t.Fatalf("add: %d", code)
	}
	if len(list) != 1 || strings.Join(list[0].Aliases, ",") != "crit,會心一擊" || list[0].Provisional {
		t.Fatalf("glossary = %+v", list)
	}
	// One name, one thing.
	if code := call("POST", "/glossary", map[string]any{"name": "爆擊", "meaning": "x", "aliases": []string{"CRIT"}}, nil); code != http.StatusConflict {
		t.Fatalf("an alias of another term was taken: %d", code)
	}
	if code := call("PUT", "/glossary/"+list[0].ID, map[string]any{"name": "暴擊", "meaning": "傷害乘上倍率", "aliases": []string{"crit"}, "revision": list[0].Revision}, &list); code != 200 || len(list[0].Aliases) != 1 {
		t.Fatalf("edit: %d %+v", code, list)
	}

	// Asked by its alias, the term and the code come back.
	var hits []search.Hit
	if code := call("GET", "/search?q="+"crit%20%E7%9A%84%E5%80%8D%E7%8E%87", nil, &hits); code != 200 {
		t.Fatalf("search: %d", code)
	}
	var got []string
	for _, h := range hits {
		got = append(got, h.ID)
	}
	if !strings.Contains(strings.Join(got, ","), "node:"+list[0].ID) || !strings.Contains(strings.Join(got, ","), "file:crit.go") {
		t.Fatalf("hits = %v", got)
	}
	if code := call("GET", "/search?q=crit&kinds=code", nil, &hits); code != 200 || len(hits) != 1 || hits[0].ID != "file:crit.go" {
		t.Fatalf("kinds=code: %d %+v", code, hits)
	}
}
