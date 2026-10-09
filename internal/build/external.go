package build

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"tealprint/internal/drift"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/store"
)

// Changes made outside TealPrint (spec 9, R7). TealPrint keeps a baseline:
// a snapshot of the code as TealPrint last left it, taken after every change
// it makes (a construction, a parameter, a revert, recording external
// changes). Anything that differs from the baseline was changed outside
// TealPrint, including new content. Before the next construction each block's
// external changes are confirmed; once recorded they are "外部修改" marks: the
// diff, which can be rolled back on its own.

// SituationExternal: changes made outside TealPrint, recorded for their block.
const SituationExternal = "external"

func init() {
	situationText[SituationExternal] = "施工前發現在 TealPrint 以外的修改時，你選擇記下來"
}

// TakeBaseline records the code as it is now as what TealPrint last left.
// Without Git there is no baseline (constructions need Git anyway).
func TakeBaseline(ctx context.Context, p Project, reason string) error {
	if out, err := git(ctx, p.Root, "rev-parse", "--is-inside-work-tree"); err != nil || strings.TrimSpace(string(out)) != "true" {
		return nil
	}
	snap, err := TakeSnapshot(ctx, p.Root, p.Objects)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(snap)
	hash, err := p.Objects.PutObject(ctx, raw)
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"snapshot": hash, "reason": reason})
	_, err = p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "BaselineTaken", Stream: events.StreamAction, Actor: events.ActorTealPrint, Payload: payload}})
	return err
}

// AdvanceBaseline moves the baseline forward for the files TealPrint just
// changed (a construction, a parameter, a revert, recorded external changes).
// Other files keep their baseline, so changes made to them outside TealPrint
// stay visible until they are handled. With no baseline yet it takes one.
func AdvanceBaseline(ctx context.Context, p Project, paths []string, reason string) error {
	hash, err := baseline(ctx, p.Engine.Log())
	if err != nil {
		return err
	}
	if hash == "" {
		return TakeBaseline(ctx, p, reason)
	}
	if len(paths) == 0 {
		return nil
	}
	snap, err := loadSnapshot(ctx, p.Objects, hash)
	if err != nil {
		return err
	}
	for _, path := range paths {
		delete(snap.Sizes, path)
		data, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(path)))
		if err != nil {
			snap.Saved[path] = "" // gone: it did not exist as TealPrint left it
			continue
		}
		h, err := p.Objects.PutObject(ctx, data)
		if err != nil {
			return err
		}
		snap.Saved[path] = h
	}
	raw, _ := json.Marshal(snap)
	next, err := p.Objects.PutObject(ctx, raw)
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"snapshot": next, "reason": reason, "paths": paths})
	_, err = p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "BaselineTaken", Stream: events.StreamAction, Actor: events.ActorTealPrint, Payload: payload}})
	return err
}

// baseline is the latest baseline's snapshot hash ("" when there is none).
func baseline(ctx context.Context, log events.Log) (string, error) {
	hash := ""
	err := log.Read(ctx, 0, func(e events.Event) error {
		if e.Type == "BaselineTaken" {
			var f map[string]any
			if json.Unmarshal(e.Payload, &f) == nil {
				if h, _ := f["snapshot"].(string); h != "" {
					hash = h
				}
			}
		}
		return nil
	})
	return hash, err
}

func loadSnapshot(ctx context.Context, objects store.Objects, hash string) (Snapshot, error) {
	var snap Snapshot
	raw, err := objects.GetObject(ctx, hash)
	if err != nil {
		return snap, err
	}
	return snap, json.Unmarshal(raw, &snap)
}

// ExternalChange is one file changed outside TealPrint since the baseline.
type ExternalChange struct {
	Path  string `json:"path"`
	Op    string `json:"op"`    // add, modify, delete
	Block string `json:"block"` // the block that owns the file ("" if none)
	Added int    `json:"added"` // lines added and removed
	Gone  int    `json:"removed"`
}

// ExternalChanges lists the changes made outside TealPrint since the baseline,
// with the baseline's hash. With no baseline yet, the code as it is becomes the
// baseline (what was there before TealPrint is not "external").
func ExternalChanges(ctx context.Context, p Project) (string, []ExternalChange, error) {
	hash, err := baseline(ctx, p.Engine.Log())
	if err != nil {
		return "", nil, err
	}
	if hash == "" {
		return "", nil, TakeBaseline(ctx, p, "第一次記下基準")
	}
	snap, err := loadSnapshot(ctx, p.Objects, hash)
	if err != nil {
		return "", nil, err
	}
	paths, err := changedSince(ctx, p.Root, snap)
	if err != nil {
		return "", nil, err
	}
	var owners map[string]string
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) { owners = drift.Owners(g, paths) })
	var out []ExternalChange
	for _, path := range paths {
		before, existed := snapshotContent(ctx, p.Root, snap, p.Objects, path)
		after, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(path)))
		exists := err == nil
		c := ExternalChange{Path: path, Block: owners[path]}
		switch {
		case !existed && exists:
			c.Op, c.Added = OpAdd, len(contentLines(string(after)))
		case existed && !exists:
			c.Op, c.Gone = OpDelete, len(contentLines(string(before)))
		case existed && exists:
			if normalize(before) == normalize(after) {
				continue // only line endings differ
			}
			added, removed := diffLines(LineDiff(path, string(before), string(after)))
			c.Op, c.Added, c.Gone = OpModify, len(added), len(removed)
		default:
			continue
		}
		out = append(out, c)
	}
	return hash, out, nil
}

func normalize(b []byte) string { return strings.ReplaceAll(string(b), "\r\n", "\n") }

