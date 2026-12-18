package flowapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/graph"
	"tealprint/internal/policy"
	"tealprint/internal/verify"
)

// Everything that can be looked at, whoever offered it, is listed the same way: a
// construction's verifications, what the planner answered when you asked to see
// something, the buttons you kept, and whatever else is running. The page only knows
// what a result looks like, not what the project makes or who offered it.

const maxResultFile = 64 << 20 // a file a result shows

// changeSetBlocks are the blocks a construction is about.
func changeSetBlocks(cs *graph.Node) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(id string) {
		if id != "" && !strings.HasPrefix(id, "new:") && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if items, ok := cs.Attrs["items"].([]any); ok {
		for _, it := range items {
			if m, ok := it.(map[string]any); ok {
				block, _ := m["block"].(string)
				add(block)
			}
		}
	}
	for _, id := range strsOf(cs.Attrs["scope"]) {
		add(id)
	}
	return out
}

// answeredActions are the buttons a request came back with. They were written by a
// model, so what is not a button is left out here as well.
func answeredActions(n graph.Node) []verify.Spec {
	raw, err := json.Marshal(n.Attrs["actions"])
	if err != nil {
		return nil
	}
	var specs []verify.Spec
	if json.Unmarshal(raw, &specs) != nil {
		return nil
	}
	out := make([]verify.Spec, 0, len(specs))
	for _, s := range specs {
		s = verify.Button(s)
		if verify.CheckButton(s) == nil {
			out = append(out, s)
		}
	}
	return out
}

// buttonItem is a button as something to look at.
func (h handlers) buttonItem(p build.Project, s verify.Spec, kept bool) verificationOut {
	id := verify.ButtonID(p.ID, s)
	out := verificationOut{ID: id, Source: "button", Kept: kept, Spec: s}
	if st, ran := h.d.Verify.Status(id); ran {
		out.Run = runOf(st)
	}
	return out
}

// askedHere says what became of something you asked to see on the page while it has
// nothing to press, so that asking never ends in silence. False: there is nothing to say
// about it on this page: it was not asked here, it was taken back, or it became a
// construction, which has a stage of its own.
func askedHere(n graph.Node, proposals map[string]graph.Node, s *stageOut) bool {
	if n.Attrs["verify"] != true {
		return false
	}
	status, _ := n.Attrs["status"].(string)
	switch status {
	case policy.StatusPlanning:
		s.Status = status
		return true
	case policy.StatusFailed:
		s.Status = status
		s.Reply, _ = n.Attrs["error"].(string)
		return true
	case statusAnswered:
		return s.Reply != ""
	case requestCanceled, requestDropped:
		return false
	}
	proposal, ok := proposals[n.ID]
	if !ok {
		return false
	}
	switch st, _ := proposal.Attrs["status"].(string); st {
	case "waiting_answers", "proposed", "approved", "building":
		s.Status, s.ChangeSet = st, proposal.ID
		s.Reply, _ = proposal.Attrs["goal"].(string)
		return true
	}
	return false
}

