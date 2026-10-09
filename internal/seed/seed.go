// Package seed keeps TealPrint's own blueprint (blueprint.go) in the project,
// so TealPrint manages itself from M0 on. Plan computes the commands that bring
// any project state to the current blueprint: on an empty project it creates
// everything; on an existing one it only changes what the blueprint owns and
// never touches the user's own settings, such as manual positions.
package seed

import (
	"encoding/json"
	"reflect"
	"sort"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
)

// managedAttrs are the attributes the blueprint owns. Anything else on a node,
// such as "position", belongs to the user.
var managedAttrs = []string{"key", "name", "description", "status", "missing", "spec", "path", "resolver", "meaning", "docMismatch"}

var managedEdges = map[string]bool{"contains": true, "depends_on": true, "binds": true, "shares": true}

type nodeSpec struct {
	key   string
	typ   string
	attrs map[string]any
}

type edgeSpec struct {
	typ, from, to string // from/to are node keys
	attrs         map[string]any
}

func (e edgeSpec) id() string { return e.typ + "|" + e.from + "|" + e.to }

// desired returns the blueprint as keyed nodes and edges.
func desired() ([]nodeSpec, []edgeSpec) {
	var nodes []nodeSpec
	var edges []edgeSpec
	artifacts := map[string]bool{}
	artifact := func(path string) string {
		key := "artifact:" + path
		if !artifacts[path] {
			artifacts[path] = true
			nodes = append(nodes, nodeSpec{key, "Artifact", map[string]any{"name": path, "path": path, "resolver": "gocode"}})
		}
		return key
	}
	for _, a := range areas {
		ak := "block:" + a.key
		nodes = append(nodes, nodeSpec{ak, "Block", map[string]any{"name": a.name, "description": a.description}})
		for _, d := range a.deps {
			var attrs map[string]any
			if d.via != "" {
				attrs = map[string]any{"via": d.via}
			}
			edges = append(edges, edgeSpec{"depends_on", ak, "block:" + d.to, attrs})
		}
		for _, l := range a.leaves {
			lk := ak + "." + l.key
			// Code makes it exist; without code it is dashed (spec 9).
			status := graph.StatusPlanned
			if len(l.binds)+len(l.shares) > 0 {
				status = graph.StatusConstructed
			}
			attrs := map[string]any{"name": l.name, "description": l.description, "status": status, "spec": l.spec}
			if l.mismatch != "" {
				attrs["docMismatch"] = l.mismatch
			}
			nodes = append(nodes, nodeSpec{lk, "Block", attrs})
			edges = append(edges, edgeSpec{"contains", ak, lk, nil})
			// What it still lacks: dashed blocks inside it, each one can be built.
			for _, todo := range l.todo {
				tk := lk + "/" + todo
				nodes = append(nodes, nodeSpec{tk, "Block", map[string]any{
					"name": todo, "description": "「" + l.name + "」還沒做的部分", "status": graph.StatusPlanned, "spec": l.spec,
				}})
				edges = append(edges, edgeSpec{"contains", lk, tk, nil})
			}
			for _, p := range l.binds {
				edges = append(edges, edgeSpec{"binds", lk, artifact(p), nil})
			}
			for _, p := range l.shares {
				edges = append(edges, edgeSpec{"shares", lk, artifact(p), nil})
			}
		}
	}
	for _, d := range definitions {
		nodes = append(nodes, nodeSpec{"definition:" + d.term, "Definition", map[string]any{"name": d.term, "meaning": d.meaning}})
	}
	for i := range nodes {
		nodes[i].attrs["key"] = nodes[i].key
	}
	return nodes, edges
}

// Commands creates the whole blueprint in an empty project.
func Commands() []engine.Command { return Plan(graph.New()) }

