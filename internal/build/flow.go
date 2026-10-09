package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/memory"
	"tealprint/internal/policy"
)

// ErrState means the ChangeSet is not in a state that allows the operation.
var ErrState = errors.New("build: not allowed in the current state")

func command(typ string, rev int, payload any) engine.Command {
	raw, _ := json.Marshal(payload)
	return engine.Command{Type: typ, ExpectedRevision: rev, Payload: raw}
}

func changeSet(en *engine.Engine, id string) (*graph.Node, error) {
	d, ok := en.Projection().Detail(id)
	if !ok || d.Node.Type != "ChangeSet" {
		return nil, fmt.Errorf("unknown ChangeSet %s", id)
	}
	return &d.Node, nil
}

// Approve is the user's approval. New blocks from the proposal are created
// now; a proposal with no code changes is complete at this point. It reports
// whether construction should start.
func Approve(ctx context.Context, en *engine.Engine, csID string) (bool, error) {
	cs, err := changeSet(en, csID)
	if err != nil {
		return false, err
	}
	if cs.Attrs["status"] != policy.StatusProposed {
		return false, fmt.Errorf("%w: the ChangeSet is %v (open questions must be answered and re-planned first)", ErrState, cs.Attrs["status"])
	}
	needsBuild := len(list(cs.Attrs["items"])) > 0
	status := policy.StatusApproved
	if !needsBuild {
		status = policy.StatusDone
	}

	var cmds []engine.Command
	created := []string{}
	refs := map[string]string{}
	newBlocks := list(cs.Attrs["newBlocks"])
	for _, nb := range newBlocks {
		ref, _ := nb["ref"].(string)
		refs[ref] = ids.New()
	}
	resolve := func(v any) string {
		s, _ := v.(string)
		if id, ok := refs[s]; ok {
			return id
		}
		return s
	}
	artifacts := map[string]string{}
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if p, _ := n.Attrs["path"].(string); n.Type == "Artifact" && p != "" {
				artifacts[p] = n.ID
			}
		}
	})
	for _, nb := range newBlocks {
		id := resolve(nb["ref"])
		created = append(created, id)
		cmds = append(cmds, command(engine.CreateNode, 0, map[string]any{"id": id, "type": "Block", "attrs": map[string]any{
			"name": nb["name"], "description": nb["description"], "status": derivedNew(nb), "changeSet": csID,
		}}))
		if parent := resolve(nb["parent"]); parent != "" {
			cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "contains", "from": parent, "to": id}))
		}
		for _, f := range strs(nb["files"]) {
			aid, ok := artifacts[f]
			if !ok {
				aid = ids.New()
				artifacts[f] = aid
				cmds = append(cmds, command(engine.CreateNode, 0, map[string]any{"id": aid, "type": "Artifact", "attrs": map[string]any{"name": f, "path": f, "resolver": "gocode"}}))
			}
			cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "binds", "from": id, "to": aid}))
		}
	}
	for _, d := range list(cs.Attrs["newDependencies"]) {
		cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "depends_on", "from": resolve(d["from"]), "to": resolve(d["to"])}))
	}
	cmds = append([]engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{
		"status": status, "createdBlocks": created,
	}})}, cmds...)
	// Going on without handling the code that is not on the blueprint makes it definite (spec 9).
	en.Projection().Read(func(g *graph.Graph, _ int64) { cmds = append(cmds, adoptedConfirms(g)...) })
	if _, err := en.Execute(ctx, events.ActorUser, cmds); err != nil {
		return false, err
	}
	return needsBuild, nil
}

// Reject is the user turning a proposal down.
func Reject(ctx context.Context, en *engine.Engine, csID string) error {
	cs, err := changeSet(en, csID)
	if err != nil {
		return err
	}
	switch cs.Attrs["status"] {
	case policy.StatusProposed, policy.StatusWaiting:
	default:
		return fmt.Errorf("%w: only a proposal can be rejected (it is %v)", ErrState, cs.Attrs["status"])
	}
	_, err = en.Execute(ctx, events.ActorUser, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{"status": policy.StatusRejected}})})
	return err
}

// Answer is the user answering a question.
func Answer(ctx context.Context, en *engine.Engine, questionID, answer string) error {
	d, ok := en.Projection().Detail(questionID)
	if !ok || d.Node.Type != "Question" {
		return fmt.Errorf("unknown question %s", questionID)
	}
	var cmds []engine.Command
	cmds = append(cmds, command(engine.UpdateNode, d.Node.Revision, map[string]any{"id": questionID, "attrs": map[string]any{"answer": answer, "status": "answered"}}))
	// Answering a promotion question decides the memory right away.
	if d.Node.Attrs["kind"] == "promote" && answer == "成為長期記憶" {
		for _, e := range d.Outgoing {
			if e.Type == "asks_about" {
				if m, ok := en.Projection().Detail(e.To); ok && m.Node.Provisional {
					cmds = append(cmds, command(engine.ConfirmNode, m.Node.Revision, map[string]any{"id": e.To}))
				}
			}
		}
	}
	_, err := en.Execute(ctx, events.ActorUser, cmds)
	return err
}

