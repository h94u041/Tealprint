package build

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/h94u041/tig"

	"tealprint/internal/blocks"
	"tealprint/internal/docs"
	"tealprint/internal/graph"
	"tealprint/internal/projection"
)

// The block picture is worked out from tig, never kept (spec 32): sentences,
// commits and files that belong together are one block.

// OpenTig gives a project its .tig the first time it is opened. There is no
// such thing as a project that has not joined: documents and code are bound
// from the start. Like git init it asks nothing and records no commit: the code
// already there is simply not bound to anything yet.
func OpenTig(ctx context.Context, p Project, actor string) error {
	if p.Root == "" {
		return nil
	}
	if tig.Open(p.Root).Exists() {
		return keepOutside(p)
	}
	_, err := JoinTig(ctx, p, false, actor)
	return err
}

// Relations reads the project's relations. Without a main document there are
// none yet, which is not an error.
func Relations(ctx context.Context, p Project) *tig.Relations {
	a, err := p.Tig().Analyze(ctx, "")
	if err != nil {
		return nil
	}
	return a.Relations(ctx)
}

type pictureEntry struct {
	key string
	at  time.Time
	pic blocks.Picture
	rel *tig.Relations
}

var pictures sync.Map // project root → pictureEntry

// How long a picture stands without looking again: its key notices commits and
// the main document, not a detail document or a file removed by hand.
const pictureFor = 15 * time.Second

func pictureKey(p Project) string {
	var b strings.Builder
	if head, err := os.ReadFile(filepath.Join(p.Root, ".tig", "WORKS")); err == nil {
		b.Write(head)
	}
	if fi, err := os.Stat(filepath.Join(p.Root, filepath.FromSlash(docs.MainDoc(p.Root)))); err == nil {
		b.WriteString(strconv.FormatInt(fi.ModTime().UnixNano(), 10))
		b.WriteString(strconv.FormatInt(fi.Size(), 10))
	}
	return b.String()
}

// PictureOf works the block picture out, with the relations it came from.
func PictureOf(ctx context.Context, p Project) (blocks.Picture, *tig.Relations) {
	key := pictureKey(p)
	if v, ok := pictures.Load(p.Root); ok {
		if e := v.(pictureEntry); e.key == key && time.Since(e.at) < pictureFor {
			return e.pic, e.rel
		}
	}
	rel := Relations(ctx, p)
	files, err := ProjectFiles(ctx, p.Root, p.Skip)
	if err != nil {
		files = nil
	}
	pic := blocks.Derive(rel, files)
	pictures.Store(p.Root, pictureEntry{key: key, at: time.Now(), pic: pic, rel: rel})
	return pic, rel
}

// ForgetPicture makes the next look work it out again.
func ForgetPicture(p Project) { pictures.Delete(p.Root) }

// Node types of the old block graph: kept in the event log, no longer read.
func oldBlockNode(typ string) bool {
	return typ == "Block" || typ == "Artifact" || typ == "Contract"
}

const (
	// EdgeSharesFiles links blocks that change the same files.
	EdgeSharesFiles = "shares_files"
	edgeContains    = "contains"
	// Origins of what is inside a block.
	OriginCommit = "commit"
	OriginFolder = "folder"
)

func commitNode(short string) string { return "c-" + short }

func folderNode(block, path string) string {
	return "f-" + tig.HashOf([]byte(block + "\x00" + path))[:10]
}

func statusOf(b blocks.Block) string {
	if b.Dashed() {
		return graph.StatusPlanned
	}
	return graph.StatusConstructed
}

