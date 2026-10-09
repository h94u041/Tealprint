package build_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/drift"
)

// A block is constructed only while its marked changes are in the code
// (spec 9): changes made without a mark show up as a problem inside the block,
// until the user accepts the code as it is (that acceptance is a mark too).
func TestMarkedChangesMustStayInTheCode(t *testing.T) {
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
	check := func() []drift.Finding {
		t.Helper()
		fs, err := build.MarkFindings(ctx, en.Log(), p.Objects, dir)
		if err != nil {
			t.Fatal(err)
		}
		return fs
	}
	if fs := check(); len(fs) != 0 {
		t.Fatalf("right after the construction everything is there: %+v", fs)
	}

	// Someone changes the marked line outside TealPrint, and deletes an added file.
	write(t, dir, "src/combat/damage.ts", "export const crit = 3;\n")
	os.Remove(filepath.Join(dir, "src", "ui", "menu.ts"))
	fs := check()
	if len(fs) != 2 {
		t.Fatalf("findings = %+v", fs)
	}
	byPath := map[string]drift.Finding{}
	for _, f := range fs {
		byPath[f.Path] = f
	}
	if f := byPath["src/combat/damage.ts"]; f.Block != "combat" || f.Kind != drift.MarkMissing || f.Severity != drift.Error || !strings.Contains(f.Message, "1 行") {
		t.Errorf("changed line: %+v", f)
	}
	if f := byPath["src/ui/menu.ts"]; f.Block != "map" || !strings.Contains(f.Message, "不見了") {
		t.Errorf("deleted file: %+v", f)
	}

	// The user accepts the code as it is: that is a mark, and the problems go away.
	if err := build.Resolve(ctx, p, "combat", build.Resolution{Action: "accept", Path: "src/combat/damage.ts"}); err != nil {
		t.Fatal(err)
	}
	if err := build.Resolve(ctx, p, "map", build.Resolution{Action: "accept", Path: "src/ui/menu.ts"}); err != nil {
		t.Fatal(err)
	}
	if fs := check(); len(fs) != 0 {
		t.Fatalf("after accepting: %+v", fs)
	}
	marks, _ := build.ReadMarks(ctx, en.Log())
	last := marks[len(marks)-1]
	if last.Actor != "user" || last.Fields["op"] != "delete" || last.Blocks[0] != "map" {
		t.Errorf("the acceptance is a user's mark: %+v", last)
	}

	// A file deleted on record that comes back unmarked is a warning.
	write(t, dir, "src/ui/menu.ts", "export const menu = [1];\n")
	if fs := check(); len(fs) != 1 || fs[0].Severity != drift.Warning || fs[0].Path != "src/ui/menu.ts" {
		t.Fatalf("file back: %+v", fs)
	}
}

// Taking a change back (ChangeReverted) means it is no longer expected.
func TestRevertedMarksAreNotExpected(t *testing.T) {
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
	marks, _ := build.ReadMarks(ctx, en.Log())
	if _, err := build.RevertMark(ctx, p, marks[0].Seq, false); err != nil {
		t.Fatal(err)
	}
	if fs, _ := build.MarkFindings(ctx, en.Log(), p.Objects, dir); len(fs) != 0 {
		t.Fatalf("a reverted change is not expected: %+v", fs)
	}
}
