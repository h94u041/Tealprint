package build

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"sort"
	"strings"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/params"
)

// A feature's adjustable settings (colours, physical properties, numbers…)
// are Parameter nodes tied to the exact value in the code. The user changes
// them from the block; each change is a marked, revertible change.

// ParameterDecl declares a parameter: where its value is and what it accepts.
type ParameterDecl struct {
	Name    string   `json:"name"`            // a short key, e.g. gravity
	Label   string   `json:"label"`           // for people, e.g. 重力
	Kind    string   `json:"kind"`            // params.Kinds
	Path    string   `json:"path"`            // file, relative to the project
	Line    string   `json:"line"`            // the code line that holds the value
	Value   string   `json:"value"`           // the value as written in that line
	Group   string   `json:"group,omitempty"` // e.g. 色系、物理
	Min     *float64 `json:"min,omitempty"`
	Max     *float64 `json:"max,omitempty"`
	Step    *float64 `json:"step,omitempty"`
	Unit    string   `json:"unit,omitempty"`
	Options []string `json:"options,omitempty"`
	Note    string   `json:"note,omitempty"`
}

// DeclareParameter adds a parameter to a block after checking that its line
// is in the code exactly once. An AI's declaration is provisional.
func DeclareParameter(ctx context.Context, p Project, actor, block string, d ParameterDecl) (string, error) {
	known := false
	for _, k := range params.Kinds {
		known = known || k == d.Kind
	}
	if !known {
		return "", fmt.Errorf("%w：類型要是 %s", ErrResolution, strings.Join(params.Kinds, "、"))
	}
	if strings.TrimSpace(d.Label) == "" {
		d.Label = d.Name
	}
	if strings.TrimSpace(d.Label) == "" {
		return "", fmt.Errorf("%w：參數要有名稱", ErrResolution)
	}
	if d.Kind == params.Choice && len(d.Options) < 2 {
		return "", fmt.Errorf("%w：選項類的參數至少要兩個選項", ErrResolution)
	}
	tpl, err := params.TemplateFrom(d.Line, d.Value)
	if err != nil {
		return "", fmt.Errorf("%w：%v", ErrResolution, err)
	}
	spec := params.Spec{Kind: d.Kind, Path: d.Path, Template: tpl, Min: d.Min, Max: d.Max, Options: d.Options}
	current, err := params.Read(p.Root, spec)
	if err != nil {
		return "", fmt.Errorf("%w：%v", ErrResolution, err)
	}
	if b, ok := p.Engine.Projection().Detail(block); !ok || b.Node.Type != "Block" {
		return "", fmt.Errorf("%w：找不到這個積木", ErrResolution)
	}
	id := ids.New()
	attrs := map[string]any{
		"name": d.Label, "key": d.Name, "kind": d.Kind, "path": d.Path, "template": tpl, "value": current,
		"group": d.Group, "unit": d.Unit, "note": d.Note,
	}
	for k, v := range map[string]*float64{"min": d.Min, "max": d.Max, "step": d.Step} {
		if v != nil {
			attrs[k] = *v
		}
	}
	if len(d.Options) > 0 {
		attrs["options"] = d.Options
	}
	_, err = p.Engine.Execute(ctx, actor, []engine.Command{
		command(engine.CreateNode, 0, map[string]any{"id": id, "type": "Parameter", "attrs": attrs}),
		command(engine.CreateEdge, 0, map[string]any{"type": "configures", "from": id, "to": block}),
	})
	return id, err
}

func spec(n *graph.Node) params.Spec {
	s := params.Spec{Kind: str(n.Attrs["kind"]), Path: str(n.Attrs["path"]), Template: str(n.Attrs["template"])}
	if v, ok := n.Attrs["min"].(float64); ok {
		s.Min = &v
	}
	if v, ok := n.Attrs["max"].(float64); ok {
		s.Max = &v
	}
	if list, ok := n.Attrs["options"].([]any); ok {
		for _, o := range list {
			s.Options = append(s.Options, str(o))
		}
	}
	return s
}

// ParameterView is a parameter with its value in the code right now.
type ParameterView struct {
	ID          string         `json:"id"`
	Block       string         `json:"block"`
	Feature     string         `json:"feature"` // the block's name
	Attrs       map[string]any `json:"attrs"`
	Current     string         `json:"current"`     // read from the code now
	Problem     string         `json:"problem"`     // why it cannot be read
	Provisional bool           `json:"provisional"` // declared by the AI, not confirmed
	Revision    int            `json:"revision"`
}

