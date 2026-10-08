// Package portable exports and imports the whole event log in a readable,
// versioned JSON format, for backup, moving machines and format upgrades.
package portable

import (
	"context"
	"errors"
	"fmt"

	"tealprint/internal/events"
)

// Format identifies export documents.
const (
	Format        = "tealprint-export"
	FormatVersion = 1
)

// Document is a full export.
type Document struct {
	Format  string         `json:"format"`
	Version int            `json:"version"`
	Head    string         `json:"head"`
	Events  []events.Event `json:"events"`
}

// Export reads the whole log after verifying its hash chain.
func Export(ctx context.Context, log events.Log) (Document, error) {
	if _, err := events.Verify(ctx, log); err != nil {
		return Document{}, fmt.Errorf("portable: refusing to export a broken log: %w", err)
	}
	doc := Document{Format: Format, Version: FormatVersion, Events: []events.Event{}}
	err := log.Read(ctx, 0, func(e events.Event) error {
		doc.Events = append(doc.Events, e)
		doc.Head = e.Hash
		return nil
	})
	return doc, err
}

// Import replays a document into an empty log and checks that every hash is
// reproduced exactly, so nothing was altered in transit.
func Import(ctx context.Context, log events.Log, doc Document) (int, error) {
	if doc.Format != Format {
		return 0, fmt.Errorf("portable: not a TealPrint export (format %q)", doc.Format)
	}
	if doc.Version > FormatVersion {
		return 0, fmt.Errorf("portable: export version %d is newer than this build (%d)", doc.Version, FormatVersion)
	}
	if seq, _, err := log.Head(ctx); err != nil {
		return 0, err
	} else if seq != 0 {
		return 0, errors.New("portable: import needs an empty project")
	}
	drafts := make([]events.Draft, len(doc.Events))
	for i, e := range doc.Events {
		drafts[i] = events.Draft{ID: e.ID, Type: e.Type, SchemaVersion: e.SchemaVersion, Stream: e.Stream, Actor: e.Actor, At: e.At, Payload: e.Payload}
	}
	// Seal first so a mismatch is caught before anything is written.
	sealed, err := events.Seal(0, "", drafts)
	if err != nil {
		return 0, err
	}
	for i, e := range sealed {
		if e.Hash != doc.Events[i].Hash {
			return 0, fmt.Errorf("portable: hash mismatch at seq %d, the export was modified", e.Seq)
		}
	}
	if len(drafts) == 0 {
		return 0, nil
	}
	if _, err := log.Append(ctx, drafts); err != nil {
		return 0, err
	}
	return len(drafts), nil
}
