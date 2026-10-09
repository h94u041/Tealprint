// Package drift compares the blueprint (the graph) with the actual code and
// reports where they disagree (spec 9). It is a pure function over a graph and
// code facts; reading the code is the job of a Resolver capability.
package drift

import (
	"fmt"
	"sort"
	"strings"

	"tealprint/internal/graph"
)

// Severity of a finding.
const (
	Error   = "error"
	Warning = "warning"
)

// Finding kinds.
const (
	UnownedFile            = "unowned_file"             // code that no block owns: maybe extra
	MultipleOwners         = "multiple_owners"          // code bound by more than one block
	MissingCode            = "missing_code"             // marked built, but the bound code is gone: missing piece
	ConstructedWithoutCode = "constructed_without_code" // marked built, but bound to nothing
	PlannedWithCode        = "planned_with_code"        // marked blueprint-only, but code exists
	InvalidStatus          = "invalid_status"
	PartialWithoutMissing  = "partial_without_missing"
	UndeclaredDependency   = "undeclared_dependency" // code imports across feature areas without a depends_on
	UnusedDependency       = "unused_dependency"     // declared depends_on that built code never uses
	MarkMissing            = "mark_missing"          // a change marked to a block is no longer in the code (internal/build)
)

// Code holds the facts a Resolver extracted from the project.
type Code struct {
	// Files are all source files, repo-relative with forward slashes.
	Files []string `json:"files"`
	// PackageOf maps each Go file to its package directory.
	PackageOf map[string]string `json:"packageOf"`
	// Imports maps each non-test Go file to the project packages it imports.
	Imports map[string][]string `json:"imports"`
}

// Finding is one disagreement between the blueprint and the code.
type Finding struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Block    string `json:"block,omitempty"`
	Path     string `json:"path,omitempty"`
}

// Report is the result of one check.
type Report struct {
	Findings []Finding `json:"findings"`
	Errors   int       `json:"errors"`
	Warnings int       `json:"warnings"`
	Files    int       `json:"files"`
}

// Owners returns the block that owns each file (files nobody owns are left out).
func Owners(g *graph.Graph, files []string) map[string]string {
	c := newChecker(g, Code{Files: files})
	c.ownership()
	return c.owner
}

