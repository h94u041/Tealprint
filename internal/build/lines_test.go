package build_test

import (
	"context"
	"encoding/json"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/events"
	"tealprint/internal/ids"
)

// Same-batch lines (spec 13.1): the blocks a construction marked, by request
// or by each message said while it was building.
func TestBatches(t *testing.T) {
	dir := gitRepo(t)
	_, en := setup(t, dir)
	ctx := context.Background()
	record := func(typ string, actor string, payload map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		if _, err := en.Record(ctx, []events.Draft{{ID: ids.New(), Type: typ, Stream: events.StreamAction, Actor: actor, Payload: raw}}); err != nil {
			t.Fatal(err)
		}
	}
	mark := func(cs string, blocks ...string) {
		record("ChangeMarked", events.ActorAgent, map[string]any{"changeSet": cs, "blocks": blocks, "op": "modify", "path": "src/" + blocks[0] + ".ts"})
	}
	// "cs" is the proposal from setup (request "支援暴擊").
	mark("cs", "combat")
	record("UserSaid", events.ActorUser, map[string]any{"changeSet": "cs", "text": "順便把地圖也放大"})
	mark("cs", "map")
	mark("cs", "combat", "map")

	byRequest, err := build.Batches(ctx, en, build.UnitRequest)
	if err != nil || len(byRequest) != 1 || len(byRequest[0].Blocks) != 2 || byRequest[0].Label != "支援暴擊" {
		t.Fatalf("by request = %+v %v", byRequest, err)
	}
	byMessage, _ := build.Batches(ctx, en, build.UnitMessage)
	if len(byMessage) != 2 {
		t.Fatalf("by message = %+v", byMessage)
	}
	labels := map[string][]string{}
	for _, b := range byMessage {
		labels[b.Label] = b.Blocks
	}
	if got := labels["支援暴擊"]; len(got) != 1 || got[0] != "combat" {
		t.Errorf("the request's batch = %v", got)
	}
	if got := labels["順便把地圖也放大"]; len(got) != 2 {
		t.Errorf("the message's batch = %v", got)
	}

	// A taken-back change is not part of a batch.
	marks, _ := build.ReadMarks(ctx, en.Log())
	record("ChangeReverted", events.ActorUser, map[string]any{"of": marks[0].Seq})
	byRequest, _ = build.Batches(ctx, en, build.UnitRequest)
	if len(byRequest) != 1 || len(byRequest[0].Blocks) != 2 {
		t.Errorf("after reverting the first change: %+v", byRequest)
	}
}

// Not conforming to the working document: the builder's mark, cleared again.
func TestConformanceMarks(t *testing.T) {
	dir := gitRepo(t)
	_, en := setup(t, dir)
	ctx := context.Background()
	if err := build.MarkConformance(ctx, en, events.ActorAgent, "combat", "文檔說暴擊倍率可以設定，程式碼寫死"); err != nil {
		t.Fatal(err)
	}
	d, _ := en.Projection().Detail("combat")
	if d.Node.Attrs["docMismatch"] != "文檔說暴擊倍率可以設定，程式碼寫死" || !d.Node.Provisional {
		t.Fatalf("marked: %v provisional=%v", d.Node.Attrs["docMismatch"], d.Node.Provisional)
	}
	if err := build.MarkConformance(ctx, en, events.ActorUser, "combat", ""); err != nil {
		t.Fatal(err)
	}
	d, _ = en.Projection().Detail("combat")
	if _, still := d.Node.Attrs["docMismatch"]; still {
		t.Fatalf("cleared: %v", d.Node.Attrs["docMismatch"])
	}
	if err := build.MarkConformance(ctx, en, events.ActorUser, "nope", "x"); err == nil {
		t.Fatal("an unknown block")
	}
}
