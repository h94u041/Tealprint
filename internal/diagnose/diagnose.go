// Package diagnose is what TealPrint says when something does not work: one
// shape for every place that can fail (a button, a call to an AI, a
// construction, tig). Each check tells what was looked at, what was seen, why
// it matters and what can be done about it; nothing is changed until you press
// a fix. A new place that can fail only adds checks: the report, the page that
// shows it and the way fixes are pressed stay the same.
package diagnose

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// How a check came out.
const (
	OK   = "ok"   // fine
	Bad  = "bad"  // this is why it does not work
	Warn = "warn" // may be why
	Info = "info" // worth knowing, not a problem
)

// Kinds of fixes. The core applies edit, stop and holder; the others are
// done where you pressed them (they open something or send something).
const (
	FixEdit   = "edit"   // rewrite a button and press it again
	FixStop   = "stop"   // stop something TealPrint runs
	FixHolder = "holder" // stop the program on a port, having been told which
	FixLogin  = "login"  // sign in to a service
	FixAsk    = "ask"    // send the report to the AI as a request
	FixGo     = "go"     // open a place in TealPrint
	FixRetry  = "retry"  // do it again
	FixCopy   = "copy"   // copy a line to paste somewhere (an install command)
)

// Fix is something you can press. Says is what pressing it changes, shown
// before you press it.
type Fix struct {
	ID    string            `json:"id"`
	Label string            `json:"label"`
	Says  string            `json:"says"`
	Kind  string            `json:"kind"`
	Args  map[string]string `json:"args,omitempty"`
}

// Finding is one check.
type Finding struct {
	Check  string   `json:"check"`
	Title  string   `json:"title"`
	Status string   `json:"status"`
	Seen   string   `json:"seen,omitempty"`
	Cause  string   `json:"cause,omitempty"`
	Lines  []string `json:"lines,omitempty"`
	Fixes  []Fix    `json:"fixes,omitempty"`
}

// Report is every check about one thing.
type Report struct {
	Kind     string    `json:"kind"`
	Subject  string    `json:"subject"`
	Title    string    `json:"title"`
	At       time.Time `json:"at"`
	Findings []Finding `json:"findings"`
	// Summary is the worst finding in a sentence ("" when all is well).
	Summary string `json:"summary"`
	Worst   string `json:"worst"`
}

// New starts a report.
func New(kind, subject, title string) *Report {
	return &Report{Kind: kind, Subject: subject, Title: title, At: time.Now(), Findings: []Finding{}}
}

// Add adds findings, numbering their fixes so each can be pressed by ID.
func (r *Report) Add(fs ...Finding) {
	for _, f := range fs {
		for i := range f.Fixes {
			if f.Fixes[i].ID == "" {
				id := fmt.Sprintf("%s-%d", f.Check, i+1)
				for n := 2; r.has(id); n++ {
					id = fmt.Sprintf("%s-%d-%d", f.Check, i+1, n)
				}
				f.Fixes[i].ID = id
			}
		}
		r.Findings = append(r.Findings, f)
	}
}

func (r *Report) has(id string) bool {
	_, ok := r.Fix(id)
	return ok
}

var rank = map[string]int{Bad: 3, Warn: 2, Info: 1, OK: 0}

// Done orders the findings, worst first, and sums them up.
func (r *Report) Done() *Report {
	stable(r.Findings)
	r.Worst, r.Summary = OK, ""
	for _, f := range r.Findings {
		if rank[f.Status] > rank[r.Worst] {
			r.Worst = f.Status
		}
	}
	if len(r.Findings) > 0 && (r.Worst == Bad || r.Worst == Warn) {
		f := r.Findings[0]
		r.Summary = f.Title
		if f.Cause != "" {
			r.Summary = f.Cause
		}
	}
	return r
}

// stable sorts by status, keeping the order checks were made in.
func stable(fs []Finding) {
	for i := 1; i < len(fs); i++ {
		for j := i; j > 0 && rank[fs[j].Status] > rank[fs[j-1].Status]; j-- {
			fs[j], fs[j-1] = fs[j-1], fs[j]
		}
	}
}

// Fix finds a fix this report offered.
func (r Report) Fix(id string) (Fix, bool) {
	for _, f := range r.Findings {
		for _, x := range f.Fixes {
			if x.ID == id {
				return x, true
			}
		}
	}
	return Fix{}, false
}

var mark = map[string]string{OK: "✓", Bad: "✗", Warn: "!", Info: "·"}

// Text is the report as plain text: to copy, or to hand to an AI.
func (r Report) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "排錯：%s（%s）\n", r.Title, r.At.Format("2006-01-02 15:04:05"))
	for _, f := range r.Findings {
		fmt.Fprintf(&b, "%s %s", mark[f.Status], f.Title)
		if f.Seen != "" {
			fmt.Fprintf(&b, "：%s", f.Seen)
		}
		b.WriteString("\n")
		if f.Cause != "" {
			fmt.Fprintf(&b, "  原因：%s\n", f.Cause)
		}
		for _, l := range f.Lines {
			fmt.Fprintf(&b, "  | %s\n", l)
		}
		for _, x := range f.Fixes {
			if x.Kind == FixEdit || x.Kind == FixHolder || x.Kind == FixStop {
				fmt.Fprintf(&b, "  可以：%s（%s）\n", x.Label, x.Says)
			}
		}
	}
	return b.String()
}

// Cache keeps the last report about each thing, so a fix is only ever one the
// report you saw offered.
type Cache struct {
	mu sync.Mutex
	m  map[string]Report
}

// NewCache makes an empty cache.
func NewCache() *Cache { return &Cache{m: map[string]Report{}} }

// MaxAge is how long a report's fixes can be pressed.
const MaxAge = 30 * time.Minute

func key(scope, kind, subject string) string { return scope + "\x00" + kind + "\x00" + subject }

// Put keeps a report.
func (c *Cache) Put(scope string, r Report) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.m {
		if time.Since(v.At) > MaxAge {
			delete(c.m, k)
		}
	}
	c.m[key(scope, r.Kind, r.Subject)] = r
}

// Get is the last report about a thing, if it is recent.
func (c *Cache) Get(scope, kind, subject string) (Report, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.m[key(scope, kind, subject)]
	if !ok || time.Since(r.At) > MaxAge {
		return Report{}, false
	}
	return r, true
}

// Clip keeps a line short enough to read.
func Clip(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r", ""))
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
