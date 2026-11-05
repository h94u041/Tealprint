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

	"tealprint/internal/graph"
	"tealprint/internal/llm"
)

// TermFinding is a place where a construction's changes use a term of the
// glossary differently from its definition (spec 9). It is the model's
// judgement, so it is provisional: you decide what to do with it.
type TermFinding struct {
	Term       string `json:"term"`
	Definition string `json:"definition"` // the Definition node
	Path       string `json:"path"`
	Block      string `json:"block,omitempty"`
	Excerpt    string `json:"excerpt"`
	Problem    string `json:"problem"`
	Suggestion string `json:"suggestion"`
}

// maxTermDiff bounds what one check sends: the changes of one construction.
const maxTermDiff = 60_000

var termSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"findings"},
	"properties": map[string]any{"findings": map[string]any{"type": "array", "items": map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"term", "path", "excerpt", "problem", "suggestion"},
		"properties": map[string]any{
			"term": map[string]any{"type": "string"}, "path": map[string]any{"type": "string"},
			"excerpt": map[string]any{"type": "string"}, "problem": map[string]any{"type": "string"},
			"suggestion": map[string]any{"type": "string"},
		},
	}}},
}

const termSystem = `你是 TealPrint 的名詞檢查者。名詞表定義了這個專案裡每個詞的意思。
你只看這次施工改到的內容（diff 裡 + 開頭的行），找出和名詞表不一致的地方：
- 名詞表裡的詞被用成不同的意思；
- 名詞表裡的概念被叫成別的名字（不在它的別名裡）。
沒改到的內容不要評論；拼字、風格、程式寫法都不是你的事。確定不一致才列出，不確定就不要列。
term 填名詞表裡的名詞（原樣），path 填檔案路徑（原樣），excerpt 引用改動裡的那一段，problem 說哪裡不一致，suggestion 說怎麼改。
沒有就回空陣列。所有文字用繁體中文。`

// CheckTerms asks the model whether this construction's changes use the
// glossary's terms consistently. Only the changed files are looked at, as
// diffs against the snapshot taken before construction.
func CheckTerms(ctx context.Context, c llm.Completer, p Project, snap Snapshot, changed []string) ([]TermFinding, error) {
	type def struct{ id, name, meaning string }
	var defs []def
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Definition" {
				defs = append(defs, def{n.ID, str(n.Attrs["name"]), str(n.Attrs["meaning"]) + aliasText(n)})
			}
		}
	})
	if len(defs) == 0 || len(changed) == 0 {
		return nil, nil
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].name < defs[j].name })

	var diff strings.Builder
	files := map[string]bool{}
	for _, path := range changed {
		after, _ := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(path)))
		before, _ := snapshotContent(ctx, p, snap, path)
		if bytes.IndexByte(after, 0) >= 0 || bytes.IndexByte(before, 0) >= 0 {
			continue // not text
		}
		d := LineDiff(path, string(before), string(after))
		if diff.Len()+len(d) > maxTermDiff {
			diff.WriteString("\n（其餘的改動太長，這次沒有檢查）\n")
			break
		}
		diff.WriteString(d)
		files[path] = true
	}
	if len(files) == 0 {
		return nil, nil
	}

	var prompt strings.Builder
	prompt.WriteString("## 名詞表\n")
	for _, d := range defs {
		fmt.Fprintf(&prompt, "- %s：%s\n", d.name, d.meaning)
	}
	prompt.WriteString("\n## 這次的改動\n```diff\n" + diff.String() + "```\n")
	resp, err := c.Complete(ctx, llm.Request{
		Task: llm.TaskTerms, System: termSystem, MaxTokens: 8000, Effort: "medium", Schema: termSchema,
		Messages: []llm.Message{{Role: "user", Text: prompt.String()}},
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		Findings []TermFinding `json:"findings"`
	}
	if err := json.Unmarshal([]byte(resp.Text), &out); err != nil {
		return nil, fmt.Errorf("terms: the model's answer is not valid JSON: %w", err)
	}

	// Only what points at a real term and a file of this construction counts.
	byName := map[string]string{}
	for _, d := range defs {
		byName[d.name] = d.id
	}
	var kept []TermFinding
	var paths []string
	for _, f := range out.Findings {
		f.Path = strings.TrimPrefix(f.Path, "./")
		id, ok := byName[f.Term]
		if !ok || !files[f.Path] {
			continue
		}
		f.Definition = id
		kept = append(kept, f)
		paths = append(paths, f.Path)
	}
	owners := OwnersOf(ctx, p, paths)
	for i := range kept {
		kept[i].Block = owners[kept[i].Path]
	}
	return kept, nil
}

// aliasText adds a Definition's other names to its meaning.
func aliasText(n *graph.Node) string {
	if as := strs(n.Attrs["aliases"]); len(as) > 0 {
		return "（別名：" + strings.Join(as, "、") + "）"
	}
	return ""
}
