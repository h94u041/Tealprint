package build

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Readiness says whether a project can be constructed, and what TealPrint
// found when it looked at the folder (spec 3.5, 7).
type Readiness struct {
	GitInstalled bool     `json:"gitInstalled"`
	GitRepo      bool     `json:"gitRepo"`
	HasCommits   bool     `json:"hasCommits"`
	Changed      int      `json:"changed"`   // files that differ from the last commit
	Languages    []string `json:"languages"` // from marker files at the root
	TestCommand  []string `json:"testCommand"`
	Ignored      []string `json:"ignored"` // folder names from .gitignore
	Ready        bool     `json:"ready"`   // construction can start (always: Git is optional)
}

// markers recognize a project's languages from files at its root.
var markers = []struct{ file, language string }{
	{"go.mod", "Go"},
	{"package.json", "JavaScript / TypeScript"},
	{"pyproject.toml", "Python"},
	{"requirements.txt", "Python"},
	{"setup.py", "Python"},
	{"Cargo.toml", "Rust"},
	{"pom.xml", "Java"},
	{"build.gradle", "Java / Kotlin"},
	{"build.gradle.kts", "Java / Kotlin"},
	{"composer.json", "PHP"},
	{"Gemfile", "Ruby"},
	{"Package.swift", "Swift"},
	{"CMakeLists.txt", "C / C++"},
}

// Inspect looks at a project folder without changing it.
func Inspect(ctx context.Context, root string) Readiness {
	// Construction never needs Git: TealPrint keeps its own snapshots.
	r := Readiness{Languages: []string{}, Ignored: GitignoreDirs(root), TestCommand: DefaultTestCommand(root), Ready: true}
	seen := map[string]bool{}
	add := func(l string) {
		if !seen[l] {
			seen[l] = true
			r.Languages = append(r.Languages, l)
		}
	}
	for _, m := range markers {
		if fileExists(filepath.Join(root, m.file)) {
			add(m.language)
		}
	}
	if sln, _ := filepath.Glob(filepath.Join(root, "*.sln")); len(sln) > 0 {
		add("C#")
	} else if proj, _ := filepath.Glob(filepath.Join(root, "*.csproj")); len(proj) > 0 {
		add("C#")
	}
	if r.TestCommand == nil {
		r.TestCommand = []string{}
	}
	if _, err := exec.LookPath("git"); err != nil {
		return r
	}
	r.GitInstalled = true
	if out, err := git(ctx, root, "rev-parse", "--show-toplevel"); err != nil || !samePath(strings.TrimSpace(string(out)), root) {
		return r // not a repo, or only a subfolder of one: snapshots need the repo root
	}
	r.GitRepo = true
	if _, err := git(ctx, root, "rev-parse", "--verify", "HEAD"); err == nil {
		r.HasCommits = true
	}
	if paths, err := dirtyPaths(ctx, root); err == nil {
		r.Changed = len(paths)
	}
	return r
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(filepath.FromSlash(a)), filepath.Clean(filepath.FromSlash(b)))
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// GitignoreDirs returns the plain folder names in the root .gitignore
// ("node_modules/", "/dist"); patterns with wildcards or paths are left to Git.
func GitignoreDirs(root string) []string {
	f, err := os.Open(filepath.Join(root, ".gitignore"))
	if err != nil {
		return []string{}
	}
	defer f.Close()
	out := []string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") || strings.ContainsAny(line, "*?[") {
			continue
		}
		name := strings.Trim(line, "/")
		if name == "" || strings.Contains(name, "/") {
			continue
		}
		if st, err := os.Stat(filepath.Join(root, name)); err == nil && st.IsDir() {
			out = append(out, name)
		}
	}
	return out
}

// defaultIgnore is written to .gitignore when TealPrint creates the repo and
// the project has none, so dependencies and build output are not committed.
var defaultIgnore = []string{"node_modules", "dist", "build", "out", "target", "bin", "obj", ".venv", "venv", "__pycache__", ".next", "coverage"}

// GitInit makes the folder ready for construction: a Git repo at the root
// with a first commit. It never rewrites existing history.
func GitInit(ctx context.Context, root string) (Readiness, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return Inspect(ctx, root), errors.New("找不到 git，請先安裝 Git（https://git-scm.com）")
	}
	before := Inspect(ctx, root)
	if before.HasCommits {
		return before, nil
	}
	if !before.GitRepo {
		if _, err := git(ctx, root, "init"); err != nil {
			return before, err
		}
		if !fileExists(filepath.Join(root, ".gitignore")) {
			var lines []string
			for _, d := range defaultIgnore {
				if st, err := os.Stat(filepath.Join(root, d)); err == nil && st.IsDir() {
					lines = append(lines, d+"/")
				}
			}
			if len(lines) > 0 {
				if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
					return before, err
				}
			}
		}
	}
	if _, err := git(ctx, root, "add", "-A"); err != nil {
		return Inspect(ctx, root), err
	}
	msg := "TealPrint：施工前的初始快照"
	if _, err := git(ctx, root, "commit", "-q", "-m", msg); err != nil {
		// No Git identity configured: commit as TealPrint rather than guess the user's.
		if _, err2 := git(ctx, root, "-c", "user.name=TealPrint", "-c", "user.email=tealprint@localhost", "commit", "-q", "-m", msg); err2 != nil {
			return Inspect(ctx, root), err
		}
	}
	return Inspect(ctx, root), nil
}

// DefaultTestCommand picks the project's tests (spec 7, v1 construction).
func DefaultTestCommand(root string) []string {
	has := func(name string) bool { return fileExists(filepath.Join(root, name)) }
	switch {
	case has("go.mod"):
		return []string{"go", "test", "./..."}
	case has("package.json"):
		data, err := os.ReadFile(filepath.Join(root, "package.json"))
		if err != nil {
			return nil
		}
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(data, &pkg) == nil {
			if t := pkg.Scripts["test"]; t != "" && !strings.Contains(t, "no test specified") {
				return []string{"npm", "test"}
			}
		}
	case has("Cargo.toml"):
		return []string{"cargo", "test"}
	case has("pyproject.toml"), has("pytest.ini"), has("setup.py"), has("requirements.txt"):
		return []string{"python", "-m", "pytest"}
	case has("pom.xml"):
		return []string{"mvn", "-q", "test"}
	case has("gradlew.bat"):
		return []string{filepath.Join(root, "gradlew.bat"), "test"}
	case has("build.gradle"), has("build.gradle.kts"):
		return []string{"gradle", "test"}
	}
	if sln, _ := filepath.Glob(filepath.Join(root, "*.sln")); len(sln) > 0 {
		return []string{"dotnet", "test"}
	}
	return nil
}
