package flowapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/events"
	"tealprint/internal/ids"
	"tealprint/internal/live"
	"tealprint/internal/llm"
)

// The tail of TealPrint's interaction with the AI on the queue (spec 23):
// planning a request, building a ChangeSet and recording it in documents go
// to the tail of the request or the ChangeSet, token by token; every
// finished call is kept on the record (an object and an LLMTranscript
// event), so a finished item can still be read after a restart.

// tails are this run's tails.
var tails = live.New()

// EventTranscript records a finished model call of the tail.
const EventTranscript = "LLMTranscript"

// What the calls on a tail are for.
const (
	stagePlan     = "規劃"
	stageBuild    = "施工"
	stageDocs     = "記進文檔"
	stageAsk      = "準備問題"  // the working document's questions (spec 25)
	stageWriteDoc = "寫工作文檔" // the working document
)

// Limits of one answer of the tail route.
const (
	maxTailBytes   = 4 << 20   // what goes back at once; the oldest entries are left out
	maxLegacyBytes = 256 << 10 // of one old response kept before the tail existed
)

func (h handlers) mountLive(s *api.Server) {
	s.Handle("GET /v1/projects/{pid}/live/{id}", api.ProjectScoped, h.liveTail)
}

// withTail is ctx with the model calls going to subject's tail, each kept
// on the record when it ends.
func withTail(ctx context.Context, p build.Project, subject, stage string) context.Context {
	return llm.WithTap(ctx, tails.Tap(subject, stage, func(tr live.Transcript) { keepTranscript(p, tr) }))
}

// keepTranscript puts a finished call on the record.
func keepTranscript(p build.Project, tr live.Transcript) {
	ctx := context.Background() // kept even when the work was stopped
	data, err := json.Marshal(tr)
	if err != nil {
		return
	}
	hash, err := p.Objects.PutObject(ctx, data)
	if err != nil {
		log.Printf("keep the tail of %s: %v", tr.Subject, err)
		return
	}
	fields := map[string]any{
		"subject": tr.Subject, "call": tr.Call, "stage": tr.Stage, "task": tr.Task, "provider": tr.Provider, "model": tr.Model,
		"start": tr.Start, "end": tr.End, "object": hash, "entries": len(tr.Entries),
	}
	if tr.Error != "" {
		fields["error"] = tr.Error
	}
	raw, _ := json.Marshal(fields)
	if _, err := p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: EventTranscript, Stream: events.StreamAction, Actor: events.ActorTealPrint, Payload: raw}}); err != nil {
		log.Printf("keep the tail of %s: %v", tr.Subject, err)
	}
}

// talked is, per project, the subjects with an interaction on the record,
// read on from where the last look stopped.
var talked sync.Map // *engine.Engine -> *talkedSet

type talkedSet struct {
	mu   sync.Mutex
	seq  int64
	subs map[string]bool
}

// tailed are the queue items with an interaction with the AI: on the
// record (from before the tail existed too), or held by this run.
func tailed(ctx context.Context, p build.Project) []string {
	v, _ := talked.LoadOrStore(p.Engine, &talkedSet{subs: map[string]bool{}})
	set := v.(*talkedSet)
	set.mu.Lock()
	defer set.mu.Unlock()
	p.Engine.Log().Read(ctx, set.seq, func(e events.Event) error {
		set.seq = e.Seq
		var f struct {
			Subject   string `json:"subject"`
			Request   string `json:"request"`
			ChangeSet string `json:"changeSet"`
		}
		switch e.Type {
		case EventTranscript, "LLMCalled", "ToolActionRecorded":
			if json.Unmarshal(e.Payload, &f) != nil {
				return nil
			}
		default:
			return nil
		}
		switch {
		case e.Type == EventTranscript:
			set.subs[f.Subject] = true
		case e.Type == "LLMCalled" && f.Request != "":
			set.subs[f.Request] = true
		case e.Type == "ToolActionRecorded" && f.ChangeSet != "":
			set.subs[f.ChangeSet] = true
		}
		return nil
	})
	out := tails.Subjects()
	for s := range set.subs {
		out = append(out, s)
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// tailEntry is an entry of the tail and whose it is.
type tailEntry struct {
	live.Entry
	Subject string `json:"subject"`
}

// liveTail is the tail of a queue item: a request's planning; for a
// ChangeSet, its request's planning and then its own construction. The
// first read (no cursor) has what is on the record too; later reads pass
// the cursor back and get what is new.
func (h handlers) liveTail(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	subjects := []string{id}
	if d, ok := p.Engine.Projection().Detail(id); ok && d.Node.Type == "ChangeSet" {
		if req := str(d.Node.Attrs["request"]); req != "" {
			subjects = []string{req, id}
		}
	}
	raw := r.URL.Query().Get("cursor")
	cursor := parseCursor(raw)
	var out []tailEntry
	running := false
	for _, s := range subjects {
		held, isLive, calls := tails.Since(s, cursor[s])
		if raw == "" {
			for _, e := range recorded(r.Context(), p, s, calls) {
				out = append(out, tailEntry{e, s})
			}
		}
		for _, e := range held {
			out = append(out, tailEntry{e, s})
		}
		if n := len(held); n > 0 {
			cursor[s] = held[n-1].N
		}
		running = running || isLive
	}
	out, dropped := capTail(out, maxTailBytes)
	if out == nil {
		out = []tailEntry{}
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"entries": out, "cursor": formatCursor(subjects, cursor), "live": running, "dropped": dropped})
}

func parseCursor(s string) map[string]int64 {
	out := map[string]int64{}
	for _, part := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(part, ":")
		if !ok {
			continue
		}
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			out[k] = n
		}
	}
	return out
}

