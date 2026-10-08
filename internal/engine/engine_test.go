package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/capability"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

func newEngine(t *testing.T) (*engine.Engine, *memory.Store, *types.Registry) {
	t.Helper()
	s := memory.New()
	reg := types.NewRegistry()
	caps := capability.NewRegistry()
	if err := caps.Register(capability.KindStore, "memory", s); err != nil {
		t.Fatal(err)
	}
	return engine.New(s, projection.New(reg), reg, caps), s, reg
}

func cmd(typ string, rev int, payload any) engine.Command {
	raw, _ := json.Marshal(payload)
	return engine.Command{Type: typ, ExpectedRevision: rev, Payload: raw}
}

func block(id, name string) engine.Command {
	return cmd(engine.CreateNode, 0, map[string]any{"id": id, "type": "Block", "attrs": map[string]any{"name": name}})
}

func dep(from, to string) engine.Command {
	return cmd(engine.CreateEdge, 0, map[string]any{"type": "depends_on", "from": from, "to": to})
}

func TestBatchCreatesGraphWithLayers(t *testing.T) {
	en, _, _ := newEngine(t)
	ctx := context.Background()
	_, err := en.Execute(ctx, events.ActorUser, []engine.Command{
		block("a", "events"), block("b", "projection"), block("c", "engine"),
		dep("b", "a"), dep("c", "b"), dep("c", "a"),
	})
	if err != nil {
		t.Fatal(err)
	}
	sk := en.Projection().Skeleton()
	layers := map[string]int{}
	for _, n := range sk.Nodes {
		layers[n.Name] = n.Layer
	}
	if layers["events"] != 0 || layers["projection"] != 1 || layers["engine"] != 2 {
		t.Fatalf("layers = %v, want events 0, projection 1, engine 2", layers)
	}
	if len(sk.Edges) != 3 || sk.Seq != 6 {
		t.Fatalf("skeleton has %d edges at seq %d", len(sk.Edges), sk.Seq)
	}
}

func TestInvalidBatchWritesNothing(t *testing.T) {
	en, s, _ := newEngine(t)
	ctx := context.Background()
	_, err := en.Execute(ctx, events.ActorUser, []engine.Command{
		block("a", "x"),
		cmd(engine.CreateEdge, 0, map[string]any{"type": "provides", "from": "a", "to": "a"}), // provides needs a Contract
	})
	if err == nil {
		t.Fatal("invalid edge accepted")
	}
	if seq, _, _ := s.Head(ctx); seq != 0 {
		t.Fatalf("failed batch wrote %d events", seq)
	}
}

func TestStaleRevisionIsRejected(t *testing.T) {
	en, _, _ := newEngine(t)
	ctx := context.Background()
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{block("a", "x")}); err != nil {
		t.Fatal(err)
	}
	update := func(rev int, name string) error {
		_, err := en.Execute(ctx, events.ActorUser, []engine.Command{
			cmd(engine.UpdateNode, rev, map[string]any{"id": "a", "attrs": map[string]any{"name": name}}),
		})
		return err
	}
	if err := update(1, "y"); err != nil {
		t.Fatal(err)
	}
	if err := update(1, "z"); !errors.Is(err, engine.ErrConflict) {
		t.Fatalf("stale update err = %v, want ErrConflict", err)
	}
}

func TestBuilderChangesAreProvisionalAndOnlyUserConfirms(t *testing.T) {
	en, _, _ := newEngine(t)
	ctx := context.Background()
	if _, err := en.Execute(ctx, events.ActorClaudeCode, []engine.Command{block("a", "extra")}); err != nil {
		t.Fatal(err)
	}
	d, _ := en.Projection().Detail("a")
	if !d.Node.Provisional {
		t.Fatal("builder change is not provisional")
	}
	confirm := []engine.Command{cmd(engine.ConfirmNode, 1, map[string]any{"id": "a"})}
	if _, err := en.Execute(ctx, events.ActorClaudeCode, confirm); !errors.Is(err, engine.ErrForbidden) {
		t.Fatalf("builder confirm err = %v, want ErrForbidden", err)
	}
	if _, err := en.Execute(ctx, events.ActorUser, confirm); err != nil {
		t.Fatal(err)
	}
	if d, _ := en.Projection().Detail("a"); d.Node.Provisional {
		t.Fatal("node still provisional after user confirm")
	}
}

func TestRebuildMatchesLiveProjection(t *testing.T) {
	en, s, reg := newEngine(t)
	ctx := context.Background()
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{block("a", "x"), block("b", "y"), dep("b", "a")}); err != nil {
		t.Fatal(err)
	}
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{cmd(engine.RemoveNode, 1, map[string]any{"id": "a"})}); err != nil {
		t.Fatal(err)
	}
	rebuilt, err := projection.Rebuild(ctx, reg, s)
	if err != nil {
		t.Fatal(err)
	}
	live, _ := json.Marshal(en.Projection().Skeleton())
	again, _ := json.Marshal(rebuilt.Skeleton())
	if string(live) != string(again) {
		t.Fatalf("rebuild differs:\n%s\n%s", live, again)
	}
}

// A batch must see its own removals: no edge to a node removed earlier in it.
func TestBatchSeesItsOwnRemovals(t *testing.T) {
	en, s, _ := newEngine(t)
	ctx := context.Background()
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{block("a", "x"), block("b", "y")}); err != nil {
		t.Fatal(err)
	}
	head, _, _ := s.Head(ctx)
	_, err := en.Execute(ctx, events.ActorUser, []engine.Command{
		cmd(engine.RemoveNode, 1, map[string]any{"id": "a"}),
		dep("b", "a"),
	})
	if err == nil {
		t.Fatal("edge to a node removed in the same batch was accepted")
	}
	if after, _, _ := s.Head(ctx); after != head {
		t.Fatal("rejected batch wrote events")
	}
}

// A batch must see its own updates: revisions and attributes move forward
// command by command, exactly as they will after the batch is applied.
func TestBatchSeesItsOwnUpdates(t *testing.T) {
	en, _, _ := newEngine(t)
	ctx := context.Background()
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{block("a", "x")}); err != nil {
		t.Fatal(err)
	}
	_, err := en.Execute(ctx, events.ActorUser, []engine.Command{
		cmd(engine.UpdateNode, 1, map[string]any{"id": "a", "attrs": map[string]any{"name": "y"}}),
		cmd(engine.UpdateNode, 2, map[string]any{"id": "a", "attrs": map[string]any{"name": "z"}}),
	})
	if err != nil {
		t.Fatalf("second update in the same batch: %v", err)
	}
	if d, _ := en.Projection().Detail("a"); d.Node.Revision != 3 || d.Node.Attrs["name"] != "z" {
		t.Fatalf("node = %+v", d.Node)
	}
	_, err = en.Execute(ctx, events.ActorUser, []engine.Command{
		cmd(engine.UpdateNode, 3, map[string]any{"id": "a", "attrs": map[string]any{"name": "w"}}),
		cmd(engine.UpdateNode, 3, map[string]any{"id": "a", "attrs": map[string]any{"name": "v"}}),
	})
	if !errors.Is(err, engine.ErrConflict) {
		t.Fatalf("stale revision inside a batch: err = %v, want ErrConflict", err)
	}
}

func TestCycleIsReported(t *testing.T) {
	en, _, _ := newEngine(t)
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{
		block("a", "x"), block("b", "y"), dep("a", "b"), dep("b", "a"),
	}); err != nil {
		t.Fatal(err)
	}
	if c := en.Projection().Skeleton().Cyclic; len(c) == 0 {
		t.Fatal("cycle not reported")
	}
}
