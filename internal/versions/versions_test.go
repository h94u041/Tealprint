package versions_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/internal/versions"
)

// fakeRun pretends every command works, except one, and writes the binaries.
func fakeRun(fail string) (versions.Run, *[]string) {
	var ran []string
	return func(_ context.Context, dir string, argv []string) (string, error) {
		line := strings.Join(argv, " ")
		ran = append(ran, line)
		if fail != "" && strings.Contains(line, fail) {
			return "boom: cannot build", errors.New("exit status 1")
		}
		for i, a := range argv {
			if a == "-o" {
				os.WriteFile(filepath.FromSlash(argv[i+1]), []byte("exe"), 0o755)
			}
		}
		return "abc123\n", nil
	}, &ran
}

func TestBuildThenSwitchThenFallBack(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	installed := filepath.Join(t.TempDir(), "tealprint-desktop.exe")

	// The installed app starts: it is remembered, nothing to hand over to.
	if target, _ := versions.Launch(home, installed); target != "" {
		t.Fatalf("first start handed over to %s", target)
	}

	run, ran := fakeRun("")
	v, err := versions.Build(context.Background(), home, repo, versions.Steps(home), run)
	if err != nil || v.Status != versions.Ready || v.Commit != "abc123" {
		t.Fatalf("build = %+v %v", v, err)
	}
	joined := strings.Join(*ran, "\n")
	if !strings.Contains(joined, "-X main.version="+v.ID) || !strings.Contains(joined, "-home "+home+" -check") {
		t.Fatalf("steps ran:\n%s", joined)
	}

	if _, err := versions.Use(home, "nope"); err == nil {
		t.Fatal("an unknown version was chosen")
	}
	if _, err := versions.Use(home, v.ID); err != nil {
		t.Fatal(err)
	}
	newExe := filepath.Join(versions.Dir(home, v.ID), versions.Desktop)
	if got := versions.Target(home, installed); got != newExe {
		t.Fatalf("target = %s", got)
	}
	// The installed app starts again and hands over to the new version...
	if target, _ := versions.Launch(home, installed); target != newExe {
		t.Fatalf("handover = %q", target)
	}
	// ...which never reports healthy: the next start falls back.
	if target, _ := versions.Launch(home, installed); target != "" {
		t.Fatalf("a version that never started was launched again: %q", target)
	}
	s, _ := versions.Load(home)
	if s.Current != "" || s.Find(v.ID).Status != versions.Failed {
		t.Fatalf("after fallback: %+v", s)
	}

	// A healthy start sticks.
	v2, _ := versions.Build(context.Background(), home, repo, versions.Steps(home), run)
	versions.Use(home, v2.ID)
	exe2 := filepath.Join(versions.Dir(home, v2.ID), versions.Desktop)
	versions.Launch(home, installed)
	if target, _ := versions.Launch(home, exe2); target != "" {
		t.Fatalf("the version itself was told to hand over to %q", target)
	}
	versions.Healthy(home, exe2)
	if target, _ := versions.Launch(home, installed); target != exe2 {
		t.Fatalf("after a healthy start: %q", target)
	}
	// Choosing the installed app again: the running version hands back.
	versions.Healthy(home, exe2)
	versions.Use(home, "")
	if target, _ := versions.Launch(home, exe2); target != installed {
		t.Fatalf("back to installed = %q", target)
	}
}

func TestFailedBuildIsRecorded(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	run, _ := fakeRun("npm run build")
	v, err := versions.Build(context.Background(), home, repo, versions.Steps(home), run)
	if err == nil || v.Status != versions.Failed || !strings.Contains(v.Error, "建置前端") || !strings.Contains(v.Log, "boom") {
		t.Fatalf("failed build = %+v %v", v, err)
	}
	if _, err := versions.Use(home, v.ID); err == nil {
		t.Fatal("a failed version was chosen")
	}
}
