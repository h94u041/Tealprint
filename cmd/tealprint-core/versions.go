package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sync"

	"tealprint/capabilities/store/sqlite"
	"tealprint/internal/api"
	"tealprint/internal/events"
	"tealprint/internal/project"
	"tealprint/internal/projection"
	"tealprint/internal/types"
	"tealprint/internal/versions"
)

// mountVersions serves TealPrint's builds of itself (spec 14): build the next
// version from the self-hosted source, list versions, choose which one runs.
// Switching takes effect when the desktop app restarts.
func mountVersions(s *api.Server, home string, busy func(projectID string) bool, reg *project.Registry) {
	if err := versions.Interrupted(home); err != nil {
		log.Printf("versions: %v", err)
	}
	var building sync.Mutex

	view := func() (any, error) {
		st, err := versions.Load(home)
		if err != nil {
			return nil, err
		}
		if st.Versions == nil {
			st.Versions = []versions.Version{}
		}
		return map[string]any{"running": version, "state": st}, nil
	}
	write := func(w http.ResponseWriter, err error) {
		if err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
		v, err := view()
		if err != nil {
			api.WriteError(w, http.StatusInternalServerError, err)
			return
		}
		api.WriteJSON(w, http.StatusOK, v)
	}

	s.Handle("GET /v1/versions", api.UserOnly, func(w http.ResponseWriter, r *http.Request) { write(w, nil) })

	s.Handle("POST /v1/versions/build", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		var self project.Info
		for _, p := range reg.List() {
			if p.SelfHost {
				self = p
			}
		}
		switch {
		case self.Root == "":
			write(w, errors.New("找不到 TealPrint 自己的原始碼資料夾"))
			return
		case busy(self.ID):
			api.WriteError(w, http.StatusConflict, errors.New("TealPrint 自己正在施工，施工結束後再建置"))
			return
		case !building.TryLock():
			api.WriteError(w, http.StatusConflict, errors.New("已經在建置新版"))
			return
		}
		v, err := versions.Begin(r.Context(), home, self.Root, versions.Exec)
		if err != nil {
			building.Unlock()
			write(w, err)
			return
		}
		go func() {
			defer building.Unlock()
			if _, err := versions.Finish(context.Background(), home, self.Root, v, versions.Steps(home), versions.Exec); err != nil {
				log.Printf("build next version: %v", err)
			}
		}()
		write(w, nil)
	})

	s.Handle("PUT /v1/versions/current", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID string `json:"id"` // "" is the installed app
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
		_, err := versions.Use(home, req.ID)
		write(w, err)
	})
}

// checkProjects opens every project read-only: the event log must verify and
// rebuild with this build's types. A new version runs it before it is offered.
func checkProjects(home string) error {
	reg, err := project.OpenRegistry(home)
	if err != nil {
		return err
	}
	ctx := context.Background()
	for _, p := range reg.List() {
		st, err := sqlite.Open(p.DataDir)
		if err != nil {
			return fmt.Errorf("%s: %w", p.Name, err)
		}
		n, err := events.Verify(ctx, st)
		if err == nil {
			_, err = projection.Rebuild(ctx, types.NewRegistry(), st)
		}
		st.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", p.Name, err)
		}
		fmt.Printf("%s: %d events ok\n", p.Name, n)
	}
	return nil
}
