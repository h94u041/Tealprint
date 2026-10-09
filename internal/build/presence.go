package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"tealprint/internal/drift"
	"tealprint/internal/events"
	"tealprint/internal/ids"
	"tealprint/internal/store"
)

// A block is constructed only while the changes marked to it are still in the
// code (spec 9). MarkFindings replays each file's marks in order: an added
// file expects its lines, a modification expects its added lines and stops
// expecting the removed ones, a deletion expects the file gone, and a
// baseline (the user accepting the code as it is) starts over from the
// content it recorded. What is expected but no longer there is reported on
// the block of the mark that put it there.

// Baseline is a mark recording the user accepting a file as it is now.
const opBaseline = "baseline"

// MarkFindings reports marked changes that are no longer in the code.
func MarkFindings(ctx context.Context, log events.Log, objects store.Objects, root string) ([]drift.Finding, error) {
	marks, err := ReadMarks(ctx, log)
	if err != nil {
		return nil, err
	}
	type file struct {
		expect map[string]int64 // line → the mark that put it there
		exists bool             // the file should exist
		last   MarkRecord
		seen   bool
	}
	files := map[string]*file{}
	byseq := map[int64]MarkRecord{}
	for _, m := range marks {
		path := m.Path()
		op := str(m.Fields["op"])
		if path == "" || m.Reverted() || (op != OpAdd && op != OpModify && op != OpDelete && op != opBaseline) {
			continue
		}
		byseq[m.Seq] = m
		f := files[path]
		if f == nil {
			f = &file{expect: map[string]int64{}}
			files[path] = f
		}
		f.last, f.seen = m, true
		text := markText(ctx, objects, m)
		switch op {
		case OpAdd, opBaseline:
			f.expect, f.exists = map[string]int64{}, true
			for _, l := range contentLines(text) {
				f.expect[l] = m.Seq
			}
		case OpModify:
			f.exists = true
			added, removed := diffLines(text)
			for _, l := range removed {
				delete(f.expect, l)
			}
			for _, l := range added {
				f.expect[l] = m.Seq
			}
		case OpDelete:
			f.expect, f.exists = map[string]int64{}, false
		}
	}

	var out []drift.Finding
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, path := range paths {
		f := files[path]
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		gone := errors.Is(err, os.ErrNotExist)
		if err != nil && !gone {
			continue // unreadable (a folder, permissions): nothing to compare
		}
		switch {
		case f.exists && gone:
			out = append(out, finding(f.last, path, fmt.Sprintf("「%s」標記的檔案 %s 不見了", f.last.Label(), path)))
		case !f.exists && !gone:
			out = append(out, drift.Finding{Kind: drift.MarkMissing, Severity: drift.Warning, Block: first(f.last.Blocks), Path: path,
				Message: fmt.Sprintf("「%s」刪掉的 %s 又出現了，沒有被標記", f.last.Label(), path)})
		case f.exists:
			have := map[string]bool{}
			for _, l := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
				have[strings.TrimSpace(l)] = true
			}
			missing := map[int64]int{}
			for l, seq := range f.expect {
				if !have[l] {
					missing[seq]++
				}
			}
			seqs := make([]int64, 0, len(missing))
			for s := range missing {
				seqs = append(seqs, s)
			}
			sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
			for _, s := range seqs {
				m := byseq[s]
				out = append(out, finding(m, path, fmt.Sprintf("「%s」的改動有 %d 行不在 %s 裡了（被沒有標記的修改改掉或刪掉）", m.Label(), missing[s], path)))
			}
		}
	}
	return out, nil
}

func finding(m MarkRecord, path, msg string) drift.Finding {
	return drift.Finding{Kind: drift.MarkMissing, Severity: drift.Error, Block: first(m.Blocks), Path: path, Message: msg}
}

func first(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

// markText is the change a mark recorded: its stored detail, else its preview.
func markText(ctx context.Context, objects store.Objects, m MarkRecord) string {
	if h := str(m.Fields["detail"]); h != "" && objects != nil {
		if data, err := objects.GetObject(ctx, h); err == nil {
			return string(data)
		}
	}
	return str(m.Fields["preview"])
}

// contentLines are the meaningful lines of a file's content. A clipped
// content (the builder keeps only the tail of a long file) drops its first,
// partial line.
func contentLines(text string) []string {
	if strings.ContainsRune(text, 0) {
		return nil // binary
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) > 0 && strings.HasPrefix(lines[0], "（前面 ") && strings.HasSuffix(lines[0], "位元組省略）") {
		lines = lines[min(2, len(lines)):]
	}
	var out []string
	for _, l := range lines {
		if t := strings.TrimSpace(l); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// diffLines are the added and removed lines of a unified diff.
func diffLines(text string) (added, removed []string) {
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(l, "+++ ") || strings.HasPrefix(l, "--- ") || strings.HasPrefix(l, "@@") {
			continue
		}
		switch {
		case strings.HasPrefix(l, "+"):
			if t := strings.TrimSpace(l[1:]); t != "" {
				added = append(added, t)
			}
		case strings.HasPrefix(l, "-"):
			if t := strings.TrimSpace(l[1:]); t != "" {
				removed = append(removed, t)
			}
		}
	}
	return added, removed
}

// AcceptCurrent records the user accepting a file as it is now for a block: a
// baseline mark with the current content, so the changes made outside
// TealPrint are marked too (spec 9).
func AcceptCurrent(ctx context.Context, p Project, blockID, path string) error {
	path = strings.Trim(filepath.ToSlash(strings.TrimSpace(path)), "/")
	if path == "" || strings.Contains(path, "..") {
		return fmt.Errorf("%w：請指定檔案", ErrResolution)
	}
	if d, ok := p.Engine.Projection().Detail(blockID); !ok || d.Node.Type != "Block" {
		return fmt.Errorf("%w：找不到這個積木", ErrResolution)
	}
	// What changed since TealPrint last left the file: recorded as an
	// external-change mark, the diff (R7-1).
	if hash, changes, err := ExternalChanges(ctx, p); err == nil && hash != "" {
		for _, c := range changes {
			if c.Path == path {
				c.Block = blockID
				return RecordExternal(ctx, p, hash, []ExternalChange{c}, "接受現況")
			}
		}
	}
	// Without a baseline: the file as it is now.
	data, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(path)))
	op, label := opBaseline, "接受 "+path+" 現在的內容"
	if errors.Is(err, os.ErrNotExist) {
		op, label, data = OpDelete, "接受 "+path+" 已經不在", nil
	} else if err != nil {
		return err
	}
	fields := map[string]any{"blocks": []string{blockID}, "op": op, "path": path, "label": label, "preview": head(string(data), 1500)}
	if data != nil {
		hash, err := p.Objects.PutObject(ctx, data)
		if err != nil {
			return err
		}
		fields["detail"] = hash
	}
	raw, _ := json.Marshal(fields)
	_, err = p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "ChangeMarked", Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw}})
	return err
}
