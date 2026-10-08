package drift_test

import (
	"testing"

	"tealprint/internal/drift"
	"tealprint/internal/graph"
)

type builder struct{ g *graph.Graph }

func (b builder) block(id, status string, missing ...string) builder {
	attrs := map[string]any{"name": id}
	if status != "" {
		attrs["status"] = status
	}
	if len(missing) > 0 {
		m := make([]any, len(missing))
		for i, s := range missing {
			m[i] = s
		}
		attrs["missing"] = m
	}
	b.g.PutNode(&graph.Node{ID: id, Type: "Block", Attrs: attrs})
	return b
}

func (b builder) artifact(path string) builder {
	b.g.PutNode(&graph.Node{ID: "a:" + path, Type: "Artifact", Attrs: map[string]any{"path": path}})
	return b
}

func (b builder) edge(typ, from, to string, attrs ...map[string]any) builder {
	e := &graph.Edge{ID: typ + from + to, Type: typ, From: from, To: to}
	if len(attrs) > 0 {
		e.Attrs = attrs[0]
	}
	if err := b.g.PutEdge(e); err != nil {
		panic(err)
	}
	return b
}

func kinds(r drift.Report) map[string]int {
	out := map[string]int{}
	for _, f := range r.Findings {
		out[f.Kind]++
	}
	return out
}

// Two areas: store (built) and api (built) that imports store.
func base() builder {
	b := builder{graph.New()}
	b.block("storeArea", "").block("store", graph.StatusConstructed).edge("contains", "storeArea", "store")
	b.block("apiArea", "").block("api", graph.StatusConstructed).edge("contains", "apiArea", "api")
	b.artifact("internal/store").edge("binds", "store", "a:internal/store")
	b.artifact("internal/api").edge("binds", "api", "a:internal/api")
	return b
}

func code() drift.Code {
	return drift.Code{
		Files:     []string{"internal/store/store.go", "internal/api/api.go", "internal/api/api_test.go"},
		PackageOf: map[string]string{"internal/store/store.go": "internal/store", "internal/api/api.go": "internal/api", "internal/api/api_test.go": "internal/api"},
		Imports:   map[string][]string{"internal/api/api.go": {"internal/store"}},
	}
}

func TestCleanBlueprint(t *testing.T) {
	b := base().edge("depends_on", "apiArea", "storeArea")
	if r := drift.Check(b.g, code()); len(r.Findings) != 0 {
		t.Fatalf("unexpected findings: %+v", r.Findings)
	}
}

func TestUndeclaredDependency(t *testing.T) {
	r := drift.Check(base().g, code())
	if kinds(r)[drift.UndeclaredDependency] != 1 || r.Errors != 1 {
		t.Fatalf("findings = %+v", r.Findings)
	}
}

func TestUnusedDependency(t *testing.T) {
	b := base().edge("depends_on", "apiArea", "storeArea").edge("depends_on", "storeArea", "apiArea")
	r := drift.Check(b.g, code())
	if kinds(r)[drift.UnusedDependency] != 1 {
		t.Fatalf("findings = %+v", r.Findings)
	}
	// A dependency through the API is not expected to be a code import.
	b = base().edge("depends_on", "apiArea", "storeArea").edge("depends_on", "storeArea", "apiArea", map[string]any{"via": "http"})
	if r := drift.Check(b.g, code()); len(r.Findings) != 0 {
		t.Fatalf("via=http still reported: %+v", r.Findings)
	}
}

func TestOwnershipAndMissingPieces(t *testing.T) {
	b := base().edge("depends_on", "apiArea", "storeArea")
	b.block("ghost", graph.StatusConstructed).edge("contains", "storeArea", "ghost")
	b.artifact("internal/ghost").edge("binds", "ghost", "a:internal/ghost")
	b.block("idea", graph.StatusPlanned).edge("contains", "apiArea", "idea")
	b.artifact("internal/api/extra.go").edge("binds", "idea", "a:internal/api/extra.go")
	b.block("half", graph.StatusPartial).edge("contains", "apiArea", "half")
	b.block("twin", graph.StatusConstructed).edge("contains", "apiArea", "twin").edge("binds", "twin", "a:internal/store")

	c := code()
	c.Files = append(c.Files, "internal/api/extra.go", "tools/stray.go")
	c.PackageOf["internal/api/extra.go"] = "internal/api"
	c.PackageOf["tools/stray.go"] = "tools"
	r := drift.Check(b.g, c)
	k := kinds(r)
	want := map[string]int{
		drift.MissingCode:            1, // ghost
		drift.PlannedWithCode:        1, // idea
		drift.ConstructedWithoutCode: 1, // half has no code
		drift.PartialWithoutMissing:  1, // half
		drift.UnownedFile:            1, // tools/stray.go
		drift.MultipleOwners:         1, // store.go bound by store and twin
	}
	for kind, n := range want {
		if k[kind] != n {
			t.Errorf("%s = %d, want %d (all: %+v)", kind, k[kind], n, r.Findings)
		}
	}
}

func TestDerivedAreaStatus(t *testing.T) {
	b := base()
	b.block("later", graph.StatusPlanned).edge("contains", "apiArea", "later")
	s := b.g.Statuses()
	if s["storeArea"] != graph.StatusConstructed || s["apiArea"] != graph.StatusPartial || s["later"] != graph.StatusPlanned {
		t.Fatalf("statuses = %v", s)
	}
}
