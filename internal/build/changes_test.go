package build_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/ids"
)

func recordMark(t *testing.T, en *engine.Engine, fields map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(fields)
	if _, err := en.Record(context.Background(), []events.Draft{{ID: ids.New(), Type: "ChangeMarked", Stream: events.StreamAction, Actor: events.ActorAgent, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
}

// The user's CRUD over changes: label (update) and take back (delete), on record.
func TestLabelAndRevertChanges(t *testing.T) {
	dir := gitRepo(t)
	p, en := setup(t, dir)
	ctx := context.Background()
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	r := &build.Runner{Builder: &markingBuilder{dir: dir}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	marks, _ := build.ReadMarks(ctx, en.Log())
	dmg, menu, install := marks[0], marks[1], marks[2]
	// Still a candidate: nothing is in the project to take back.
	if c, _, err := build.CheckRevert(ctx, p, menu.Seq); err != nil || c.Cannot == "" {
		t.Fatalf("%+v %v", c, err)
	}
	if err := build.Merge(ctx, p, "cs", false); err != nil {
		t.Fatal(err)
	}
	if dmg.Label() != "修改 src/combat/damage.ts" {
		t.Errorf("auto label = %q", dmg.Label())
	}

	// Update: a human label.
	if err := build.LabelMark(ctx, p, dmg.Seq, "暴擊倍率改成 2", "數值之後再調"); err != nil {
		t.Fatal(err)
	}
	marks, _ = build.ReadMarks(ctx, en.Log())
	if marks[0].Label() != "暴擊倍率改成 2" || marks[0].Fields["note"] != "數值之後再調" {
		t.Errorf("label = %q %v", marks[0].Label(), marks[0].Fields["note"])
	}

	// Delete: a command cannot be taken back automatically.
	if _, err := build.RevertMark(ctx, p, install.Seq, false); !errors.Is(err, build.ErrResolution) {
		t.Errorf("revert an install = %v", err)
	}
	if _, err := build.RevertMark(ctx, p, menu.Seq, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "src", "ui", "menu.ts")); err == nil {
		t.Error("the added file is still there")
	}
	// A modified file goes back to how it was before the construction.
	if _, err := build.RevertMark(ctx, p, dmg.Seq, false); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "src/combat/damage.ts"); got != "export const crit = 1;\n" {
		t.Errorf("damage.ts = %q", got)
	}
	marks, _ = build.ReadMarks(ctx, en.Log())
	if !marks[0].Reverted() || !marks[1].Reverted() || marks[2].Reverted() {
		t.Errorf("reverted = %v %v %v", marks[0].Reverted(), marks[1].Reverted(), marks[2].Reverted())
	}
	if _, err := build.RevertMark(ctx, p, dmg.Seq, true); !errors.Is(err, build.ErrResolution) {
		t.Error("a change was taken back twice")
	}

	// A later construction's change to the same file is named before reverting.
	recordMark(t, en, map[string]any{"op": "modify", "path": "src/map/grid.ts", "changeSet": "cs"})
	recordMark(t, en, map[string]any{"op": "modify", "path": "src/map/grid.ts", "changeSet": "later", "label": "地圖變大"})
	marks, _ = build.ReadMarks(ctx, en.Log())
	c, _, _ := build.CheckRevert(ctx, p, marks[3].Seq)
	if len(c.Later) != 1 || c.Later[0] != "地圖變大" {
		t.Errorf("later = %v", c.Later)
	}
}
