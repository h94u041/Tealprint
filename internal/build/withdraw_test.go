package build_test

import (
	"context"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/policy"
)

// Item 9: a construction waiting its turn can be taken back at once; when
// its turn comes it does not run.
func TestWithdrawWaitingConstruction(t *testing.T) {
	dir := gitRepo(t)
	p, en := setup(t, dir)
	ctx := context.Background()
	if err := build.Withdraw(ctx, en, "cs"); err == nil {
		t.Fatal("a proposal is rejected, not withdrawn")
	}
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if err := build.Withdraw(ctx, en, "cs"); err != nil {
		t.Fatal(err)
	}
	if d, _ := en.Projection().Detail("cs"); d.Node.Attrs["status"] != policy.StatusRejected {
		t.Fatalf("status %v", d.Node.Attrs["status"])
	}
	r := &build.Runner{Builder: &fakeBuilder{dir: dir}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if err := r.Build(ctx, p, "cs"); err == nil {
		t.Fatal("its turn came: it does not run")
	}
}
