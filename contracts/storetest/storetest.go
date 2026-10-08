// Package storetest is the contract test suite every Storage capability must
// pass before it can be enabled (spec 3.4).
package storetest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"tealprint/internal/events"
	"tealprint/internal/ids"
	"tealprint/internal/store"
)

// Factory returns a fresh, empty store for one subtest.
type Factory func(t *testing.T) store.Store

// Run runs the whole contract against stores produced by newStore.
func Run(t *testing.T, newStore Factory) {
	ctx := context.Background()

	t.Run("EmptyHead", func(t *testing.T) {
		s := newStore(t)
		seq, hash, err := s.Head(ctx)
		if err != nil || seq != 0 || hash != "" {
			t.Fatalf("Head on empty store = (%d, %q, %v), want (0, \"\", nil)", seq, hash, err)
		}
	})

	t.Run("AppendAndReadInOrder", func(t *testing.T) {
		s := newStore(t)
		first := mustAppend(t, s, draft("A", `{"n":1}`), draft("B", `{"n":2}`))
		second := mustAppend(t, s, draft("C", `{"n":3}`))
		if first[0].Seq != 1 || first[1].Seq != 2 || second[0].Seq != 3 {
			t.Fatalf("unexpected seqs %d %d %d", first[0].Seq, first[1].Seq, second[0].Seq)
		}
		if second[0].PrevHash != first[1].Hash {
			t.Fatal("second append is not chained to the first")
		}
		var got []events.Event
		if err := s.Read(ctx, 0, func(e events.Event) error { got = append(got, e); return nil }); err != nil {
			t.Fatal(err)
		}
		want := append(first, second...)
		if len(got) != len(want) {
			t.Fatalf("read %d events, want %d", len(got), len(want))
		}
		for i := range want {
			if got[i].Hash != want[i].Hash || got[i].Type != want[i].Type || !bytes.Equal(got[i].Payload, want[i].Payload) {
				t.Fatalf("event %d differs after round trip: %+v vs %+v", i, got[i], want[i])
			}
			if !got[i].At.Equal(want[i].At) {
				t.Fatalf("event %d time differs: %v vs %v", i, got[i].At, want[i].At)
			}
		}
		if n, err := events.Verify(ctx, s); err != nil || n != 3 {
			t.Fatalf("Verify = (%d, %v), want (3, nil)", n, err)
		}
	})

	t.Run("ReadAfter", func(t *testing.T) {
		s := newStore(t)
		mustAppend(t, s, draft("A", `{}`), draft("B", `{}`), draft("C", `{}`))
		var types []string
		if err := s.Read(ctx, 2, func(e events.Event) error { types = append(types, e.Type); return nil }); err != nil {
			t.Fatal(err)
		}
		if len(types) != 1 || types[0] != "C" {
			t.Fatalf("Read(after=2) = %v, want [C]", types)
		}
	})

	t.Run("ReadStopsOnError", func(t *testing.T) {
		s := newStore(t)
		mustAppend(t, s, draft("A", `{}`), draft("B", `{}`))
		stop := errors.New("stop")
		calls := 0
		err := s.Read(ctx, 0, func(events.Event) error { calls++; return stop })
		if !errors.Is(err, stop) || calls != 1 {
			t.Fatalf("Read returned (%v) after %d calls, want stop after 1", err, calls)
		}
	})

	t.Run("AppendInsideReadCallback", func(t *testing.T) {
		s := newStore(t)
		mustAppend(t, s, draft("A", `{}`))
		err := s.Read(ctx, 0, func(events.Event) error {
			_, err := s.Append(ctx, []events.Draft{draft("B", `{}`)})
			return err
		})
		if err != nil {
			t.Fatalf("append during read: %v", err)
		}
		if seq, _, _ := s.Head(ctx); seq != 2 {
			t.Fatalf("head = %d, want 2", seq)
		}
	})

	t.Run("RejectsInvalidDraft", func(t *testing.T) {
		s := newStore(t)
		if _, err := s.Append(ctx, []events.Draft{{Type: "A", Actor: events.ActorUser}}); err == nil {
			t.Fatal("draft without ID was accepted")
		}
		if seq, _, _ := s.Head(ctx); seq != 0 {
			t.Fatal("failed append left events behind")
		}
	})

	t.Run("Objects", func(t *testing.T) {
		s := newStore(t)
		data := []byte("snapshot ✓ 積木")
		h1, err := s.PutObject(ctx, data)
		if err != nil {
			t.Fatal(err)
		}
		h2, err := s.PutObject(ctx, data)
		if err != nil || h1 != h2 {
			t.Fatalf("same content got different hashes %s %s (%v)", h1, h2, err)
		}
		got, err := s.GetObject(ctx, h1)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("GetObject = (%q, %v)", got, err)
		}
		if _, err := s.GetObject(ctx, "0000000000000000000000000000000000000000000000000000000000000000"); err == nil {
			t.Fatal("missing object returned no error")
		}
	})
}

func draft(typ, payload string) events.Draft {
	return events.Draft{ID: ids.New(), Type: typ, Actor: events.ActorUser, Payload: json.RawMessage(payload)}
}

func mustAppend(t *testing.T, s store.Store, drafts ...events.Draft) []events.Event {
	t.Helper()
	out, err := s.Append(context.Background(), drafts)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
