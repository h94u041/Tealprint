package versions

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Step is one command of a build.
type Step struct {
	Name string   // shown to the user
	Dir  string   // relative to the repo
	Argv []string // {{dir}} is replaced by the version folder, {{id}} by its id
	// Skip reports whether the step is not needed (or its tool is missing).
	Skip func(repo string) bool
}

// Steps build TealPrint from its source: core, bindings, frontend, desktop,
// then the new core checks that it can read every project's event log.
func Steps(home string) []Step {
	missing := func(tool string) func(string) bool {
		return func(string) bool { _, err := exec.LookPath(tool); return err != nil }
	}
	return []Step{
		{Name: "建置核心", Argv: []string{"go", "build", "-ldflags", "-X main.version={{id}}", "-o", "{{dir}}/" + Core, "./cmd/tealprint-core"}},
		{Name: "產生介面綁定", Dir: "desktop", Argv: []string{"wails3", "generate", "bindings", "-ts", "-d", "frontend/bindings"}, Skip: missing("wails3")},
		{Name: "安裝前端套件", Dir: "desktop/frontend", Argv: []string{"npm", "ci"},
			Skip: func(repo string) bool {
				_, err := os.Stat(filepath.Join(repo, "desktop", "frontend", "node_modules"))
				return err == nil
			}},
		{Name: "建置前端", Dir: "desktop/frontend", Argv: []string{"npm", "run", "build"}},
		{Name: "建置桌面程式", Dir: "desktop", Argv: []string{"go", "build", "-ldflags", "-H windowsgui -X main.version={{id}}", "-o", "{{dir}}/" + Desktop, "."}},
		{Name: "新版檢查資料", Argv: []string{"{{dir}}/" + Core, "-home", home, "-check"}},
	}
}

// Run is how a step's command runs (replaced in tests).
type Run func(ctx context.Context, dir string, argv []string) (string, error)

// Exec runs a command and returns its combined output.
func Exec(ctx context.Context, dir string, argv []string) (string, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	hide(cmd)
	err := cmd.Run()
	return out.String(), err
}

// Build makes a new version from the repo and records how it went.
func Build(ctx context.Context, home, repo string, steps []Step, run Run) (Version, error) {
	v, err := Begin(ctx, home, repo, run)
	if err != nil {
		return v, err
	}
	return Finish(ctx, home, repo, v, steps, run)
}

// Begin records a new version with status Building, so the user sees it
// before the (long) build runs in Finish.
func Begin(ctx context.Context, home, repo string, run Run) (Version, error) {
	v := Version{ID: time.Now().Format("20060102-150405"), CreatedAt: time.Now().UTC(), Status: Building}
	if out, err := run(ctx, repo, []string{"git", "rev-parse", "--short", "HEAD"}); err == nil {
		v.Commit = strings.TrimSpace(out)
	}
	if out, err := run(ctx, repo, []string{"git", "status", "--porcelain"}); err == nil {
		v.Dirty = strings.TrimSpace(out) != ""
	}
	if _, err := Update(home, func(s *State) error {
		for _, o := range s.Versions {
			if o.Status == Building {
				return fmt.Errorf("版本 %s 正在建置中", o.ID)
			}
		}
		s.Versions = append(s.Versions, v)
		return nil
	}); err != nil {
		return v, err
	}
	return v, nil
}

// Finish runs the steps for a version made by Begin.
func Finish(ctx context.Context, home, repo string, v Version, steps []Step, run Run) (Version, error) {
	dir := Dir(home, v.ID)
	set := func(change func(*Version)) {
		Update(home, func(s *State) error {
			if p := s.Find(v.ID); p != nil {
				change(p)
				v = *p
			}
			return nil
		})
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		set(func(p *Version) { p.Status, p.Error = Failed, err.Error() })
		return v, err
	}
	for _, step := range steps {
		if step.Skip != nil && step.Skip(repo) {
			continue
		}
		set(func(p *Version) { p.Step = step.Name })
		argv := make([]string, len(step.Argv))
		for i, a := range step.Argv {
			a = strings.ReplaceAll(a, "{{dir}}", filepath.ToSlash(dir))
			argv[i] = strings.ReplaceAll(a, "{{id}}", v.ID)
		}
		out, err := run(ctx, filepath.Join(repo, filepath.FromSlash(step.Dir)), argv)
		if err != nil {
			set(func(p *Version) {
				p.Status, p.Error, p.Log = Failed, fmt.Sprintf("%s失敗：%v", step.Name, err), tail(out, 4000)
			})
			return v, fmt.Errorf("%s: %w", step.Name, err)
		}
	}
	set(func(p *Version) { p.Status, p.Step = Ready, "" })
	return v, nil
}

// Interrupted marks builds that were running when the core stopped.
func Interrupted(home string) error {
	_, err := Update(home, func(s *State) error {
		for i := range s.Versions {
			if s.Versions[i].Status == Building {
				s.Versions[i].Status, s.Versions[i].Error = Failed, "建置中途核心結束了"
			}
		}
		return nil
	})
	return err
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}
