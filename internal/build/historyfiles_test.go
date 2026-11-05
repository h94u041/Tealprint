package build_test

import (
	"context"
	"testing"

	"tealprint/internal/build"
)

// Only diffs of the project's files, from real hashes.
func TestHistoryDiffOnlyOfTheProject(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t)
	p, _ := setup(t, dir)
	for _, q := range []build.DiffQuery{{Path: "../secret", Commit: "HEAD"}, {Path: "src/combat/damage.ts", Commit: "--output=x"}} {
		if _, err := build.HistoryDiff(ctx, p, q); err == nil {
			t.Errorf("accepted %+v", q)
		}
	}
}
