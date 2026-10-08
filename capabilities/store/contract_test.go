package store_test

import (
	"context"
	"testing"

	"tealprint/internal/events"
	"tealprint/internal/ids"

	"tealprint/capabilities/store/memory"
	"tealprint/capabilities/store/sqlite"
	"tealprint/contracts/storetest"
	"tealprint/internal/store"
)

func TestMemoryContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) store.Store { return memory.New() })
}

func TestSQLiteContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) store.Store {
		s, err := sqlite.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	})
}

func TestSQLiteReopenKeepsChain(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(ctx, []events.Draft{{ID: ids.New(), Type: "A", Actor: events.ActorUser}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = sqlite.Open(dir); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s.Close()
	if _, err := s.Append(ctx, []events.Draft{{ID: ids.New(), Type: "B", Actor: events.ActorUser}}); err != nil {
		t.Fatal(err)
	}
	if n, err := events.Verify(ctx, s); err != nil || n != 2 {
		t.Fatalf("Verify after reopen = (%d, %v), want (2, nil)", n, err)
	}
}
