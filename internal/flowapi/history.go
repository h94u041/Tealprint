package flowapi

import (
	"net/http"
	"strconv"
	"strings"

	"tealprint/internal/api"
	"tealprint/internal/build"
)

// One file's diff in a block's history (build/historyfiles.go): from two tig
// trees, a Git commit, or the steps (marks) that made it.

func (h handlers) mountHistory(s *api.Server) {
	s.Handle("GET /v1/projects/{pid}/history/diff", api.ProjectScoped, h.historyDiff)
}

func (h handlers) historyDiff(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	dq := build.DiffQuery{Path: q.Get("path"), Before: q.Get("before"), After: q.Get("after"), Commit: q.Get("commit")}
	for _, s := range strings.Split(q.Get("marks"), ",") {
		if seq, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			dq.Marks = append(dq.Marks, seq)
		}
	}
	diff, err := build.HistoryDiff(r.Context(), p, dq)
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]string{"diff": diff})
}
