package flowapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/docs"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/hands"
	"tealprint/internal/ids"
	"tealprint/internal/verify"
)

// Buttons: what an agent offers instead of doing it. An agent writes a button
// into what it says; you press it; TealPrint itself runs it under the hands
// rules and looks after what it started (start, state, output, stop), like a
// supervisor. Every route that does something is the user's alone, so no agent
// can press anything. A button that was pressed stays in the buttons' document,
// to press again.

// statusAnswered is a request that came back as buttons: nothing to build.
const statusAnswered = "answered"

const actionsHead = "# 按鍵\n\n按過的按鍵留在這裡，可以再按。按下去由 TealPrint 程式自己執行與管理，不經過 AI。這份文檔可以直接改。\n"

// actionsMu is for writing the buttons' document, in any project.
var actionsMu sync.Mutex

func (h handlers) mountActions(s *api.Server) {
	s.Handle("GET /v1/projects/{pid}/buttons", api.ProjectScoped, h.actionList)
	s.Handle("POST /v1/projects/{pid}/buttons", api.ProjectUserOnly, h.addAction)
	s.Handle("POST /v1/projects/{pid}/buttons/status", api.ProjectScoped, h.actionStatus)
	s.Handle("POST /v1/projects/{pid}/buttons/run", api.ProjectUserOnly, h.runAction)
	s.Handle("POST /v1/projects/{pid}/buttons/remove", api.ProjectUserOnly, h.removeAction)
	s.Handle("GET /v1/projects/{pid}/buttons/{id}/run", api.ProjectScoped, h.actionRun)
	s.Handle("POST /v1/projects/{pid}/buttons/{id}/stop", api.ProjectUserOnly, h.stopAction)
}

// actionOut is a button and how it is doing.
type actionOut struct {
	ID string `json:"id"`
	verify.Spec
	Run *runOut `json:"run,omitempty"`
	// Kept: it is in the buttons' document. What is not is running anyway: a
	// verification's service, or a button taken out while it ran.
	Kept bool `json:"kept"`
}

func (h handlers) actionOut(p build.Project, s verify.Spec, kept bool) actionOut {
	id := verify.ButtonID(p.ID, s)
	out := actionOut{ID: id, Spec: s, Kept: kept}
	if st, ran := h.d.Verify.Status(id); ran {
		out.Run = runOf(st)
	}
	return out
}

func keptButtons(p build.Project) []verify.Spec {
	data, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(docs.ActionsDoc)))
	if err != nil {
		return nil
	}
	return verify.ParseButtons(string(data))
}

func (h handlers) actionList(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	items := []actionOut{}
	seen := map[string]bool{}
	for _, s := range keptButtons(p) {
		item := h.actionOut(p, s, true)
		if !seen[item.ID] {
			seen[item.ID] = true
			items = append(items, item)
		}
	}
	live := h.d.Verify.Running(p.ID)
	sort.Slice(live, func(i, j int) bool { return live[i].ID < live[j].ID })
	for _, l := range live {
		if seen[l.ID] {
			continue
		}
		item := actionOut{ID: l.ID, Spec: verify.Spec{Kind: l.Kind, Title: l.Title, Command: l.Command, Open: l.Open}}
		if st, ran := h.d.Verify.Status(l.ID); ran {
			item.Run = runOf(st)
		}
		items = append(items, item)
	}
	autoPort := p.AutoPort != nil && p.AutoPort()
	api.WriteJSON(w, http.StatusOK, map[string]any{"items": items, "autoPort": autoPort, "doc": docs.ActionsDoc})
}

// readButton reads a button from a request: exactly what you were shown.
func readButton(w http.ResponseWriter, r *http.Request, into any, spec func() *verify.Spec) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(into); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return false
	}
	s := spec()
	*s = verify.Button(*s)
	if err := verify.CheckButton(*s); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return false
	}
	return true
}

