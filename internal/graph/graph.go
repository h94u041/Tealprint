// Package graph holds the typed graph: nodes and typed edges, plus layer
// computation. It has no knowledge of storage or events.
package graph

import (
	"fmt"
	"sort"
)

// Node is a vertex in the typed graph.
type Node struct {
	ID          string         `json:"id"`
	Type        string         `json:"type"`
	Attrs       map[string]any `json:"attrs"`
	Revision    int            `json:"revision"`
	Actor       string         `json:"actor"` // last actor to change the node
	CreatedBy   string         `json:"createdBy"`
	Provisional bool           `json:"provisional"`
	Removed     bool           `json:"removed,omitempty"`
}

// Block statuses. Leaves carry one of the first three; a block that contains
// other blocks gets its status derived from its leaves.
const (
	StatusConstructed = "constructed" // working code exists
	StatusPartial     = "partial"     // some of it is built; attrs.missing says what is not
	StatusPlanned     = "planned"     // blueprint only
)

// Edge is a typed, directed relation between two nodes.
type Edge struct {
	ID    string         `json:"id"`
	Type  string         `json:"type"`
	From  string         `json:"from"`
	To    string         `json:"to"`
	Attrs map[string]any `json:"attrs,omitempty"`
	// Actor drew it; anyone but the user (or the seed) makes it provisional
	// until the user confirms it (spec 5.5).
	Actor       string `json:"actor,omitempty"`
	Provisional bool   `json:"provisional,omitempty"`
}

// Graph is an in-memory graph. It is not safe for concurrent use; callers
// (the projection) serialize access.
type Graph struct {
	nodes map[string]*Node
	edges map[string]*Edge
}

// New returns an empty graph.
func New() *Graph {
	return &Graph{nodes: map[string]*Node{}, edges: map[string]*Edge{}}
}

// Node returns a live (not removed) node.
func (g *Graph) Node(id string) (*Node, bool) {
	n, ok := g.nodes[id]
	if !ok || n.Removed {
		return nil, false
	}
	return n, true
}

// Edge returns an edge by ID.
func (g *Graph) Edge(id string) (*Edge, bool) {
	e, ok := g.edges[id]
	return e, ok
}

// PutNode inserts or replaces a node.
func (g *Graph) PutNode(n *Node) { g.nodes[n.ID] = n }

// PutEdge inserts an edge. Both endpoints must exist.
func (g *Graph) PutEdge(e *Edge) error {
	if _, ok := g.Node(e.From); !ok {
		return fmt.Errorf("graph: edge %s: unknown from node %s", e.ID, e.From)
	}
	if _, ok := g.Node(e.To); !ok {
		return fmt.Errorf("graph: edge %s: unknown to node %s", e.ID, e.To)
	}
	g.edges[e.ID] = e
	return nil
}

// RemoveEdge deletes an edge.
func (g *Graph) RemoveEdge(id string) { delete(g.edges, id) }

// RemoveNode marks a node removed and drops its edges. The node record is kept
// so history and lineage can still refer to it.
func (g *Graph) RemoveNode(id string) {
	if n, ok := g.nodes[id]; ok {
		n.Removed = true
	}
	for eid, e := range g.edges {
		if e.From == id || e.To == id {
			delete(g.edges, eid)
		}
	}
}

