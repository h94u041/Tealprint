package portable_test

import (
	"context"
	"encoding/json"
	"testing"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/events"
	"tealprint/internal/ids"
	"tealprint/internal/portable"
)

func TestRoundTripAndTamperDetection(t *testing.T) {
	ctx := context.Background()
	src := memory.New()
	for i := 0; i < 3; i++ {
		if _, err := src.Append(ctx, []events.Draft{{ID: ids.New(), Type: "A", Actor: events.ActorUser, Payload: json.RawMessage(`{"v":"積木"}`)}}); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := portable.Export(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	// Through JSON, as a file would be.
	raw, _ := json.Marshal(doc)
	var back portable.Document
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}

	dst := memory.New()
	if n, err := portable.Import(ctx, dst, back); err != nil || n != 3 {
		t.Fatalf("Import = (%d, %v)", n, err)
	}
	_, srcHead, _ := src.Head(ctx)
	_, dstHead, _ := dst.Head(ctx)
	if srcHead != dstHead {
		t.Fatal("imported log has a different head hash")
	}
	if _, err := portable.Import(ctx, dst, back); err == nil {
		t.Fatal("import into a non-empty project was accepted")
	}

	back.Events[1].Payload = json.RawMessage(`{"v":"changed"}`)
	if _, err := portable.Import(ctx, memory.New(), back); err == nil {
		t.Fatal("modified export was accepted")
	}
}
