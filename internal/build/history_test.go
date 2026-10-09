package build_test

import (
	"context"
	"strings"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/events"
)

func TestBlockHistoryIsAGraph(t *testing.T) {
	dir := gitRepo(t)
	p, en := setup(t, dir)
	ctx := context.Background()
	if _, err := build.Approve(ctx, en, "cs"); err != nil {
		t.Fatal(err)
	}
	r := &build.Runner{Builder: &markingBuilder{dir: dir}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	// A parameter, a relabel and a revert come after the construction.
	id, err := build.DeclareParameter(ctx, p, events.ActorUser, "combat", build.ParameterDecl{
		Label: "暴擊倍率", Kind: "number", Path: "src/combat/damage.ts", Line: "export const crit = 2;", Value: "2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := build.SetParameter(ctx, p, id, "3"); err != nil {
		t.Fatal(err)
	}
	marks, _ := build.ReadMarks(ctx, en.Log())
	build.LabelMark(ctx, p, marks[0].Seq, "暴擊加倍", "")
	if _, err := build.RevertMark(ctx, p, marks[1].Seq, true); err != nil {
		t.Fatal(err)
	}

	h, err := build.BlockHistory(ctx, p, "combat")
	if err != nil {
		t.Fatal(err)
	}
	// Lanes: the block first, then the features inside it.
	if len(h.Lanes) != 2 || h.Lanes[0].ID != "combat" || h.Lanes[1].Name != "暴擊設定" || h.Lanes[1].Depth != 1 {
		t.Fatalf("lanes = %+v", h.Lanes)
	}
	var kinds []string
	for _, e := range h.Entries {
		kinds = append(kinds, e.Kind)
	}
	got := strings.Join(kinds, ",")
	// Newest first: revert, label, parameter change, parameter added, construction, the new feature, the block.
	for _, want := range []string{"revert", "label", "parameter", "construction", "block"} {
		if !strings.Contains(got, want) {
			t.Errorf("history %s lacks %s", got, want)
		}
	}
	if !strings.HasPrefix(got, "revert,label,parameter") {
		t.Errorf("order = %s", got)
	}
	for _, e := range h.Entries {
		if e.Kind != "construction" {
			continue
		}
		if e.Title != "支援暴擊" || e.Counts["modify"] != 1 || e.Counts["add"] != 1 || e.Counts["install"] != 1 {
			t.Errorf("construction = %+v", e)
		}
		if len(e.Outside) != 1 || e.Outside[0] != "地圖" {
			t.Errorf("a change shared with 地圖 should show it: %v", e.Outside)
		}
	}
	// Another block's history does not show combat's own events.
	other, _ := build.BlockHistory(ctx, p, "map")
	for _, e := range other.Entries {
		if e.Kind == "parameter" {
			t.Errorf("map shows combat's parameter: %+v", e)
		}
	}
}
