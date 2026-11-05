// Package projection rebuilds the current graph from the event log. Everything
// it holds can be thrown away and rebuilt by replaying events.
package projection

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"sync"

	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/types"
)

// Domain event types handled by the graph projection.
const (
	NodeCreated        = "NodeCreated"
	NodeUpdated        = "NodeUpdated"
	NodeConfirmed      = "NodeConfirmed"
	NodeRemoved        = "NodeRemoved"
	EdgeCreated        = "EdgeCreated"
	EdgeRemoved        = "EdgeRemoved"
	EdgeConfirmed      = "EdgeConfirmed"
	CapabilitySwitched = "CapabilitySwitched"
)

// NodeCreatedPayload is the payload of NodeCreated.
type NodeCreatedPayload struct {
	ID    string         `json:"id"`
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs"`
}

// NodeUpdatedPayload merges Attrs into the node; a nil value deletes the key.
type NodeUpdatedPayload struct {
	ID    string         `json:"id"`
	Attrs map[string]any `json:"attrs"`
}

// NodeRefPayload is the payload of NodeConfirmed and NodeRemoved.
type NodeRefPayload struct {
	ID string `json:"id"`
}

// EdgeCreatedPayload is the payload of EdgeCreated.
type EdgeCreatedPayload struct {
	ID    string         `json:"id"`
	Type  string         `json:"type"`
	From  string         `json:"from"`
	To    string         `json:"to"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

// EdgeRefPayload is the payload of EdgeRemoved.
type EdgeRefPayload struct {
	ID string `json:"id"`
}

// CapabilitySwitchedPayload records which implementation is active for a kind.
type CapabilitySwitchedPayload struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// Projection is the in-memory view of the log. It is safe for concurrent use.
type Projection struct {
	mu           sync.RWMutex
	reg          *types.Registry
	g            *graph.Graph
	seq          int64
	hash         string
	capabilities map[string]string
}

// New returns an empty projection.
func New(reg *types.Registry) *Projection {
	return &Projection{reg: reg, g: graph.New(), capabilities: map[string]string{}}
}

// Rebuild replays the whole log into a fresh projection.
func Rebuild(ctx context.Context, reg *types.Registry, log events.Log) (*Projection, error) {
	p := New(reg)
	err := log.Read(ctx, 0, func(e events.Event) error { return p.Apply(e) })
	if err != nil {
		return nil, err
	}
	return p, nil
}

// Apply folds one event into the projection. Events must arrive in order.
func (p *Projection) Apply(e events.Event) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e.Seq != p.seq+1 {
		return fmt.Errorf("projection: expected seq %d, got %d", p.seq+1, e.Seq)
	}
	if e.Stream == events.StreamDomain {
		if err := p.applyDomain(e); err != nil {
			return fmt.Errorf("projection: seq %d (%s): %w", e.Seq, e.Type, err)
		}
	}
	p.seq, p.hash = e.Seq, e.Hash
	return nil
}

func (p *Projection) applyDomain(e events.Event) error {
	switch e.Type {
	case NodeCreated:
		var pl NodeCreatedPayload
		if err := json.Unmarshal(e.Payload, &pl); err != nil {
			return err
		}
		p.g.PutNode(&graph.Node{
			ID:          pl.ID,
			Type:        pl.Type,
			Attrs:       cloneAttrs(pl.Attrs),
			Revision:    1,
			Actor:       e.Actor,
			CreatedBy:   e.Actor,
			Provisional: isProvisional(e.Actor),
		})
	case NodeUpdated:
		var pl NodeUpdatedPayload
		if err := json.Unmarshal(e.Payload, &pl); err != nil {
			return err
		}
		n, ok := p.g.Node(pl.ID)
		if !ok {
			return fmt.Errorf("unknown node %s", pl.ID)
		}
		for k, v := range pl.Attrs {
			if v == nil {
				delete(n.Attrs, k)
			} else {
				n.Attrs[k] = v
			}
		}
		n.Revision++
		n.Actor = e.Actor
		n.Provisional = isProvisional(e.Actor)
	case NodeConfirmed:
		var pl NodeRefPayload
		if err := json.Unmarshal(e.Payload, &pl); err != nil {
			return err
		}
		n, ok := p.g.Node(pl.ID)
		if !ok {
			return fmt.Errorf("unknown node %s", pl.ID)
		}
		n.Provisional = false
		// Confirming a node confirms its relations to nodes already confirmed;
		// a line between two definite nodes stays provisional only when added later.
		for _, ed := range p.g.Edges() {
			if !ed.Provisional || (ed.From != n.ID && ed.To != n.ID) {
				continue
			}
			other := ed.To
			if other == n.ID {
				other = ed.From
			}
			if o, ok := p.g.Node(other); ok && !o.Provisional {
				ed.Provisional = false
			}
		}
	case NodeRemoved:
		var pl NodeRefPayload
		if err := json.Unmarshal(e.Payload, &pl); err != nil {
			return err
		}
		p.g.RemoveNode(pl.ID)
	case EdgeCreated:
		var pl EdgeCreatedPayload
		if err := json.Unmarshal(e.Payload, &pl); err != nil {
			return err
		}
		return p.g.PutEdge(&graph.Edge{ID: pl.ID, Type: pl.Type, From: pl.From, To: pl.To, Attrs: cloneAttrs(pl.Attrs), Actor: e.Actor, Provisional: isProvisional(e.Actor)})
	case EdgeRemoved:
		var pl EdgeRefPayload
		if err := json.Unmarshal(e.Payload, &pl); err != nil {
			return err
		}
		p.g.RemoveEdge(pl.ID)
	case EdgeConfirmed:
		var pl EdgeRefPayload
		if err := json.Unmarshal(e.Payload, &pl); err != nil {
			return err
		}
		if ed, ok := p.g.Edge(pl.ID); ok {
			ed.Provisional = false
		}
	case CapabilitySwitched:
		var pl CapabilitySwitchedPayload
		if err := json.Unmarshal(e.Payload, &pl); err != nil {
			return err
		}
		p.capabilities[pl.Kind] = pl.Name
	}
	// Unknown domain event types are ignored so newer logs stay readable.
	return nil
}

// Seq returns the last applied sequence number.
func (p *Projection) Seq() int64 {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.seq
}

// Read runs fn with read access to the graph and the current seq.
func (p *Projection) Read(fn func(g *graph.Graph, seq int64)) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	fn(p.g, p.seq)
}

// ActiveCapability returns the implementation chosen for a kind, if any.
func (p *Projection) ActiveCapability(kind string) (string, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	name, ok := p.capabilities[kind]
	return name, ok
}

// SkeletonNode is the first, smallest layer of progressive loading (spec 13.3).
type SkeletonNode struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Name        string `json:"name,omitempty"`
	Layer       int    `json:"layer"`
	Revision    int    `json:"revision"`
	Provisional bool   `json:"provisional"`
	Actor       string `json:"actor"`
	// Status is constructed, partial or planned; derived from the leaves for blocks with children.
	Status string `json:"status,omitempty"`
	// Missing lists what a partial block still lacks.
	Missing []string `json:"missing,omitempty"`
	// DocMismatch says how the feature does not conform to the working document yet.
	DocMismatch string `json:"docMismatch,omitempty"`
	// Parent is the block that contains this one.
	Parent string `json:"parent,omitempty"`
	// Position is a manually placed [x, z]; manual positions are never moved by layout.
	Position []float64 `json:"position,omitempty"`
	// Origin marks blocks TealPrint made for code that is not on the blueprint.
	Origin string `json:"origin,omitempty"`
	// Minimal: 檢視 found it cannot be unfolded further (spec 30).
	Minimal bool `json:"minimal,omitempty"`
	// Unfolded: 檢視 has unfolded it (spec 30).
	Unfolded bool `json:"unfolded,omitempty"`
}

// SkeletonEdge is an edge in the skeleton.
type SkeletonEdge struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	From string `json:"from"`
	To   string `json:"to"`
	// Provisional: made by the AI or TealPrint and not calibrated yet.
	Provisional bool `json:"provisional,omitempty"`
}

// Skeleton is a versioned snapshot of the graph structure.
type Skeleton struct {
	Seq    int64          `json:"seq"`
	Nodes  []SkeletonNode `json:"nodes"`
	Edges  []SkeletonEdge `json:"edges"`
	Cyclic []string       `json:"cyclic,omitempty"`
}

// Skeleton returns the skeleton layer at the current seq.
func (p *Projection) Skeleton() Skeleton {
	p.mu.RLock()
	defer p.mu.RUnlock()
	layers, cyclic := p.g.Layers(p.reg.LayeringEdges())
	statuses := p.g.Statuses()
	parents := p.g.Parents()
	s := Skeleton{Seq: p.seq, Nodes: []SkeletonNode{}, Edges: []SkeletonEdge{}, Cyclic: cyclic}
	for _, n := range p.g.Nodes() {
		name, _ := n.Attrs["name"].(string)
		origin, _ := n.Attrs["origin"].(string)
		s.Nodes = append(s.Nodes, SkeletonNode{
			ID: n.ID, Type: n.Type, Name: name, Layer: layers[n.ID],
			Revision: n.Revision, Provisional: n.Provisional, Actor: n.Actor,
			Status: statuses[n.ID], Missing: strings(n.Attrs["missing"]), Parent: parents[n.ID],
			DocMismatch: text(n.Attrs["docMismatch"]),
			Position:    position(n.Attrs["position"]), Origin: origin,
			Minimal: n.Attrs["granularity"] == "minimal", Unfolded: n.Attrs["unfold"] != nil,
		})
	}
	for _, e := range p.g.Edges() {
		s.Edges = append(s.Edges, SkeletonEdge{ID: e.ID, Type: e.Type, From: e.From, To: e.To, Provisional: e.Provisional})
	}
	return s
}

// NodeDetail is the detail layer for one node.
type NodeDetail struct {
	Seq      int64        `json:"seq"`
	Node     graph.Node   `json:"node"`
	Outgoing []graph.Edge `json:"outgoing"`
	Incoming []graph.Edge `json:"incoming"`
}

// Detail returns one node with its edges.
func (p *Projection) Detail(id string) (NodeDetail, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	n, ok := p.g.Node(id)
	if !ok {
		return NodeDetail{}, false
	}
	d := NodeDetail{Seq: p.seq, Node: *n, Outgoing: []graph.Edge{}, Incoming: []graph.Edge{}}
	d.Node.Attrs = cloneAttrs(n.Attrs)
	for _, e := range p.g.Edges() {
		if e.From == id {
			d.Outgoing = append(d.Outgoing, *e)
		}
		if e.To == id {
			d.Incoming = append(d.Incoming, *e)
		}
	}
	return d, true
}

// strings reads a list of strings stored in attrs.
func strings(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// position reads an [x, z] pair stored by the UI; anything else means "not placed".
func position(v any) []float64 {
	arr, ok := v.([]any)
	if !ok || len(arr) != 2 {
		return nil
	}
	x, okx := arr[0].(float64)
	z, okz := arr[1].(float64)
	if !okx || !okz {
		return nil
	}
	return []float64{x, z}
}

// isProvisional reports whether changes by actor need calibration by the user.
func isProvisional(actor string) bool {
	return actor != events.ActorUser && actor != events.ActorSeed
}

func cloneAttrs(a map[string]any) map[string]any {
	if a == nil {
		return map[string]any{}
	}
	return maps.Clone(a)
}

// text reads a string stored in attrs.
func text(v any) string { s, _ := v.(string); return s }

// firstLine is the first line of s, at most max characters.
func firstLine(s string, max int) string {
	for i, r := range s {
		if r == '\n' {
			s = s[:i]
			break
		}
	}
	if rs := []rune(s); len(rs) > max {
		return string(rs[:max-1]) + "…"
	}
	return s
}
