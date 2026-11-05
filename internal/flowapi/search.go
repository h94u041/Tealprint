package flowapi

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"strings"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/docs"
	"tealprint/internal/graph"
	"tealprint/internal/search"
)

// source is a project as the retrieval sees it.
func source(p build.Project) search.Source {
	return search.Source{
		Key: p.ID, Dir: p.Cache, Root: p.Root,
		Graph:   func(fn func(g *graph.Graph)) { p.Engine.Projection().Read(func(g *graph.Graph, _ int64) { fn(g) }) },
		Content: func(n *graph.Node) string { return docs.Content(context.Background(), p.Objects, n) },
		Marks: func(ctx context.Context) ([]search.Mark, error) {
			marks, err := build.ReadMarks(ctx, p.Engine.Log())
			if err != nil {
				return nil, err
			}
			out := make([]search.Mark, 0, len(marks))
			for _, m := range marks {
				label := m.Label()
				if m.Reverted() {
					label += "（已撤回）"
				}
				note, _ := m.Fields["note"].(string)
				preview, _ := m.Fields["preview"].(string)
				out = append(out, search.Mark{Seq: m.Seq, Label: label, Text: m.Path() + m.Command() + "\n" + note + "\n" + preview})
			}
			return out, nil
		},
		Blocks: func(ctx context.Context) []search.Block {
			pic, rel := build.PictureOf(ctx, p)
			intents := map[string]string{}
			if rel != nil {
				for _, c := range rel.Commits {
					intents[c.Short] = c.Intent
				}
			}
			out := make([]search.Block, 0, len(pic.Blocks))
			for _, b := range pic.Blocks {
				var body strings.Builder
				for _, s := range b.Sentences {
					body.WriteString(s.Text + "\n")
				}
				for _, c := range b.Commits {
					body.WriteString(intents[c] + "\n")
				}
				body.WriteString(strings.Join(b.Files, "\n"))
				out = append(out, search.Block{ID: b.ID, Name: b.Name, Body: body.String()})
			}
			return out
		},
		Files: func(ctx context.Context) ([]string, error) { return build.ProjectFiles(ctx, p.Root, p.Skip) },
	}
}

// maxRelated is how much retrieved context a prompt carries.
const maxRelated = 20

// related is what the retrieval finds related to text, written for a prompt.
func (h handlers) related(ctx context.Context, p build.Project, text string, kinds ...string) string {
	if h.d.Search == nil {
		return ""
	}
	hits, err := h.d.Search.Search(ctx, source(p), text, kinds, maxRelated)
	if err != nil {
		log.Printf("search: %v", err)
		return ""
	}
	names := map[string]string{}
	pic, _ := build.PictureOf(ctx, p)
	for _, b := range pic.Blocks {
		names[b.ID] = b.Name
	}
	return search.Section(hits, names)
}

// search finds blocks, terms, memory, marks, documents and code.
func (h handlers) search(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	hits, err := h.d.Search.Search(r.Context(), source(p), r.URL.Query().Get("q"), search.Kinds(r.URL.Query().Get("kinds")), limit)
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	if hits == nil {
		hits = []search.Hit{}
	}
	api.WriteJSON(w, http.StatusOK, hits)
}
