package live_test

import (
	"errors"
	"testing"

	"tealprint/internal/live"
	"tealprint/internal/llm"
)

// The tail of a subject (spec 23): numbered entries a client asks for after
// the last one it has, whether a call is running, and every finished call
// handed over, compacted, to be kept.
func TestTheTailOfASubject(t *testing.T) {
	h := live.New()
	var kept []live.Transcript
	base := h.Tap("req", "", func(tr live.Transcript) { kept = append(kept, tr) })
	tap := base.(llm.Forker).Fork()

	tap.Begin(llm.Call{Task: llm.TaskPlan, Provider: "claude", Model: "m", Sent: "加暴擊"})
	tap.Piece(llm.Piece{Kind: llm.PieceThinking, Text: "先看", Raw: `{"a":1}`})
	tap.Piece(llm.Piece{Kind: llm.PieceThinking, Text: "積木", Delta: true, Raw: `{"a":2}`})
	tap.Piece(llm.Piece{Raw: `{"ping":1}`})

	all, running, calls := h.Since("req", 0)
	if !running || len(all) != 5 || len(calls) != 1 {
		t.Fatalf("running %v, %d entries, %d calls", running, len(all), len(calls))
	}
	if all[0].Kind != live.KindCall || all[0].Text != "plan · claude · m" || all[1].Kind != llm.PieceSent || all[1].Text != "加暴擊" {
		t.Fatalf("start = %+v %+v", all[0], all[1])
	}
	for i, e := range all {
		if e.N != int64(i+1) || !calls[e.Call] {
			t.Fatalf("entry %d = %+v", i, e)
		}
	}
	newer, _, _ := h.Since("req", 3)
	if len(newer) != 2 || newer[0].N != 4 || newer[0].Text != "積木" {
		t.Fatalf("after 3 = %+v", newer)
	}

	tap.Piece(llm.Piece{Kind: llm.PieceText, Text: "{}"})
	tap.End(llm.Response{Usage: llm.Usage{InputTokens: 10, OutputTokens: 3}}, nil)
	if _, running, _ := h.Since("req", 0); running {
		t.Fatal("still running after the end")
	}
	if len(kept) != 1 {
		t.Fatalf("%d kept", len(kept))
	}
	tr := kept[0]
	if tr.Subject != "req" || tr.Task != llm.TaskPlan || tr.Usage.OutputTokens != 3 || tr.End.IsZero() {
		t.Fatalf("transcript = %+v", tr)
	}
	// call, sent, thinking (joined), raw only, text, done.
	if len(tr.Entries) != 6 || tr.Entries[2].Text != "先看積木" || tr.Entries[2].Raw != "{\"a\":1}\n{\"a\":2}" || tr.Entries[5].Kind != llm.PieceDone {
		t.Fatalf("entries = %+v", tr.Entries)
	}
	for _, e := range tr.Entries {
		if e.N != 0 {
			t.Fatalf("a kept entry has a number: %+v", e)
		}
	}

	// A failed call ends with its error; pieces before a Begin start a call.
	other := base.(llm.Forker).Fork()
	other.Piece(llm.Piece{Kind: llm.PieceText, Text: "hi"})
	other.End(llm.Response{}, errors.New("額度不足"))
	if len(kept) != 2 || kept[1].Error != "額度不足" || kept[1].Call == tr.Call {
		t.Fatalf("second = %+v", kept[1])
	}
	last, _, calls := h.Since("req", 7)
	if len(last) != 3 || last[0].Kind != live.KindCall || last[2].Kind != llm.PieceError || len(calls) != 2 {
		t.Fatalf("second call entries = %+v", last)
	}
	if e, ok, _ := h.Since("nobody", 0); e != nil || ok {
		t.Fatal("an unknown subject has a tail")
	}
}

// Calls side by side on forks of one tap stay apart.
func TestForksKeepCallsApart(t *testing.T) {
	h := live.New()
	var kept []live.Transcript
	base := h.Tap("cs", "施工", func(tr live.Transcript) { kept = append(kept, tr) }).(llm.Forker)
	a, b := base.Fork(), base.Fork()
	a.Begin(llm.Call{Task: "a", Provider: "Claude Code"})
	b.Begin(llm.Call{Task: "b"})
	if e, _, _ := h.Since("cs", 0); e[0].Text != "施工 · Claude Code" {
		t.Fatalf("header = %q", e[0].Text)
	}
	a.Piece(llm.Piece{Kind: llm.PieceText, Text: "A"})
	b.Piece(llm.Piece{Kind: llm.PieceText, Text: "B"})
	b.End(llm.Response{}, nil)
	if _, running, _ := h.Since("cs", 0); !running {
		t.Fatal("a is still running")
	}
	a.End(llm.Response{}, nil)
	if len(kept) != 2 || kept[0].Task != "b" || kept[0].Entries[1].Text != "B" || kept[1].Entries[1].Text != "A" {
		t.Fatalf("kept = %+v", kept)
	}
}
