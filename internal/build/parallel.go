package build

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/h94u041/tig"
)

// 並行施工 (item 4): a project can build several constructions at once. With
// one at a time (the default) a construction builds in the project folder, as
// always. With more, every construction builds in its own workspace: a copy
// of the project as its "before" snapshot, so what it changes, what its tests
// see and what undoing it takes back are its own. When it ends its changes
// are merged into the project folder; the 施工鍊 already keeps two
// constructions of the same block from running together, and a file that
// changed in the project meanwhile is never overwritten.

// MaxParallel is the most constructions a project builds at once.
const MaxParallel = 4

// ErrMergeConflict means a workspace's changes could not be merged: the
// project folder changed the same files meanwhile.
var ErrMergeConflict = errors.New("合併衝突")

// parallel is how many constructions the project builds at once now.
func (p Project) parallel() int {
	if p.Parallel == nil {
		return 1
	}
	return max(1, min(p.Parallel(), MaxParallel))
}

// slots are a project's running constructions.
type slots struct {
	n int
	// inPlace: the one running builds in the project folder; nothing else runs.
	inPlace bool
}

// take gives a construction a place to run, if there is one now: the project
// folder when the project builds one at a time, otherwise its own workspace.
// full says how many run at once when there is none.
func (r *Runner) take(p Project) (inPlace, ok bool, full int) {
	limit := p.parallel()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.slots == nil {
		r.slots = map[string]*slots{}
	}
	s := r.slots[p.ID]
	if s == nil {
		s = &slots{}
		r.slots[p.ID] = s
	}
	switch {
	case s.inPlace:
		return false, false, 1
	case limit == 1 && s.n > 0, s.n >= limit:
		return false, false, max(s.n, limit)
	case limit == 1:
		s.n, s.inPlace = 1, true
		return true, true, 0
	}
	s.n++
	return false, true, 0
}

// give frees the place a construction ran in.
func (r *Runner) give(projectID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.slots[projectID]; s != nil {
		s.n--
		s.inPlace = false
		if s.n <= 0 {
			delete(r.slots, projectID)
		}
	}
}

// issue gives a construction's builder its identity token, which also says
// which construction it works for (several can run at once).
func (r *Runner) issue(p Project, csID string) string {
	token := r.Tokens.IssueToken(actorOf(r.builderFor(p)), p.ID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tokens == nil {
		r.tokens = map[string]string{}
	}
	r.tokens[token] = csID
	return token
}

func (r *Runner) revoke(token string) {
	r.Tokens.RevokeToken(token)
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tokens, token)
}

// ActiveFor is the construction a builder's token works for; any other token
// (the user's) gets the project's running construction, as Active.
func (r *Runner) ActiveFor(projectID, token string) (string, bool) {
	r.mu.Lock()
	cs, ok := r.tokens[token]
	r.mu.Unlock()
	if ok {
		return cs, true
	}
	return r.Active(projectID)
}

// depDirs are folders of installed dependencies: a workspace links to the
// project's instead of copying them (they are not the project's files).
var depDirs = []string{"node_modules", ".venv", "venv"}

// workspace is a construction's own copy of the project.
type workspace struct {
	dir   string
	links []string
}

// openWorkspace makes a construction's workspace from its "before" snapshot.
// In a Git project the copy is a Git repository of its own with the same
// files, so what .gitignore leaves out is left out there too.
func openWorkspace(ctx context.Context, p Project, csID string, snap Snapshot) (Project, *workspace, error) {
	base := p.Cache
	if base == "" {
		base = filepath.Join(os.TempDir(), "tealprint")
	}
	w := &workspace{dir: filepath.Join(base, "workspaces", csID)}
	w.close() // what an earlier run left
	ws := p
	ws.Root = w.dir
	ws.Cache = w.dir + ".tig"
	ws.Skip = append(slices.Clone(p.Skip), depDirs...)
	ws.Hands.Root = w.dir
	if p.Joined() {
		ws.TigShared = filepath.Join(p.Root, ".tig", "objects")
	}
	for _, d := range []string{ws.Root, ws.Cache} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return ws, w, err
		}
	}
	files, err := tig.ReadTree(ctx, p.Tig().Objects, snap.Tree)
	if err != nil {
		return ws, w, err
	}
	paths := make([]string, 0, len(files))
	for rel := range files {
		paths = append(paths, rel)
	}
	slices.Sort(paths)
	if err := ws.Tig().Restore(ctx, snap.Tree, paths); err != nil {
		return ws, w, err
	}
	if isGitRepo(ctx, p.Root) {
		if err := gitWorkspace(ctx, ws, paths); err != nil {
			return ws, w, fmt.Errorf("工作區的 Git：%w", err)
		}
	}
	for _, rel := range dependencies(p) {
		at := filepath.Join(w.dir, filepath.FromSlash(rel))
		if _, err := os.Lstat(at); err == nil || os.MkdirAll(filepath.Dir(at), 0o755) != nil {
			continue
		}
		if err := link(ctx, filepath.Join(p.Root, filepath.FromSlash(rel)), at); err == nil {
			w.links = append(w.links, at)
		}
	}
	return ws, w, nil
}

