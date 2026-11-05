package store_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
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

// Objects are compressed when that saves space; objects written before
// compression (plain files) still read.
func TestSQLiteCompressesObjects(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	text := []byte(strings.Repeat("package main // the same line again\n", 400))
	h, err := s.PutObject(ctx, text)
	if err != nil {
		t.Fatal(err)
	}
	z, err := os.Stat(filepath.Join(dir, "objects", h[:2], h+".z"))
	if err != nil {
		t.Fatalf("not compressed: %v", err)
	}
	if z.Size() >= int64(len(text))/4 {
		t.Fatalf("compressed to %d of %d bytes", z.Size(), len(text))
	}
	if got, err := s.GetObject(ctx, h); err != nil || string(got) != string(text) {
		t.Fatalf("read back: %v", err)
	}

	plain := []byte(strings.Repeat("written by an earlier version\n", 100))
	sum := sha256.Sum256(plain)
	ph := hex.EncodeToString(sum[:])
	os.MkdirAll(filepath.Join(dir, "objects", ph[:2]), 0o700)
	if err := os.WriteFile(filepath.Join(dir, "objects", ph[:2], ph), plain, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetObject(ctx, ph); err != nil || string(got) != string(plain) {
		t.Fatalf("plain object: %v", err)
	}
	if again, _ := s.PutObject(ctx, plain); again != ph {
		t.Fatal("storing it again changed its hash")
	}
	if _, err := os.Stat(filepath.Join(dir, "objects", ph[:2], ph+".z")); err == nil {
		t.Fatal("an object already stored plain was stored again")
	}
}
