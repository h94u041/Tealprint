package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/h94u041/tig"

	"tealprint/internal/docs"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/plan"
)

// ErrStalePins stops a construction from starting on words that have changed:
// someone has to say what to do about it.
var ErrStalePins = errors.New("施工依據的文句改過了")

// Why a pin no longer holds.
const (
	PinEdited     = "edited"
	PinRejected   = "rejected"
	PinDeprecated = "deprecated"
	PinSuperseded = "superseded"
	PinGone       = "gone"
	PinBaseGone   = "base_gone"
)

// StalePin is something a construction stands on that no longer says what it
// said when it was planned.
type StalePin struct {
	Ref string `json:"ref"`
	Was string `json:"was"`
	Now string `json:"now,omitempty"`
	Why string `json:"why"`
}

// StalePins compares a construction's pins with the documents and the ledger as
// they are now. It writes nothing: an edit nobody has synced yet shows here too.
func StalePins(ctx context.Context, p Project, csID string) ([]StalePin, error) {
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return nil, err
	}
	var out []StalePin
	if goal, gone := baseGone(p, cs); gone {
		out = append(out, StalePin{Ref: plan.BaseOf(cs).On, Was: goal, Why: PinBaseGone})
	}
	pins := list(cs.Attrs["pins"])
	if len(pins) == 0 || !p.Joined() {
		return out, nil
	}
	repo := p.Tig()
	a, err := repo.Analyze(ctx, "")
	if err != nil {
		return nil, err
	}
	l, err := repo.Ledger(ctx)
	if err != nil {
		return nil, err
	}
	rel := a.Relations(ctx)
	for _, pin := range pins {
		was := StalePin{Ref: str(pin["ref"]), Was: str(pin["text"])}
		short := str(pin["intent"])
		if short == "" {
			if !hasLine(rel, str(pin["line"]), str(pin["text"])) {
				was.Why = PinGone
				out = append(out, was)
			}
			continue
		}
		revision, _ := pin["revision"].(float64)
		it, err := l.Intent(short)
		if err != nil {
			was.Why = PinGone
			out = append(out, was)
			continue
		}
		line := lineOfIntent(rel, it.Short)
		switch {
		case it.State == tig.IntentRejected:
			was.Why = PinRejected
		case it.State == tig.IntentDeprecated:
			was.Why = PinDeprecated
		case it.State == tig.IntentSuperseded:
			was.Why = PinSuperseded
		case line == nil:
			was.Why = PinGone
		case line.Unsynced:
			was.Why, was.Now = PinEdited, line.Text
		case it.Revision > int(revision):
			was.Why, was.Now = PinEdited, it.Text
		default:
			continue
		}
		out = append(out, was)
	}
	return out, nil
}

// hasLine reports whether a line with these words is still in the documents.
func hasLine(rel *tig.Relations, hash, text string) bool {
	for _, s := range rel.Sentences {
		if (hash != "" && s.Hash == hash) || s.Text == text {
			return true
		}
	}
	return false
}

// lineOfIntent is the line an intent is on now.
func lineOfIntent(rel *tig.Relations, short string) *tig.Sentence {
	for i := range rel.Sentences {
		for _, it := range rel.Sentences[i].Intents {
			if it.Short == short {
				return &rel.Sentences[i]
			}
		}
	}
	return nil
}

// StaleWords says in the user's words what has changed.
func StaleWords(stale []StalePin) string {
	var b strings.Builder
	for _, s := range stale {
		switch s.Why {
		case PinEdited:
			fmt.Fprintf(&b, "\n- 「%s」改成了「%s」", s.Was, s.Now)
		case PinRejected:
			fmt.Fprintf(&b, "\n- 「%s」被否決了", s.Was)
		case PinDeprecated:
			fmt.Fprintf(&b, "\n- 「%s」已經不用了", s.Was)
		case PinSuperseded:
			fmt.Fprintf(&b, "\n- 「%s」被新的意圖取代了", s.Was)
		case PinBaseGone:
			fmt.Fprintf(&b, "\n- 這次接在「%s」上，它被撤回了", s.Was)
		default:
			fmt.Fprintf(&b, "\n- 「%s」已經不在文檔裡了", s.Was)
		}
	}
	return b.String()
}

