// Package memory is an in-memory Storage capability, used for tests and as a
// second implementation that keeps the storage contract honest.
package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"

	"tealprint/internal/events"
)

// Store keeps everything in memory.
type Store struct {
	mu      sync.Mutex
	log     []events.Event
	objects map[string][]byte
}

// New returns an empty store.
func New() *Store { return &Store{objects: map[string][]byte{}} }

// Append implements events.Log.
func (s *Store) Append(_ context.Context, drafts []events.Draft) ([]events.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var seq int64
	hash := ""
	if n := len(s.log); n > 0 {
		seq, hash = s.log[n-1].Seq, s.log[n-1].Hash
	}
	sealed, err := events.Seal(seq, hash, drafts)
	if err != nil {
		return nil, err
	}
	s.log = append(s.log, sealed...)
	return sealed, nil
}

// Read implements events.Log.
func (s *Store) Read(ctx context.Context, after int64, fn func(events.Event) error) error {
	s.mu.Lock()
	snapshot := append([]events.Event(nil), s.log...)
	s.mu.Unlock()
	for _, e := range snapshot {
		if e.Seq <= after {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := fn(e); err != nil {
			return err
		}
	}
	return nil
}

// Head implements events.Log.
func (s *Store) Head(context.Context) (int64, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.log); n > 0 {
		return s.log[n-1].Seq, s.log[n-1].Hash, nil
	}
	return 0, "", nil
}

// PutObject implements store.Objects.
func (s *Store) PutObject(_ context.Context, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	h := hex.EncodeToString(sum[:])
	s.mu.Lock()
	s.objects[h] = append([]byte(nil), data...)
	s.mu.Unlock()
	return h, nil
}

// GetObject implements store.Objects.
func (s *Store) GetObject(_ context.Context, hash string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.objects[hash]
	if !ok {
		return nil, fmt.Errorf("memory: object %s not found", hash)
	}
	return append([]byte(nil), data...), nil
}

// Close implements store.Store.
func (s *Store) Close() error { return nil }
