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

var situationText = map[string]string{}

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
	levels := PromotionLevels(ctx, en)
	en.Projection().Read(func(g *graph.Graph, _ int64) { fb = memory.Feedback(g, []string{id}, levels) })
	if len(fb) == 0 {
		return nil
	}
	_, err := en.Execute(ctx, events.ActorTealPrint, fb)
	return err
}
