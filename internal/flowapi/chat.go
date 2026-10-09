package flowapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"sync"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/chat"
)

// Block conversations (積木對話, E9): one turn at a time per block, running in
// the background; you can stop it. A proposal the model makes waits in the
// conversation until you send it.

func (h handlers) mountChat(s *api.Server) {
	s.Handle("GET /v1/projects/{pid}/blocks/{id}/chat", api.ProjectScoped, h.chatHistory)
	s.Handle("POST /v1/projects/{pid}/blocks/{id}/chat", api.ProjectUserOnly, h.chatSay)
	s.Handle("POST /v1/projects/{pid}/blocks/{id}/chat/stop", api.ProjectUserOnly, h.chatStop)
	s.Handle("POST /v1/projects/{pid}/blocks/{id}/chat/{seq}/send", api.ProjectUserOnly, h.chatSend)
}

// talking are the turns running now, by project and block, with how to stop them.
var talking sync.Map // "pid/block" -> context.CancelFunc

// sending makes sending a proposal happen once, even when clicked twice.
var sending sync.Mutex

func (h handlers) chatEnv(p build.Project) chat.Env {
	return chat.Env{Engine: p.Engine, Objects: p.Objects, Root: p.Root, LLM: h.d.Planner}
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
	if d, ok := p.Engine.Projection().Detail(block); !ok || d.Node.Type != "Block" {
		api.WriteError(w, http.StatusNotFound, errors.New("找不到這個積木"))
		return
	}
	key := r.PathValue("pid") + "/" + block
	ctx, cancel := context.WithCancel(h.d.Background)
	if _, busy := talking.LoadOrStore(key, cancel); busy {
		cancel()
		api.WriteError(w, http.StatusConflict, errors.New("上一則還在回答：等它答完，或先停止"))
		return
	}
	go func() {
		defer talking.Delete(key)
		defer cancel()
		if err := chat.Say(ctx, h.chatEnv(p), block, req.Text); err != nil {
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
	id, err := h.requestFull(r.Context(), r.PathValue("pid"), p, m.Text, []string{block}, nil, m.Build)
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