// SkeletonOf is the graph the screens draw: the project's requests, memory and
// the rest as they are, the blocks worked out from tig.
func SkeletonOf(ctx context.Context, p Project, base projection.Skeleton) projection.Skeleton {
	pic, rel := PictureOf(ctx, p)
	out := projection.Skeleton{Seq: base.Seq, Nodes: []projection.SkeletonNode{}, Edges: []projection.SkeletonEdge{}}
	kept := map[string]bool{}
	for _, n := range base.Nodes {
		if !oldBlockNode(n.Type) {
			out.Nodes = append(out.Nodes, n)
			kept[n.ID] = true
		}
	}
	for _, e := range base.Edges {
		if kept[e.From] && kept[e.To] {
			out.Edges = append(out.Edges, e)
		}
	}
	add := func(n projection.SkeletonNode) {
		n.Type = "Block"
		out.Nodes = append(out.Nodes, n)
		if n.Parent != "" {
			out.Edges = append(out.Edges, projection.SkeletonEdge{ID: n.Parent + ">" + n.ID, Type: edgeContains, From: n.Parent, To: n.ID})
		}
	}
	intents := map[string]string{}
	if rel != nil {
		for _, c := range rel.Commits {
			intents[c.Short] = c.Intent
		}
	}
	for _, b := range pic.Blocks {
		add(projection.SkeletonNode{ID: b.ID, Name: b.Name, Status: statusOf(b), Origin: b.Kind, Layer: layerOf(b)})
		for _, c := range b.Commits {
			add(projection.SkeletonNode{ID: commitNode(c), Name: c + " " + oneLineOf(intents[c]), Status: graph.StatusConstructed, Parent: b.ID, Origin: OriginCommit})
		}
		if len(b.Commits) == 0 {
			for _, f := range blocks.Folders(b.Files) {
				add(projection.SkeletonNode{ID: folderNode(b.ID, f.Path), Name: f.Path, Status: graph.StatusConstructed, Parent: b.ID, Origin: OriginFolder})
			}
		}
	}
	for _, e := range pic.Edges {
		out.Edges = append(out.Edges, projection.SkeletonEdge{ID: e.From + "~" + e.To, Type: EdgeSharesFiles, From: e.From, To: e.To})
	}
	return out
}

// layerOf is where a block stands in the picture: the code no sentence reaches
// at the bottom, then the code as it came, what was built, and on top the design
// with no code yet.
func layerOf(b blocks.Block) int {
	switch b.Kind {
	case blocks.KindRest:
		return 0
	case blocks.KindBaseline:
		return 1
	case blocks.KindOpen:
		return 3
	}
	return 2
}

func oneLineOf(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 24 {
		return string(r[:24]) + "…"
	}
	return s
}

// NodeOf is one block of the picture, or something inside one, as the screens
// read it; ok is false when the id is none of those.
func NodeOf(ctx context.Context, p Project, id string) (projection.NodeDetail, bool) {
	pic, _ := PictureOf(ctx, p)
	detail := func(attrs map[string]any, kids []string) projection.NodeDetail {
		d := projection.NodeDetail{Seq: p.Engine.Projection().Seq(), Node: graph.Node{ID: id, Type: "Block", Attrs: attrs}, Outgoing: []graph.Edge{}, Incoming: []graph.Edge{}}
		for _, k := range kids {
			d.Outgoing = append(d.Outgoing, graph.Edge{ID: id + ">" + k, Type: edgeContains, From: id, To: k})
		}
		return d
	}
	for _, b := range pic.Blocks {
		if b.ID == id {
			var kids []string
			for _, c := range b.Commits {
				kids = append(kids, commitNode(c))
			}
			if len(b.Commits) == 0 {
				for _, f := range blocks.Folders(b.Files) {
					kids = append(kids, folderNode(b.ID, f.Path))
				}
			}
			var shared []map[string]any
			for _, e := range pic.Edges {
				switch id {
				case e.From:
					shared = append(shared, map[string]any{"block": e.To, "files": e.Files})
				case e.To:
					shared = append(shared, map[string]any{"block": e.From, "files": e.Files})
				}
			}
			return detail(map[string]any{"name": b.Name, "kind": b.Kind, "sentences": b.Sentences, "commits": b.Commits, "files": b.Files, "shared": shared}, kids), true
		}
		for _, c := range b.Commits {
			if commitNode(c) == id {
				return detail(map[string]any{"name": c, "kind": OriginCommit, "commit": c, "block": b.ID}, nil), true
			}
		}
		if len(b.Commits) == 0 {
			for _, f := range blocks.Folders(b.Files) {
				if folderNode(b.ID, f.Path) == id {
					return detail(map[string]any{"name": f.Path, "kind": OriginFolder, "files": f.Files, "block": b.ID}, nil), true
				}
			}
		}
	}
	return projection.NodeDetail{}, false
}