// changedSince lists files that differ from the snapshot, also when HEAD moved
// (the user committed in between).
func changedSince(ctx context.Context, root string, snap Snapshot) ([]string, error) {
	changed, err := Changed(ctx, root, snap)
	if err != nil {
		return nil, err
	}
	head := ""
	if out, err := git(ctx, root, "rev-parse", "HEAD"); err == nil {
		head = strings.TrimSpace(string(out))
	}
	if snap.Head == "" || head == "" || head == snap.Head {
		return changed, nil
	}
	seen := map[string]bool{}
	for _, c := range changed {
		seen[c] = true
	}
	out, err := git(ctx, root, "diff", "--name-only", "-z", snap.Head, head)
	if err != nil {
		return changed, nil
	}
	for _, p := range bytes.Split(out, []byte{0}) {
		path := string(p)
		if path == "" || seen[path] {
			continue
		}
		if _, wasDirty := snap.Saved[path]; wasDirty {
			continue // Changed compared it with its saved content already
		}
		before, existed := snapshotContent(ctx, root, snap, nil, path)
		after, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if existed != (err == nil) || (existed && normalize(before) != normalize(after)) {
			changed = append(changed, path)
			seen[path] = true
		}
	}
	sort.Strings(changed)
	return changed, nil
}

// snapshotContent is a file's content at the snapshot, and whether it existed.
func snapshotContent(ctx context.Context, root string, snap Snapshot, objects store.Objects, path string) ([]byte, bool) {
	if saved, wasDirty := snap.Saved[path]; wasDirty {
		if saved == "" || objects == nil {
			return nil, saved != ""
		}
		data, err := objects.GetObject(ctx, saved)
		return data, err == nil
	}
	if snap.Head == "" {
		return nil, false
	}
	blob, err := git(ctx, root, "cat-file", "blob", snap.Head+":"+path)
	if err != nil {
		return nil, false
	}
	return blob, true
}

// RecordExternal records external changes as the user's "外部修改" marks on
// their blocks (the diff, rollable on its own); the baseline moves forward
// for those files.
func RecordExternal(ctx context.Context, p Project, hash string, changes []ExternalChange, note string) error {
	snap, err := loadSnapshot(ctx, p.Objects, hash)
	if err != nil {
		return err
	}
	var drafts []events.Draft
	for _, c := range changes {
		before, _ := snapshotContent(ctx, p.Root, snap, p.Objects, c.Path)
		after, _ := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(c.Path)))
		var detail string
		switch c.Op {
		case OpAdd:
			detail = string(after)
		case OpDelete:
			detail = string(before)
		default:
			detail = LineDiff(c.Path, string(before), string(after))
		}
		dh, err := p.Objects.PutObject(ctx, []byte(detail))
		if err != nil {
			return err
		}
		blocks := []string{}
		if c.Block != "" {
			blocks = append(blocks, c.Block)
		}
		fields := map[string]any{
			"blocks": blocks, "op": c.Op, "path": c.Path, "external": true, "snapshot": hash,
			"label": "外部修改：" + AutoLabel(c.Op, c.Path, ""), "detail": dh, "preview": head(detail, 1500),
		}
		if note != "" {
			fields["note"] = note
		}
		raw, _ := json.Marshal(fields)
		drafts = append(drafts, events.Draft{ID: ids.New(), Type: "ChangeMarked", Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw})
	}
	if len(drafts) > 0 {
		if _, err := p.Engine.Record(ctx, drafts); err != nil {
			return err
		}
	}
	paths := make([]string, 0, len(changes))
	for _, c := range changes {
		paths = append(paths, c.Path)
	}
	return AdvanceBaseline(ctx, p, paths, "記下外部修改")
}

// RollbackExternal puts files back to how TealPrint last left them.
func RollbackExternal(ctx context.Context, p Project, hash string, paths []string) error {
	snap, err := loadSnapshot(ctx, p.Objects, hash)
	if err != nil {
		return err
	}
	return Restore(ctx, p.Root, snap, p.Objects, paths)
}

// LineDiff is a unified-style diff of two texts (+ and - lines with a little
// context), enough for marks and for checking that marked lines are present.
func LineDiff(path, before, after string) string {
	a := strings.Split(strings.ReplaceAll(before, "\r\n", "\n"), "\n")
	b := strings.Split(strings.ReplaceAll(after, "\r\n", "\n"), "\n")
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	midA, midB := a[pre:len(a)-suf], b[pre:len(b)-suf]
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", path, path)
	if pre > 0 {
		fmt.Fprintf(&out, " %s\n", a[pre-1])
	}
	if len(midA)*len(midB) > 4_000_000 {
		for _, l := range midA {
			out.WriteString("-" + l + "\n")
		}
		for _, l := range midB {
			out.WriteString("+" + l + "\n")
		}
	} else {
		n, m := len(midA), len(midB)
		lcs := make([][]int32, n+1)
		for i := range lcs {
			lcs[i] = make([]int32, m+1)
		}
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				if midA[i] == midB[j] {
					lcs[i][j] = lcs[i+1][j+1] + 1
				} else {
					lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
				}
			}
		}
		i, j := 0, 0
		for i < n || j < m {
			switch {
			case i < n && j < m && midA[i] == midB[j]:
				out.WriteString(" " + midA[i] + "\n")
				i, j = i+1, j+1
			case j < m && (i == n || lcs[i][j+1] >= lcs[i+1][j]):
				out.WriteString("+" + midB[j] + "\n")
				j++
			default:
				out.WriteString("-" + midA[i] + "\n")
				i++
			}
		}
	}
	if suf > 0 {
		fmt.Fprintf(&out, " %s\n", a[len(a)-suf])
	}
	return out.String()
}
