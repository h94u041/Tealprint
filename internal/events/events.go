// Package events defines the append-only, hash-chained event log that is the
// single source of truth for TealPrint.
package events

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// Streams. Domain events describe engineering facts; the action stream records
// every builder action (tool call, file write). Both share one hash chain.
const (
	StreamDomain = "domain"
	StreamAction = "action"
)

// Actors. Changes by anyone other than ActorUser are provisional until calibrated.
const (
	ActorUser       = "user"
	ActorSeed       = "seed"
	ActorTealPrint  = "tealprint-ai"
	ActorClaudeCode = "claude-code"
	ActorAgent      = "tealprint-agent" // the built-in coding agent
)

// Event is an immutable, persisted record.
type Event struct {
	Seq           int64           `json:"seq"`
	ID            string          `json:"id"`
	Type          string          `json:"type"`
	SchemaVersion int             `json:"schemaVersion"`
	Stream        string          `json:"stream"`
	Actor         string          `json:"actor"`
	At            time.Time       `json:"at"`
	Payload       json.RawMessage `json:"payload"`
	PrevHash      string          `json:"prevHash"`
	Hash          string          `json:"hash"`
}

// Draft is an event before it gets a sequence number and hash.
type Draft struct {
	ID            string
	Type          string
	SchemaVersion int
	Stream        string
	Actor         string
	At            time.Time
	Payload       json.RawMessage
}

// Log is the storage contract for the event log. Implementations are Storage
// capabilities and must pass contracts/storetest.
type Log interface {
	// Append assigns sequence numbers and hashes and persists all drafts atomically.
	Append(ctx context.Context, drafts []Draft) ([]Event, error)
	// Read calls fn for every event with Seq > after, in order.
	Read(ctx context.Context, after int64, fn func(Event) error) error
	// Head returns the last sequence number and hash ("" when empty).
	Head(ctx context.Context) (int64, string, error)
}

// ComputeHash returns the chain hash of e. Hash itself is not part of the input.
func ComputeHash(e Event) string {
	h := sha256.New()
	for _, part := range []string{
		e.PrevHash,
		strconv.FormatInt(e.Seq, 10),
		e.ID,
		e.Type,
		strconv.Itoa(e.SchemaVersion),
		e.Stream,
		e.Actor,
		e.At.UTC().Format(time.RFC3339Nano),
		string(e.Payload),
	} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Seal turns drafts into events chained after (headSeq, headHash).
func Seal(headSeq int64, headHash string, drafts []Draft) ([]Event, error) {
	out := make([]Event, 0, len(drafts))
	prev := headHash
	for i, d := range drafts {
		if d.ID == "" || d.Type == "" || d.Actor == "" {
			return nil, errors.New("events: draft needs ID, Type and Actor")
		}
		if d.Stream == "" {
			d.Stream = StreamDomain
		}
		if d.SchemaVersion == 0 {
			d.SchemaVersion = 1
		}
		if d.At.IsZero() {
			d.At = time.Now()
		}
		if len(d.Payload) == 0 {
			d.Payload = json.RawMessage("{}")
		}
		e := Event{
			Seq:           headSeq + int64(i) + 1,
			ID:            d.ID,
			Type:          d.Type,
			SchemaVersion: d.SchemaVersion,
			Stream:        d.Stream,
			Actor:         d.Actor,
			At:            d.At.UTC(),
			Payload:       d.Payload,
			PrevHash:      prev,
		}
		e.Hash = ComputeHash(e)
		prev = e.Hash
		out = append(out, e)
	}
	return out, nil
}

// Verify walks the whole log and checks sequence continuity and the hash chain.
func Verify(ctx context.Context, log Log) (int64, error) {
	var prevSeq int64
	prevHash := ""
	err := log.Read(ctx, 0, func(e Event) error {
		if e.Seq != prevSeq+1 {
			return fmt.Errorf("events: gap at seq %d (previous %d)", e.Seq, prevSeq)
		}
		if e.PrevHash != prevHash {
			return fmt.Errorf("events: broken chain at seq %d", e.Seq)
		}
		if ComputeHash(e) != e.Hash {
			return fmt.Errorf("events: tampered event at seq %d", e.Seq)
		}
		prevSeq, prevHash = e.Seq, e.Hash
		return nil
	})
	return prevSeq, err
}