// gitWorkspace makes the workspace a Git repository holding its files as
// they are, committed, so the builder's git diff shows its own changes.
func gitWorkspace(ctx context.Context, ws Project, paths []string) error {
	list := filepath.Join(ws.Cache, "paths")
	if err := os.WriteFile(list, []byte(strings.Join(paths, "\x00")), 0o644); err != nil {
		return err
	}
	conf := []string{"-c", "core.autocrlf=false", "-c", "core.safecrlf=false", "-c", "user.name=TealPrint", "-c", "user.email=tealprint@localhost", "-c", "commit.gpgsign=false"}
	steps := [][]string{
		{"init", "-q"},
		append(conf, "--literal-pathspecs", "add", "-f", "--pathspec-from-file="+list, "--pathspec-file-nul"),
		append(conf, "commit", "-q", "--no-verify", "--allow-empty", "-m", "施工前"),
	}
	for _, args := range steps {
		if len(paths) == 0 && args[len(args)-1] == "--pathspec-file-nul" {
			continue
		}
		if _, err := git(ctx, ws.Root, args...); err != nil {
			return err
		}
	}
	return nil
}

// dependencies are the project's dependency folders (depDirs), a few levels deep.
func dependencies(p Project) []string {
	skip := map[string]bool{".git": true, ".tig": true, ".tealprint": true}
	for _, s := range p.Skip {
		skip[s] = true
	}
	var out []string
	filepath.WalkDir(p.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || path == p.Root {
			return nil
		}
		rel, _ := filepath.Rel(p.Root, path)
		rel = filepath.ToSlash(rel)
		switch {
		case slices.Contains(depDirs, d.Name()):
			out = append(out, rel)
			return filepath.SkipDir
		case skip[d.Name()] || strings.Count(rel, "/") >= 3:
			return filepath.SkipDir
		}
		return nil
	})
	return out
}

// link makes at point to the folder target: a junction on Windows (no
// administrator needed), a symbolic link elsewhere.
func link(ctx context.Context, target, at string) error {
	if runtime.GOOS == "windows" {
		return exec.CommandContext(ctx, "cmd", "/c", "mklink", "/J", at, target).Run()
	}
	return os.Symlink(target, at)
}

// close removes the workspace: the links first. (os.RemoveAll removes a link
// itself, never what it points to, so one an earlier run left is safe too.)
func (w *workspace) close() {
	for _, l := range w.links {
		os.Remove(l)
	}
	w.links = nil
	os.RemoveAll(w.dir)
	os.RemoveAll(w.dir + ".tig")
}

// merge brings a workspace's changes into the project folder and returns
// them. A file that also changed in the project folder since the snapshot
// (another construction, or you) is not overwritten: then nothing is merged.
func merge(ctx context.Context, p, ws Project, snap Snapshot) ([]string, error) {
	mine, err := ws.Tig().Changed(ctx, snap.Tree)
	if err != nil {
		return nil, err
	}
	if len(mine) == 0 {
		return []string{}, nil
	}
	theirs, err := p.Tig().Changed(ctx, snap.Tree)
	if err != nil {
		return nil, err
	}
	other := map[string]bool{}
	for _, c := range theirs {
		other[c.Path] = true
	}
	var clash []string
	for _, c := range mine {
		if other[c.Path] {
			clash = append(clash, c.Path)
		}
	}
	if len(clash) > 0 {
		return nil, fmt.Errorf("%w：施工期間專案裡的 %s 也被改了，這次施工的結果沒有合併進專案，可以重新施工", ErrMergeConflict, strings.Join(clash, "、"))
	}
	for _, c := range mine {
		dst := filepath.Join(p.Root, filepath.FromSlash(c.Path))
		if c.Op == "delete" {
			if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			continue
		}
		src := filepath.Join(ws.Root, filepath.FromSlash(c.Path))
		data, err := os.ReadFile(src)
		if err != nil {
			return nil, err
		}
		mode := fs.FileMode(0o644)
		if fi, err := os.Stat(src); err == nil {
			mode = fi.Mode().Perm()
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(dst, data, mode); err != nil {
			return nil, err
		}
	}
	return tig.Paths(mine), nil
}
