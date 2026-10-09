package build_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/events"
)

func TestParametersChangeTheCode(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	write(t, dir, "src/combat/damage.ts", "export const crit = 1;\nexport const critColor = \"#ff5c7a\";\n")
	write(t, dir, "src/map/grid.ts", "x")
	p, en := setup(t, dir)
	max := 5.0

	// The AI declares a parameter: provisional, tied to the block.
	id, err := build.DeclareParameter(ctx, p, events.ActorAgent, "combat", build.ParameterDecl{
		Name: "crit", Label: "暴擊倍率", Kind: "number", Path: "src/combat/damage.ts",
		Line: "export const crit = 1;", Value: "1", Group: "數值", Max: &max,
	})
	if err != nil {
		t.Fatal(err)
	}
	// A line that is not in the code is refused.
	if _, err := build.DeclareParameter(ctx, p, events.ActorUser, "combat", build.ParameterDecl{
		Label: "速度", Kind: "number", Path: "src/combat/damage.ts", Line: "export const speed = 3;", Value: "3",
	}); !errors.Is(err, build.ErrResolution) {
		t.Errorf("a line that is not in the code = %v", err)
	}
	color, err := build.DeclareParameter(ctx, p, events.ActorUser, "combat", build.ParameterDecl{
		Label: "暴擊顏色", Kind: "color", Path: "src/combat/damage.ts", Line: "export const critColor = \"#ff5c7a\";", Value: "#ff5c7a", Group: "色系",
	})
	if err != nil {
		t.Fatal(err)
	}

	list := build.Parameters(p, "combat")
	if len(list) != 2 || list[0].Current != "1" || !list[0].Provisional || list[1].Current != "#ff5c7a" || list[1].Provisional {
		t.Fatalf("parameters = %+v", list)
	}

	// Changing a value changes the code and is a marked change.
	if _, err := build.SetParameter(ctx, p, id, "9"); !errors.Is(err, build.ErrResolution) {
		t.Errorf("a value above the maximum = %v", err)
	}
	if v, err := build.SetParameter(ctx, p, id, "2.5"); err != nil || v != "2.5" {
		t.Fatalf("set = %q %v", v, err)
	}
	if got := read(t, dir, "src/combat/damage.ts"); !strings.Contains(got, "export const crit = 2.5;") || !strings.Contains(got, "\"#ff5c7a\"") {
		t.Fatalf("code = %q", got)
	}
	marks, _ := build.ReadMarks(ctx, en.Log())
	m := marks[len(marks)-1]
	if m.Label() != "「暴擊倍率」從 1 改成 2.5" || m.Actor != events.ActorUser || strings.Join(m.Blocks, ",") != "combat" {
		t.Errorf("mark = %q by %s for %v", m.Label(), m.Actor, m.Blocks)
	}

	// Taking it back sets the old value.
	if _, err := build.RevertMark(ctx, p, m.Seq, false); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "src/combat/damage.ts"); !strings.Contains(got, "export const crit = 1;") {
		t.Errorf("after revert = %q", got)
	}
	// A change made again later cannot be taken back over the newer value.
	build.SetParameter(ctx, p, color, "#00ff00")
	marks, _ = build.ReadMarks(ctx, en.Log())
	first := marks[len(marks)-1]
	build.SetParameter(ctx, p, color, "#0000ff")
	if _, err := build.RevertMark(ctx, p, first.Seq, false); !errors.Is(err, build.ErrResolution) {
		t.Errorf("revert an older change over a newer value = %v", err)
	}

	// Removing the parameter leaves the code alone.
	if err := build.RemoveParameter(ctx, p, color); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "src/combat/damage.ts"); !strings.Contains(got, "#0000ff") || len(build.Parameters(p, "combat")) != 1 {
		t.Errorf("after removing: %q", got)
	}
}
