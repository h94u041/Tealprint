package build_test

import (
	"context"
	"strings"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/policy"
)

// The automatic retry follows its confirmation level (spec 5.2): by default
// an implementation error is retried; at 每次問 it stops after the first
// attempt and says why.
func TestRetryFollowsItsLevel(t *testing.T) {
	for _, tc := range []struct {
		level    policy.Level
		attempts int
	}{{policy.Notify, build.MaxAttempts}, {policy.Always, 1}} {
		dir := gitRepo(t)
		p, en := setup(t, dir)
		ctx := context.Background()
		if tc.level != policy.Notify {
			if err := build.SetPolicy(ctx, en, policy.SafetyNet{BlockRollback: true}, "retry", tc.level, build.ByUser, "測試"); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := build.Approve(ctx, p, "cs"); err != nil {
			t.Fatal(err)
		}
		b := &fakeBuilder{dir: dir}
		// A test command that fails with an exit code: an implementation error.
		r := &build.Runner{Builder: b, Tokens: &tokens{}, MCPURL: func(string) string { return "" },
			TestCommand: func(string) []string { return []string{"git", "rev-parse", "--verify", "no-such-ref"} }}
		r.Build(ctx, p, "cs")
		d, _ := en.Projection().Detail("cs")
		res := d.Node.Attrs["result"].(map[string]any)
		if got := int(res["attempts"].(float64)); got != tc.attempts || len(b.prompts) != tc.attempts {
			t.Fatalf("%s: attempts = %d (builder ran %d), want %d", tc.level, got, len(b.prompts), tc.attempts)
		}
		held, _ := res["retryHeld"].(string)
		if (tc.level == policy.Always) != strings.Contains(held, "不自動重試") {
			t.Fatalf("%s: retryHeld = %q", tc.level, held)
		}
	}
}
