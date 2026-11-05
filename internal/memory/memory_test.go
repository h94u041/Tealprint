package memory_test

import (
	"context"
	"encoding/json"
	"testing"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/capability"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	mem "tealprint/internal/memory"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

func setup(t *testing.T) *engine.Engine {
	t.Helper()
	reg := types.NewRegistry()
	en := engine.New(memory.New(), projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	return en
}

func run(t *testing.T, en *engine.Engine, actor string, cmds ...map[string]any) {
	t.Helper()
	var out []engine.Command
	for _, c := range cmds {
		raw, _ := json.Marshal(c["payload"])
		rev, _ := c["rev"].(int)
		out = append(out, engine.Command{Type: c["type"].(string), ExpectedRevision: rev, Payload: raw})
	}
	if _, err := en.Execute(context.Background(), actor, out); err != nil {
		t.Fatal(err)
	}
}

func create(id, typ, text string) map[string]any {
	return map[string]any{"type": engine.CreateNode, "payload": map[string]any{"id": id, "type": typ, "attrs": map[string]any{"text": text, "name": text}}}
}

func edge(typ, from, to string) map[string]any {
	return map[string]any{"type": engine.CreateEdge, "payload": map[string]any{"type": typ, "from": from, "to": to}}
}

func TestRelevantFollowsAreasAndKeepsFutureDirections(t *testing.T) {
	en := setup(t)
	run(t, en, events.ActorUser,
		create("area", "Block", "Combat"), create("dmg", "Block", "Damage"), edge("contains", "area", "dmg"),
		create("other", "Block", "Map"),
		create("c1", "Constraint", "武器不能綁定 Player"), edge("constrains", "c1", "area"),
		create("c2", "Constraint", "地圖用格子"), edge("constrains", "c2", "other"),
		create("f1", "FutureDirection", "未來要支援 PvP"), edge("anticipates", "f1", "other"),
		create("d1", "Decision", "全專案用 UTF-8"),
	)
	var got []mem.Item
	en.Projection().Read(func(g *graph.Graph, _ int64) { got = mem.Relevant(g, []string{"dmg"}) })
	ids := map[string]bool{}
	for _, it := range got {
		ids[it.ID] = true
	}
	if !ids["c1"] || !ids["f1"] || !ids["d1"] || ids["c2"] {
		t.Fatalf("relevant = %+v; want c1 (via area), f1 (future), d1 (global), not c2", got)
	}
}

func TestFeedbackPromotesNotesAndAsksForBigFacts(t *testing.T) {
	en := setup(t)
	ctx := context.Background()
	run(t, en, events.ActorUser, create("b1", "Block", "A"), create("b2", "Block", "B"), create("b3", "Block", "C"), create("b4", "Block", "D"), create("b5", "Block", "E"))
	// AI-made memories are pending (provisional).
	run(t, en, events.ActorTealPrint, create("n1", "Note", "store 讀 blob 偏好串流"), create("c1", "Constraint", "回滾不改寫 Git 歷史"))
	for _, b := range []string{"b1", "b2", "b3", "b4", "b5"} {
		run(t, en, events.ActorUser, edge("constrains", "c1", b))
	}

	for round := 0; round < policy.FeedbackThreshold; round++ {
		var cmds []engine.Command
		en.Projection().Read(func(g *graph.Graph, _ int64) { cmds = mem.Feedback(g, []string{"n1", "c1"}, mem.DefaultLevels) })
		if _, err := en.Execute(ctx, events.ActorTealPrint, cmds); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
	}
	note, _ := en.Projection().Detail("n1")
	if note.Node.Provisional {
		t.Fatal("note with enough feedback was not promoted")
	}
	fact, _ := en.Projection().Detail("c1")
	if !fact.Node.Provisional {
		t.Fatal("a fact on 5 blocks was promoted without asking")
	}
	asked := false
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Question" && n.Attrs["kind"] == "promote" {
				asked = true
			}
		}
	})
	if !asked {
		t.Fatal("no question was raised for the big fact")
	}
}

func TestObjectionStopsUseAndPromotion(t *testing.T) {
	en := setup(t)
	run(t, en, events.ActorTealPrint, create("n1", "Note", "錯的筆記"))
	var n graph.Node
	en.Projection().Read(func(g *graph.Graph, _ int64) { x, _ := g.Node("n1"); n = *x })
	if _, err := en.Execute(context.Background(), events.ActorTealPrint, []engine.Command{mem.Object(&n)}); err == nil {
		t.Fatal("AI objected on the user's behalf")
	}
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{mem.Object(&n)}); err != nil {
		t.Fatal(err)
	}
	var cmds []engine.Command
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		cmds = mem.Feedback(g, []string{"n1"}, mem.DefaultLevels)
		if len(mem.Relevant(g, nil)) != 0 {
			t.Error("objected memory is still used")
		}
	})
	if len(cmds) != 0 {
		t.Fatal("objected memory still gets feedback")
	}
}

// Promotion follows its confirmation level (spec 5.2): 事後提示 promotes and
// leaves a notice; 每次問 asks every time, once per memory while the question
// is out.
func TestPromotionFollowsItsLevel(t *testing.T) {
	en := setup(t)
	ctx := context.Background()
	run(t, en, events.ActorTealPrint, create("n1", "Note", "小筆記"), create("c1", "Constraint", "只影響一個積木的事實"))
	levels := mem.Levels{Note: policy.Notify, Fact: policy.Always}
	for round := 0; round < policy.FeedbackThreshold+2; round++ {
		var cmds []engine.Command
		en.Projection().Read(func(g *graph.Graph, _ int64) { cmds = mem.Feedback(g, []string{"n1", "c1"}, levels) })
		if _, err := en.Execute(ctx, events.ActorTealPrint, cmds); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
	}
	note, _ := en.Projection().Detail("n1")
	if note.Node.Provisional || note.Node.Attrs["promotionNotice"] == nil {
		t.Fatalf("事後提示: promoted with a notice; got provisional=%v %v", note.Node.Provisional, note.Node.Attrs)
	}
	fact, _ := en.Projection().Detail("c1")
	if !fact.Node.Provisional {
		t.Fatal("每次問: a small fact was promoted without asking")
	}
	questions := 0
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Question" && n.Attrs["kind"] == "promote" {
				questions++
			}
		}
	})
	if questions != 1 {
		t.Fatalf("asked %d times; want once while the question is out", questions)
	}
}
