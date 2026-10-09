package docs

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/llm"
	"tealprint/internal/plan"
)

// Block documents and 比對文檔 (E4/E8): a block can have its own document
// (.tealprint/blocks/, written by the agent, editable by you, recognized like
// any other document). Comparing a block puts its own document, the parts of
// other documents that are about it, and its code next to the project
// document; the model judges where they do not agree. The judgment is
// TealPrint's, so the block's 不符文檔 mark it leaves is provisional until you
// correct it.

// Where block documents live, and their kind.
const (
	BlocksDir = ".tealprint/blocks"
	KindBlock = "block"
)

// Limits of what one comparison reads.
const (
	maxCode       = 48 << 10
	maxCodeFile   = 8 << 10
	maxSource     = 8 << 10
	maxProjectDoc = 32 << 10
)

// Source is a piece of document the comparison read.
type Source struct {
	Document string `json:"document,omitempty"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Kind     string `json:"kind"`              // block, request, project-section
	Excerpt  string `json:"excerpt,omitempty"` // the part picked (not for the block's own document)
}

// Mismatch is one place where the documents and the code do not agree.
type Mismatch struct {
	Text   string `json:"text"`
	Source string `json:"source"`
}

// Check is the result of one comparison, kept on the block as "docCheck".
type Check struct {
	At         time.Time  `json:"at"`
	Conforms   bool       `json:"conforms"`
	Summary    string     `json:"summary"`
	Mismatches []Mismatch `json:"mismatches"`
	Sources    []Source   `json:"sources"`
	BlockDoc   string     `json:"blockDoc,omitempty"` // the block's document (id)
	Wrote      bool       `json:"wrote,omitempty"`    // the block's document was written by this comparison
}

// BlockDoc is the document of a block, or nil.
func BlockDoc(g *graph.Graph, block string) *graph.Node {
	for _, n := range g.Nodes() {
		if n.Type == "Document" && n.Attrs["kind"] == KindBlock && n.Attrs["block"] == block {
			return n
		}
	}
	return nil
}

// Sources are the documents a comparison of the block reads: its own
// document, documents linked to it (request documents), and the sections of
// the project document that name it.
func Sources(ctx context.Context, env Env, block string) []Source {
	var name string
	var own *graph.Node
	var linked []graph.Node
	var project *graph.Node
	env.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		if n, ok := g.Node(block); ok {
			name = str(n.Attrs["name"])
		}
		if n := BlockDoc(g, block); n != nil {
			c := *n
			own = &c
		}
		if n := ProjectDoc(g); n != nil {
			c := *n
			project = &c
		}
		for _, e := range g.Edges() {
			if e.Type != "documents" || e.To != block {
				continue
			}
			if n, ok := g.Node(e.From); ok && n.Type == "Document" && n.Attrs["kind"] == KindRequest {
				linked = append(linked, *n)
			}
		}
	})
	var out []Source
	if own != nil {
		out = append(out, Source{Document: own.ID, Name: str(own.Attrs["name"]), Path: str(own.Attrs["path"]), Kind: KindBlock})
	}
	sort.Slice(linked, func(i, j int) bool { return linked[i].ID < linked[j].ID })
	for _, n := range linked {
		out = append(out, Source{Document: n.ID, Name: str(n.Attrs["name"]), Path: str(n.Attrs["path"]), Kind: KindRequest, Excerpt: clip(Content(ctx, env.Objects, &n), maxSource)})
	}
	if project != nil && name != "" {
		for _, sec := range Sections(Content(ctx, env.Objects, project)) {
			if strings.Contains(sec, name) {
				out = append(out, Source{Document: project.ID, Name: firstLine(sec), Path: str(project.Attrs["path"]), Kind: "project-section", Excerpt: clip(sec, maxSource)})
			}
		}
	}
	return out
}

// Sections splits Markdown at its headings; a section is a heading and the text up to the next one.
func Sections(md string) []string {
	var out []string
	var cur []string
	flush := func() {
		if s := strings.TrimSpace(strings.Join(cur, "\n")); s != "" {
			out = append(out, s)
		}
		cur = nil
	}
	fence := false
	for _, l := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			fence = !fence
		}
		if !fence && strings.HasPrefix(l, "#") {
			flush()
		}
		cur = append(cur, l)
	}
	flush()
	return out
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(strings.TrimLeft(l, "# "))
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n…（後面省略）"
}

// blockCode is the block's code as the comparison sees it: the files bound or shared, clipped.
func blockCode(env Env, block string) string {
	var paths []string
	env.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, e := range g.Edges() {
			if e.From != block || (e.Type != "binds" && e.Type != "shares") {
				continue
			}
			if n, ok := g.Node(e.To); ok && n.Type == "Artifact" {
				paths = append(paths, str(n.Attrs["path"]))
			}
		}
	})
	sort.Strings(paths)
	var b strings.Builder
	for _, p := range paths {
		full := filepath.Join(env.Root, filepath.FromSlash(p))
		filepath.WalkDir(full, func(path string, d fs.DirEntry, err error) error {
			if err != nil || b.Len() >= maxCode {
				return filepath.SkipDir
			}
			if d.IsDir() {
				if base := d.Name(); path != full && (strings.HasPrefix(base, ".") || base == "node_modules" || base == "bin" || base == "dist") {
					return filepath.SkipDir
				}
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil || !utf8.Valid(data) {
				return nil
			}
			rel, _ := filepath.Rel(env.Root, path)
			fmt.Fprintf(&b, "### %s\n```\n%s\n```\n", filepath.ToSlash(rel), clip(string(data), maxCodeFile))
			return nil
		})
	}
	if b.Len() > maxCode {
		return clip(b.String(), maxCode)
	}
	return b.String()
}

// Compare compares a block's documents and code with the project document.
// It writes the block's document when it has none, records the result on the
// block, and leaves (or takes away) the block's 不符文檔 mark, provisional.
func Compare(ctx context.Context, env Env, block string) (Check, error) {
	d, ok := env.Engine.Projection().Detail(block)
	if !ok || d.Node.Type != "Block" {
		return Check{}, fmt.Errorf("找不到這個積木")
	}
	name := str(d.Node.Attrs["name"])
	sources := Sources(ctx, env, block)
	var projectText, ownText, ownID string
	env.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		if n := ProjectDoc(g); n != nil {
			c := *n
			projectText = Content(ctx, env.Objects, &c)
		}
		if n := BlockDoc(g, block); n != nil {
			c := *n
			ownID = n.ID
			ownText = Content(ctx, env.Objects, &c)
		}
	})
	if strings.TrimSpace(projectText) == "" {
		return Check{}, fmt.Errorf("這個專案還沒有工作文檔，沒有可以對照的：先在「專案」完成工作文檔的問答")
	}

	var p strings.Builder
	fmt.Fprintf(&p, "## 積木\n名稱：%s\n說明：%s\n\n", name, str(d.Node.Attrs["description"]))
	if ownText != "" {
		fmt.Fprintf(&p, "## 這個積木的文檔\n%s\n\n", clip(ownText, maxSource))
	} else {
		p.WriteString("## 這個積木的文檔\n（還沒有：請在 blockDoc 寫出來）\n\n")
	}
	for _, s := range sources {
		if s.Kind == KindBlock {
			continue
		}
		fmt.Fprintf(&p, "## 其他文檔裡關於它的部分：%s（%s）\n%s\n\n", s.Name, s.Path, s.Excerpt)
	}
	fmt.Fprintf(&p, "## 程式碼\n%s\n\n", orNone(blockCode(env, block)))
	fmt.Fprintf(&p, "## 專案工作文檔（%s）\n%s\n", ProjectPath, clip(projectText, maxProjectDoc))

	resp, err := env.LLM.Complete(ctx, llm.Request{
		Task: llm.TaskPlan, System: compareSystem, MaxTokens: 12000, Effort: "high", Schema: compareSchema,
		Messages: []llm.Message{{Role: "user", Text: p.String()}},
	})
	plan.Record(ctx, env.Engine, env.Objects, block, resp, err)
	if err != nil {
		return Check{}, err
	}
	var out struct {
		Summary    string     `json:"summary"`
		Conforms   bool       `json:"conforms"`
		Mismatches []Mismatch `json:"mismatches"`
		BlockDoc   string     `json:"blockDoc"`
	}
	if err := json.Unmarshal([]byte(resp.Text), &out); err != nil {
		return Check{}, fmt.Errorf("比對文檔：模型的回答不是有效的 JSON：%w", err)
	}
	if out.Mismatches == nil {
		out.Mismatches = []Mismatch{}
	}
	check := Check{At: time.Now().UTC(), Conforms: out.Conforms && len(out.Mismatches) == 0, Summary: out.Summary, Mismatches: out.Mismatches, Sources: sources, BlockDoc: ownID}

	// The block has no document yet: the agent writes it (you can edit it).
	if ownID == "" && strings.TrimSpace(out.BlockDoc) != "" {
		id, err := newBlockDoc(ctx, env, block, name, out.BlockDoc)
		if err != nil {
			return check, err
		}
		check.BlockDoc, check.Wrote = id, true
		if dd, ok := env.Engine.Projection().Detail(id); ok {
			check.Sources = append([]Source{{Document: id, Name: str(dd.Node.Attrs["name"]), Path: str(dd.Node.Attrs["path"]), Kind: KindBlock}}, check.Sources...)
		}
	}

	var mismatch any
	if !check.Conforms {
		var parts []string
		for _, m := range check.Mismatches {
			parts = append(parts, m.Text)
		}
		if len(parts) == 0 {
			parts = append(parts, check.Summary)
		}
		mismatch = strings.Join(parts, "；")
	}
	raw, _ := json.Marshal(check)
	var stored map[string]any
	json.Unmarshal(raw, &stored)
	d, _ = env.Engine.Projection().Detail(block)
	_, err = env.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, d.Node.Revision, map[string]any{"id": block, "attrs": map[string]any{
		"docCheck": stored, "docMismatch": mismatch,
	}})})
	return check, err
}

// newBlockDoc writes a block's first document under .tealprint/blocks/.
func newBlockDoc(ctx context.Context, env Env, block, name, content string) (string, error) {
	slug := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|. `, r) || r < 32 {
			return '-'
		}
		return r
	}, name)
	if len([]rune(slug)) > 40 {
		slug = string([]rune(slug)[:40])
	}
	if slug == "" {
		slug = "block"
	}
	taken := map[string]bool{}
	env.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Document" {
				taken[str(n.Attrs["path"])] = true
			}
		}
	})
	path := BlocksDir + "/" + slug + ".md"
	for i := 2; taken[path]; i++ {
		path = fmt.Sprintf("%s/%s-%d.md", BlocksDir, slug, i)
	}
	if _, err := os.Stat(filepath.Join(env.Root, filepath.FromSlash(path))); err == nil {
		path = fmt.Sprintf("%s/%s-%s.md", BlocksDir, slug, time.Now().Format("150405"))
	}
	id := ids.New()
	if _, err := env.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{
		command(engine.CreateNode, 0, map[string]any{"id": id, "type": "Document", "attrs": map[string]any{
			"name": "積木文檔：" + name, "kind": KindBlock, "path": path, "status": StatusWriting, "block": block,
		}}),
	}); err != nil {
		return "", err
	}
	if _, err := Save(ctx, env.Engine, env.Objects, env.Root, id, content, events.ActorTealPrint, "比對文檔時寫成"); err != nil {
		return id, err
	}
	return id, Link(ctx, env.Engine, id, []string{block})
}

