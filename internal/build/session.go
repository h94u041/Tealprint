package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/llm"
)

// A construction is a working session, like a Claude Code session: the user
// can talk to the builder while it works, change how hard it thinks (effort)
// or which model it uses, answer its questions, and stop it. Everything said
// and done is on the record, which is also what the conversation view shows.

// Efforts are the thinking levels a session can use.
var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

// session is one running construction's live controls.
type session struct {
	mu     sync.Mutex
	inbox  []llm.Message
	effort string
	model  string
}

func (r *Runner) sessionOf(csID string) *session {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions == nil {
		r.sessions = map[string]*session{}
	}
	return r.sessions[csID]
}

func (r *Runner) openSession(csID, effort, model string) *session {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions == nil {
		r.sessions = map[string]*session{}
	}
	s := &session{effort: effort, model: model}
	r.sessions[csID] = s
	return s
}

func (r *Runner) closeSession(csID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sessions, csID)
}

// ErrNotRunning means the construction is not running (nothing to talk to).
var ErrNotRunning = errors.New("這個提案沒有在施工")

func (r *Runner) running(projectID, csID string) (*session, error) {
	if !r.Building(projectID, csID) {
		return nil, ErrNotRunning
	}
	s := r.sessionOf(csID)
	if s == nil {
		return nil, ErrNotRunning
	}
	return s, nil
}

// storeImages keeps pictures as objects and returns their records.
func storeImages(ctx context.Context, p Project, images []llm.Image) []map[string]string {
	var out []map[string]string
	for i := range images {
		if images[i].Object == "" {
			if h, err := p.Objects.PutObject(ctx, images[i].Data); err == nil {
				images[i].Object = h
			}
		}
		out = append(out, map[string]string{"object": images[i].Object, "mediaType": images[i].MediaType})
	}
	return out
}

// Say is the user talking to the builder while it works: the builder reads it
// on its next turn.
func (r *Runner) Say(ctx context.Context, p Project, csID, text string, images []llm.Image) error {
	s, err := r.running(p.ID, csID)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(map[string]any{"changeSet": csID, "text": text, "images": storeImages(ctx, p, images)})
	if _, err := p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "UserSaid", Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw}}); err != nil {
		return err
	}
	s.mu.Lock()
	s.inbox = append(s.inbox, llm.Message{Role: "user", Text: text, Images: images})
	s.mu.Unlock()
	return nil
}

// Tune changes how hard the builder thinks or which model it uses, from its
// next turn. Before construction it sets what the construction starts with.
func Tune(ctx context.Context, r *Runner, p Project, csID, effort, model string) error {
	if effort != "" {
		ok := false
		for _, e := range Efforts {
			ok = ok || e == effort
		}
		if !ok {
			return fmt.Errorf("%w：effort 只能是 low、medium、high、xhigh、max", ErrResolution)
		}
	}
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return err
	}
	attrs := map[string]any{}
	if effort != "" {
		attrs["effort"] = effort
	}
	if model != "" {
		attrs["model"] = model
	}
	if len(attrs) == 0 {
		return nil
	}
	if _, err := p.Engine.Execute(ctx, events.ActorUser, []engine.Command{command(engine.UpdateNode, cs.Revision, map[string]any{"id": csID, "attrs": attrs})}); err != nil {
		return err
	}
	if s, err := r.running(p.ID, csID); err == nil {
		s.mu.Lock()
		if effort != "" {
			s.effort = effort
		}
		if model != "" {
			s.model = model
		}
		s.mu.Unlock()
	}
	raw, _ := json.Marshal(map[string]any{"changeSet": csID, "effort": effort, "model": model})
	_, err = p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "SessionTuned", Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw}})
	return err
}

// Ask is a question the builder puts to the user, with options; it waits for
// the answer (Question style).
type Ask struct {
	Text    string   `json:"text"`
	Options []string `json:"options"`
}

func (r *Runner) ask(ctx context.Context, p Project, csID string, q Ask) (string, error) {
	qid := ids.New()
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{
		command(engine.CreateNode, 0, map[string]any{"id": qid, "type": "Question", "attrs": map[string]any{
			"kind": "ask", "changeSet": csID, "text": q.Text, "options": q.Options, "status": "open",
		}}),
		command(engine.CreateEdge, 0, map[string]any{"type": "asks_about", "from": qid, "to": csID}),
	}); err != nil {
		return "", err
	}
	if d, ok := DecideQuestion(ctx, p, PointAsk, qid); ok {
		r.progress(ctx, p, csID, "ask", 0.5, "暢通模式：AI 回答了施工者的問題「"+q.Text+"」："+d.Answer)
	} else {
		r.progress(ctx, p, csID, "ask", 0.5, "施工者在等你回答："+q.Text)
	}
	answer := waitAnswer(ctx, p.Engine, qid)
	if answer == "" {
		return "", ErrStopped
	}
	return answer, nil
}