// withoutConstruction is what is listed beside the constructions' stages: what you
// asked to see, newest first, then what you kept and what else runs, each only once.
func (h handlers) withoutConstruction(p build.Project, requests []graph.Node, proposals map[string]graph.Node, stages []*stageOut) (asked, rest []*stageOut) {
	keptSpecs := keptButtons(p)
	keptIDs := map[string]bool{}
	for _, s := range keptSpecs {
		keptIDs[verify.ButtonID(p.ID, s)] = true
	}
	listed := map[string]bool{}
	for _, s := range stages {
		for _, item := range s.Items {
			listed[item.ID] = true
		}
	}
	for _, n := range requests {
		text, _ := n.Attrs["text"].(string)
		reply, _ := n.Attrs["reply"].(string)
		scope := strsOf(n.Attrs["scope"])
		stage := &stageOut{ID: n.ID, Source: stageRequest, Blocks: scope, Reply: reply, Goal: text, Status: statusAnswered, VerifyHow: []string{}, Items: []verificationOut{}}
		replaced := strsOf(n.Attrs["replaced"]) // fixed by 排錯: the new one is kept
		for _, s := range answeredActions(n) {
			if slices.Contains(replaced, verify.ButtonID(p.ID, s)) {
				continue
			}
			s.Blocks = scope
			item := h.buttonItem(p, s, keptIDs[verify.ButtonID(p.ID, s)])
			listed[item.ID] = true
			stage.Items = append(stage.Items, item)
		}
		if len(stage.Items) > 0 || askedHere(n, proposals, stage) {
			asked = append(asked, stage)
		}
	}
	sort.Slice(asked, func(i, j int) bool { return asked[i].ID > asked[j].ID })

	kept := &stageOut{ID: stageKept, Source: stageKept, Goal: "留下的按鍵", VerifyHow: []string{}, Items: []verificationOut{}}
	for _, s := range keptSpecs {
		item := h.buttonItem(p, s, true)
		if !listed[item.ID] {
			listed[item.ID] = true
			kept.Items = append(kept.Items, item)
		}
	}
	live := &stageOut{ID: stageLive, Source: stageLive, Goal: "其他正在執行的", VerifyHow: []string{}, Items: []verificationOut{}}
	running := h.d.Verify.Running(p.ID)
	sort.Slice(running, func(i, j int) bool { return running[i].ID < running[j].ID })
	for _, l := range running {
		// What a verification needs being installed is shown with that verification.
		if listed[l.ID] || strings.Contains(l.ID, "/requires/") {
			continue
		}
		item := verificationOut{ID: l.ID, Source: stageLive, Spec: verify.Spec{Kind: l.Kind, Title: l.Title, Command: l.Command, Open: l.Open}}
		if st, ran := h.d.Verify.Status(l.ID); ran {
			item.Run = runOf(st)
		}
		live.Items = append(live.Items, item)
	}
	if len(live.Items) > 0 {
		rest = append(rest, live)
	}
	if len(kept.Items) > 0 {
		rest = append(rest, kept)
	}
	return asked, rest
}

// focusRun brings a running program's window forward.
func (h handlers) focusRun(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok || !h.mine(w, r, p) {
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"focused": h.d.Verify.Focus(r.PathValue("id"))})
}

// frame says whether a web address lets itself be shown inside the page.
func (h handlers) frame(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	if !verify.IsURL(req.URL) {
		api.WriteError(w, http.StatusBadRequest, errors.New("要是網址（http://…）"))
		return
	}
	if _, ok := h.project(w, r); !ok {
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]string{"refusal": verify.FrameRefusal(r.Context(), req.URL)})
}

// resultFile is a file of the project as bytes, for the page to draw: it decides
// how, and never as something that runs with TealPrint's rights. A verification of
// a construction not in the project yet looks in that construction's copy.
func (h handlers) resultFile(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	root := p.Root
	if id := r.URL.Query().Get("verification"); id != "" {
		if d, found := p.Engine.Projection().Detail(id); found && d.Node.Type == "Verification" {
			root = h.tryIn(r.Context(), p, d.Node).Root
		}
	}
	full, _, err := projectFile(root, r.URL.Query().Get("path"))
	if err != nil {
		api.WriteError(w, http.StatusNotFound, err)
		return
	}
	f, err := os.Open(full)
	if err != nil {
		api.WriteError(w, http.StatusNotFound, errors.New("找不到這個檔案"))
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		api.WriteError(w, http.StatusNotFound, errors.New("找不到這個檔案"))
		return
	}
	if info.Size() > maxResultFile {
		api.WriteError(w, http.StatusRequestEntityTooLarge, errors.New("這個檔案太大，不能在這裡顯示"))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	io.Copy(w, f)
}
