package events_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/events"
	"tealprint/internal/ids"
)

func TestVerifyDetectsTampering(t *testing.T) {
	ctx := context.Background()
	s := memory.New()
	for i := 0; i < 3; i++ {
		if _, err := s.Append(ctx, []events.Draft{{ID: ids.New(), Type: "A", Actor: events.ActorUser, Payload: json.RawMessage(`{"n":1}`)}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := events.Verify(ctx, s); err != nil {
		t.Fatalf("clean log failed verification: %v", err)
	}

	tampered := &rewritingLog{Log: s, seq: 2}
	_, err := events.Verify(ctx, tampered)
	if err == nil || !strings.Contains(err.Error(), "seq 2") {
		t.Fatalf("tampered log err = %v, want failure at seq 2", err)
	}
}

// rewritingLog changes the payload of one event on read, as an attacker editing the database would.
type rewritingLog struct {
	events.Log
	seq int64
}

func (r *rewritingLog) Read(ctx context.Context, after int64, fn func(events.Event) error) error {
	return r.Log.Read(ctx, after, func(e events.Event) error {
		if e.Seq == r.seq {
			e.Payload = json.RawMessage(`{"n":2}`)
		}
		return fn(e)
	})
}

func TestIDsAreOrdered(t *testing.T) {
	prev := ids.New()
	for i := 0; i < 10000; i++ {
		next := ids.New()
		if next <= prev {
			t.Fatalf("id %s not greater than %s", next, prev)
		}
		if next[14] != '7' {
			t.Fatalf("id %s is not version 7", next)
		}
		prev = next
	}
}