// Check compares g with code.
func Check(g *graph.Graph, code Code) Report {
	c := newChecker(g, code)
	c.ownership()
	c.leaves()
	c.dependencies()

	sort.Slice(c.findings, func(i, j int) bool {
		a, b := c.findings[i], c.findings[j]
		if a.Severity != b.Severity {
			return a.Severity == Error
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Path+a.Message < b.Path+b.Message
	})
	r := Report{Findings: c.findings, Files: len(code.Files)}
	if r.Findings == nil {
		r.Findings = []Finding{}
	}
	for _, f := range r.Findings {
		if f.Severity == Error {
			r.Errors++
		} else {
			r.Warnings++
		}
	}
	return r
}

// Add puts more findings (for example from other checks) into the report.
func (r *Report) Add(fs ...Finding) {
	for _, f := range fs {
		r.Findings = append(r.Findings, f)
		if f.Severity == Error {
			r.Errors++
		} else {
			r.Warnings++
		}
	}
}

type checker struct {
	g        *graph.Graph
	code     Code
	parents  map[string]string
	statuses map[string]string
	children map[string]int
	// Artifacts by path, and which blocks bind or share them.
	paths    map[string]string // artifact id -> path
	binds    map[string][]string
	shares   map[string][]string
	owner    map[string]string // file -> owning block
	files    map[string]bool
	findings []Finding
}

func newChecker(g *graph.Graph, code Code) *checker {
	c := &checker{
		g: g, code: code,
		parents: g.Parents(), statuses: g.Statuses(), children: map[string]int{},
		paths: map[string]string{}, binds: map[string][]string{}, shares: map[string][]string{},
		owner: map[string]string{}, files: map[string]bool{},
	}
	for _, p := range c.parents {
		c.children[p]++
	}
	for _, n := range g.Nodes() {
		if n.Type == "Artifact" {
			if p, _ := n.Attrs["path"].(string); p != "" {
				c.paths[n.ID] = strings.TrimSuffix(p, "/")
			}
		}
	}
	for _, e := range g.Edges() {
		switch e.Type {
		case "binds":
			c.binds[e.To] = append(c.binds[e.To], e.From)
		case "shares":
			c.shares[e.To] = append(c.shares[e.To], e.From)
		}
	}
	for _, f := range code.Files {
		c.files[f] = true
	}
	return c
}

func (c *checker) add(kind, severity, block, path, format string, args ...any) {
	c.findings = append(c.findings, Finding{Kind: kind, Severity: severity, Block: block, Path: path, Message: fmt.Sprintf(format, args...)})
}

func (c *checker) name(id string) string {
	if n, ok := c.g.Node(id); ok {
		if s, _ := n.Attrs["name"].(string); s != "" {
			return s
		}
	}
	return id
}

func covers(path, file string) bool {
	return file == path || strings.HasPrefix(file, path+"/")
}

// ownership gives every file the block that binds the most specific artifact
// covering it. Shares never own.
func (c *checker) ownership() {
	for _, f := range c.code.Files {
		best, bestLen := "", -1
		for id, p := range c.paths {
			if len(c.binds[id]) > 0 && covers(p, f) && len(p) > bestLen {
				best, bestLen = id, len(p)
			}
		}
		switch owners := c.binds[best]; {
		case best == "":
			c.add(UnownedFile, Error, "", f, "沒有任何積木擁有 %s（可能是多出來的程式碼）", f)
		case len(owners) > 1:
			names := make([]string, len(owners))
			for i, o := range owners {
				names[i] = c.name(o)
			}
			sort.Strings(names)
			c.add(MultipleOwners, Error, owners[0], f, "%s 同時被 %s 擁有；共用請改用 shares", f, strings.Join(names, "、"))
		default:
			c.owner[f] = owners[0]
		}
	}
}

func (c *checker) exists(path string) bool {
	for f := range c.files {
		if covers(path, f) {
			return true
		}
	}
	return false
}

// leaves checks each leaf block's status against the code it is bound to.
func (c *checker) leaves() {
	bound := map[string][]string{} // block -> artifact paths (binds)
	shared := map[string][]string{}
	for id, blocks := range c.binds {
		for _, b := range blocks {
			bound[b] = append(bound[b], c.paths[id])
		}
	}
	for id, blocks := range c.shares {
		for _, b := range blocks {
			shared[b] = append(shared[b], c.paths[id])
		}
	}
	for _, n := range c.g.Nodes() {
		if n.Type != "Block" || c.children[n.ID] > 0 {
			continue
		}
		status, _ := n.Attrs["status"].(string)
		name := c.name(n.ID)
		switch status {
		case graph.StatusConstructed, graph.StatusPartial:
			all := append(append([]string{}, bound[n.ID]...), shared[n.ID]...)
			if len(all) == 0 {
				c.add(ConstructedWithoutCode, Error, n.ID, "", "「%s」標成已施工，但沒有對應任何程式碼", name)
			}
			for _, p := range all {
				if !c.exists(p) {
					c.add(MissingCode, Error, n.ID, p, "「%s」標成已施工，但 %s 不存在（缺塊）", name, p)
				}
			}
			if status == graph.StatusPartial {
				if m, _ := n.Attrs["missing"].([]any); len(m) == 0 {
					c.add(PartialWithoutMissing, Warning, n.ID, "", "「%s」是部分施工，但沒寫還缺什麼", name)
				}
			}
		case graph.StatusPlanned:
			for _, p := range bound[n.ID] {
				if c.exists(p) {
					c.add(PlannedWithCode, Warning, n.ID, p, "「%s」標成只有圖紙，但 %s 已經有程式碼", name, p)
				}
			}
		default:
			c.add(InvalidStatus, Error, n.ID, "", "「%s」的狀態 %q 不是 constructed、partial 或 planned", name, status)
		}
	}
}

// dependencies compares imports between feature areas with declared depends_on.
func (c *checker) dependencies() {
	area := func(block string) string { return graph.Top(c.parents, block) }

	dirAreas := map[string]map[string]bool{}
	for f, dir := range c.code.PackageOf {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		if o, ok := c.owner[f]; ok {
			if dirAreas[dir] == nil {
				dirAreas[dir] = map[string]bool{}
			}
			dirAreas[dir][area(o)] = true
		}
	}

	type pair struct{ from, to string }
	used := map[pair]string{} // -> example "file imports dir"
	for f, imports := range c.code.Imports {
		o, ok := c.owner[f]
		if !ok {
			continue
		}
		from := area(o)
		for _, dir := range imports {
			for to := range dirAreas[dir] {
				if to != from {
					if _, seen := used[pair{from, to}]; !seen {
						used[pair{from, to}] = f + " → " + dir
					}
				}
			}
		}
	}

	declared := map[pair]map[string]any{}
	for _, e := range c.g.Edges() {
		if e.Type != "depends_on" {
			continue
		}
		from, to := area(e.From), area(e.To)
		if from != to {
			declared[pair{from, to}] = e.Attrs
		}
	}

	for p, example := range used {
		if _, ok := declared[p]; !ok {
			c.add(UndeclaredDependency, Error, p.from, strings.SplitN(example, " → ", 2)[0],
				"「%s」的程式碼用到「%s」，但積木圖沒有這個依賴（%s）", c.name(p.from), c.name(p.to), example)
		}
	}

	hasCode := map[string]bool{}
	for _, o := range c.owner {
		hasCode[area(o)] = true
	}
	for p, attrs := range declared {
		if via, _ := attrs["via"].(string); via != "" {
			continue // runtime dependency through the API, not a code import
		}
		if c.statuses[p.from] != graph.StatusConstructed || !hasCode[p.to] {
			continue // only fully built areas are expected to use everything they declare
		}
		if _, ok := used[p]; !ok {
			c.add(UnusedDependency, Warning, p.from, "", "「%s」宣告依賴「%s」，但程式碼沒有用到", c.name(p.from), c.name(p.to))
		}
	}
}
