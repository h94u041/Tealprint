package project_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/project"
	"tealprint/internal/store"
)

func TestRegistryPersistsAndRejectsDuplicates(t *testing.T) {
	home := t.TempDir()
	src := t.TempDir()
	reg, err := project.OpenRegistry(home)
	if err != nil {
		t.Fatal(err)
	}
	p, err := reg.Add("", src, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != filepath.Base(src) || p.DataDir != filepath.Join(home, "projects", p.ID) {
		t.Fatalf("unexpected project %+v", p)
	}
	if _, err := reg.Add("again", src, "", false); err == nil {
		t.Fatal("same folder registered twice")
	}
	if _, err := reg.Add("missing", filepath.Join(src, "nope"), "", false); err == nil {
		t.Fatal("missing folder accepted")
	}
	if _, err := reg.Add("empty", "  ", "", false); err == nil {
		t.Fatal("empty folder accepted (it would silently mean the working directory)")
	}
	reopened, err := project.OpenRegistry(home)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := reopened.Get(p.ID); !ok || got.Root != p.Root {
		t.Fatalf("project not persisted: %+v", got)
	}
}

func TestManagerIsolatesProjects(t *testing.T) {
	ctx := context.Background()
	reg, _ := project.OpenRegistry(t.TempDir())
	a, _ := reg.Add("a", t.TempDir(), "", false)
	b, _ := reg.Add("b", t.TempDir(), "", false)
	stores := map[string]*memory.Store{}
	setups := 0
	m := project.NewManager(reg, func(dir string) (store.Store, error) {
		s := memory.New()
		stores[dir] = s
		return s, nil
	}, func(context.Context, *project.Runtime) error { setups++; return nil })

	ra, err := m.Runtime(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := m.Runtime(ctx, a.ID); again != ra {
		t.Fatal("runtime opened twice")
	}
	raw, _ := json.Marshal(map[string]any{"type": "Block", "attrs": map[string]any{"name": "x"}})
	if _, err := ra.Engine.Execute(ctx, events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
	rb, err := m.Runtime(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rb.Projection.Seq() != 0 || ra.Projection.Seq() != 1 {
		t.Fatal("projects share state")
	}
	if setups != 2 {
		t.Fatalf("setup ran %d times, want 2", setups)
	}
	if _, err := m.Runtime(ctx, "nope"); err == nil {
		t.Fatal("unknown project opened")
	}
}

func TestUpdateRemoveAndRestore(t *testing.T) {
	ctx := context.Background()
	reg, _ := project.OpenRegistry(t.TempDir())
	src, moved := t.TempDir(), t.TempDir()
	p, _ := reg.Add("game", src, "", false)
	other, _ := reg.Add("other", t.TempDir(), "", false)
	m := project.NewManager(reg, func(string) (store.Store, error) { return memory.New(), nil }, nil)
	first, err := m.Runtime(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := reg.Update(p.ID, func(i *project.Info) error { i.Root = other.Root; return nil }); err == nil {
		t.Fatal("two projects share a folder")
	}
	if _, err := reg.Update(p.ID, func(i *project.Info) error { i.Name = " "; return nil }); err == nil {
		t.Fatal("empty name accepted")
	}
	if _, err := reg.Update(p.ID, func(i *project.Info) error {
		i.Name, i.Root, i.TestCommand = "遊戲", moved, "npm run test:unit"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rt, _ := m.Runtime(ctx, p.ID)
	if rt.Info.Root != moved || rt.Info.Name != "遊戲" || rt.Engine != first.Engine {
		t.Fatalf("opened project did not follow the new settings: %+v", rt.Info)
	}
	if first.Info.Root != src {
		t.Fatal("a runtime handed out earlier was changed underneath its reader")
	}
	if got := rt.Info.Tests(func(string) []string { return []string{"detected"} }); strings.Join(got, " ") != "npm run test:unit" {
		t.Fatalf("test command = %v", got)
	}

	if err := reg.Remove(p.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := reg.Get(p.ID); !got.Hidden {
		t.Fatal("removed project is still listed")
	}
	back, err := reg.Add("", moved, "", false)
	if err != nil || back.ID != p.ID || back.Hidden {
		t.Fatalf("re-adding the folder did not restore the project: %+v %v", back, err)
	}

	self, _ := reg.Add("TealPrint", t.TempDir(), "", true)
	if err := reg.Remove(self.ID); err == nil {
		t.Fatal("the self-hosted project was removed")
	}
}