func formatCursor(subjects []string, cursor map[string]int64) string {
	parts := make([]string, len(subjects))
	for i, s := range subjects {
		parts[i] = s + ":" + strconv.FormatInt(cursor[s], 10)
	}
	return strings.Join(parts, ",")
}

// capTail keeps the newest entries within max bytes.
func capTail(entries []tailEntry, max int) ([]tailEntry, int) {
	size := 0
	for i := len(entries) - 1; i >= 0; i-- {
		size += len(entries[i].Text) + len(entries[i].Raw) + 64
		if size > max {
			return entries[i+1:], i + 1
		}
	}
	return entries, 0
}

// recorded is a subject's finished calls on the record that this run does
// not hold, oldest first. Work from before the tail existed has no record of
// it: its model calls and the builder's actions stand in.
func recorded(ctx context.Context, p build.Project, subject string, held map[string]bool) []live.Entry {
	type kept struct {
		at     time.Time
		object string
	}
	var calls []kept
	var legacy []events.Event
	p.Engine.Log().Read(ctx, 0, func(e events.Event) error {
		switch e.Type {
		case EventTranscript:
			var f struct {
				Subject string    `json:"subject"`
				Call    string    `json:"call"`
				Start   time.Time `json:"start"`
				Object  string    `json:"object"`
			}
			if json.Unmarshal(e.Payload, &f) == nil && f.Subject == subject && !held[f.Call] {
				calls = append(calls, kept{f.Start, f.Object})
			}
		case "LLMCalled", "ToolActionRecorded":
			var f struct {
				Request   string `json:"request"`
				ChangeSet string `json:"changeSet"`
			}
			if json.Unmarshal(e.Payload, &f) == nil && (f.Request == subject || (e.Type == "ToolActionRecorded" && f.ChangeSet == subject)) {
				legacy = append(legacy, e)
			}
		}
		return nil
	})
	if len(calls) == 0 && len(held) == 0 {
		return legacyEntries(ctx, p, legacy)
	}
	sort.SliceStable(calls, func(i, j int) bool { return calls[i].at.Before(calls[j].at) })
	var out []live.Entry
	for _, c := range calls {
		data, err := p.Objects.GetObject(ctx, c.object)
		if err != nil {
			continue
		}
		var tr live.Transcript
		if json.Unmarshal(data, &tr) == nil {
			out = append(out, tr.Entries...)
		}
	}
	return out
}