// Answers collects a ChangeSet's answered questions for a re-plan.
func Answers(en *engine.Engine, csID string) (answers []map[string]string, open int) {
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, e := range g.Edges() {
			if e.Type != "asks_about" || e.To != csID {
				continue
			}
			q, ok := g.Node(e.From)
			if !ok {
				continue
			}
			if a, _ := q.Attrs["answer"].(string); a != "" {
				answers = append(answers, map[string]string{"question": fmt.Sprint(q.Attrs["text"]), "answer": a})
			} else {
				open++
			}
		}
	})
	return answers, open
}

// Supersede marks an old proposal replaced by a re-plan.
func Supersede(ctx context.Context, en *engine.Engine, csID string) error {
	cs, err := changeSet(en, csID)
	if err != nil {
		return err
	}
	_, err = en.Execute(ctx, events.ActorUser, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{"status": policy.StatusSuperseded}})})
	return err
}

// Confirm is the user accepting a construction result: the blocks get their
// new status and the memories used get positive feedback (spec 6).
func Confirm(ctx context.Context, en *engine.Engine, csID string) error {
	cs, err := changeSet(en, csID)
	if err != nil {
		return err
	}
	if cs.Attrs["status"] != policy.StatusBuilt {
		return fmt.Errorf("%w: only a finished construction can be confirmed (it is %v)", ErrState, cs.Attrs["status"])
	}
	cmds := []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{"status": policy.StatusConfirmed}})}
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		// A block's status comes from its code, never from what was declared
		// (spec 9): the blocks this construction touched get it now.
		blocks := strs(cs.Attrs["createdBlocks"])
		for _, it := range list(cs.Attrs["items"]) {
			id, _ := it["block"].(string)
			blocks = append(blocks, id)
		}
		hasKids := map[string]bool{}
		for _, parent := range g.Parents() {
			hasKids[parent] = true
		}
		for _, id := range blocks {
			n, ok := g.Node(id)
			// TealPrint's own blueprint is owned by its code (spec 14); never fight it.
			if !ok || n.Type != "Block" || n.CreatedBy == events.ActorSeed {
				continue
			}
			status := derivedStatus(g, id, hasKids[id])
			if status == "" || n.Attrs["status"] == status {
				continue
			}
			cmds = append(cmds, command(engine.UpdateNode, n.Revision, map[string]any{"id": id, "attrs": map[string]any{"status": status}}))
		}
	})
	if _, err := en.Execute(ctx, events.ActorUser, cmds); err != nil {
		return err
	}
	var feedback []engine.Command
	en.Projection().Read(func(g *graph.Graph, _ int64) { feedback = memory.Feedback(g, strs(cs.Attrs["memoryUsed"])) })
	if len(feedback) > 0 {
		if _, err := en.Execute(ctx, events.ActorTealPrint, feedback); err != nil {
			return fmt.Errorf("confirmed, but recording memory feedback failed: %w", err)
		}
	}
	return nil
}

// Undo puts every file the construction changed back to how it was before
// (ChangeSet-level rollback; spec 7, v1 construction).
func Undo(ctx context.Context, p Project, csID string) error {
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return err
	}
	switch cs.Attrs["status"] {
	case policy.StatusBuilt, policy.StatusFailed:
	default:
		return fmt.Errorf("%w: only a finished construction can be undone (it is %v)", ErrState, cs.Attrs["status"])
	}
	result, _ := cs.Attrs["result"].(map[string]any)
	hash, _ := cs.Attrs["snapshot"].(string)
	if hash == "" {
		return fmt.Errorf("%w: no snapshot was taken, nothing to undo", ErrState)
	}
	raw, err := p.Objects.GetObject(ctx, hash)
	if err != nil {
		return err
	}
	var snap Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	changed := strs(result["changedFiles"])
	if len(changed) == 0 {
		// The construction may have failed before its changes were listed.
		if changed, err = Changed(ctx, p.Root, snap); err != nil {
			return err
		}
	}
	if err := Restore(ctx, p.Root, snap, p.Objects, changed); err != nil {
		return err
	}
	_, err = p.Engine.Execute(ctx, events.ActorUser, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{"status": policy.StatusUndone, "undoneFiles": changed}})})
	if err != nil {
		return err
	}
	return AdvanceBaseline(ctx, p, changed, "撤回施工")
}

// derivedNew is a new block's status: it exists when it names code that exists.
func derivedNew(nb map[string]any) string {
	if len(strs(nb["files"])) > 0 {
		return graph.StatusConstructed
	}
	return graph.StatusPlanned
}

// derivedStatus is a block's own status from its code: bound or shared code
// makes it exist, none leaves it dashed. A block with inner features and no
// code of its own has no status of its own ("": derived from inside).
func derivedStatus(g *graph.Graph, id string, hasKids bool) string {
	for _, e := range g.Edges() {
		if (e.Type == "binds" || e.Type == "shares") && e.From == id {
			return graph.StatusConstructed
		}
	}
	if hasKids {
		return ""
	}
	return graph.StatusPlanned
}
