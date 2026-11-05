package build

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/policy"
)

// Focus (spec 5.4): the blocks you are paying attention to now. Every act of
// attention is a FocusTouched event — a construction finishing, opening a
// block, talking in its conversation, a manual setting, putting it in Focus
// yourself. A block's score is the sum of its touches' weights, each faded by
// FocusDecay for every act of attention after it, so the Focus follows what
// you do and nothing stays in it unless you keep coming back (F1–F5). Time
// alone does not fade it: when you do not use TealPrint, nothing changes.

// Kinds of attention.
const (
	TouchBuilt   = "built"   // a construction finished on it
	TouchOpen    = "open"    // you opened it
	TouchChat    = "chat"    // you said something in its conversation
	TouchSetting = "setting" // a manual setting: parameter, mark, label, conformance
	TouchPin     = "pin"     // you put it in Focus
	TouchRemove  = "remove"  // you took it out of Focus
)

// Weights of attention 【提議】.
var touchWeight = map[string]float64{TouchBuilt: 1.0, TouchOpen: 0.5, TouchChat: 1.0, TouchSetting: 1.5, TouchPin: 3.0}

// How the Focus fades, and the score that keeps a block in it.
const (
	FocusDecay     = 0.8
	FocusThreshold = 0.5
)

// TouchFocus records an act of attention on blocks.
func TouchFocus(ctx context.Context, en *engine.Engine, actor, kind string, blocks []string) error {
	if _, ok := touchWeight[kind]; !ok && kind != TouchRemove {
		return fmt.Errorf("%w：不認得的關注種類 %s", ErrResolution, kind)
	}
	if len(blocks) == 0 {
		return nil
	}
	raw, _ := json.Marshal(map[string]any{"kind": kind, "blocks": blocks})
	_, err := en.Record(ctx, []events.Draft{{ID: ids.New(), Type: "FocusTouched", Stream: events.StreamAction, Actor: actor, Payload: raw}})
	return err
}

// FocusScores are the blocks' attention scores now.
func FocusScores(ctx context.Context, log events.Log) (map[string]float64, error) {
	scores := map[string]float64{}
	err := log.Read(ctx, 0, func(e events.Event) error {
		if e.Type != "FocusTouched" {
			return nil
		}
		var f struct {
			Kind   string   `json:"kind"`
			Blocks []string `json:"blocks"`
		}
		if json.Unmarshal(e.Payload, &f) != nil {
			return nil
		}
		// Every act of attention fades what came before it.
		for b := range scores {
			scores[b] *= FocusDecay
		}
		for _, b := range f.Blocks {
			if f.Kind == TouchRemove {
				scores[b] = 0
				continue
			}
			scores[b] += touchWeight[f.Kind]
		}
		return nil
	})
	for b, s := range scores {
		if s < 0.01 {
			delete(scores, b)
		} else {
			scores[b] = math.Round(s*100) / 100
		}
	}
	return scores, err
}

// FocusOf is the Focus: blocks scoring at least FocusThreshold.
func FocusOf(scores map[string]float64) map[string]bool {
	out := map[string]bool{}
	for b, s := range scores {
		if s >= FocusThreshold {
			out[b] = true
		}
	}
	return out
}

// FocusList is the Focus as the picture has it now, highest score first.
func FocusList(ctx context.Context, p Project) ([]FocusEntry, error) {
	scores, err := FocusScores(ctx, p.Engine.Log())
	if err != nil {
		return nil, err
	}
	pic, _ := PictureOf(ctx, p)
	out := []FocusEntry{}
	for b := range FocusOf(scores) {
		if _, ok := pic.Block(b); ok {
			out = append(out, FocusEntry{Block: b, Score: scores[b]})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Block < out[j].Block
	})
	return out, nil
}

// FocusEntry is one block in Focus with its score.
type FocusEntry struct {
	Block string  `json:"block"`
	Score float64 `json:"score"`
}

// TouchesFocus reports whether a proposal's set reaches a block in Focus.
func TouchesFocus(ctx context.Context, p Project, focus map[string]bool, cs *graph.Node) bool {
	for _, it := range list(cs.Attrs["items"]) {
		if focus[str(it["block"])] {
			return true
		}
	}
	pic, _ := PictureOf(ctx, p)
	for _, f := range setFiles(cs) {
		for _, b := range pic.Of("", f) {
			if focus[b.ID] {
				return true
			}
		}
	}
	return false
}

// Stricter is one level stricter (a change touching the Focus, F6).
func Stricter(l policy.Level) policy.Level {
	if l == policy.AlwaysLocked {
		return l
	}
	if r := rank(l); r < len(order)-1 {
		return order[r+1]
	}
	return policy.Always
}
