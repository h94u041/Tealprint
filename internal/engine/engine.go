// Package engine turns commands into events. It is the only write path into
// TealPrint's state: it validates commands against the current projection,
// appends the resulting events and folds them into the projection.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"tealprint/internal/capability"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

// Command types.
const (
	CreateNode       = "CreateNode"
	UpdateNode       = "UpdateNode"
	ConfirmNode      = "ConfirmNode"
	RemoveNode       = "RemoveNode"
	CreateEdge       = "CreateEdge"
	RemoveEdge       = "RemoveEdge"
	ConfirmEdge      = "ConfirmEdge"
	SwitchCapability = "SwitchCapability"
)

// Command is a request to change state. Commands that touch an existing node
// must carry the node revision the caller saw (optimistic concurrency).
type Command struct {
	Type             string          `json:"type"`
	ExpectedRevision int             `json:"expectedRevision,omitempty"`
	Payload          json.RawMessage `json:"payload"`
}

// ErrConflict means the caller acted on stale data and should refresh.
var ErrConflict = errors.New("engine: revision conflict")

// ErrForbidden means the actor may not run the command.
var ErrForbidden = errors.New("engine: forbidden")

// Guard decides whether actor may run a command on an existing node. attrs is
// the change for UpdateNode and nil otherwise. Policy rules plug in here so the
// engine itself stays generic. Errors should wrap ErrForbidden.
type Guard func(actor, command string, node *graph.Node, attrs map[string]any) error

// userOnlyConfirm is the rule used when no guard is set.
func userOnlyConfirm(actor, command string, _ *graph.Node, _ map[string]any) error {
	if (command == ConfirmNode || command == ConfirmEdge) && actor != events.ActorUser {
		return fmt.Errorf("%w: only the user can confirm", ErrForbidden)
	}
	return nil
}

// Engine serializes all writes.
type Engine struct {
	mu   sync.Mutex
	log  events.Log
	proj *projection.Projection
	reg  *types.Registry
	caps *capability.Registry

	subMu sync.Mutex
	wake  chan struct{}

	guard Guard
}

// SetGuard installs the policy guard. Call it before serving requests.
func (en *Engine) SetGuard(g Guard) { en.guard = g }

// New returns an engine over an already rebuilt projection.
func New(log events.Log, proj *projection.Projection, reg *types.Registry, caps *capability.Registry) *Engine {
	return &Engine{log: log, proj: proj, reg: reg, caps: caps, wake: make(chan struct{}), guard: userOnlyConfirm}
}

// Projection returns the read model.
func (en *Engine) Projection() *projection.Projection { return en.proj }

// Log returns the underlying event log.
func (en *Engine) Log() events.Log { return en.log }

// Changed returns a channel that is closed the next time new events are applied.
func (en *Engine) Changed() <-chan struct{} {
	en.subMu.Lock()
	defer en.subMu.Unlock()
	return en.wake
}

func (en *Engine) notify() {
	en.subMu.Lock()
	close(en.wake)
	en.wake = make(chan struct{})
	en.subMu.Unlock()
}

// Execute validates a batch of commands for actor and applies them atomically.
func (en *Engine) Execute(ctx context.Context, actor string, cmds []Command) ([]events.Event, error) {
	if len(cmds) == 0 {
		return nil, errors.New("engine: no commands")
	}
	en.mu.Lock()
	defer en.mu.Unlock()

	var drafts []events.Draft
	var verr error
	en.proj.Read(func(g *graph.Graph, _ int64) {
		b := batch{g: g, reg: en.reg, caps: en.caps, actor: actor, guard: en.guard, created: map[string]string{}, removedNodes: map[string]bool{}, removedEdges: map[string]bool{}, updated: map[string]*graph.Node{}}
		for i, c := range cmds {
			d, err := b.validate(c)
			if err != nil {
				verr = fmt.Errorf("command %d (%s): %w", i, c.Type, err)
				return
			}
			drafts = append(drafts, d)
		}
	})
	if verr != nil {
		return nil, verr
	}
	return en.appendAndApply(ctx, drafts)
}

// Record appends events that need no graph validation, such as builder actions
// on the action stream.
func (en *Engine) Record(ctx context.Context, drafts []events.Draft) ([]events.Event, error) {
	en.mu.Lock()
	defer en.mu.Unlock()
	return en.appendAndApply(ctx, drafts)
}

func (en *Engine) appendAndApply(ctx context.Context, drafts []events.Draft) ([]events.Event, error) {
	sealed, err := en.log.Append(ctx, drafts)
	if err != nil {
		return nil, err
	}
	for _, e := range sealed {
		if err := en.proj.Apply(e); err != nil {
			// The log is the source of truth; a projection bug must not lose data.
			return sealed, fmt.Errorf("engine: events stored but projection failed, restart rebuilds it: %w", err)
		}
	}
	en.notify()
	return sealed, nil
}

// batch validates commands against the graph plus nodes created earlier in the same batch.
type batch struct {
	g       *graph.Graph
	reg     *types.Registry
	caps    *capability.Registry
	actor   string
	guard   Guard
	created map[string]string // node id -> type
	// Removals earlier in the same batch, so later commands see them.
	removedNodes map[string]bool
	removedEdges map[string]bool
	// Nodes changed earlier in the same batch, as they will be after it.
	updated map[string]*graph.Node
}

func (b *batch) nodeType(id string) (string, bool) {
	if b.removedNodes[id] {
		return "", false
	}
	if t, ok := b.created[id]; ok {
		return t, true
	}
	if n, ok := b.g.Node(id); ok {
		return n.Type, true
	}
	return "", false
}

