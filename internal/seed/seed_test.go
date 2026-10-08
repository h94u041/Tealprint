package seed_test

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"tealprint/capabilities/resolver/gocode"
	"tealprint/capabilities/store/memory"
	"tealprint/internal/capability"
	"tealprint/internal/drift"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/projection"
	"tealprint/internal/seed"
	"tealprint/internal/types"
)

const repoRoot = "../.."

func newEngine(t *testing.T) *engine.Engine {
	t.Helper()
	reg := types.NewRegistry()
	return engine.New(memory.New(), projection.New(reg), reg, capability.NewRegistry())
}

func apply(t *testing.T, en *engine.Engine, actor string, cmds []engine.Command) {
	t.Helper()
	if len(cmds) == 0 {
		return
	}
	if _, err := en.Execute(context.Background(), actor, cmds); err != nil {
		t.Fatal(err)
	}
}

func plan(en *engine.Engine) (cmds []engine.Command) {
	en.Projection().Read(func(g *graph.Graph, _ int64) { cmds = seed.Plan(g) })
	return cmds
}

// The blueprint must own every source file exactly once, its statuses must
// match the code, and its dependencies must match the imports.
func TestBlueprintMatchesCode(t *testing.T) {
	en := newEngine(t)
	apply(t, en, events.ActorSeed, seed.Commands())
	code, err := gocode.Scan(repoRoot, seed.ScanOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(code.Files) == 0 {
		t.Fatal("scan found no source files")
	}
	var report drift.Report
	en.Projection().Read(func(g *graph.Graph, _ int64) { report = drift.Check(g, code) })
	for _, f := range report.Findings {
		t.Errorf("[%s %s] %s", f.Severity, f.Kind, f.Message)
	}
}

// Every functional section of the spec must be implemented by at least one
// feature block, and every reference must point at a real section.
func TestBlueprintCoversSpec(t *testing.T) {
	sections := specSections(t)
	notFeatures := map[string]string{
		"3.3": "目錄結構是慣例，由漂移偵測的歸屬檢查保證",
	}

	en := newEngine(t)
	apply(t, en, events.ActorSeed, seed.Commands())
	covered := map[string][]string{}
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		parents := g.Parents()
		hasChildren := map[string]bool{}
		for _, p := range parents {
			hasChildren[p] = true
		}
		for _, n := range g.Nodes() {
			if n.Type != "Block" || hasChildren[n.ID] {
				continue
			}
			name, _ := n.Attrs["name"].(string)
			refs, _ := n.Attrs["spec"].([]any)
			if len(refs) == 0 {
				t.Errorf("feature %q has no spec reference", name)
			}
			for _, r := range refs {
				id := r.(string)
				if _, ok := sections.all[id]; !ok {
					t.Errorf("feature %q references spec section %s, which does not exist", name, id)
				}
				covered[id] = append(covered[id], name)
			}
		}
	})
	for _, id := range sections.functional {
		if _, skip := notFeatures[id]; skip {
			continue
		}
		if len(covered[id]) == 0 {
			t.Errorf("spec section %s「%s」is not covered by any feature block", id, sections.all[id])
		}
	}
}

type specIndex struct {
	all        map[string]string // id -> title
	functional []string          // leaf sections of chapters 3–15
}

func specSections(t *testing.T) specIndex {
	t.Helper()
	f, err := os.Open(repoRoot + "/spec-v1.md")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// "## 4. 資料模型" and "### 4.4 事件" (subsections have no trailing dot).
	re := regexp.MustCompile(`^#{2,3} (\d+(?:\.\d+)?)\.?\s+(.*)$`)
	idx := specIndex{all: map[string]string{}}
	var order []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if m := re.FindStringSubmatch(sc.Text()); m != nil {
			idx.all[m[1]] = strings.TrimSpace(m[2])
			order = append(order, m[1])
		}
	}
	for _, id := range order {
		chapter := strings.SplitN(id, ".", 2)[0]
		n := 0
		for _, c := range chapter {
			n = n*10 + int(c-'0')
		}
		if n < 3 || n > 15 {
			continue
		}
		hasSub := false
		for _, other := range order {
			if strings.HasPrefix(other, id+".") {
				hasSub = true
			}
		}
		if !hasSub {
			idx.functional = append(idx.functional, id)
		}
	}
	if len(idx.functional) < 20 {
		t.Fatalf("parsed only %d functional spec sections; is the heading format still `## N. title`?", len(idx.functional))
	}
	return idx
}

func TestPlanIsIdempotent(t *testing.T) {
	en := newEngine(t)
	apply(t, en, events.ActorSeed, seed.Commands())
	if cmds := plan(en); len(cmds) != 0 {
		t.Fatalf("plan after seeding has %d commands, want 0", len(cmds))
	}
}

// Syncing an outdated project changes only what the blueprint owns and keeps
// the user's manual position.
func TestPlanUpdatesOwnedAttrsAndKeepsUserSettings(t *testing.T) {
	ctx := context.Background()
	en := newEngine(t)
	apply(t, en, events.ActorSeed, seed.Commands())

	var target graph.Node
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Attrs["key"] == "block:record" {
				target = *n
			}
		}
	})
	if target.ID == "" {
		t.Fatal("area block:record not found")
	}
	update := func(actor string, rev int, attrs map[string]any) {
		raw, _ := json.Marshal(map[string]any{"id": target.ID, "attrs": attrs})
		if _, err := en.Execute(ctx, actor, []engine.Command{{Type: engine.UpdateNode, ExpectedRevision: rev, Payload: raw}}); err != nil {
			t.Fatal(err)
		}
	}
	update(events.ActorSeed, 1, map[string]any{"description": "舊版說明", "missing": []string{"舊的"}})
	update(events.ActorUser, 2, map[string]any{"position": []float64{3, 4}})

	apply(t, en, events.ActorSeed, plan(en))
	d, _ := en.Projection().Detail(target.ID)
	if d.Node.Attrs["description"] == "舊版說明" {
		t.Error("outdated description was not updated")
	}
	if _, ok := d.Node.Attrs["missing"]; ok {
		t.Error("attribute removed from the blueprint was kept")
	}
	if pos, _ := d.Node.Attrs["position"].([]any); len(pos) != 2 {
		t.Errorf("user position was lost: %v", d.Node.Attrs["position"])
	}
	if cmds := plan(en); len(cmds) != 0 {
		t.Fatalf("plan not idempotent after sync: %d commands", len(cmds))
	}
}

// Blocks from an older blueprint without keys are replaced; nodes the user
// created are never touched.
func TestPlanReplacesOldSeedAndKeepsUserNodes(t *testing.T) {
	en := newEngine(t)
	old := []engine.Command{
		{Type: engine.CreateNode, Payload: json.RawMessage(`{"id":"old","type":"Block","attrs":{"name":"events"}}`)},
	}
	apply(t, en, events.ActorSeed, old)
	apply(t, en, events.ActorUser, []engine.Command{
		{Type: engine.CreateNode, Payload: json.RawMessage(`{"id":"mine","type":"Block","attrs":{"name":"我的積木"}}`)},
	})
	apply(t, en, events.ActorSeed, plan(en))
	if _, ok := en.Projection().Detail("old"); ok {
		t.Error("old seed block without a key was kept")
	}
	if _, ok := en.Projection().Detail("mine"); !ok {
		t.Error("user-created block was removed")
	}
	if cmds := plan(en); len(cmds) != 0 {
		t.Fatalf("plan not idempotent: %d commands", len(cmds))
	}
}