const compareSystem = `你是 TealPrint 的工程師。你要比對一個積木（軟體裡的一個功能）的文檔、程式碼，和專案工作文檔，找出它們不一致的地方。

規則：
- 以專案工作文檔為準；這個積木的文檔、其他文檔裡關於它的部分，都要和專案工作文檔對照，也要和程式碼對照。
- mismatches：每一項是一個具體的不一致（文檔說了但程式碼沒做、程式碼做了但文檔沒寫或寫得不一樣、積木文檔和專案文檔互相矛盾）。text 寫清楚哪裡不一致；source 寫是哪一份文檔（例如「積木文檔」「專案工作文檔 第 5.2 節」「需求工作文檔」）。
- 只列真的不一致；措辭不同但意思相同不算。看不到的程式碼（被省略的）不要臆測。
- conforms：沒有不一致時為 true。
- summary：一兩句話說比對的結論。
- blockDoc：如果「這個積木的文檔」還沒有，寫出它（Markdown）：這個功能做什麼、輸入與輸出、重要的規則與邊界情況、它的檔案、和專案工作文檔哪些章節有關；要具體，寫的是現在的實際狀態，還沒做的部分另外列出。已經有文檔時，blockDoc 給空字串。
- 用繁體中文。`

var compareSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"blockDoc", "conforms", "mismatches", "summary"},
	"properties": map[string]any{
		"summary":  map[string]any{"type": "string"},
		"conforms": map[string]any{"type": "boolean"},
		"mismatches": map[string]any{"type": "array", "items": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"source", "text"},
			"properties": map[string]any{"text": map[string]any{"type": "string"}, "source": map[string]any{"type": "string"}},
		}},
		"blockDoc": map[string]any{"type": "string"},
	},
}
