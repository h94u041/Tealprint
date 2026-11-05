package build_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/internal/build"
)

func TestInspectAndGitInit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"test":"vitest"}}`), 0o644)
	os.MkdirAll(filepath.Join(root, "node_modules", "x"), 0o755)
	os.WriteFile(filepath.Join(root, "node_modules", "x", "i.js"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, "main.ts"), []byte("export {}\n"), 0o644)

	r := build.Inspect(ctx, root)
	// Ready without Git: TealPrint keeps its own snapshots.
	if r.GitRepo || !r.Ready || len(r.Languages) != 1 || strings.Join(r.TestCommand, " ") != "npm test" {
		t.Fatalf("before: %+v", r)
	}
	r, err := build.GitInit(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if !r.GitRepo || !r.HasCommits || !r.Ready || r.Changed != 0 {
		t.Fatalf("after: %+v", r)
	}
	if len(r.Ignored) != 1 || r.Ignored[0] != "node_modules" {
		t.Fatalf("node_modules should be ignored: %v", r.Ignored)
	}
	out, _ := exec.Command("git", "-C", root, "ls-files").Output()
	if strings.Contains(string(out), "node_modules") || !strings.Contains(string(out), "main.ts") {
		t.Fatalf("first commit: %s", out)
	}
	// A second call changes nothing.
	head1, _ := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	build.GitInit(ctx, root)
	head2, _ := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if string(head1) != string(head2) {
		t.Fatal("GitInit rewrote an existing repo")
	}
}
