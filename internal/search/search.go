// Package search is TealPrint's retrieval (spec 13.4, M1): a full-text index
// over a project's blocks, definitions (with their aliases), memory,
// construction marks, documents and code, kept up to date incrementally. It
// narrows what planning and block conversations carry to what is related to
// the request, instead of everything.
//
// The index itself is a capability (Index); this package decides what goes
// in, keeps it current, and turns a request into a query.
package search

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"tealprint/internal/graph"
)

// Kinds of documents.
const (
	KindBlock      = "block"
	KindDefinition = "definition"
	KindMemory     = "memory"
	KindMark       = "mark"
	KindDoc        = "doc"
	KindCode       = "code"
)

// Doc is one searchable thing.
type Doc struct {
	ID      string // unique: "node:<id>", "mark:<seq>", "file:<path>"
	Kind    string
	Title   string
	Body    string
	Ref     string // the node id or file path it points at
	Version string // changes when the thing changes
}

// Hit is a search result.
type Hit struct {
	ID      string  `json:"id"`
	Kind    string  `json:"kind"`
	Title   string  `json:"title"`
	Ref     string  `json:"ref"`
	Excerpt string  `json:"excerpt"`
	Score   float64 `json:"score"`
}

// Index stores documents and finds them. Terms of three or more characters
// may use the full-text index; shorter ones (two-character Chinese words)
// are matched as substrings.
type Index interface {
	Versions(ctx context.Context) (map[string]string, error)
	Put(ctx context.Context, docs []Doc) error
	Delete(ctx context.Context, ids []string) error
	Search(ctx context.Context, terms []string, kinds []string, limit int) ([]Hit, error)
	Close() error
}

// Limits.
const (
	maxFile  = 256 << 10 // larger files are left out
	maxTerms = 60
)

// Source is a project as the index sees it.
type Source struct {
	Key  string // the project
	Dir  string // its data folder, where the index lives
	Root string // its source folder
	// Graph reads the blueprint and memory.
	Graph func(fn func(g *graph.Graph))
	// Content is a Document node's text.
	Content func(n *graph.Node) string
	// Marks are the construction marks.
	Marks func(ctx context.Context) ([]Mark, error)
	// Blocks are the blocks as they are now.
	Blocks func(ctx context.Context) []Block
	// Files are the project's files (repo-relative).
	Files func(ctx context.Context) ([]string, error)
}

// Block is one block of the picture.
type Block struct {
	ID, Name, Body string
}

// Mark is one construction mark: what was actually done.
type Mark struct {
	Seq   int64
	Label string // changes when the mark is relabeled or reverted
	Text  string // path or command, note, preview
}

// Pool keeps one index per project, opened on first use.
type Pool struct {
	Open func(dir string) (Index, error)

	mu      sync.Mutex
	indexes map[string]*entry
}

type entry struct {
	mu     sync.Mutex
	ix     Index
	synced time.Time
}

func (p *Pool) entry(src Source) (*entry, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.indexes == nil {
		p.indexes = map[string]*entry{}
	}
	if e := p.indexes[src.Key]; e != nil {
		return e, nil
	}
	if src.Dir == "" {
		return nil, fmt.Errorf("search: project %s has no data folder", src.Key)
	}
	ix, err := p.Open(src.Dir)
	if err != nil {
		return nil, err
	}
	e := &entry{ix: ix}
	p.indexes[src.Key] = e
	return e, nil
}

// Close closes every index.
func (p *Pool) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, e := range p.indexes {
		e.ix.Close()
	}
	p.indexes = nil
}

// Search brings the project's index up to date and finds what is related to
// text. kinds limits the kinds (none: all).
func (p *Pool) Search(ctx context.Context, src Source, text string, kinds []string, limit int) ([]Hit, error) {
	e, err := p.entry(src)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	// Constructions and edits come in bursts: one sync covers a moment.
	if time.Since(e.synced) > 2*time.Second {
		if err := Sync(ctx, e.ix, src); err != nil {
			return nil, err
		}
		e.synced = time.Now()
	}
	var vocab []Synonyms
	src.Graph(func(g *graph.Graph) { vocab = Vocabulary(g) })
	terms := Terms(text, vocab)
	if len(terms) == 0 {
		return nil, nil
	}
	return e.ix.Search(ctx, terms, kinds, limit)
}