func (b *batch) existing(id string, expected int) (*graph.Node, error) {
	n, ok := b.g.Node(id)
	if u, changed := b.updated[id]; changed {
		n = u
	}
	if !ok || b.removedNodes[id] {
		return nil, fmt.Errorf("unknown node %s", id)
	}
	if expected != n.Revision {
		return nil, fmt.Errorf("%w: node %s is at revision %d, command expected %d", ErrConflict, id, n.Revision, expected)
	}
	return n, nil
}

func (b *batch) validate(c Command) (events.Draft, error) {
	d := events.Draft{ID: ids.New(), Actor: b.actor, Stream: events.StreamDomain}
	switch c.Type {
	case CreateNode:
		var p projection.NodeCreatedPayload
		if err := json.Unmarshal(c.Payload, &p); err != nil {
			return d, err
		}
		if _, ok := b.reg.Node(p.Type); !ok {
			return d, fmt.Errorf("unknown node type %q", p.Type)
		}
		if p.ID == "" {
			p.ID = ids.New()
		}
		if _, exists := b.nodeType(p.ID); exists {
			return d, fmt.Errorf("node %s already exists", p.ID)
		}
		b.created[p.ID] = p.Type
		return withPayload(d, projection.NodeCreated, p)

	case UpdateNode:
		var p projection.NodeUpdatedPayload
		if err := json.Unmarshal(c.Payload, &p); err != nil {
			return d, err
		}
		n, err := b.existing(p.ID, c.ExpectedRevision)
		if err != nil {
			return d, err
		}
		if err := b.guard(b.actor, UpdateNode, n, p.Attrs); err != nil {
			return d, err
		}
		next := clone(n)
		for k, v := range p.Attrs {
			if v == nil {
				delete(next.Attrs, k)
			} else {
				next.Attrs[k] = normalize(v)
			}
		}
		next.Revision++
		b.updated[p.ID] = next
		return withPayload(d, projection.NodeUpdated, p)

	case ConfirmNode:
		var p projection.NodeRefPayload
		if err := json.Unmarshal(c.Payload, &p); err != nil {
			return d, err
		}
		n, err := b.existing(p.ID, c.ExpectedRevision)
		if err != nil {
			return d, err
		}
		// Only the user can calibrate provisional changes (spec 5.5), unless the policy says otherwise.
		if err := b.guard(b.actor, ConfirmNode, n, nil); err != nil {
			return d, err
		}
		next := clone(n)
		next.Provisional = false
		b.updated[p.ID] = next
		return withPayload(d, projection.NodeConfirmed, p)

	case RemoveNode:
		var p projection.NodeRefPayload
		if err := json.Unmarshal(c.Payload, &p); err != nil {
			return d, err
		}
		n, err := b.existing(p.ID, c.ExpectedRevision)
		if err != nil {
			return d, err
		}
		if err := b.guard(b.actor, RemoveNode, n, nil); err != nil {
			return d, err
		}
		b.removedNodes[p.ID] = true
		for _, e := range b.g.Edges() {
			if e.From == p.ID || e.To == p.ID {
				b.removedEdges[e.ID] = true
			}
		}
		return withPayload(d, projection.NodeRemoved, p)

	case CreateEdge:
		var p projection.EdgeCreatedPayload
		if err := json.Unmarshal(c.Payload, &p); err != nil {
			return d, err
		}
		fromType, ok := b.nodeType(p.From)
		if !ok {
			return d, fmt.Errorf("unknown from node %s", p.From)
		}
		toType, ok := b.nodeType(p.To)
		if !ok {
			return d, fmt.Errorf("unknown to node %s", p.To)
		}
		if err := b.reg.CheckEdge(p.Type, fromType, toType); err != nil {
			return d, err
		}
		if p.ID == "" {
			p.ID = ids.New()
		}
		return withPayload(d, projection.EdgeCreated, p)

	case RemoveEdge:
		var p projection.EdgeRefPayload
		if err := json.Unmarshal(c.Payload, &p); err != nil {
			return d, err
		}
		if _, ok := b.g.Edge(p.ID); !ok || b.removedEdges[p.ID] {
			return d, fmt.Errorf("unknown edge %s", p.ID)
		}
		b.removedEdges[p.ID] = true
		return withPayload(d, projection.EdgeRemoved, p)

	case ConfirmEdge:
		var p projection.EdgeRefPayload
		if err := json.Unmarshal(c.Payload, &p); err != nil {
			return d, err
		}
		if _, ok := b.g.Edge(p.ID); !ok || b.removedEdges[p.ID] {
			return d, fmt.Errorf("unknown edge %s", p.ID)
		}
		// Only the user calibrates (spec 5.5).
		if err := b.guard(b.actor, ConfirmEdge, nil, nil); err != nil {
			return d, err
		}
		return withPayload(d, projection.EdgeConfirmed, p)

	case SwitchCapability:
		var p projection.CapabilitySwitchedPayload
		if err := json.Unmarshal(c.Payload, &p); err != nil {
			return d, err
		}
		if _, err := b.caps.Get(p.Kind, p.Name); err != nil {
			return d, err
		}
		return withPayload(d, projection.CapabilitySwitched, p)
	}
	return d, fmt.Errorf("unknown command type %q", c.Type)
}

func clone(n *graph.Node) *graph.Node {
	c := *n
	c.Attrs = make(map[string]any, len(n.Attrs))
	for k, v := range n.Attrs {
		c.Attrs[k] = v
	}
	return &c
}

// normalize gives a value the shape it will have after the event round trip
// (numbers become float64, lists []any), so guards see what the projection will.
func normalize(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if json.Unmarshal(raw, &out) != nil {
		return v
	}
	return out
}

func withPayload(d events.Draft, typ string, payload any) (events.Draft, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return d, err
	}
	d.Type = typ
	d.Payload = raw
	return d, nil
}