// Plan returns the commands that bring g to the current blueprint, or nil when
// it is already up to date. Only nodes created by the seed actor are managed.
func Plan(g *graph.Graph) []engine.Command {
	wantNodes, wantEdges := desired()

	owned := map[string]*graph.Node{} // key -> existing seed node
	var stale []*graph.Node
	for _, n := range g.Nodes() {
		if n.CreatedBy != events.ActorSeed {
			continue
		}
		key, _ := n.Attrs["key"].(string)
		if key == "" || owned[key] != nil {
			stale = append(stale, n)
			continue
		}
		owned[key] = n
	}

	var removeNodes, removeEdges, createNodes, updateNodes, createEdges []engine.Command
	idOf := map[string]string{}
	wanted := map[string]bool{}
	for _, want := range wantNodes {
		wanted[want.key] = true
		if n, ok := owned[want.key]; ok && n.Type == want.typ {
			idOf[want.key] = n.ID
			if diff := changedAttrs(n.Attrs, want.attrs); len(diff) > 0 {
				updateNodes = append(updateNodes, command(engine.UpdateNode, n.Revision, map[string]any{"id": n.ID, "attrs": diff}))
			}
			continue
		}
		if n, ok := owned[want.key]; ok {
			stale = append(stale, n) // same key, different type
		}
		id := ids.New()
		idOf[want.key] = id
		createNodes = append(createNodes, command(engine.CreateNode, 0, map[string]any{"id": id, "type": want.typ, "attrs": want.attrs}))
	}
	for key, n := range owned {
		if !wanted[key] {
			stale = append(stale, n)
		}
	}
	removed := map[string]bool{}
	sort.Slice(stale, func(i, j int) bool { return stale[i].ID < stale[j].ID })
	for _, n := range stale {
		if !removed[n.ID] {
			removed[n.ID] = true
			removeNodes = append(removeNodes, command(engine.RemoveNode, n.Revision, map[string]any{"id": n.ID}))
		}
	}

	keyOf := map[string]string{}
	for key, id := range idOf {
		keyOf[id] = key
	}
	wantByID := map[string]edgeSpec{}
	for _, e := range wantEdges {
		wantByID[e.id()] = e
	}
	have := map[string]bool{}
	for _, e := range g.Edges() {
		if !managedEdges[e.Type] || removed[e.From] || removed[e.To] {
			continue
		}
		from, fromOK := keyOf[e.From]
		to, toOK := keyOf[e.To]
		if !fromOK || !toOK {
			continue // touches a node the blueprint does not own
		}
		id := edgeSpec{typ: e.Type, from: from, to: to}.id()
		if want, ok := wantByID[id]; ok && !have[id] && sameAttrs(e.Attrs, want.attrs) {
			have[id] = true
			continue
		}
		removeEdges = append(removeEdges, command(engine.RemoveEdge, 0, map[string]any{"id": e.ID}))
	}
	for _, e := range wantEdges {
		if have[e.id()] {
			continue
		}
		payload := map[string]any{"type": e.typ, "from": idOf[e.from], "to": idOf[e.to]}
		if len(e.attrs) > 0 {
			payload["attrs"] = e.attrs
		}
		createEdges = append(createEdges, command(engine.CreateEdge, 0, payload))
	}

	var out []engine.Command
	for _, group := range [][]engine.Command{removeNodes, removeEdges, createNodes, updateNodes, createEdges} {
		out = append(out, group...)
	}
	return out
}

// changedAttrs returns the managed attributes that differ, with nil for ones to delete.
func changedAttrs(have, want map[string]any) map[string]any {
	diff := map[string]any{}
	for _, k := range managedAttrs {
		// Once a block was compared (比對文檔), its 不符文檔 mark is the comparison's.
		if _, compared := have["docCheck"]; compared && k == "docMismatch" {
			continue
		}
		w, inWant := want[k]
		h, inHave := have[k]
		switch {
		case inWant && (!inHave || !sameValue(h, w)):
			diff[k] = w
		case !inWant && inHave:
			diff[k] = nil
		}
	}
	return diff
}

// sameValue compares after a JSON round trip, because stored attrs come back
// as []any and float64.
func sameValue(a, b any) bool { return reflect.DeepEqual(normalize(a), normalize(b)) }

func sameAttrs(a, b map[string]any) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return sameValue(a, b)
}

func normalize(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	json.Unmarshal(raw, &out)
	return out
}

func command(typ string, rev int, payload any) engine.Command {
	raw, _ := json.Marshal(payload)
	return engine.Command{Type: typ, ExpectedRevision: rev, Payload: raw}
}
