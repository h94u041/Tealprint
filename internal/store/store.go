// Package store defines the Storage capability contract.
package store

import (
	"context"

	"tealprint/internal/events"
)

// Objects is a content-addressed blob store for large and multimodal content
// (snapshots, patches, images).
type Objects interface {
	// PutObject stores data and returns its SHA-256 hex hash. Storing the same
	// data twice is a no-op.
	PutObject(ctx context.Context, data []byte) (string, error)
	// GetObject returns the data for a hash.
	GetObject(ctx context.Context, hash string) ([]byte, error)
}

// Store is a Storage capability: the event log plus the object store.
// Implementations must pass contracts/storetest.
type Store interface {
	events.Log
	Objects
	Close() error
}
