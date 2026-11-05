package projection

import (
	"encoding/json"
	"testing"

	"tealprint/internal/events"
	"tealprint/internal/types"
)

func TestConfirmingLines(t *testing.T) {
	p := New(types.NewRegistry())
	seq := int64(0)
	apply := func(actor, typ string, payload any) {
		t.Helper()
		seq++
		raw, _ := json.Marshal(payload)
		if err := p.Apply(events.Event{Seq: seq, Type: typ, Stream: events.StreamDomain, Actor: actor, Payload: raw}); err != nil {
			t.Fatal(err)
		}
	}
	apply(events.ActorUser, NodeCreated, NodeCreatedPayload{ID: "combat", Type: "Block", Attrs: map[string]any{"name": "戰鬥", "description": "回合制戰鬥\n第二行不顯示"}})
	apply(events.ActorTealPrint, NodeCreated, NodeCreatedPayload{ID: "dmg", Type: "Contract", Attrs: map[string]any{"name": "傷害計算"}})
	apply(events.ActorTealPrint, EdgeCreated, EdgeCreatedPayload{ID: "e1", Type: "provides", From: "combat", To: "dmg"})

	if e, _ := p.g.Edge("e1"); !e.Provisional {
		t.Fatal("an AI line starts provisional")
	}
	// Confirming the Contract confirms its line to the confirmed block.
	apply(events.ActorUser, NodeConfirmed, NodeRefPayload{ID: "dmg"})
	if e, _ := p.g.Edge("e1"); e.Provisional {
		t.Fatal("line should be confirmed with its node")
	}
}
