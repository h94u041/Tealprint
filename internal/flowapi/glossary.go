package flowapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"tealprint/internal/api"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
)

// The glossary (spec 4): terms with their meaning and aliases. Searching or
// asking by an alias finds the term (retrieval), and term drift knows them.

type term struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Meaning     string   `json:"meaning"`
	Aliases     []string `json:"aliases"`
	Provisional bool     `json:"provisional"`
	Revision    int      `json:"revision"`
}

func (h handlers) mountGlossary(s *api.Server) {
	s.Handle("GET /v1/projects/{pid}/glossary", api.ProjectScoped, h.glossary)
	s.Handle("POST /v1/projects/{pid}/glossary", api.ProjectUserOnly, h.putTerm)
	s.Handle("PUT /v1/projects/{pid}/glossary/{id}", api.ProjectUserOnly, h.putTerm)
}

func terms(g *graph.Graph) []term {
	out := []term{}
	for _, n := range g.Nodes() {
		if n.Type != "Definition" {
			continue
		}
		t := term{ID: n.ID, Name: str(n.Attrs["name"]), Meaning: str(n.Attrs["meaning"]), Aliases: []string{}, Provisional: n.Provisional, Revision: n.Revision}
		if as, ok := n.Attrs["aliases"].([]any); ok {
			for _, a := range as {
				if s, ok := a.(string); ok && s != "" {
					t.Aliases = append(t.Aliases, s)
				}
			}
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (h handlers) glossary(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	var out []term
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) { out = terms(g) })
	api.WriteJSON(w, http.StatusOK, out)
}

// putTerm adds a term (POST) or changes one (PUT): yours, so definite.
func (h handlers) putTerm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string   `json:"name"`
		Meaning  string   `json:"meaning"`
		Aliases  []string `json:"aliases"`
		Revision int      `json:"revision"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	req.Name = strings.TrimSpace(req.Name)
	req.Meaning = strings.TrimSpace(req.Meaning)
	if req.Name == "" || req.Meaning == "" {
		api.WriteError(w, http.StatusBadRequest, errors.New("名詞和意思都要填"))
		return
	}
	// Aliases: trimmed, once, never the name itself.
	aliases := []string{}
	seen := map[string]bool{strings.ToLower(req.Name): true}
	for _, a := range req.Aliases {
		a = strings.TrimSpace(a)
		if a != "" && !seen[strings.ToLower(a)] {
			seen[strings.ToLower(a)] = true
			aliases = append(aliases, a)
		}
	}
	// One name means one thing: no name or alias may belong to another term.
	var conflict error
	exists := id == ""
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, t := range terms(g) {
			if t.ID == id {
				exists = true
				continue
			}
			for _, n := range append([]string{t.Name}, t.Aliases...) {
				if seen[strings.ToLower(n)] {
					conflict = fmt.Errorf("「%s」已經是名詞「%s」的名稱或別名", n, t.Name)
				}
			}
		}
	})
	if !exists {
		api.WriteError(w, http.StatusNotFound, errors.New("找不到這個名詞"))
		return
	}
	if conflict != nil {
		api.WriteError(w, http.StatusConflict, conflict)
		return
	}
	attrs := map[string]any{"name": req.Name, "meaning": req.Meaning, "aliases": aliases}
	var cmd engine.Command
	if id == "" {
		id = ids.New()
		cmd = command(engine.CreateNode, 0, map[string]any{"id": id, "type": "Definition", "attrs": attrs})
	} else {
		cmd = command(engine.UpdateNode, req.Revision, map[string]any{"id": id, "attrs": attrs})
	}
	if _, err := p.Engine.Execute(r.Context(), events.ActorUser, []engine.Command{cmd}); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	var out []term
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) { out = terms(g) })
	api.WriteJSON(w, http.StatusOK, out)
}
