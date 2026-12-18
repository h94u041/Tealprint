// Package projectapi is the API for setting up and managing one project
// (spec 3.5): what TealPrint found in its folder, making it ready for
// construction, and the project's own settings. Only the user may call it.
package projectapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/hands"
	"tealprint/internal/mcpsrc"
	"tealprint/internal/project"
)

// Deps are what the routes need from the core.
type Deps struct {
	Registry *project.Registry
	// Active reports whether a construction is running in the project.
	Active func(projectID string) bool
}

// View is a project's settings and what TealPrint found in its folder.
type View struct {
	Project   project.Info    `json:"project"`
	Readiness build.Readiness `json:"readiness"`
	// Tests is the test command construction will run (empty: none).
	Tests []string `json:"tests"`
}

// Mount registers the routes.
func Mount(s *api.Server, d Deps) {
	h := handlers{d}
	s.Handle("GET /v1/projects/{pid}/setup", api.ProjectUserOnly, h.setup)
	s.Handle("PATCH /v1/projects/{pid}", api.ProjectUserOnly, h.update)
	s.Handle("DELETE /v1/projects/{pid}", api.ProjectUserOnly, h.remove)
	s.Handle("POST /v1/projects/{pid}/git", api.ProjectUserOnly, h.git)
}

type handlers struct{ d Deps }

func (h handlers) view(r *http.Request, p project.Info, readiness *build.Readiness) View {
	v := View{Project: p, Tests: p.Tests(build.DefaultTestCommand)}
	if readiness != nil {
		v.Readiness = *readiness
	} else {
		v.Readiness = build.Inspect(r.Context(), p.Root)
	}
	if v.Tests == nil {
		v.Tests = []string{}
	}
	return v
}

func (h handlers) info(w http.ResponseWriter, r *http.Request) (project.Info, bool) {
	p, ok := h.d.Registry.Get(r.PathValue("pid"))
	if !ok {
		api.WriteError(w, http.StatusNotFound, errors.New("unknown project"))
	}
	return p, ok
}

func (h handlers) setup(w http.ResponseWriter, r *http.Request) {
	if p, ok := h.info(w, r); ok {
		api.WriteJSON(w, http.StatusOK, h.view(r, p, nil))
	}
}

// update changes only the fields present in the body.
func (h handlers) update(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name           *string   `json:"name"`
		Root           *string   `json:"root"`
		TestCommand    *string   `json:"testCommand"`
		NoTests        *bool     `json:"noTests"`
		Ignore         *[]string `json:"ignore"`
		HandLevel      *string   `json:"handLevel"`
		PermissionMode *string   `json:"permissionMode"`
		AutoPort       *bool     `json:"autoPort"`
		Parallel       *int      `json:"parallel"`
		Builder        *string   `json:"builder"`
		// AllowedCommands replaces the list (to take commands back).
		AllowedCommands *[]string `json:"allowedCommands"`
		// MCPSources replaces the plugged-in MCP servers (U8).
		MCPSources *[]mcpsrc.Source `json:"mcpSources"`
		// Smooth turns 暢通 on or off (W1).
		Smooth *bool `json:"smooth"`
		// DirectAgentCommands replaces the agent commands run without asking (R4).
		DirectAgentCommands *[]string `json:"directAgentCommands"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	pid := r.PathValue("pid")
	if req.Root != nil && h.d.Active != nil && h.d.Active(pid) {
		api.WriteError(w, http.StatusConflict, errors.New("施工進行中，不能更換資料夾"))
		return
	}
	p, err := h.d.Registry.Update(pid, func(p *project.Info) error {
		if req.Name != nil {
			p.Name = *req.Name
		}
		if req.Root != nil {
			p.Root = *req.Root
		}
		if req.TestCommand != nil {
			p.TestCommand = strings.TrimSpace(*req.TestCommand)
		}
		if req.NoTests != nil {
			p.NoTests = *req.NoTests
		}
		if req.HandLevel != nil {
			ok := false
			for _, l := range hands.Levels {
				ok = ok || l == *req.HandLevel
			}
			if !ok {
				return errors.New("施工者權限只能是 strict、standard 或 trusted")
			}
			p.HandLevel = *req.HandLevel
		}
		if req.AutoPort != nil {
			p.AutoPort = *req.AutoPort
		}
		if req.PermissionMode != nil {
			if !slices.Contains(hands.Modes, *req.PermissionMode) {
				return errors.New("權限模式只能是預設（空白）、acceptEdits、plan 或 bypass")
			}
			p.PermissionMode = *req.PermissionMode
		}
		if req.Parallel != nil {
			if *req.Parallel < 1 || *req.Parallel > build.MaxParallel {
				return fmt.Errorf("同時施工的數量只能是 1 到 %d", build.MaxParallel)
			}
			p.Parallel = *req.Parallel
		}
		if req.AllowedCommands != nil {
			p.AllowedCommands = *req.AllowedCommands
		}
		if req.MCPSources != nil {
			list := *req.MCPSources
			for i := range list {
				list[i].Name = strings.TrimSpace(list[i].Name)
				list[i].URL = strings.TrimSpace(list[i].URL)
				list[i].Command = strings.TrimSpace(list[i].Command)
			}
			if err := mcpsrc.Check(list); err != nil {
				return err
			}
			p.MCPSources = list
		}
		if req.Smooth != nil {
			p.Smooth = *req.Smooth
		}
		if req.DirectAgentCommands != nil {
			p.DirectAgentCommands = *req.DirectAgentCommands
		}
		if req.Builder != nil {
			if *req.Builder != "" && *req.Builder != project.BuilderClaudeCode {
				return errors.New("施工者只能是內建施工者（空白）或 claude-code")
			}
			p.Builder = *req.Builder
		}
		if req.Ignore != nil {
			p.Ignore = nil
			for _, name := range *req.Ignore {
				name = strings.Trim(strings.TrimSpace(name), `/\`)
				if name == "" {
					continue
				}
				if strings.ContainsAny(name, `/\`) {
					return errors.New("忽略的資料夾請填名稱（例如 node_modules），不要填路徑")
				}
				p.Ignore = append(p.Ignore, name)
			}
		}
		return nil
	})
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, h.view(r, p, nil))
}

// remove takes the project off the list; its data stays and comes back when
// the same folder is added again.
func (h handlers) remove(w http.ResponseWriter, r *http.Request) {
	pid := r.PathValue("pid")
	if h.d.Active != nil && h.d.Active(pid) {
		api.WriteError(w, http.StatusConflict, errors.New("施工進行中，不能移除專案"))
		return
	}
	if err := h.d.Registry.Remove(pid); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// git makes the folder a Git repo with a first commit; history is never rewritten.
func (h handlers) git(w http.ResponseWriter, r *http.Request) {
	p, ok := h.info(w, r)
	if !ok {
		return
	}
	readiness, err := build.GitInit(r.Context(), p.Root)
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, h.view(r, p, &readiness))
}