func (h handlers) actionStatus(w http.ResponseWriter, r *http.Request) {
	var s verify.Spec
	if !readButton(w, r, &s, func() *verify.Spec { return &s }) {
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	api.WriteJSON(w, http.StatusOK, h.actionOut(p, s, false))
}

// addAction keeps a button without running it. One the hands rules would never
// run is refused right here, instead of when it is pressed.
func (h handlers) addAction(w http.ResponseWriter, r *http.Request) {
	var s verify.Spec
	if !readButton(w, r, &s, func() *verify.Spec { return &s }) {
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	if s.Command != "" {
		if v := hands.Decide(s.Command, p.Hands); v.Decision == hands.Deny {
			api.WriteError(w, http.StatusBadRequest, fmt.Errorf("TealPrint 不允許這個指令：%s", v.Reason))
			return
		}
	}
	if err := h.keep(r.Context(), p, s); err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, h.actionOut(p, s, true))
}

// keep writes a button into the buttons' document, unless it is there.
func (h handlers) keep(ctx context.Context, p build.Project, s verify.Spec) error {
	actionsMu.Lock()
	defer actionsMu.Unlock()
	file := filepath.Join(p.Root, filepath.FromSlash(docs.ActionsDoc))
	data, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	text := string(data)
	id := verify.ButtonID(p.ID, s)
	for _, have := range verify.ParseButtons(text) {
		if verify.ButtonID(p.ID, have) == id {
			return nil
		}
	}
	if strings.TrimSpace(text) == "" {
		text = actionsHead
	}
	return h.writeButtons(ctx, p, strings.TrimRight(text, "\r\n \t")+"\n\n"+verify.ButtonBlock(s), "留下按鍵「"+s.Title+"」")
}

func (h handlers) writeButtons(ctx context.Context, p build.Project, text, reason string) error {
	file := filepath.Join(p.Root, filepath.FromSlash(docs.ActionsDoc))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		return err
	}
	// The file is what counts, and it is written. If keeping the books fails, the
	// next look at the documents catches up with it, and pressing still worked.
	if err := docs.Refresh(ctx, p.Engine, p.Objects, p.Root, docs.ActionsDoc, events.ActorTealPrint, reason); err != nil {
		log.Printf("record the buttons' document of %s: %v", p.ID, err)
	}
	if err := build.AdvanceBaseline(ctx, p, []string{docs.ActionsDoc}, reason); err != nil {
		log.Printf("baseline after the buttons' document of %s: %v", p.ID, err)
	}
	return nil
}

func (h handlers) removeAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	actionsMu.Lock()
	defer actionsMu.Unlock()
	data, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(docs.ActionsDoc)))
	if err != nil {
		api.WriteError(w, http.StatusNotFound, errors.New("這個專案還沒有留下按鍵"))
		return
	}
	text, removed := verify.WithoutButton(string(data), func(s verify.Spec) bool { return verify.ButtonID(p.ID, s) == req.ID })
	if !removed {
		api.WriteError(w, http.StatusNotFound, errors.New("文檔裡沒有這個按鍵"))
		return
	}
	if err := h.writeButtons(r.Context(), p, text, "移除按鍵"); err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// mine says whether a run belongs to the project in the path.
func (h handlers) mine(w http.ResponseWriter, r *http.Request, p build.Project) bool {
	if owner, ok := h.d.Verify.ProjectOf(r.PathValue("id")); ok && owner != p.ID {
		api.WriteError(w, http.StatusNotFound, errors.New("這不是這個專案的執行"))
		return false
	}
	return true
}

func (h handlers) actionRun(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok || !h.mine(w, r, p) {
		return
	}
	st, ran := h.d.Verify.Status(r.PathValue("id"))
	if !ran {
		api.WriteJSON(w, http.StatusOK, map[string]any{})
		return
	}
	api.WriteJSON(w, http.StatusOK, st)
}

func (h handlers) stopAction(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok || !h.mine(w, r, p) {
		return
	}
	id := r.PathValue("id")
	stopped := h.d.Verify.Stop(id)
	if stopped {
		recordAction(r.Context(), p, "ActionStopped", map[string]any{"id": id})
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"stopped": stopped})
}

func recordAction(ctx context.Context, p build.Project, typ string, payload map[string]any) {
	raw, _ := json.Marshal(payload)
	if _, err := p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: typ, Stream: events.StreamAction, Actor: events.ActorTealPrint, Payload: raw}}); err != nil {
		log.Printf("record %s: %v", typ, err)
	}
}