// BlockSet is what working on a block needs: its sentences, commits and files.
func BlockSet(ctx context.Context, p Project, id string) (tig.Set, error) {
	pic, rel := PictureOf(ctx, p)
	b, ok := pic.Block(id)
	if !ok {
		return tig.Set{}, fmt.Errorf("%w：沒有積木 %s", ErrState, id)
	}
	set := tig.Set{Sentences: b.Sentences, Files: b.Files}
	if rel != nil {
		for _, c := range rel.Commits {
			for _, short := range b.Commits {
				if c.Short == short {
					set.Commits = append(set.Commits, tig.SetCommit{Short: c.Short, Intent: c.Intent, Files: c.Files})
				}
			}
		}
	}
	return set, nil
}

// SeedsOf adds what blocks hold to where a set starts from.
func SeedsOf(ctx context.Context, p Project, scope []string, seeds tig.SetInput) tig.SetInput {
	for _, id := range scope {
		set, err := BlockSet(ctx, p, id)
		if err != nil {
			continue
		}
		for _, s := range set.Sentences {
			seeds.Sentences = append(seeds.Sentences, s.Text)
		}
		for _, c := range set.Commits {
			seeds.Commits = append(seeds.Commits, c.Short)
		}
		seeds.Files = append(seeds.Files, set.Files...)
	}
	return seeds
}

// AboutBlock is what a conversation about a block starts from: its set.
func AboutBlock(ctx context.Context, p Project, id string) string {
	pic, _ := PictureOf(ctx, p)
	b, ok := pic.Block(id)
	if !ok {
		return ""
	}
	set, _ := BlockSet(ctx, p, id)
	var out strings.Builder
	fmt.Fprintf(&out, "\n\n## 這個對話的對象：積木「%s」\n", b.Name)
	if b.Dashed() {
		out.WriteString("還沒有施工（虛線）：這些文句還沒有 hashid。\n")
	}
	if len(set.Sentences) > 0 {
		out.WriteString("\n### 文句\n")
		for _, s := range set.Sentences {
			fmt.Fprintf(&out, "- %s", s.Text)
			if len(s.IDs) > 0 {
				fmt.Fprintf(&out, "（%s）", strings.Join(s.IDs, " "))
			}
			out.WriteString("\n")
		}
	}
	if len(set.Commits) > 0 {
		out.WriteString("\n### hashid\n")
		for _, c := range set.Commits {
			fmt.Fprintf(&out, "- %s：%s\n", c.Short, c.Intent)
		}
	}
	if len(set.Files) > 0 {
		out.WriteString("\n### 檔案\n")
		for _, f := range set.Files {
			fmt.Fprintf(&out, "- %s\n", f)
		}
	}
	return out.String()
}

// OwnersOf says which block each file is in (the first, when it is in several).
func OwnersOf(ctx context.Context, p Project, files []string) map[string]string {
	pic, _ := PictureOf(ctx, p)
	out := map[string]string{}
	for _, f := range files {
		if bs := pic.Of("", f); len(bs) > 0 {
			out[f] = bs[0].ID
		}
	}
	return out
}

// BlocksOfFile is every block a file is in: a file can be in several.
func BlocksOfFile(ctx context.Context, p Project, file string) []string {
	pic, _ := PictureOf(ctx, p)
	out := []string{}
	for _, b := range pic.Of("", file) {
		out = append(out, b.ID)
	}
	return out
}

// DocumentsOf is the documents the relations read, the guesses left out: those
// are a document of their own, with its own place.
func DocumentsOf(ctx context.Context, p Project) []string {
	_, rel := PictureOf(ctx, p)
	if rel == nil {
		return nil
	}
	var out []string
	for _, s := range rel.Sentences {
		if !s.Inferred && !slices.Contains(out, s.Path) {
			out = append(out, s.Path)
		}
	}
	return out
}

// HasBlock says whether the picture has this block now.
func HasBlock(ctx context.Context, p Project, id string) bool {
	pic, _ := PictureOf(ctx, p)
	_, ok := pic.Block(id)
	return ok
}

// BlockName is a block's name ("" when there is no such block).
func BlockName(ctx context.Context, p Project, id string) string {
	pic, _ := PictureOf(ctx, p)
	b, _ := pic.Block(id)
	return b.Name
}
