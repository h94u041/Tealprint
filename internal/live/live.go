// Package live keeps the tail of TealPrint's interaction with models (spec
// 23): for each subject (a request being planned, a construction) the pieces
// of its model calls as they come, numbered so a client can ask for what is
// new. It lives in memory for this run; every finished call is handed over
// to be kept on the record (Transcript), so the tail survives a restart.
package live

import (
	"strconv"
	"sync"
	"time"

	"tealprint/internal/ids"
	"tealprint/internal/llm"
)

// Kinds of entries besides the pieces' own.
const (
	KindCall = "call" // a call starts: task, service, model
)

// Entry is one piece of a subject's tail.
type Entry struct {
	N    int64     `json:"n"` // its number in the subject (0: from the record)
	At   time.Time `json:"at"`
	Call string    `json:"call"`
	llm.Piece
}

// Transcript is one finished model call, kept on the record.
type Transcript struct {
	Call     string    `json:"call"`
	Subject  string    `json:"subject"`
	Stage    string    `json:"stage,omitempty"`
	Task     string    `json:"task,omitempty"`
	Provider string    `json:"provider,omitempty"`
	Model    string    `json:"model,omitempty"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Usage    llm.Usage `json:"usage"`
	Error    string    `json:"error,omitempty"`
	Entries  []Entry   `json:"entries"`
}

// Limits of what is held in memory.
var (
	maxEntries = 50000         // per subject; the oldest finished calls go (they are on the record)
	idleFor    = 2 * time.Hour // a subject with nothing running and nothing new is let go
)

// Hub holds the tails of this run.
type Hub struct {
	mu   sync.Mutex
	subs map[string]*feed
}

type feed struct {
	entries []Entry
	next    int64
	open    int // calls in progress
	touched time.Time
	calls   map[string]bool // the calls held here
}

// New returns an empty hub.
func New() *Hub { return &Hub{subs: map[string]*feed{}} }

// Tap feeds a subject's tail; stage says what the calls are for (規劃,
// 施工; empty: the call's task), and keep gets every finished call (nil: not
// kept). Pieces that come between calls (a service that runs tools itself)
// go to the last call.
func (h *Hub) Tap(subject, stage string, keep func(Transcript)) llm.Tap {
	h.mu.Lock()
	h.evict()
	h.mu.Unlock()
	return &tap{h: h, subject: subject, stage: stage, keep: keep}
}

// Since is a subject's entries after n, whether a call is in progress, and
// the calls held here (the record has the others).
func (h *Hub) Since(subject string, n int64) (entries []Entry, live bool, calls map[string]bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f, ok := h.subs[subject]
	if !ok {
		return nil, false, nil
	}
	for i := len(f.entries) - 1; i >= 0 && f.entries[i].N > n; i-- {
		entries = append(entries, f.entries[i])
	}
	for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
		entries[i], entries[j] = entries[j], entries[i]
	}
	calls = make(map[string]bool, len(f.calls))
	for c := range f.calls {
		calls[c] = true
	}
	return entries, f.open > 0, calls
}

// Subjects are the subjects this run holds a tail of.
func (h *Hub) Subjects() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.subs))
	for s := range h.subs {
		out = append(out, s)
	}
	return out
}

func (h *Hub) feed(subject string) *feed {
	f, ok := h.subs[subject]
	if !ok {
		f = &feed{calls: map[string]bool{}}
		h.subs[subject] = f
	}
	f.touched = time.Now()
	return f
}

func (h *Hub) add(subject, call string, p llm.Piece) Entry {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.feed(subject)
	f.next++
	e := Entry{N: f.next, At: time.Now().UTC(), Call: call, Piece: p}
	f.entries = append(f.entries, e)
	if len(f.entries) > maxEntries {
		f.trim()
	}
	return e
}

// trim lets the oldest finished calls go; the record has them.
func (f *feed) trim() {
	cut := len(f.entries) / 2
	gone := map[string]bool{}
	for _, e := range f.entries[:cut] {
		gone[e.Call] = true
	}
	kept := f.entries[:0]
	for _, e := range f.entries {
		if !gone[e.Call] {
			kept = append(kept, e)
		}
	}
	f.entries = kept
	for c := range gone {
		delete(f.calls, c)
	}
}

func (h *Hub) evict() {
	for s, f := range h.subs {
		if f.open == 0 && time.Since(f.touched) > idleFor {
			delete(h.subs, s)
		}
	}
}

// tap is one subject's tap; calls on it come one after another (the gateway
// forks one for each call).
type tap struct {
	h       *Hub
	subject string
	stage   string
	keep    func(Transcript)

	mu  sync.Mutex
	cur *Transcript // the call in progress, or the last one
	run bool        // cur is in progress
}

// Fork is a tap of the same subject for one more call.
func (t *tap) Fork() llm.Tap { return &tap{h: t.h, subject: t.subject, stage: t.stage, keep: t.keep} }

func (t *tap) Begin(c llm.Call) {
	id := ids.New()
	t.h.mu.Lock()
	f := t.h.feed(t.subject)
	f.open++
	f.calls[id] = true
	t.h.mu.Unlock()
	tr := &Transcript{Call: id, Subject: t.subject, Stage: t.stage, Task: c.Task, Provider: c.Provider, Model: c.Model, Start: time.Now().UTC()}
	t.mu.Lock()
	t.cur, t.run = tr, true
	t.mu.Unlock()
	what := t.stage
	if what == "" {
		what = c.Task
	}
	t.add(llm.Piece{Kind: KindCall, Text: header(what, c.Provider, c.Model)})
	if c.Sent != "" {
		t.add(llm.Piece{Kind: llm.PieceSent, Text: c.Sent})
	}
}

func (t *tap) Piece(p llm.Piece) {
	t.mu.Lock()
	started := t.cur != nil
	t.mu.Unlock()
	if !started {
		t.Begin(llm.Call{})
	}
	t.add(p)
}

func (t *tap) End(resp llm.Response, err error) {
	t.mu.Lock()
	tr, running := t.cur, t.run
	t.run = false
	t.mu.Unlock()
	if tr == nil || !running {
		return
	}
	if err != nil {
		tr.Error = err.Error()
		t.add(llm.Piece{Kind: llm.PieceError, Text: err.Error()})
	} else {
		t.add(llm.Piece{Kind: llm.PieceDone, Text: usageText(resp)})
	}
	t.h.mu.Lock()
	if f, ok := t.h.subs[t.subject]; ok && f.open > 0 {
		f.open--
	}
	t.h.mu.Unlock()
	if tr.Model == "" {
		tr.Model = resp.Model
	}
	tr.Usage, tr.End = resp.Usage, time.Now().UTC()
	t.mu.Lock()
	tr.Entries = Compact(tr.Entries)
	done := *tr
	t.mu.Unlock()
	if t.keep != nil {
		t.keep(done)
	}
}

func (t *tap) add(p llm.Piece) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cur == nil {
		return
	}
	e := t.h.add(t.subject, t.cur.Call, p)
	t.cur.Entries = append(t.cur.Entries, e)
}

// Compact joins the pieces that continue one another (a reply token by
// token) into one entry: what is kept on the record.
func Compact(entries []Entry) []Entry {
	var out []Entry
	for _, e := range entries {
		if n := len(out); n > 0 && e.Delta && e.Kind != "" && out[n-1].Kind == e.Kind && out[n-1].Call == e.Call {
			last := &out[n-1]
			last.Text += e.Text
			if e.Raw != "" {
				if last.Raw != "" {
					last.Raw += "\n"
				}
				last.Raw += e.Raw
			}
			continue
		}
		e.N = 0
		out = append(out, e)
	}
	return out
}

func header(task, provider, model string) string {
	s := task
	for _, v := range []string{provider, model} {
		if v != "" {
			if s != "" {
				s += " · "
			}
			s += v
		}
	}
	return s
}

func usageText(resp llm.Response) string {
	u := resp.Usage
	s := ""
	if resp.Model != "" {
		s = resp.Model + " · "
	}
	in := strconv.FormatInt(u.InputTokens+u.CacheRead+u.CacheWrite, 10)
	return s + "輸入 " + in + " tokens（快取讀 " + strconv.FormatInt(u.CacheRead, 10) + "）· 輸出 " + strconv.FormatInt(u.OutputTokens, 10) + " tokens"
}
