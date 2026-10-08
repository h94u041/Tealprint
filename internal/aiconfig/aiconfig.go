// Package aiconfig exposes the LLM Gateway settings over the API (spec 11).
// Only the user can read or change them, and keys are write-only.
package aiconfig

import (
	"encoding/json"
	"net/http"

	"tealprint/internal/api"
	"tealprint/internal/llm"
)

// Mount registers the settings routes.
func Mount(s *api.Server, g *llm.Gateway) {
	s.Handle("GET /v1/settings/llm", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		api.WriteJSON(w, http.StatusOK, g.View())
	})

	s.Handle("PUT /v1/settings/llm/providers/{name}", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Kind    string  `json:"kind"`
			BaseURL string  `json:"baseURL"`
			Model   string  `json:"model"`
			APIKey  *string `json:"apiKey"` // omitted: keep the stored key; "": remove it
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
		ps := llm.ProviderSettings{Name: r.PathValue("name"), Kind: req.Kind, BaseURL: req.BaseURL, Model: req.Model}
		if err := g.PutProvider(ps, req.APIKey); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
		api.WriteJSON(w, http.StatusOK, g.View())
	})

	s.Handle("DELETE /v1/settings/llm/providers/{name}", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		if err := g.DeleteProvider(r.PathValue("name")); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
		api.WriteJSON(w, http.StatusOK, g.View())
	})

	s.Handle("PUT /v1/settings/llm/default", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Provider string `json:"provider"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
		if err := g.SetDefault(req.Provider); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
		api.WriteJSON(w, http.StatusOK, g.View())
	})

	s.Handle("PUT /v1/settings/llm/routes/{task}", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		var route llm.Route
		if err := json.NewDecoder(r.Body).Decode(&route); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
		if err := g.SetRoute(r.PathValue("task"), route); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
		api.WriteJSON(w, http.StatusOK, g.View())
	})

	// preset picks a ready-made model; the key is needed once per service.
	s.Handle("PUT /v1/settings/llm/preset", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Preset string  `json:"preset"`
			APIKey *string `json:"apiKey"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
		if err := g.UsePreset(req.Preset, req.APIKey); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
		api.WriteJSON(w, http.StatusOK, g.View())
	})

	// test sends a tiny request so the user can check a key. It costs a few tokens.
	s.Handle("POST /v1/settings/llm/providers/{name}/test", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		resp, err := g.CompleteWith(r.Context(), r.PathValue("name"), llm.Request{
			Task:      llm.TaskTest,
			Messages:  []llm.Message{{Role: "user", Text: "請只回覆 OK"}},
			MaxTokens: 2048,
			Effort:    "low",
		})
		if err != nil {
			api.WriteJSON(w, http.StatusOK, map[string]any{"ok": false, "code": llm.Code(err), "error": err.Error()})
			return
		}
		api.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "model": resp.Model, "text": resp.Text, "usage": resp.Usage})
	})
}
