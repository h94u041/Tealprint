package build

import (
	"context"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/memory"
	"tealprint/internal/policy"
)

// TealPrint asks by default and learns, by kind of situation, when it no
// longer needs to (spec 5.2): each situation is a TealPrint note in the
// engineering memory. Every time the user goes on, the note gets positive
// feedback; at the threshold it becomes long-term memory and TealPrint stops
// asking, showing a notice instead (the work can still be undone). Marking the
// note as wrong in the memory brings the question back.

// Situations TealPrint learns about.
const (
	// SituationBuildOutside: 施工 on a block reaches features outside it.
	SituationBuildOutside = "build_outside"
	// SituationBuildMajor: 施工 on a block was major or high risk, so the block
	// was built alone and the rest became dashed blocks for the user to keep.
	SituationBuildMajor = "build_major"
)

var situationText = map[string]string{
	SituationBuildOutside: "從積木按「施工」、提案牽涉這個積木以外的功能時，你選擇照樣施工",
	SituationBuildMajor:   "從積木按「施工」、提案是大幅修改或高風險時，你保留 AI 另外提出的虛線積木",
}

func situationNote(g *graph.Graph, situation string) *graph.Node {
	for _, n := range g.Nodes() {
		if n.Type == "Note" && n.Attrs["situation"] == situation {
			return n
		}
	}
	return nil
}

// Learned reports whether TealPrint has learned not to ask about a situation:
// its note is long-term memory and not marked wrong.
func Learned(g *graph.Graph, situation string) bool {
	n := situationNote(g, situation)
	return n != nil && !n.Provisional && !policy.Objected(n)
}

// LearnFrom records the user's answer in a situation: going on is positive
// feedback; anything else starts the count over.
func LearnFrom(ctx context.Context, en *engine.Engine, situation string, wentOn bool) error {
	var cmds []engine.Command
	var id string
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		if n := situationNote(g, situation); n != nil {
			id = n.ID
			if !wentOn && policy.Feedback(n) > 0 {
				cmds = append(cmds, command(engine.UpdateNode, n.Revision, map[string]any{"id": n.ID, "attrs": map[string]any{"feedback": 0}}))
			}
		}
	})
	if id == "" {
		id = ids.New()
		cmds = append(cmds, command(engine.CreateNode, 0, map[string]any{"id": id, "type": "Note", "attrs": map[string]any{
			"text": situationText[situation], "kind": "policy", "situation": situation, "feedback": 0,
		}}))
	}
	if len(cmds) > 0 {
		if _, err := en.Execute(ctx, events.ActorTealPrint, cmds); err != nil {
			return err
		}
	}
	if !wentOn {
		return nil
	}
	var fb []engine.Command
	en.Projection().Read(func(g *graph.Graph, _ int64) { fb = memory.Feedback(g, []string{id}) })
	if len(fb) == 0 {
		return nil
	}
	_, err := en.Execute(ctx, events.ActorTealPrint, fb)
	return err
}

// RemoveDashed removes blocks that do not exist yet (dashed, no code), for the
// user who did not want them. Anything with code is left alone.
func RemoveDashed(ctx context.Context, en *engine.Engine, blocks []string) error {
	var cmds []engine.Command
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		withCode := map[string]bool{}
		for _, e := range g.Edges() {
			if e.Type == "binds" || e.Type == "shares" {
				withCode[e.From] = true
			}
		}
		for _, id := range blocks {
			n, ok := g.Node(id)
			if !ok || n.Type != "Block" || n.Attrs["status"] != graph.StatusPlanned || withCode[id] {
				continue
			}
			// The guard lets a block go only after the removal check (policy.Guard);
			// a dashed block has no changes for other features to contain.
			cmds = append(cmds,
				command(engine.UpdateNode, n.Revision, map[string]any{"id": n.ID, "attrs": map[string]any{"removal": "checked"}}),
				command(engine.RemoveNode, n.Revision+1, map[string]any{"id": n.ID}),
			)
		}
	})
	if len(cmds) == 0 {
		return nil
	}
	_, err := en.Execute(ctx, events.ActorUser, cmds)
	return err
}
