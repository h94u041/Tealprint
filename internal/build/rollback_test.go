package build_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/internal/blocks"
	"tealprint/internal/build"
)

// Rolling back one block (spec 8): its changes come out segment by segment and
// other changes to the same file stay.
func TestRollBackOneBlock(t *testing.T) {
	dir := gitRepo(t)
	p, _ := setup(t, dir)
	ctx := context.Background()
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	r := &build.Runner{Builder: &markingBuilder{dir: dir}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if err := build.Merge(ctx, p, "cs", false); err != nil {
		t.Fatal(err)
	}
	build.ForgetPicture(p)
	// Someone adds a line to the same file later: it must survive the rollback.
	write(t, dir, "src/combat/damage.ts", "export const crit = 2;\nexport const later = true;\n")

	plan, err := build.PlanRollback(ctx, p, blocks.RestID)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Marks) != 2 || len(plan.BatchMarks) != 1 {
		t.Fatalf("plan = %+v, the same construction's %+v", plan.Marks, plan.BatchMarks)
	}

	res, err := build.RollbackDirect(ctx, p, blocks.RestID, build.RollbackChoice{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Reverted != 2 || len(res.Conflicts) != 0 {
		t.Fatalf("result = %+v", res)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "src", "combat", "damage.ts"))
	if s := strings.ReplaceAll(string(got), "\r\n", "\n"); s != "export const crit = 1;\nexport const later = true;\n" {
		t.Fatalf("damage.ts after rollback:\n%s", s)
	}
	if _, err := os.Stat(filepath.Join(dir, "src", "ui", "menu.ts")); err == nil {
		t.Error("the added file is still there")
	}
	// Taken back is on record: a second rollback finds nothing more to do there.
	again, _ := build.PlanRollback(ctx, p, blocks.RestID)
	if len(again.Marks) != 0 {
		t.Errorf("after rolling back: %+v", again.Marks)
	}

	// Handed to the AI: a request listing the changes.
	text := build.RollbackRequest(plan, build.RollbackChoice{})
	if !strings.Contains(text, "damage.ts") {
		t.Errorf("request = %s", text)
	}
}
