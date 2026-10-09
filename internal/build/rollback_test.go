package build_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/internal/build"
)

// Rolling back one block (spec 8): its changes come out segment by segment,
// other changes to the same file stay, shared changes are the user's choice,
// and what cannot be taken back directly is listed.
func TestRollBackOneBlock(t *testing.T) {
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
	// Someone adds a line to the same file later: it must survive the rollback.
	write(t, dir, "src/combat/damage.ts", "export const crit = 2;\nexport const later = true;\n")

	plan, err := build.PlanRollback(ctx, p, "combat")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Marks) != 3 {
		t.Fatalf("plan = %+v", plan.Marks)
	}
	shared := 0
	for _, m := range plan.Marks {
		if m.Shared {
			shared++
		}
	}
	if shared != 1 {
		t.Errorf("the menu change is also the map's: %+v", plan.Marks)
	}

	res, err := build.RollbackDirect(ctx, p, "combat", build.RollbackChoice{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Reverted != 1 || len(res.Conflicts) != 2 {
		t.Fatalf("result = %+v", res)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "src", "combat", "damage.ts"))
	if s := strings.ReplaceAll(string(got), "\r\n", "\n"); s != "export const crit = 1;\nexport const later = true;\n" {
		t.Fatalf("damage.ts after rollback:\n%s", s)
	}
	if _, err := os.Stat(filepath.Join(dir, "src", "ui", "menu.ts")); err != nil {
		t.Error("the shared change was taken back although you chose to keep it")
	}
	reasons := ""
	for _, c := range res.Conflicts {
		reasons += c.Reason + "|"
	}
	if !strings.Contains(reasons, "其他功能包含") || !strings.Contains(reasons, "指令") {
		t.Errorf("conflicts = %s", reasons)
	}
	// Taken back is on record: a second rollback finds nothing more to do there.
	again, _ := build.PlanRollback(ctx, p, "combat")
	if len(again.Marks) != 2 {
		t.Errorf("after rolling back: %+v", again.Marks)
	}

	// Choosing to take the shared change too.
	res, err = build.RollbackDirect(ctx, p, "combat", build.RollbackChoice{Shared: true})
	if err != nil || res.Reverted != 1 {
		t.Fatalf("with the shared change: %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "src", "ui", "menu.ts")); err == nil {
		t.Error("the added file is still there")
	}

	// Handed to the AI: a request listing the changes.
	text := build.RollbackRequest(plan, build.RollbackChoice{})
	if !strings.Contains(text, "回滾「戰鬥」") || !strings.Contains(text, "damage.ts") || strings.Contains(text, "menu.ts") {
		t.Errorf("request = %s", text)
	}
}