// legacyEntries are the tail of work from before the tail existed: each
// planning call's answer, and the builder's actions.
func legacyEntries(ctx context.Context, p build.Project, evs []events.Event) []live.Entry {
	var out []live.Entry
	call := ""
	add := func(at time.Time, kind, text, raw string) {
		out = append(out, live.Entry{At: at, Call: call, Piece: llm.Piece{Kind: kind, Text: text, Raw: raw}})
	}
	for _, e := range evs {
		switch e.Type {
		case "LLMCalled":
			var f struct {
				Provider       string    `json:"provider"`
				Model          string    `json:"model"`
				Usage          llm.Usage `json:"usage"`
				Error          string    `json:"error"`
				ResponseObject string    `json:"responseObject"`
			}
			if json.Unmarshal(e.Payload, &f) != nil {
				continue
			}
			call = e.ID
			add(e.At, live.KindCall, strings.Join(nonEmpty(stagePlan, f.Provider, f.Model), " · ")+"（舊紀錄，沒有逐字內容）", "")
			if f.ResponseObject != "" {
				if data, err := p.Objects.GetObject(ctx, f.ResponseObject); err == nil {
					if len(data) > maxLegacyBytes {
						data = append(data[:maxLegacyBytes:maxLegacyBytes], []byte("\n…（截斷）")...)
					}
					for _, pc := range legacyPieces(data) {
						add(e.At, pc.Kind, pc.Text, "")
					}
					add(e.At, "", "", string(data))
				}
			}
			if f.Error != "" {
				add(e.At, llm.PieceError, f.Error, "")
			} else {
				add(e.At, llm.PieceDone, fmt.Sprintf("輸入 %d tokens · 輸出 %d tokens", f.Usage.InputTokens+f.Usage.CacheRead+f.Usage.CacheWrite, f.Usage.OutputTokens), "")
			}
		case "ToolActionRecorded":
			var f struct {
				Kind    string `json:"kind"`
				Tool    string `json:"tool"`
				Summary string `json:"summary"`
				Detail  string `json:"detail"`
				Attempt int    `json:"attempt"`
			}
			if json.Unmarshal(e.Payload, &f) != nil {
				continue
			}
			if want := "build-" + strconv.Itoa(f.Attempt); call != want {
				call = want
				add(e.At, live.KindCall, stageBuild+"（舊紀錄，只有施工者的動作）", "")
			}
			text := f.Detail
			if text == "" {
				text = f.Summary
			}
			switch f.Kind {
			case "tool":
				add(e.At, llm.PieceTool, f.Tool+" "+text, string(e.Payload))
			case "text":
				add(e.At, llm.PieceText, text, string(e.Payload))
			case "error":
				add(e.At, llm.PieceError, text, string(e.Payload))
			default:
				add(e.At, llm.PieceResult, text, string(e.Payload))
			}
		}
	}
	return out
}

func nonEmpty(s ...string) []string {
	var out []string
	for _, v := range s {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// block is a content block of a model's answer (the Claude API's, and Claude Code's lines).
type block struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Thinking string          `json:"thinking"`
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
	Content  json.RawMessage `json:"content"`
	IsError  bool            `json:"is_error"`
}

// legacyPieces reads an old response the services gave: the Claude API's
// message, an OpenAI-compatible answer, or Claude Code's lines.
func legacyPieces(raw []byte) []llm.Piece {
	var whole struct {
		Content []block `json:"content"`
		Choices []struct {
			Message struct {
				Content          string `json:"content"`
				Reasoning        string `json:"reasoning"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(raw, &whole) == nil && (len(whole.Content) > 0 || len(whole.Choices) > 0) {
		out := blockPieces(whole.Content)
		for _, c := range whole.Choices {
			m := c.Message
			if t := m.Reasoning + m.ReasoningContent; t != "" {
				out = append(out, llm.Piece{Kind: llm.PieceThinking, Text: t})
			}
			if m.Content != "" {
				out = append(out, llm.Piece{Kind: llm.PieceText, Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				out = append(out, llm.Piece{Kind: llm.PieceTool, Text: tc.Function.Name + " " + tc.Function.Arguments})
			}
		}
		return out
	}
	var out []llm.Piece
	for _, line := range bytes.Split(raw, []byte("\n")) {
		var msg struct {
			Type    string `json:"type"`
			Message struct {
				Content []block `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "assistant", "user":
			out = append(out, blockPieces(msg.Message.Content)...)
		}
	}
	return out
}

func blockPieces(blocks []block) []llm.Piece {
	var out []llm.Piece
	for _, b := range blocks {
		switch b.Type {
		case "thinking":
			out = append(out, llm.Piece{Kind: llm.PieceThinking, Text: b.Thinking})
		case "text":
			out = append(out, llm.Piece{Kind: llm.PieceText, Text: b.Text})
		case "tool_use":
			out = append(out, llm.Piece{Kind: llm.PieceTool, Text: b.Name + " " + string(b.Input)})
		case "tool_result":
			text := ""
			var s string
			var parts []block
			if json.Unmarshal(b.Content, &s) == nil {
				text = s
			} else if json.Unmarshal(b.Content, &parts) == nil {
				for _, p := range parts {
					text += p.Text
				}
			}
			if b.IsError {
				text = "（錯誤）" + text
			}
			out = append(out, llm.Piece{Kind: llm.PieceResult, Text: text})
		}
	}
	return out
}
