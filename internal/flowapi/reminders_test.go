package flowapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/capability"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/flowapi"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

func TestFutureDirectionsRemind(t *testing.T) {
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	ctx := context.Background()
	exec := func(actor string, cmds ...map[string]any) {
		var out []engine.Command
		for _, c := range cmds {
			typ := engine.CreateNode
			if c["from"] != nil {
				typ = engine.CreateEdge
			}
			raw, _ := json.Marshal(c)
			out = append(out, engine.Command{Type: typ, Payload: raw})
		}
		if _, err := en.Execute(ctx, actor, out); err != nil {
			t.Fatal(err)
		}
	}
	exec(events.ActorUser,
		map[string]any{"id": "combat", "type": "Block", "attrs": map[string]any{"name": "戰鬥"}},
		map[string]any{"id": "dmg", "type": "Block", "attrs": map[string]any{"name": "傷害"}},
		map[string]any{"id": "map", "type": "Block", "attrs": map[string]any{"name": "地圖"}},
		map[string]any{"type": "contains", "from": "combat", "to": "dmg"},
		map[string]any{"id": "pvp", "type": "FutureDirection", "attrs": map[string]any{"text": "未來要支援 PvP"}},
		map[string]any{"id": "fog", "type": "FutureDirection", "attrs": map[string]any{"text": "地圖之後要有迷霧"}},
		map[string]any{"type": "anticipates", "from": "fog", "to": "map"},
	)
	// A pending direction the AI noted, on the combat area.
	exec(events.ActorTealPrint,
		map[string]any{"id": "net", "type": "FutureDirection", "attrs": map[string]any{"text": "戰鬥結果之後要能在網路上同步"}},
		map[string]any{"type": "anticipates", "from": "net", "to": "combat"},
	)
	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Engine: en, Objects: st}
	flowapi.Mount(s, flowapi.Deps{Project: func(context.Context, string) (build.Project, error) { return project, nil }, Background: ctx})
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
	type reminder struct {
		ID    string `json:"id"`
		Tier  string `json:"tier"`
		Block string `json:"block"`
	}
	ids := func(rs []reminder) map[string]string {
		out := map[string]string{}
		for _, r := range rs {
			out[r.ID] = r.Tier
		}
		return out
	}
	// The damage block: the direction on its area and the project-wide one, not the map's.
	var rs []reminder
	call("GET", "/reminders?blocks=dmg", nil, &rs)
	got := ids(rs)
	if len(got) != 2 || got["net"] != "pending" || got["pvp"] != "long-term" {
		t.Fatalf("reminders = %+v", rs)
	}
	// Ignore: not for this block any more, and the memory is not confirmed by it.
	if code := call("POST", "/reminders/ignore", map[string]string{"memory": "net", "block": "dmg"}, nil); code != 200 {
		t.Fatalf("ignore: %d", code)
	}
	call("GET", "/reminders?blocks=dmg", nil, &rs)
	if got := ids(rs); len(got) != 1 || got["pvp"] == "" {
		t.Fatalf("after ignoring: %+v", rs)
	}
	if d, _ := en.Projection().Detail("net"); !d.Node.Provisional {
		t.Fatal("ignoring confirmed the memory")
	}
	// Still reminded on another block of the area.
	call("GET", "/reminders?blocks=combat", nil, &rs)
	if got := ids(rs); got["net"] == "" {
		t.Fatalf("ignored everywhere: %+v", rs)
	}
	// Accept: long-term memory.
	if code := call("POST", "/memory/net/accept", nil, nil); code != 200 {
		t.Fatalf("accept: %d", code)
	}
	call("GET", "/reminders?blocks=combat", nil, &rs)
	if got := ids(rs); got["net"] != "long-term" {
		t.Fatalf("after accepting: %+v", rs)
	}
}