// runAction is pressing a button: the hands rules first, then the port. It runs
// what the request says, which is what the button showed; nothing is read from
// text here, so what you saw is what runs.
func (h handlers) runAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		verify.Spec
		allowAnswer
	}
	if !readButton(w, r, &req, func() *verify.Spec { return &req.Spec }) {
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	s := req.Spec
	id := verify.ButtonID(p.ID, s)
	// Nothing runs for these: what they show is the app's. They are kept all the same.
	if s.Kind == verify.KindOpen || s.Kind == verify.KindSteps {
		if err := h.keep(r.Context(), p, s); err != nil {
			log.Printf("keep button: %v", err)
		}
		api.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "shown": true})
		return
	}
	root := p.Root
	if s.Dir != "" {
		root = filepath.Join(p.Root, filepath.FromSlash(s.Dir))
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			api.WriteError(w, http.StatusBadRequest, fmt.Errorf("專案裡沒有 %s 這個資料夾", s.Dir))
			return
		}
	}
	about := graph.Node{ID: id, Attrs: map[string]any{}}
	if !h.gateCommand(w, r, p, about, s.Command, req.Allow, purposeRun) {
		return
	}
	if req.Restart {
		h.d.Verify.Stop(id)
	}
	way, ok := h.clearPort(w, r, p, about, s, req.Allow, req.Port)
	if !ok {
		return
	}
	err := h.d.Verify.Start(h.d.Background, verify.Job{ID: id, Project: p.ID, Root: root, Home: p.Root, Kind: s.Kind,
		Command: way.spec.Command, Open: way.spec.Open, Env: append(hands.Env(), way.env...), Title: s.Title, Note: way.note})
	if errors.Is(err, verify.ErrRunning) {
		api.WriteError(w, http.StatusConflict, errors.New("這個按鍵正在執行"))
		return
	}
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	// A kept button is the one you pressed: moved or not, it says what you asked for.
	if err := h.keep(r.Context(), p, s); err != nil {
		log.Printf("keep button: %v", err)
	}
	recordAction(r.Context(), p, "ActionStarted", map[string]any{"id": id, "title": s.Title, "kind": s.Kind, "command": way.spec.Command, "open": way.spec.Open, "note": way.note})
	go h.watchAction(p, id, s.Title)
	api.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "started": true, "address": way.spec.Open, "note": way.note})
}

// watchAction records how a run ended: nobody is asked to read it, it is only on
// the record, and it does not start again by itself.
func (h handlers) watchAction(p build.Project, id, title string) {
	done := h.d.Verify.Done(id)
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-h.d.Background.Done():
		return
	}
	if st, ran := h.d.Verify.Status(id); ran {
		recordAction(h.d.Background, p, "ActionEnded", map[string]any{"id": id, "title": title, "state": st.State, "exit": st.Exit})
	}
}

// portChoice is your answer about a taken port.
type portChoice struct {
	Choice string `json:"choice"` // replace, other or free
	// PID is the program you were told about, for replace.
	PID int `json:"pid"`
	// Number is the port you named, for other.
	Number int `json:"number"`
	// Always is 「之後不需詢問」, for free.
	Always bool `json:"always"`
}

// Choices about a taken port.
const (
	portReplace = "replace"
	portOther   = "other"
	portFree    = "free"
)

// portBusy is the question about a taken port.
type portBusy struct {
	Port    int    `json:"port"`
	Address string `json:"address"`
	// Holder is what is on it; Managed names it when TealPrint itself runs it.
	Holder  *verify.Holder `json:"holder,omitempty"`
	Managed string         `json:"managed,omitempty"`
	// Why says why it cannot be replaced ("": it can).
	Why string `json:"why,omitempty"`
	// Free is a port nothing is on, to offer (0: none nearby).
	Free int `json:"free"`
}

// portWay is how a service is going to run once its port is settled.
type portWay struct {
	spec verify.Spec
	env  []string
	note string
}

func (h handlers) busyAnswer(port int, open string) portBusy {
	q := portBusy{Port: port, Address: open, Free: verify.FreePort(port)}
	if live, ok := h.d.Verify.OnPort(port); ok {
		q.Managed = live.Title
		return q
	}
	holder, ok := verify.HolderOf(port)
	if !ok {
		q.Why = "看不出是哪個程式占用"
		return q
	}
	q.Holder = &holder
	q.Why = verify.Replaceable(holder)
	return q
}

