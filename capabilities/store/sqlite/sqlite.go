// Package sqlite is the default Storage capability: events and indexes in one
// SQLite file, large content as content-addressed object files next to it.
package sqlite

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	_ "modernc.org/sqlite" // pure Go driver, no cgo

	"tealprint/internal/events"
)

// FormatVersion is the internal storage format this build writes.
const FormatVersion = 1

// migrations[i] upgrades format version i to i+1.
var migrations = []string{
	0: `
CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS events (
	seq            INTEGER PRIMARY KEY,
	id             TEXT NOT NULL UNIQUE,
	type           TEXT NOT NULL,
	schema_version INTEGER NOT NULL,
	stream         TEXT NOT NULL,
	actor          TEXT NOT NULL,
	at             TEXT NOT NULL,
	payload        BLOB NOT NULL,
	prev_hash      TEXT NOT NULL,
	hash           TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS events_type ON events(type);`,
}

// Store is the SQLite-backed store.
type Store struct {
	db      *sql.DB
	dir     string
	writeMu sync.Mutex
}

// Open opens or creates a store in dir, migrating older formats after taking a backup.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "objects"), 0o700); err != nil {
		return nil, err
	}
	dbPath := filepath.Join(dir, "tealprint.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, dir: dir}
	if err := s.migrate(dbPath); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate(dbPath string) error {
	current := 0
	var raw string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'format_version'`).Scan(&raw)
	if err == nil {
		if current, err = strconv.Atoi(raw); err != nil {
			return fmt.Errorf("sqlite: bad format_version %q", raw)
		}
	}
	if current > FormatVersion {
		return fmt.Errorf("sqlite: data format %d is newer than this build (%d)", current, FormatVersion)
	}
	if current == FormatVersion {
		return nil
	}
	if current > 0 {
		if err := backup(dbPath, current); err != nil {
			return fmt.Errorf("sqlite: backup before migration: %w", err)
		}
	}
	for v := current; v < FormatVersion; v++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[v]); err != nil {
			tx.Rollback()
			return fmt.Errorf("sqlite: migrate %d→%d: %w", v, v+1, err)
		}
		if _, err := tx.Exec(`INSERT INTO meta(key, value) VALUES('format_version', ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, strconv.Itoa(v+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func backup(dbPath string, version int) error {
	src, err := os.Open(dbPath)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.Create(fmt.Sprintf("%s.v%d.%s.bak", dbPath, version, time.Now().Format("20060102-150405")))
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}

// Append implements events.Log. Drafts are sealed and inserted in one transaction.
func (s *Store) Append(ctx context.Context, drafts []events.Draft) ([]events.Event, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var seq int64
	hash := ""
	err = tx.QueryRowContext(ctx, `SELECT seq, hash FROM events ORDER BY seq DESC LIMIT 1`).Scan(&seq, &hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	sealed, err := events.Seal(seq, hash, drafts)
	if err != nil {
		return nil, err
	}
	for _, e := range sealed {
		_, err := tx.ExecContext(ctx, `INSERT INTO events
			(seq, id, type, schema_version, stream, actor, at, payload, prev_hash, hash)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			e.Seq, e.ID, e.Type, e.SchemaVersion, e.Stream, e.Actor,
			e.At.Format(time.RFC3339Nano), []byte(e.Payload), e.PrevHash, e.Hash)
		if err != nil {
			return nil, fmt.Errorf("sqlite: insert seq %d: %w", e.Seq, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return sealed, nil
}

// Read implements events.Log.
func (s *Store) Read(ctx context.Context, after int64, fn func(events.Event) error) error {
	rows, err := s.db.QueryContext(ctx, `SELECT seq, id, type, schema_version, stream, actor, at, payload, prev_hash, hash
		FROM events WHERE seq > ? ORDER BY seq`, after)
	if err != nil {
		return err
	}
	// Collect first: fn may append, and the single connection is held by rows.
	var batch []events.Event
	for rows.Next() {
		var e events.Event
		var at string
		var payload []byte
		if err := rows.Scan(&e.Seq, &e.ID, &e.Type, &e.SchemaVersion, &e.Stream, &e.Actor, &at, &payload, &e.PrevHash, &e.Hash); err != nil {
			rows.Close()
			return err
		}
		if e.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
			rows.Close()
			return err
		}
		e.Payload = payload
		batch = append(batch, e)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, e := range batch {
		if err := fn(e); err != nil {
			return err
		}
	}
	return nil
}

// Head implements events.Log.
func (s *Store) Head(ctx context.Context) (int64, string, error) {
	var seq int64
	hash := ""
	err := s.db.QueryRowContext(ctx, `SELECT seq, hash FROM events ORDER BY seq DESC LIMIT 1`).Scan(&seq, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil
	}
	return seq, hash, err
}

// PutObject implements store.Objects. Objects live at objects/ab/<hash>, or
// compressed at objects/ab/<hash>.z when that saves space (like Git, the hash
// is of the content itself).
func (s *Store) PutObject(_ context.Context, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	h := hex.EncodeToString(sum[:])
	path := s.objectPath(h)
	if _, err := os.Stat(path); err == nil {
		return h, nil
	}
	if _, err := os.Stat(path + ".z"); err == nil {
		return h, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if len(data) >= minCompress {
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		w.Write(data)
		if w.Close() == nil && z.Len() < len(data)-len(data)/10 {
			data, path = z.Bytes(), path+".z"
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return h, nil
}

// GetObject implements store.Objects and verifies the content hash.
func (s *Store) GetObject(_ context.Context, hash string) ([]byte, error) {
	if len(hash) != 64 {
		return nil, fmt.Errorf("sqlite: invalid object hash %q", hash)
	}
	data, err := os.ReadFile(s.objectPath(hash) + ".z")
	if err == nil {
		r, zerr := zlib.NewReader(bytes.NewReader(data))
		if zerr != nil {
			return nil, fmt.Errorf("sqlite: object %s is corrupted: %w", hash, zerr)
		}
		data, zerr = io.ReadAll(r)
		if zerr != nil {
			return nil, fmt.Errorf("sqlite: object %s is corrupted: %w", hash, zerr)
		}
	} else if data, err = os.ReadFile(s.objectPath(hash)); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != hash {
		return nil, fmt.Errorf("sqlite: object %s is corrupted", hash)
	}
	return data, nil
}

// minCompress: smaller objects are kept as they are.
const minCompress = 512

func (s *Store) objectPath(hash string) string {
	return filepath.Join(s.dir, "objects", hash[:2], hash)
}

// Close implements store.Store.
func (s *Store) Close() error { return s.db.Close() }