// Nodes returns live nodes sorted by ID (UUIDv7, so roughly by creation time).
func (g *Graph) Nodes() []*Node {
	out := make([]*Node, 0, len(g.nodes))
	for _, n := range g.nodes {
		if !n.Removed {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Edges returns all edges sorted by ID.
func (g *Graph) Edges() []*Edge {
	out := make([]*Edge, 0, len(g.edges))
	for _, e := range g.edges {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Parents maps each block to the block that contains it.
func (g *Graph) Parents() map[string]string {
	out := map[string]string{}
	for _, e := range g.Edges() {
		if e.Type == "contains" {
			if _, taken := out[e.To]; !taken {
				out[e.To] = e.From
			}
		}
	}
	return out
}

// Top returns the outermost block containing id (id itself when it has no parent).
func Top(parents map[string]string, id string) string {
	seen := map[string]bool{}
	for {
		p, ok := parents[id]
		if !ok || seen[p] {
			return id
		}
		seen[id] = true
		id = p
	}
}

// Statuses returns the status of every block: a leaf's own status, or for a
// block with children, constructed when all leaves are constructed, planned
// when all are planned, and partial otherwise. A block with children that has
// code of its own (its own status) counts itself as one of the parts: a
// feature that exists with a dashed part still to build is partial.
func (g *Graph) Statuses() map[string]string {
	children := map[string][]string{}
	for child, parent := range g.Parents() {
		children[parent] = append(children[parent], child)
	}
	out := map[string]string{}
	var resolve func(id string, depth int) string
	resolve = func(id string, depth int) string {
		if s, ok := out[id]; ok {
			return s
		}
		kids := children[id]
		if len(kids) == 0 || depth > 64 {
			s := StatusPlanned
			if n, ok := g.Node(id); ok {
				if v, _ := n.Attrs["status"].(string); v != "" {
					s = v
				}
			}
			out[id] = s
			return s
		}
		parts := make([]string, 0, len(kids)+1)
		if n, ok := g.Node(id); ok {
			if v, _ := n.Attrs["status"].(string); v != "" {
				parts = append(parts, v)
			}
		}
		for _, k := range kids {
			parts = append(parts, resolve(k, depth+1))
		}
		built, planned := 0, 0
		for _, p := range parts {
			switch p {
			case StatusConstructed:
				built++
			case StatusPlanned:
				planned++
			}
		}
		s := StatusPartial
		if built == len(parts) {
			s = StatusConstructed
		} else if planned == len(parts) {
			s = StatusPlanned
		}
		out[id] = s
		return s
	}
	for _, n := range g.Nodes() {
		if n.Type == "Block" {
			resolve(n.ID, 0)
		}
	}
	return out
}

// Impact returns the blocks indirectly affected by changing the given blocks:
// every area that depends (directly or through others) on an affected block's
// area, excluding the affected areas themselves (spec 13.1: direct vs indirect).
func (g *Graph) Impact(changed []string) []string {
	parents := g.Parents()
	direct := map[string]bool{}
	for _, id := range changed {
		direct[Top(parents, id)] = true
	}
	dependents := map[string][]string{} // area -> areas that depend on it
	for _, e := range g.Edges() {
		if e.Type == "depends_on" {
			from, to := Top(parents, e.From), Top(parents, e.To)
			if from != to {
				dependents[to] = append(dependents[to], from)
			}
		}
	}
	seen := map[string]bool{}
	queue := make([]string, 0, len(direct))
	for a := range direct {
		queue = append(queue, a)
	}
	var out []string
	for len(queue) > 0 {
		a := queue[0]
		queue = queue[1:]
		for _, d := range dependents[a] {
			if !seen[d] && !direct[d] {
				seen[d] = true
				out = append(out, d)
				queue = append(queue, d)
			}
		}
	}
	sort.Strings(out)
	return out
}

// Layers computes the dependency depth of every live node along the given
// layering edge types: a node with no dependencies is layer 0, otherwise
// 1 + the highest layer among its dependencies (spec 13.1). Nodes on a cycle
// are reported in cyclic and placed at layer 0.
func (g *Graph) Layers(layering map[string]bool) (layers map[string]int, cyclic []string) {
	deps := map[string][]string{}
	for _, e := range g.edges {
		if layering[e.Type] {
			deps[e.From] = append(deps[e.From], e.To)
		}
	}

	const (
		unvisited = iota
		visiting
		done
	)
	state := map[string]int{}
	layers = map[string]int{}
	onCycle := map[string]bool{}

	var visit func(id string) int
	visit = func(id string) int {
		switch state[id] {
		case done:
			return layers[id]
		case visiting:
			onCycle[id] = true
			return 0
		}
		state[id] = visiting
		layer := 0
		for _, dep := range deps[id] {
			if l := visit(dep) + 1; l > layer {
				layer = l
			}
		}
		state[id] = done
		layers[id] = layer
		return layer
	}

	for _, n := range g.Nodes() {
		visit(n.ID)
	}
	for id := range onCycle {
		layers[id] = 0
		cyclic = append(cyclic, id)
	}
	sort.Strings(cyclic)
	return layers, cyclic
}
