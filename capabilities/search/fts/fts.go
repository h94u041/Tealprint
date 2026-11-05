// Package fts is the search index on SQLite FTS5 with the trigram tokenizer,
// so Chinese needs no word segmentation: terms of three or more characters
// use the index, shorter ones are matched as substrings. The index lives in
// the project's data folder and can always be rebuilt from the project.
package fts

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	_ "modernc.org/sqlite"

	"tealprint/internal/search"
)

// File is the index's file name in the project's data folder.
const File = "search.db"

// Index implements search.Index.
type Index struct{ db *sql.DB }

// Open opens (or creates) the index in dir.
func Open(dir string) (search.Index, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, File))+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS docs(rid INTEGER PRIMARY KEY, id TEXT UNIQUE NOT NULL, kind TEXT NOT NULL, ref TEXT NOT NULL, version TEXT NOT NULL)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS fts USING fts5(title, body, tokenize='trigram')`,
	} {
		if _, err := db.Exec(q); err != nil {
			db.Close()
			return nil, fmt.Errorf("search index: %w", err)
		}
	}
	return &Index{db: db}, nil
}

// Close implements search.Index.
func (x *Index) Close() error { return x.db.Close() }

// Versions implements search.Index.
func (x *Index) Versions(ctx context.Context) (map[string]string, error) {
	rows, err := x.db.QueryContext(ctx, `SELECT id, version FROM docs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, v string
		if err := rows.Scan(&id, &v); err != nil {
			return nil, err
		}
		out[id] = v
	}
	return out, rows.Err()
}

// Put implements search.Index.
func (x *Index) Put(ctx context.Context, docs []search.Doc) error {
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, d := range docs {
		var rid int64
		switch err := tx.QueryRowContext(ctx, `SELECT rid FROM docs WHERE id = ?`, d.ID).Scan(&rid); {
		case err == sql.ErrNoRows:
			res, err := tx.ExecContext(ctx, `INSERT INTO docs(id, kind, ref, version) VALUES (?, ?, ?, ?)`, d.ID, d.Kind, d.Ref, d.Version)
			if err != nil {
				return err
			}
			rid, _ = res.LastInsertId()
		case err != nil:
			return err
		default:
			if _, err := tx.ExecContext(ctx, `UPDATE docs SET kind = ?, ref = ?, version = ? WHERE rid = ?`, d.Kind, d.Ref, d.Version, rid); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM fts WHERE rowid = ?`, rid); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO fts(rowid, title, body) VALUES (?, ?, ?)`, rid, d.Title, d.Body); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Delete implements search.Index.
func (x *Index) Delete(ctx context.Context, ids []string) error {
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		var rid int64
		if err := tx.QueryRowContext(ctx, `SELECT rid FROM docs WHERE id = ?`, id).Scan(&rid); err != nil {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM fts WHERE rowid = ?`, rid); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM docs WHERE rid = ?`, rid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const candidates = 80

// Search implements search.Index: candidates from the index (long terms)
// and substrings (short terms), ranked by how often the terms appear, in
// the title first.
func (x *Index) Search(ctx context.Context, terms []string, kinds []string, limit int) ([]search.Hit, error) {
	var long, short []string
	for _, t := range terms {
		if utf8.RuneCountInString(t) >= 3 {
			long = append(long, t)
		} else if t != "" {
			short = append(short, t)
		}
	}
	kindFilter, kindArgs := "", []any{}
	if len(kinds) > 0 {
		kindFilter = " AND d.kind IN (?" + strings.Repeat(", ?", len(kinds)-1) + ")"
		for _, k := range kinds {
			kindArgs = append(kindArgs, k)
		}
	}
	type cand struct {
		rid           int64
		id, kind, ref string
		title, body   string
	}
	found := map[int64]*cand{}
	collect := func(q string, args ...any) error {
		rows, err := x.db.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			c := &cand{}
			if err := rows.Scan(&c.rid, &c.id, &c.kind, &c.ref, &c.title, &c.body); err != nil {
				return err
			}
			found[c.rid] = c
		}
		return rows.Err()
	}
	const sel = `SELECT d.rid, d.id, d.kind, d.ref, fts.title, substr(fts.body, 1, 65536) FROM fts JOIN docs d ON d.rid = fts.rowid WHERE `
	if len(long) > 0 {
		quoted := make([]string, len(long))
		for i, t := range long {
			quoted[i] = `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
		}
		args := append([]any{strings.Join(quoted, " OR ")}, kindArgs...)
		args = append(args, candidates)
		if err := collect(sel+`fts MATCH ?`+kindFilter+` ORDER BY bm25(fts, 5.0, 1.0) LIMIT ?`, args...); err != nil {
			return nil, err
		}
	}
	if len(short) > 0 {
		var conds []string
		var args []any
		for _, t := range short {
			like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(t) + "%"
			conds = append(conds, `fts.title LIKE ? ESCAPE '\' OR fts.body LIKE ? ESCAPE '\'`)
			args = append(args, like, like)
		}
		args = append(args, kindArgs...)
		args = append(args, candidates)
		if err := collect(sel+`(`+strings.Join(conds, " OR ")+`)`+kindFilter+` LIMIT ?`, args...); err != nil {
			return nil, err
		}
	}

	hits := make([]search.Hit, 0, len(found))
	for _, c := range found {
		title, body := strings.ToLower(c.title), strings.ToLower(c.body)
		score, best, at := 0.0, "", -1
		for _, t := range terms {
			lt := strings.ToLower(t)
			inTitle := strings.Count(title, lt)
			inBody := strings.Count(body, lt)
			if inBody > 10 {
				inBody = 10
			}
			w := float64(utf8.RuneCountInString(t)) // longer terms say more
			score += w * float64(5*inTitle+inBody)
			if i := strings.Index(body, lt); i >= 0 && len(lt) > len(best) {
				best, at = lt, i
			}
		}
		if score == 0 {
			continue
		}
		hits = append(hits, search.Hit{ID: c.id, Kind: c.kind, Title: c.title, Ref: c.ref, Excerpt: excerpt(c.body, at, len(best)), Score: score})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].ID < hits[j].ID
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// excerpt is the text around a match (the start of the body without one).
func excerpt(body string, at, n int) string {
	const around = 160
	if at < 0 {
		at, n = 0, 0
	}
	start := at - around/2
	if start < 0 {
		start = 0
	}
	end := at + n + around/2
	if end > len(body) {
		end = len(body)
	}
	for start > 0 && !utf8.RuneStart(body[start]) {
		start--
	}
	for end < len(body) && !utf8.RuneStart(body[end]) {
		end++
	}
	s := strings.TrimSpace(body[start:end])
	if start > 0 {
		s = "…" + s
	}
	if end < len(body) {
		s += "…"
	}
	return s
}
