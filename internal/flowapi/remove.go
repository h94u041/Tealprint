package flowapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/policy"
)

// Removing a construction (W3): one that changed nothing goes from the list
// at once; one that changed files is asked first, and then a request takes
// its changes out — the agent plans and builds it with the construction as
// its reference. The construction itself stays in the record, hidden.

func (h handlers) mountRemove(s *api.Server) {
	s.Handle("POST /v1/projects/{pid}/changesets/{id}/remove", api.ProjectUserOnly, h.removeChangeSet)
}

// built are the files a construction changed and did not take back.
func built(ctx context.Context, p build.Project, csID string) []string {
	marks, err := build.ReadMarks(ctx, p.Engine.Log())
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range marks {
		if m.ChangeSet != csID || m.Reverted() {
			continue
		}
		what := m.Path()
		if what == "" {
			what = m.Command()
		}
		if what != "" && !seen[what] {
			seen[what] = true
			out = append(out, what)
		}
	}
	sort.Strings(out)
	return out
}

func (h handlers) removeChangeSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		// Confirm: the user saw that the construction changed files and goes on.
		Confirm bool `json:"confirm"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	csID := r.PathValue("id")
	d, found := p.Engine.Projection().Detail(csID)
	if !found || d.Node.Type != "ChangeSet" {
		api.WriteError(w, http.StatusNotFound, errors.New("找不到這個施工"))
		return
	}
	st, _ := d.Node.Attrs["status"].(string)
	if st == policy.StatusApproved || st == policy.StatusBuilding {
		api.WriteError(w, http.StatusConflict, errors.New("施工進行中：先停止，再移除"))
		return
	}
	files := built(r.Context(), p, csID)
	if len(files) > 0 && !req.Confirm {
		api.WriteJSON(w, http.StatusOK, map[string]any{"needsConfirm": true, "files": files})
		return
	}
	if st == policy.StatusProposed || st == policy.StatusWaiting {
		if err := build.Reject(r.Context(), p.Engine, csID); err != nil {
			api.WriteError(w, status(err), err)
			return
		}
	}
	out := map[string]any{"removed": true}
	if len(files) > 0 {
		id, err := h.request(r.Context(), r.PathValue("pid"), p, removalText(d.Node.Attrs, csID, files))
		if err != nil {
			api.WriteError(w, status(err), err)
			return
		}
		out["request"] = id
		if rq, ok := p.Engine.Projection().Detail(id); ok {
			p.Engine.Execute(r.Context(), events.ActorUser, []engine.Command{command(engine.UpdateNode, rq.Node.Revision, map[string]any{"id": id, "attrs": map[string]any{"removes": csID}})})
		}
	}
	if err := hide(r.Context(), p, csID); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	if rq, _ := d.Node.Attrs["request"].(string); rq != "" {
		hide(r.Context(), p, rq)
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// hide takes a Request or ChangeSet off the list; the record keeps it.
func hide(ctx context.Context, p build.Project, id string) error {
	d, ok := p.Engine.Projection().Detail(id)
	if !ok {
		return nil
	}
	_, err := p.Engine.Execute(ctx, events.ActorUser, []engine.Command{command(engine.UpdateNode, d.Node.Revision, map[string]any{"id": id, "attrs": map[string]any{"removed": true}})})
	return err
}

// removalText is the request that takes a construction's changes out, with
// the construction as the agent's reference.
func removalText(cs map[string]any, csID string, files []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "移除「%s」這次施工做的改動。\n\n參考那次施工（%s）：\n", str(cs["goal"]), csID)
	for _, s := range listOf(cs["newSentences"]) {
		fmt.Fprintf(&b, "- %s\n", str(s["text"]))
	}
	fmt.Fprintf(&b, "改到的檔案與指令：%s\n\n", strings.Join(files, "、"))
	b.WriteString("請把這些改動拿掉，讓專案回到沒有這個功能的樣子。之後的施工也用到的部分要保留，並說明保留了什麼；因此不再需要的積木一併提出。")
	return b.String()
}
