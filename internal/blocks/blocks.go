// Package blocks is what the block picture shows, worked out from tig (spec
// 32). A block is not kept anywhere: it is a group of sentences, commits and
// files the relations say belong together, so it can never disagree with them.
package blocks

import (
	"maps"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/h94u041/tig"
)

// Kinds of block; the group kinds of tig, and what no sentence reaches yet.
const (
	KindBuilt      = tig.GroupBound
	KindNoSentence = tig.GroupNoSentence
	KindBaseline   = tig.GroupBaseline
	KindOpen       = tig.GroupOpen // drawn dashed: design with no code yet
	KindRest       = "rest"
)

// RestID is the block of the code no sentence reaches yet.
const RestID = "b-rest"

// Block is one block of the picture.
type Block struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"`
	Name      string         `json:"name"`
	Sentences []tig.Sentence `json:"sentences,omitempty"`
	Commits   []string       `json:"commits,omitempty"` // short IDs, oldest first
	Files     []string       `json:"files,omitempty"`
}

// Dashed reports whether the block is design with no code yet.
func (b Block) Dashed() bool { return b.Kind == KindOpen }

// Edge says two blocks change some of the same files.
type Edge struct {
	From  string   `json:"from"`
	To    string   `json:"to"`
	Files []string `json:"files"`
}

// Picture is every block and what links them.
type Picture struct {
	Blocks []Block `json:"blocks"`
	Edges  []Edge  `json:"edges"`
}

// Block finds one block.
func (p Picture) Block(id string) (Block, bool) {
	for _, b := range p.Blocks {
		if b.ID == id {
			return b, true
		}
	}
	return Block{}, false
}

// Of is the blocks a commit is in, or a file.
func (p Picture) Of(commit, file string) []Block {
	var out []Block
	for _, b := range p.Blocks {
		if commit != "" && slices.Contains(b.Commits, commit) || file != "" && slices.Contains(b.Files, file) {
			out = append(out, b)
		}
	}
	return out
}

// Derive works the picture out from the relations and the project's files
// (documents are design, not code, and are left out). rel may be nil: the main
// document is not written yet, so all code is what no sentence reaches.
func Derive(rel *tig.Relations, files []string) Picture {
	pic := Picture{Blocks: []Block{}, Edges: []Edge{}}
	covered := map[string]bool{}
	if rel != nil {
		for _, g := range rel.Groups() {
			b := Block{Kind: g.Kind, Sentences: g.Sentences, Commits: g.Commits, Files: g.Files}
			switch g.Kind {
			case tig.GroupOpen:
				b.ID, b.Name = "d-"+g.Key, sectionName(g)
			case tig.GroupBaseline:
				b.ID, b.Name = "s-"+g.Key, sectionName(g)
			case tig.GroupNoSentence:
				b.ID, b.Name = "t-"+g.Key, firstIntent(rel, g)
			default:
				b.ID, b.Name = "t-"+g.Key, oneLine(g.Sentences[0].Text)
			}
			for _, f := range b.Files {
				covered[f] = true
			}
			pic.Blocks = append(pic.Blocks, b)
		}
	}
	var rest []string
	for _, f := range files {
		if !tig.IsMarkdown(f) && !covered[f] {
			rest = append(rest, f)
		}
	}
	if len(rest) > 0 {
		slices.Sort(rest)
		pic.Blocks = append(pic.Blocks, Block{ID: RestID, Kind: KindRest, Name: "還沒對照的舊程式", Files: rest})
	}
	pic.Edges = sharedFiles(pic.Blocks)
	return pic
}

// sharedFiles links the blocks that change the same files. A file everybody
// changes links nothing: the lines would say nothing.
func sharedFiles(blocks []Block) []Edge {
	reach := map[string]int{}
	for _, b := range blocks {
		for _, f := range b.Files {
			reach[f]++
		}
	}
	common := max(4, len(blocks)/4)
	edges := []Edge{}
	for i, a := range blocks {
		for _, b := range blocks[i+1:] {
			var shared []string
			for _, f := range a.Files {
				if reach[f] < common && slices.Contains(b.Files, f) {
					shared = append(shared, f)
				}
			}
			if len(shared) > 0 {
				edges = append(edges, Edge{From: a.ID, To: b.ID, Files: shared})
			}
		}
	}
	return edges
}

func sectionName(g tig.Group) string {
	if h := g.Sentences[0].Heading; len(h) > 0 {
		return oneLine(h[len(h)-1])
	}
	return oneLine(g.Sentences[0].Text)
}

func firstIntent(rel *tig.Relations, g tig.Group) string {
	for _, c := range rel.Commits {
		if c.Short == g.Key {
			return oneLine(c.Intent)
		}
	}
	return g.Key
}

const maxName = 28

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= maxName {
		return s
	}
	return string([]rune(s)[:maxName]) + "…"
}

// Folder is a part of a block's files under one folder.
type Folder struct {
	Path  string   `json:"path"`
	Files []string `json:"files"`
}

// Folders splits files by their first folders, going one deeper while they all
// sit in the same one. It is how a block with nothing but files is opened.
func Folders(files []string) []Folder {
	if len(files) == 0 {
		return nil
	}
	prefix := ""
	for {
		parts := map[string][]string{}
		for _, f := range files {
			rest := strings.TrimPrefix(f, prefix)
			first, _, ok := strings.Cut(rest, "/")
			if !ok {
				first = ""
			}
			parts[first] = append(parts[first], f)
		}
		if _, loose := parts[""]; !loose && len(parts) == 1 {
			prefix += slices.Collect(maps.Keys(parts))[0] + "/"
			continue
		}
		out := make([]Folder, 0, len(parts))
		for _, name := range slices.Sorted(maps.Keys(parts)) {
			at := strings.TrimSuffix(path.Join(prefix, name), "/")
			if name == "" {
				at = strings.TrimSuffix(prefix, "/")
				if at == "" {
					at = "."
				}
			}
			out = append(out, Folder{Path: at, Files: parts[name]})
		}
		return out
	}
}