// Sync puts what changed since the last sync into the index and takes out
// what is gone.
func Sync(ctx context.Context, ix Index, src Source) error {
	have, err := ix.Versions(ctx)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var put []Doc
	want := func(id, version string, load func() (Doc, bool)) {
		seen[id] = true
		if have[id] == version {
			return
		}
		if d, ok := load(); ok {
			d.ID, d.Version = id, version
			put = append(put, d)
		}
	}

	// The graph: blocks, definitions, memory, documents.
	src.Graph(func(g *graph.Graph) {
		for _, n := range g.Nodes() {
			n := n
			kind := nodeKind(n.Type)
			if kind == "" {
				continue
			}
			want("node:"+n.ID, fmt.Sprint(n.Revision), func() (Doc, bool) {
				d := Doc{Kind: kind, Ref: n.ID, Title: str(n.Attrs["name"])}
				switch n.Type {
				case "Definition":
					d.Body = strings.Join(strs(n.Attrs["aliases"]), "、") + "\n" + str(n.Attrs["meaning"])
				case "Document":
					if src.Content != nil {
						c := *n
						d.Body = src.Content(&c)
					}
				default: // memory
					d.Title = n.Type
					d.Body = str(n.Attrs["text"])
				}
				return d, true
			})
		}
	})

	if src.Blocks != nil {
		for _, b := range src.Blocks(ctx) {
			b := b
			want("block:"+b.ID, b.Name+"\x00"+b.Body, func() (Doc, bool) {
				return Doc{Kind: KindBlock, Ref: b.ID, Title: b.Name, Body: b.Body}, true
			})
		}
	}

	// Construction marks: what was actually done.
	if src.Marks != nil {
		marks, err := src.Marks(ctx)
		if err != nil {
			return err
		}
		for _, m := range marks {
			m := m
			want(fmt.Sprintf("mark:%d", m.Seq), m.Label, func() (Doc, bool) {
				return Doc{Kind: KindMark, Title: m.Label, Body: m.Text}, true
			})
		}
	}

	// Files: documents and code, by size and time.
	var files []string
	if src.Files != nil {
		if files, err = src.Files(ctx); err != nil {
			return err
		}
	}
	for _, rel := range files {
		rel := rel
		full := filepath.Join(src.Root, filepath.FromSlash(rel))
		st, err := os.Stat(full)
		if err != nil || st.Size() > maxFile {
			continue
		}
		want("file:"+rel, fmt.Sprintf("%d:%d", st.Size(), st.ModTime().UnixNano()), func() (Doc, bool) {
			raw, err := os.ReadFile(full)
			if err != nil || !utf8.Valid(raw) || strings.IndexByte(string(raw), 0) >= 0 {
				return Doc{}, false // not text
			}
			kind := KindCode
			if isDoc(rel) {
				kind = KindDoc
			}
			return Doc{Kind: kind, Title: rel, Body: string(raw), Ref: rel}, true
		})
	}

	var gone []string
	for id := range have {
		if !seen[id] {
			gone = append(gone, id)
		}
	}
	if len(gone) > 0 {
		if err := ix.Delete(ctx, gone); err != nil {
			return err
		}
	}
	if len(put) > 0 {
		return ix.Put(ctx, put)
	}
	return nil
}

func nodeKind(t string) string {
	switch t {
	case "Definition":
		return KindDefinition
	case "Decision", "Constraint", "FutureDirection", "Note":
		return KindMemory
	case "Document":
		return KindDoc
	}
	return ""
}

func isDoc(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".md", ".txt", ".rst", ".adoc":
		return true
	}
	return strings.HasPrefix(rel, ".tealprint/")
}

// Synonyms are the names of one thing: a definition and its aliases.
type Synonyms []string

// Vocabulary is what the project calls things: every definition with its
// aliases.
func Vocabulary(g *graph.Graph) []Synonyms {
	var out []Synonyms
	for _, n := range g.Nodes() {
		switch n.Type {
		case "Definition":
			names := Synonyms{str(n.Attrs["name"])}
			names = append(names, strs(n.Attrs["aliases"])...)
			out = append(out, names)
		}
	}
	return out
}

// Terms turns a request into search terms: the project's own names found in
// it (with every alias of a definition, so asking by an alias finds the
// term and the other way round), English words, short Chinese words as they
// are and longer Chinese runs as overlapping three-character pieces.
func Terms(text string, vocab []Synonyms) []string {
	var out []string
	seen := map[string]bool{}
	add := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" || seen[strings.ToLower(t)] || len(out) >= maxTerms {
			return
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	lower := strings.ToLower(text)
	for _, names := range vocab {
		hit := false
		for _, n := range names {
			if utf8.RuneCountInString(n) >= 2 && strings.Contains(lower, strings.ToLower(n)) {
				hit = true
			}
		}
		if hit {
			for _, n := range names {
				add(n)
			}
		}
	}
	var run []rune
	cjk := false
	flush := func() {
		switch {
		case len(run) == 0:
		case !cjk && len(run) >= 3:
			add(string(run))
		case cjk && len(run) >= 2 && len(run) <= 4:
			add(string(run))
		case cjk && len(run) > 4:
			for i := 0; i+3 <= len(run); i++ {
				add(string(run[i : i+3]))
			}
		}
		run = run[:0]
	}
	for _, r := range text {
		isCJK := unicode.Is(unicode.Han, r)
		word := isCJK || unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
		if !word || (len(run) > 0 && isCJK != cjk) {
			flush()
		}
		if word {
			cjk = isCJK
			run = append(run, r)
		}
	}
	flush()
	return out
}

// Section writes hits for a prompt: what the retrieval found related.
func Section(hits []Hit, names map[string]string) string {
	if len(hits) == 0 {
		return ""
	}
	var b strings.Builder
	kinds := map[string]string{KindBlock: "積木", KindDefinition: "名詞", KindMemory: "記憶", KindMark: "施工標記", KindDoc: "文件", KindCode: "程式碼"}
	for _, h := range hits {
		title := h.Title
		if h.Kind == KindMark {
			var blocks []string
			for _, id := range strings.Split(h.Ref, ",") {
				if n := names[id]; n != "" {
					blocks = append(blocks, n)
				}
			}
			if len(blocks) > 0 {
				title += "（" + strings.Join(blocks, "、") + "）"
			}
		}
		fmt.Fprintf(&b, "- [%s] %s", kinds[h.Kind], title)
		if h.Excerpt != "" {
			fmt.Fprintf(&b, "：%s", strings.Join(strings.Fields(h.Excerpt), " "))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// Kinds sorts and checks a list of kinds from a request.
func Kinds(raw string) []string {
	known := map[string]bool{KindBlock: true, KindDefinition: true, KindMemory: true, KindMark: true, KindDoc: true, KindCode: true}
	var out []string
	for _, k := range strings.Split(raw, ",") {
		if k = strings.TrimSpace(k); known[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func str(v any) string { s, _ := v.(string); return s }

func strs(v any) []string {
	var out []string
	switch x := v.(type) {
	case []any:
		for _, s := range x {
			if t, ok := s.(string); ok && t != "" {
				out = append(out, t)
			}
		}
	case []string:
		out = append(out, x...)
	}
	return out
}
