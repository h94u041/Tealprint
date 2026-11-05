package memory

import (
	"context"
	"encoding/json"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/policy"
)

// Reminders (spec 6): a future direction comes back when you touch a block it
// is about — opening it, sending a request for it, or a proposal reaching it
// — so it is not forgotten. Review opens the memory, Accept makes it
// long-term memory, Ignore stops it for that block.

// IgnoredEvent records "do not remind me of this on this block". It is an
// action, not a change to the memory: ignoring is not confirming.
const IgnoredEvent = "ReminderIgnored"

// Reminder is one future direction to bring up for a block.
type Reminder struct {
	Item
	Block string `json:"block"` // the block it came up for
}

// Reminders are the future directions for blocks: attached to a block or an
// area containing it, or to the whole project; not objected to, and not
// ignored for that block.
func Reminders(g *graph.Graph, blocks []string, ignored map[string]bool) []Reminder {
	parents := g.Parents()
	att := attachments(g)
	var out []Reminder
	seen := map[string]bool{}
	for _, b := range blocks {
		up := map[string]bool{}
		for cur, n := b, 0; cur != "" && n < 64; n++ {
			up[cur] = true
			cur = parents[cur]
		}
		for _, n := range g.Nodes() {
			if n.Type != "FutureDirection" || policy.Objected(n) || ignored[n.ID+"|"+b] || seen[n.ID] {
				continue
			}
			on := len(att[n.ID]) == 0 // the whole project
			for _, a := range att[n.ID] {
				if up[a] {
					on = true
				}
			}
			if on {
				seen[n.ID] = true
				out = append(out, Reminder{Item: item(n, att[n.ID]), Block: b})
			}
		}
	}
	return out
}

// Ignored reads which reminders were ignored: "memory|block".
func Ignored(ctx context.Context, log events.Log) (map[string]bool, error) {
	out := map[string]bool{}
	err := log.Read(ctx, 0, func(e events.Event) error {
		if e.Type != IgnoredEvent {
			return nil
		}
		var p struct{ Memory, Block string }
		if json.Unmarshal(e.Payload, &p) == nil {
			out[p.Memory+"|"+p.Block] = true
		}
		return nil
	})
	return out, err
}

// Ignore stops reminding of a memory on a block.
func Ignore(ctx context.Context, en *engine.Engine, memoryID, block string) error {
	raw, _ := json.Marshal(map[string]string{"memory": memoryID, "block": block})
	_, err := en.Record(ctx, []events.Draft{{ID: ids.New(), Type: IgnoredEvent, Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw}})
	return err
}
