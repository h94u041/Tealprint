// Package memory is an in-memory secret store for tests.
package memory

import (
	"sync"

	"tealprint/internal/secret"
)

// Store keeps secrets in memory.
type Store struct {
	mu sync.Mutex
	m  map[string][]byte
}

// New returns an empty store.
func New() *Store { return &Store{m: map[string][]byte{}} }

// Set implements secret.Store.
func (s *Store) Set(name string, value []byte) error {
	if err := secret.CheckName(name); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[name] = append([]byte(nil), value...)
	return nil
}

// Get implements secret.Store.
func (s *Store) Get(name string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[name]
	if !ok {
		return nil, secret.ErrNotFound
	}
	return append([]byte(nil), v...), nil
}

// Delete implements secret.Store.
func (s *Store) Delete(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, name)
	return nil
}

// Has implements secret.Store.
func (s *Store) Has(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.m[name]
	return ok
}
