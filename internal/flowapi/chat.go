package flowapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/chat"
	"tealprint/internal/convo"
	"tealprint/internal/events"
	"tealprint/internal/plan"
	"tealprint/internal/search"
)

// Block conversations (積木對話, E9): one turn at a time per block, running in
// the background; you can stop it. A proposal the model makes waits in the
// conversation until you send it.

func (h handlers) mountChat(s *api.Server) {
	s.Handle("GET /v1/projects/{pid}/blocks/{id}/chat", api.ProjectScoped, h.chatHistory)
	s.Handle("POST /v1/projects/{pid}/blocks/{id}/chat", api.ProjectUserOnly, h.chatSay)
	s.Handle("POST /v1/projects/{pid}/blocks/{id}/chat/stop", api.ProjectUserOnly, h.chatStop)
	s.Handle("POST /v1/projects/{pid}/blocks/{id}/chat/{seq}/send", api.ProjectUserOnly, h.chatSend)
	s.Handle("GET /v1/projects/{pid}/conversations", api.ProjectScoped, h.conversations)
}

// conversations are the conversations a service like Claude Code keeps for
// the project (?object=<block>; none: the project's; ?all=1: every object's
// latest turn). Each names its session, to resume it in Claude Code.
func (h handlers) conversations(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	all := r.URL.Query().Get("all") != ""
	turns, err := convo.Turns(r.Context(), p.Engine.Log(), r.URL.Query().Get("object"), all)
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	if all {
		latest := map[string]convo.Turn{}
		for _, t := range turns {
			latest[t.Object] = t
		}
		out := []convo.Turn{}
		for _, t := range latest {
			out = append(out, t)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Seq > out[j].Seq })
		api.WriteJSON(w, http.StatusOK, map[string]any{"dir": p.Root, "latest": out})
		return
	}
	if turns == nil {
		turns = []convo.Turn{}
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"dir": p.Root, "turns": turns})
}

// talking are the turns running now, by project and block, with how to stop them.
var talking sync.Map // "pid/block" -> context.CancelFunc

// sending makes sending a proposal happen once, even when clicked twice.
var sending sync.Mutex

func (h handlers) chatEnv(p build.Project) chat.Env {
	return chat.Env{Engine: p.Engine, Objects: p.Objects, Root: p.Root, LLM: h.model(p), Sources: p.Sources,
		About: func(ctx context.Context, block string) string { return build.AboutBlock(ctx, p, block) },
		Related: func(ctx context.Context, text string) string {
			return h.related(ctx, p, text, search.KindDefinition, search.KindMemory, search.KindMark, search.KindDoc, search.KindCode)
		}}
}

// model is the project's model: on its conversations when the core keeps them.
func (h handlers) model(p build.Project) plan.Completer {
	if h.d.Talk != nil {
		return h.d.Talk(p)
	}
	return h.d.Planner
}

func (h handlers) chatHistory(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	msgs, err := chat.History(r.Context(), p.Engine.Log(), r.PathValue("id"))
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	if msgs == nil {
		msgs = []chat.Message{}
	}
	_, busy := talking.Load(r.PathValue("pid") + "/" + r.PathValue("id"))
	api.WriteJSON(w, http.StatusOK, map[string]any{"messages": msgs, "busy": busy})
}

func (h handlers) chatSay(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil || req.Text == "" {
		api.WriteError(w, http.StatusBadRequest, errors.New("text is required"))
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	block := r.PathValue("id")
	d, ok := p.Engine.Projection().Detail(block)
	verification := ok && d.Node.Type == "Verification"
	if !verification && !build.HasBlock(r.Context(), p, block) {
		api.WriteError(w, http.StatusNotFound, errors.New("找不到這個積木"))
		return
	}
	// A verification conversation is about the blocks it checks (Focus),
	// and knows the verification's last run.
	env := h.chatEnv(p)
	touched := []string{block}
	if verification {
		touched = specOf(d.Node).Blocks
		if st, ran := h.d.Verify.Status(block); ran {
			out := st.Output
			if len(out) > maxRunOutput {
				out = "…" + strings.ToValidUTF8(out[len(out)-maxRunOutput:], "")
			}
			env.Extra = fmt.Sprintf("## 這個驗證最近一次執行\n- 狀態：%s，結束代碼 %d %s\n```\n%s\n```", st.State, st.Exit, st.Error, strings.TrimRight(out, "\n"))
			if dx := diagnosisOf(block, st); dx != nil && dx.Summary != "" {
				env.Extra += fmt.Sprintf("\n- AI 看過輸出的判斷（%s）：%s", dx.Cause, dx.Summary)
			}
		}
	}
	key := r.PathValue("pid") + "/" + block
	ctx, cancel := context.WithCancel(h.d.Background)
	if _, busy := talking.LoadOrStore(key, cancel); busy {
		cancel()
		api.WriteError(w, http.StatusConflict, errors.New("上一則還在回答：等它答完，或先停止"))
		return
	}
	if len(touched) > 0 {
		if err := build.TouchFocus(r.Context(), p.Engine, events.ActorUser, build.TouchChat, touched); err != nil {
			log.Printf("focus: %v", err)
		}
	}
	go func() {
		defer talking.Delete(key)
		defer cancel()
		if err := chat.Say(ctx, env, block, req.Text); err != nil {
			log.Printf("block chat %s: %v", block, err)
		}
	}()
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h handlers) chatStop(w http.ResponseWriter, r *http.Request) {
	if c, ok := talking.Load(r.PathValue("pid") + "/" + r.PathValue("id")); ok {
		c.(context.CancelFunc)()
	}
	api.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// chatSend is you sending a proposal: a request locked to the block, through
// the usual proposal and confirmation levels ("施工" proposals: the click approves).
func (h handlers) chatSend(w http.ResponseWriter, r *http.Request) {
	seq, err := strconv.ParseInt(r.PathValue("seq"), 10, 64)
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	block := r.PathValue("id")
	sending.Lock()
	defer sending.Unlock()
	m, err := chat.Proposal(r.Context(), p.Engine.Log(), block, seq)
	if err != nil {
		api.WriteError(w, http.StatusConflict, err)
		return
	}
	// A block's proposal is locked to it; a verification's starts from it.
	scope, start := []string{block}, (*requestStart)(nil)
	if d, ok := p.Engine.Projection().Detail(block); ok && d.Node.Type == "Verification" {
		scope, start = nil, h.verificationStart(p, d.Node, false, "", nil)
	}
	id, err := h.requestFull(r.Context(), r.PathValue("pid"), p, m.Text, scope, nil, m.Build && scope != nil, false, start)
	if err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	if _, err := chat.Record(r.Context(), p.Engine, block, chat.Message{Role: chat.RoleSent, Proposal: seq, Request: id}); err != nil {
		api.WriteError(w, status(err), err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]string{"request": id})
}
