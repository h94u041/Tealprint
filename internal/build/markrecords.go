package build

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"tealprint/internal/events"
	"tealprint/internal/store"
)

// ErrResolution means a request cannot be handled as asked.
var ErrResolution = errors.New("無法處理")

const opBaseline = "baseline"

func contains(list []string, v string) bool { return slices.Contains(list, v) }

// MarkRecord is a ChangeMarked event read back.
type MarkRecord struct {
	Seq       int64          `json:"seq"`
	At        time.Time      `json:"at"`
	Actor     string         `json:"actor"`
	Blocks    []string       `json:"blocks"`
	ChangeSet string         `json:"changeSet,omitempty"`
	Fields    map[string]any `json:"mark"` // op, path, command, exitCode, note, detail, preview
}

// Path and Command of a mark.
func (m MarkRecord) Path() string    { return str(m.Fields["path"]) }
func (m MarkRecord) Command() string { return str(m.Fields["command"]) }

// Reverted reports whether the user took this change back.
func (m MarkRecord) Reverted() bool { v, _ := m.Fields["reverted"].(bool); return v }

// Label is the human label of a change: the one given, or one made from it.
func (m MarkRecord) Label() string {
	if l := str(m.Fields["label"]); l != "" {
		return l
	}
	return AutoLabel(str(m.Fields["op"]), m.Path(), m.Command())
}

// AutoLabel describes a change in a few words.
func AutoLabel(op, path, command string) string {
	verb := map[string]string{OpAdd: "新增", OpModify: "修改", OpDelete: "刪除", OpInstall: "安裝", OpUninstall: "卸載", OpCommand: "執行"}[op]
	if verb == "" {
		verb = op
	}
	if path != "" {
		return verb + " " + path
	}
	return verb + " " + command
}

// ReadMarks reads every mark, oldest first.
func ReadMarks(ctx context.Context, log events.Log) ([]MarkRecord, error) {
	var out []MarkRecord
	labels := map[int64]map[string]any{} // ChangeLabeled: the latest label per mark
	reverted := map[int64]bool{}         // ChangeReverted
	err := log.Read(ctx, 0, func(e events.Event) error {
		if e.Type == "ChangeLabeled" || e.Type == "ChangeReverted" {
			var f map[string]any
			if json.Unmarshal(e.Payload, &f) == nil {
				if of, ok := f["of"].(float64); ok {
					if e.Type == "ChangeLabeled" {
						labels[int64(of)] = f
					} else {
						reverted[int64(of)] = true
					}
				}
			}
			return nil
		}
		if e.Type != "ChangeMarked" {
			return nil
		}
		var f map[string]any
		if json.Unmarshal(e.Payload, &f) != nil {
			return nil
		}
		m := MarkRecord{Seq: e.Seq, At: e.At, Actor: e.Actor, ChangeSet: str(f["changeSet"]), Fields: f}
		if list, ok := f["blocks"].([]any); ok {
			for _, b := range list {
				if s, ok := b.(string); ok {
					m.Blocks = union(m.Blocks, []string{s})
				}
			}
		}
		if b := str(f["block"]); b != "" { // marks written before several blocks were allowed
			m.Blocks = union(m.Blocks, []string{b})
		}
		out = append(out, m)
		return nil
	})
	for i := range out {
		if l, ok := labels[out[i].Seq]; ok {
			out[i].Fields["label"], out[i].Fields["note"], out[i].Fields["relabeled"] = l["label"], l["note"], true
		}
		if reverted[out[i].Seq] {
			out[i].Fields["reverted"] = true
		}
	}
	// A mark made again ("of" an earlier one) extends that change's blocks.
	bySeq := map[int64]int{}
	for i, m := range out {
		bySeq[m.Seq] = i
	}
	for _, m := range out {
		if of, ok := m.Fields["of"].(float64); ok {
			if i, ok := bySeq[int64(of)]; ok {
				out[i].Blocks = union(out[i].Blocks, m.Blocks)
			}
		}
	}
	return out, err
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