// clearPort settles a service's port before it starts. Nothing to settle: it
// runs as it is. Taken: without an answer you are asked, unless you said not to
// be asked again. True when it may start; otherwise the answer is already written.
func (h handlers) clearPort(w http.ResponseWriter, r *http.Request, p build.Project, about graph.Node, s verify.Spec, allow string, choice *portChoice) (portWay, bool) {
	way := portWay{spec: s}
	port := 0
	if s.Kind == verify.KindService {
		port = verify.LocalPort(s.Open)
	}
	if port == 0 || !verify.Taken(port) {
		return way, true
	}
	// Its own run is on it: starting it again says so, nobody has to choose.
	if live, ok := h.d.Verify.OnPort(port); ok && live.ID == about.ID {
		return way, true
	}
	if choice == nil {
		if p.AutoPort == nil || !p.AutoPort() {
			api.WriteJSON(w, http.StatusOK, map[string]any{"busy": h.busyAnswer(port, s.Open)})
			return way, false
		}
		choice = &portChoice{Choice: portFree}
	}
	to := 0
	switch choice.Choice {
	case portReplace:
		return way, h.replacePort(w, r, p, about, port, choice.PID, s.Open)
	case portOther:
		to = choice.Number
		if to < 1 || to > 65535 {
			api.WriteError(w, http.StatusBadRequest, errors.New("埠號要在 1 到 65535 之間"))
			return way, false
		}
		if verify.Taken(to) {
			api.WriteError(w, http.StatusConflict, fmt.Errorf("%d 埠也被占用了，換一個", to))
			return way, false
		}
	case portFree:
		if to = verify.FreePort(port); to == 0 {
			api.WriteError(w, http.StatusConflict, fmt.Errorf("%d 之後找不到空的埠", port))
			return way, false
		}
		if choice.Always && p.SetAutoPort != nil {
			if err := p.SetAutoPort(true); err != nil {
				api.WriteError(w, http.StatusInternalServerError, err)
				return way, false
			}
		}
	default:
		api.WriteError(w, http.StatusBadRequest, errors.New("埠的回答是 replace、other 或 free"))
		return way, false
	}
	moved, inCommand := verify.OnPort(s, port, to)
	// A command that changed is another command: the rules look at it again.
	if moved.Command != s.Command && !h.gateCommand(w, r, p, about, moved.Command, allow, purposeRun) {
		return way, false
	}
	return portWay{spec: moved, env: []string{"PORT=" + strconv.Itoa(to)}, note: verify.MovedNote(port, to, inCommand)}, true
}

// replacePort stops what is on the port, because you said so, having been told
// what it is. If it is not what you were told about any more you are asked again.
func (h handlers) replacePort(w http.ResponseWriter, r *http.Request, p build.Project, about graph.Node, port, pid int, open string) bool {
	if live, ok := h.d.Verify.OnPort(port); ok {
		h.d.Verify.Stop(live.ID)
		recordAction(r.Context(), p, "ActionStopped", map[string]any{"id": live.ID, "because": about.ID, "port": port})
	} else {
		holder, ok := verify.HolderOf(port)
		if !ok {
			if verify.WaitFree(port, 2*time.Second) {
				return true
			}
			api.WriteJSON(w, http.StatusOK, map[string]any{"busy": h.busyAnswer(port, open)})
			return false
		}
		if holder.PID != pid {
			api.WriteJSON(w, http.StatusOK, map[string]any{"busy": h.busyAnswer(port, open)})
			return false
		}
		if why := verify.Replaceable(holder); why != "" {
			api.WriteError(w, http.StatusForbidden, fmt.Errorf("不能換掉 %s：%s", holder.Name, why))
			return false
		}
		if err := verify.StopHolder(holder.PID); err != nil {
			api.WriteError(w, http.StatusConflict, err)
			return false
		}
		recordAction(r.Context(), p, "PortReplaced", map[string]any{"id": about.ID, "port": port, "pid": holder.PID, "name": holder.Name, "by": "user"})
	}
	if !verify.WaitFree(port, 5*time.Second) {
		api.WriteError(w, http.StatusConflict, fmt.Errorf("%d 埠等了 5 秒還沒有空出來", port))
		return false
	}
	return true
}