// Parameters lists the parameters of a block and the features inside it.
func Parameters(p Project, block string) []ParameterView {
	out := []ParameterView{}
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		inside := subtree(g, block)
		for _, e := range g.Edges() {
			if e.Type != "configures" || !inside[e.To] {
				continue
			}
			n, ok := g.Node(e.From)
			if !ok {
				continue
			}
			v := ParameterView{ID: n.ID, Block: e.To, Attrs: maps.Clone(n.Attrs), Provisional: n.Provisional, Revision: n.Revision} // a copy: attrs change in place
			if b, ok := g.Node(e.To); ok {
				v.Feature = str(b.Attrs["name"])
			}
			if cur, err := params.Read(p.Root, spec(n)); err != nil {
				v.Problem = err.Error()
			} else {
				v.Current = cur
			}
			out = append(out, v)
		}
	})
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		return a.Feature+str(a.Attrs["group"])+str(a.Attrs["name"]) < b.Feature+str(b.Attrs["group"])+str(b.Attrs["name"])
	})
	return out
}

// SetParameter is the user changing a parameter: the value in the code
// changes, and the change is marked to the block (so it can be taken back).
func SetParameter(ctx context.Context, p Project, id, value string) (string, error) {
	var n *graph.Node
	block := ""
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		if node, ok := g.Node(id); ok && node.Type == "Parameter" {
			c := *node
			n = &c
			for _, e := range g.Edges() {
				if e.Type == "configures" && e.From == id {
					block = e.To
				}
			}
		}
	})
	if n == nil {
		return "", fmt.Errorf("%w：找不到這個參數", ErrResolution)
	}
	s := spec(n)
	current, err := params.Read(p.Root, s)
	if err != nil {
		return "", fmt.Errorf("%w：%v", ErrResolution, err)
	}
	next, err := params.Check(s, value, current)
	if err != nil {
		return "", fmt.Errorf("%w：%v", ErrResolution, err)
	}
	if next == current {
		return current, nil
	}
	if _, _, err := params.Write(p.Root, s, next); err != nil {
		return "", fmt.Errorf("%w：%v", ErrResolution, err)
	}
	label := str(n.Attrs["name"])
	line := func(v string) string { return strings.Replace(s.Template, params.Placeholder, v, 1) }
	raw, _ := json.Marshal(map[string]any{
		"blocks": []string{block}, "op": OpModify, "path": s.Path, "parameter": id, "from": current, "to": next,
		"label":   fmt.Sprintf("「%s」從 %s 改成 %s", label, current, next),
		"preview": fmt.Sprintf("--- %s\n+++ %s\n-%s\n+%s\n", s.Path, s.Path, line(current), line(next)),
	})
	if _, err := p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "ChangeMarked", Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw}}); err != nil {
		return "", err
	}
	if _, err = p.Engine.Execute(ctx, events.ActorUser, []engine.Command{
		command(engine.UpdateNode, n.Revision, map[string]any{"id": id, "attrs": map[string]any{"value": next}}),
	}); err != nil {
		return next, err
	}
	return next, AdvanceBaseline(ctx, p, []string{s.Path}, "改參數")
}

// RemoveParameter takes a parameter off the block; the code is not touched.
func RemoveParameter(ctx context.Context, p Project, id string) error {
	d, ok := p.Engine.Projection().Detail(id)
	if !ok || d.Node.Type != "Parameter" {
		return fmt.Errorf("%w：找不到這個參數", ErrResolution)
	}
	_, err := p.Engine.Execute(ctx, events.ActorUser, []engine.Command{command(engine.RemoveNode, d.Node.Revision, map[string]any{"id": id})})
	return err
}

// revertParameter takes back a parameter change by setting the old value,
// if the code still has the value that change wrote.
func revertParameter(ctx context.Context, p Project, m *MarkRecord) error {
	id, from, to := str(m.Fields["parameter"]), str(m.Fields["from"]), str(m.Fields["to"])
	d, ok := p.Engine.Projection().Detail(id)
	if !ok {
		return fmt.Errorf("%w：這個參數已經不在積木上", ErrResolution)
	}
	current, err := params.Read(p.Root, spec(&d.Node))
	if err != nil {
		return fmt.Errorf("%w：%v", ErrResolution, err)
	}
	if current != to {
		return fmt.Errorf("%w：之後又改過這個參數（現在是 %s），請直接在參數頁改", ErrResolution, current)
	}
	if _, err := SetParameter(ctx, p, id, from); err != nil {
		return err
	}
	raw, _ := json.Marshal(map[string]any{"of": m.Seq, "path": m.Path(), "parameter": id})
	_, err = p.Engine.Record(ctx, []events.Draft{{ID: ids.New(), Type: "ChangeReverted", Stream: events.StreamAction, Actor: events.ActorUser, Payload: raw}})
	return err
}