// recordUsage keeps one model call's tokens and estimated price.
func (r *Runner) recordUsage(ctx context.Context, p Project, csID, model, billing string, u llm.Usage) {
	cost, known := llm.Cost(model, u)
	if billing == llm.BillingSubscription {
		cost, known = 0, true // the subscription paid; no API price applies
	}
	raw, _ := json.Marshal(map[string]any{"changeSet": csID, "task": llm.TaskBuild, "model": model, "usage": u, "cost": cost, "priced": known, "billing": billing})
	p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "LLMUsage", Stream: events.StreamAction, Actor: events.ActorTealPrint, Payload: raw}})
}

// Usage sums the model calls of a construction (its planning included) or,
// with csID "", of the whole project.
type Usage struct {
	Calls   int       `json:"calls"`
	Tokens  llm.Usage `json:"tokens"`
	Cost    float64   `json:"cost"`
	Unknown int       `json:"unknown"` // calls whose model has no price
	// Subscription counts calls a Claude subscription paid for (through Claude Code).
	Subscription int                `json:"subscription"`
	ByModel      map[string]float64 `json:"byModel"`
	// Total is every token (input, output and cache); ByModelTokens the same per model.
	Total         int64            `json:"total"`
	ByModelTokens map[string]int64 `json:"byModelTokens"`
}

// SumUsage reads the record and adds up usage.
func SumUsage(ctx context.Context, p Project, csID string) (Usage, error) {
	u := Usage{ByModel: map[string]float64{}, ByModelTokens: map[string]int64{}}
	request := ""
	if csID != "" {
		if cs, ok := p.Engine.Projection().Detail(csID); ok {
			request = str(cs.Node.Attrs["request"])
		}
	}
	err := p.Engine.Log().Read(ctx, 0, func(e events.Event) error {
		if e.Type != "LLMUsage" && e.Type != "LLMCalled" {
			return nil
		}
		var f struct {
			ChangeSet string    `json:"changeSet"`
			Request   string    `json:"request"`
			Model     string    `json:"model"`
			Usage     llm.Usage `json:"usage"`
			Billing   string    `json:"billing"`
		}
		if json.Unmarshal(e.Payload, &f) != nil {
			return nil
		}
		if csID != "" && f.ChangeSet != csID && (request == "" || f.Request != request) {
			return nil
		}
		u.Calls++
		u.Tokens.InputTokens += f.Usage.InputTokens
		u.Tokens.OutputTokens += f.Usage.OutputTokens
		u.Tokens.CacheRead += f.Usage.CacheRead
		u.Tokens.CacheWrite += f.Usage.CacheWrite
		all := f.Usage.InputTokens + f.Usage.OutputTokens + f.Usage.CacheRead + f.Usage.CacheWrite
		u.Total += all
		u.ByModelTokens[f.Model] += all
		if f.Billing == llm.BillingSubscription {
			u.Subscription++ // paid by the subscription: no API price
			return nil
		}
		cost, known := llm.Cost(f.Model, f.Usage)
		if !known {
			u.Unknown++
		}
		u.Cost += cost
		u.ByModel[f.Model] += cost
		return nil
	})
	return u, err
}

// converse is the Converse of a construction's job: a conversation of its
// own (item 3). On the block's or the project's conversation every step read
// that conversation's whole history again — in orgtree 370,000 tokens a
// step. What it built still reaches them: their next turn brings its result.
func (r *Runner) converse(p Project, csID string) func(llm.Completer) llm.Completer {
	if r.Converse == nil {
		return nil
	}
	return func(inner llm.Completer) llm.Completer { return r.Converse(p, ConstructionObject(csID), inner) }
}

// constructionPrefix marks a construction's own conversation among the objects
// conversations are kept for (blocks; "" the project).
const constructionPrefix = "施工:"

// ConstructionObject is the conversation object of a construction.
func ConstructionObject(csID string) string { return constructionPrefix + csID }

// ConstructionOf is the ChangeSet a conversation object is the construction
// of, or "" when it is a block's or the project's.
func ConstructionOf(object string) string {
	id, ok := strings.CutPrefix(object, constructionPrefix)
	if !ok {
		return ""
	}
	return id
}

// Object is what a ChangeSet is about: the one block its items work on, or
// "" (the project) when it works on several or none.
func Object(g *graph.Graph, csID string) string {
	n, ok := g.Node(csID)
	if !ok {
		return ""
	}
	seen := map[string]bool{}
	items, _ := n.Attrs["items"].([]any)
	for _, raw := range items {
		if it, ok := raw.(map[string]any); ok && str(it["block"]) != "" {
			seen[str(it["block"])] = true
		}
	}
	if len(seen) != 1 {
		return ""
	}
	for b := range seen {
		return b
	}
	return ""
}
