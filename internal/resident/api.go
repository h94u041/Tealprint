package resident

import (
	"encoding/json"
	"errors"
	"net/http"

	"tealprint/internal/api"
)

// Mount registers the routes: opening a desktop app window (for a desktop
// app started while the core runs) and the core's settings.
func Mount(s *api.Server, k *Keeper) {
	s.Handle("POST /v1/desktop/open", api.Public, func(w http.ResponseWriter, r *http.Request) {
		opened, err := k.OpenDesktop()
		if err != nil {
			api.WriteError(w, http.StatusServiceUnavailable, err)
			return
		}
		api.WriteJSON(w, http.StatusOK, map[string]bool{"opened": opened})
	})
	// A desktop app that connected to a running core: the core stays while
	// it is open.
	s.Handle("POST /v1/desktop/attach", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			PID int `json:"pid"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PID <= 0 {
			api.WriteError(w, http.StatusBadRequest, errors.New("pid 不正確"))
			return
		}
		k.Attach(req.PID)
		api.WriteJSON(w, http.StatusOK, map[string]bool{"attached": true})
	})
	s.Handle("GET /v1/core/settings", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		api.WriteJSON(w, http.StatusOK, LoadSettings(k.Home))
	})
	s.Handle("PUT /v1/core/settings", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		var req Settings
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			api.WriteError(w, http.StatusBadRequest, errors.New("設定格式不正確"))
			return
		}
		if err := SaveSettings(k.Home, req); err != nil {
			api.WriteError(w, http.StatusInternalServerError, err)
			return
		}
		api.WriteJSON(w, http.StatusOK, req)
	})
}
