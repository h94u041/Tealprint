package flowapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"tealprint/internal/api"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/memory"
	"tealprint/internal/policy"
)

// Reminders of future directions (spec 6): when a block is opened, a
// request is sent for it, or a proposal reaches it.
func (h handlers) mountReminders(s *api.Server) {
	s.Handle("GET /v1/projects/{pid}/reminders", api.ProjectScoped, h.reminders)
	s.Handle("POST /v1/projects/{pid}/reminders/ignore", api.ProjectUserOnly, h.ignoreReminder)
	s.Handle("POST /v1/projects/{pid}/memory/{id}/accept", api.ProjectUserOnly, h.acceptMemory)
}

func (h handlers) reminders(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	var blocks []string
	for _, b := range strings.Split(r.URL.Query().Get("blocks"), ",") {
		if b = strings.TrimSpace(b); b != "" {
			blocks = append(blocks, b)
		}
	}
	ignored, err := memory.Ignored(r.Context(), p.Engine.Log())
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	var out []memory.Reminder
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) { out = memory.Reminders(g, blocks, ignored) })
	if out == nil {
		out = []memory.Reminder{}
	}
	api.WriteJSON(w, http.StatusOK, out)
}

func (h handlers) ignoreReminder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Memory string `json:"memory"`
		Block  string `json:"block"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Memory == "" || req.Block == "" {
		api.WriteError(w, http.StatusBadRequest, errors.New("memory and block are required"))
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if err := memory.Ignore(r.Context(), p.Engine, req.Memory, req.Block); err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// acceptMemory is the user making a pending memory long-term memory.
func (h handlers) acceptMemory(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	d, found := p.Engine.Projection().Detail(r.PathValue("id"))
	if !found || !policy.MemoryTypes[d.Node.Type] {
		api.WriteError(w, http.StatusNotFound, errors.New("找不到這個記憶"))
		return
	}
	if d.Node.Provisional {
		if _, err := p.Engine.Execute(r.Context(), events.ActorUser, []engine.Command{command(engine.ConfirmNode, d.Node.Revision, map[string]any{"id": d.Node.ID})}); err != nil {
			api.WriteError(w, status(err), err)
			return
		}
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