// Repin puts a construction on what the documents say now: edits become versions
// first, then the set is worked out again from where it started.
func Repin(ctx context.Context, p Project, csID, actor, reason string) error {
	if _, err := SyncLines(ctx, p, actor, "文檔改過，換上新的行標記"); err != nil {
		return err
	}
	ForgetPicture(p)
	pic, rel := PictureOf(ctx, p)
	if rel == nil {
		return errors.New("讀不到文檔與程式的關聯")
	}
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return err
	}
	var seeds tig.SetInput
	if raw, err := json.Marshal(cs.Attrs["seeds"]); err == nil {
		json.Unmarshal(raw, &seeds)
	}
	set := rel.Set(seeds)
	pins := plan.PinsOf(set)
	for _, s := range list(cs.Attrs["newSentences"]) {
		pins = append(pins, pinsOfWritten(rel, str(s["text"]))...)
	}
	degree := ""
	if items := list(cs.Attrs["items"]); len(items) > 0 {
		degree = str(items[0]["degree"])
	}
	attrs := map[string]any{
		"set": set, "seeds": plan.WithIntents(seeds, set), "pins": pins, "items": plan.ItemsOf(pic, set, degree, str(cs.Attrs["goal"])),
		"held": "", "repinned": reason,
	}
	if _, gone := baseGone(p, cs); gone {
		attrs["base"] = plan.Base{Kind: plan.BaseAccepted, Why: "原本接的施工被撤回了"}
	}
	_, err = p.Engine.Execute(ctx, actor, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": attrs})})
	return err
}

// RepinSmooth is 暢通 going on with the new words, and saying that it did.
func RepinSmooth(ctx context.Context, p Project, csID string, stale []StalePin) error {
	if err := Repin(ctx, p, csID, events.ActorTealPrint, "暢通模式照現在的文檔施工"); err != nil {
		return err
	}
	text := "施工依據的文句改過了：" + StaleWords(stale)
	if err := RecordDecision(ctx, p.Engine, DecisionAsk{Point: PointAsk, ChangeSet: csID, Text: text}, Decision{
		Answer: AnswerPinNow, Reason: "暢通模式不會停下來問；照現在的文檔施工。",
	}); err != nil {
		return err
	}
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return err
	}
	_, err = p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{
		"notice": "暢通模式：" + text + "\n照現在的文檔施工。",
	}})})
	return err
}

// AnswerPinNow goes on with what the documents say now.
const AnswerPinNow = "照現在的文檔施工"

// pinsOfWritten is the versions of the intents on a line just written.
func pinsOfWritten(rel *tig.Relations, text string) []plan.Pin {
	for _, s := range rel.Sentences {
		if s.Text != text {
			continue
		}
		return plan.PinsOf(tig.Set{Sentences: []tig.Sentence{s}})
	}
	return nil
}

// pinWritten pins the intents an approval has just created.
func pinWritten(ctx context.Context, p Project, csID string, add []docs.Sentence) error {
	if !p.Joined() {
		return nil
	}
	rel := Relations(ctx, p)
	if rel == nil {
		return nil
	}
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return err
	}
	pins := list(cs.Attrs["pins"])
	var more []plan.Pin
	for _, s := range add {
		more = append(more, pinsOfWritten(rel, s.Text)...)
	}
	all := make([]any, 0, len(pins)+len(more))
	seen := map[string]bool{}
	for _, pin := range pins {
		seen[str(pin["ref"])] = true
		all = append(all, pin)
	}
	for _, pin := range more {
		if !seen[pin.Ref] {
			seen[pin.Ref] = true
			all = append(all, pin)
		}
	}
	_, err = p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": map[string]any{"pins": all}})})
	return err
}
