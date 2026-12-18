package build_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tealprint/internal/build"
	"tealprint/internal/store"
)

// plainFolder is a project without Git.
func plainFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "src/combat/damage.ts", "export const crit = 1;\n")
	write(t, dir, "src/map/grid.ts", "export const size = 8;\n")
	write(t, dir, "notes.txt", "draft\n")
	write(t, dir, "node_modules/lib/index.js", "installed\n")
	return dir
}

func TestProjectWithoutGitBuildsAndUndoes(t *testing.T) {
	dir := plainFolder(t)
	p, en := setup(t, dir)
	ctx := context.Background()
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	r := &build.Runner{Builder: &fakeBuilder{dir: dir}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	d, _ := en.Projection().Detail("cs")
	res := d.Node.Attrs["result"].(map[string]any)
	if got := strings.Join(toStrings(res["changedFiles"]), ","); got != "src/combat/crit.ts,src/combat/damage.ts,src/map/grid.ts" {
		t.Fatalf("changed = %s", got)
	}
	if err := build.Merge(ctx, p, "cs", false); err != nil {
		t.Fatal(err)
	}
	if err := build.Undo(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "src/combat/damage.ts"); got != "export const crit = 1;\n" {
		t.Errorf("damage.ts = %q", got)
	}
	if got := read(t, dir, "src/combat/crit.ts"); got != "<missing>" {
		t.Errorf("the new file stayed: %q", got)
	}
	if got := read(t, dir, "node_modules/lib/index.js"); got != "installed\n" {
		t.Errorf("installed packages were touched: %q", got)
	}
}

func TestExternalChangesWithoutGit(t *testing.T) {
	dir := plainFolder(t)
	p, _ := setup(t, dir)
	ctx := context.Background()
	if err := build.TakeBaseline(ctx, p, "test"); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "src/map/grid.ts", "export const size = 12;\n")
	write(t, dir, "src/map/new.ts", "export {};\n")
	hash, changes, err := build.ExternalChanges(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, c := range changes {
		paths = append(paths, c.Op+" "+c.Path)
	}
	if got := strings.Join(paths, ","); got != "modify src/map/grid.ts,add src/map/new.ts" {
		t.Fatalf("external changes = %s", got)
	}
	if err := build.RollbackExternal(ctx, p, hash, []string{"src/map/grid.ts", "src/map/new.ts"}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "src/map/grid.ts"); got != "export const size = 8;\n" {
		t.Errorf("grid.ts = %q", got)
	}
	if got := read(t, dir, "src/map/new.ts"); got != "<missing>" {
		t.Errorf("new.ts stayed: %q", got)
	}
	// Recording a change moves the baseline for that file only.
	write(t, dir, "notes.txt", "final\n")
	write(t, dir, "src/map/grid.ts", "export const size = 13;\n")
	hash, changes, _ = build.ExternalChanges(ctx, p)
	if err := build.RecordExternal(ctx, p, hash, changes[:1], ""); err != nil { // notes.txt
		t.Fatal(err)
	}
	if _, changes, _ = build.ExternalChanges(ctx, p); len(changes) != 1 || changes[0].Path != "src/map/grid.ts" {
		t.Errorf("after recording notes.txt: %+v", changes)
	}
}

// countingObjects counts content stored for the first time.
type countingObjects struct {
	store.Objects
	seen map[string]bool
	new  int
}

func (c *countingObjects) PutObject(ctx context.Context, data []byte) (string, error) {
	h, err := c.Objects.PutObject(ctx, data)
	if !c.seen[h] {
		c.seen[h] = true
		c.new++
	}
	return h, err
}

func TestSnapshotsKeepContentOnce(t *testing.T) {
	dir := plainFolder(t)
	for i := 0; i < 30; i++ {
		write(t, dir, "assets/copy"+string(rune('a'+i%26))+string(rune('0'+i/26))+".txt", "the same content\n")
	}
	p, _ := setup(t, dir)
	p.Cache = t.TempDir() // tig keeps its head here
	objects := &countingObjects{Objects: p.Objects, seen: map[string]bool{}}
	p.Objects = objects
	ctx := context.Background()
	first, err := build.TakeSnapshot(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	// 4 different contents, 5 folders (root, src, src/combat, src/map, assets), 1 snapshot record.
	if objects.new != 10 {
		t.Errorf("first snapshot stored %d objects, want 10", objects.new)
	}
	objects.new = 0
	second, _ := build.TakeSnapshot(ctx, p)
	if second.Tree != first.Tree || objects.new != 0 {
		t.Errorf("an unchanged project stored %d new objects", objects.new)
	}
	write(t, dir, "src/map/grid.ts", "export const size = 9;\n")
	objects.new = 0
	third, _ := build.TakeSnapshot(ctx, p)
	// The file, its folder, src, the root and the record; src/combat and assets are reused.
	if third.Tree == first.Tree || objects.new != 5 {
		t.Errorf("one changed file stored %d new objects, want 5", objects.new)
	}
}

func TestUnchangedFilesAreNotReadAgain(t *testing.T) {
	dir := plainFolder(t)
	p, _ := setup(t, dir)
	p.Cache = t.TempDir()
	ctx := context.Background()
	old := time.Now().Add(-time.Hour)
	file := filepath.Join(dir, "notes.txt")
	os.Chtimes(file, old, old)
	snap, err := build.TakeSnapshot(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	// Same size and time: the cache is trusted, the file is not read.
	os.WriteFile(file, []byte("DRAFT\n"), 0o644)
	os.Chtimes(file, old, old)
	if changed, _ := build.Changed(ctx, p, snap); len(changed) != 0 {
		t.Errorf("an unchanged size and time was read again: %v", changed)
	}
	// A new time means it is read.
	now := time.Now()
	os.Chtimes(file, now, now)
	if changed, _ := build.Changed(ctx, p, snap); strings.Join(changed, ",") != "notes.txt" {
		t.Errorf("changed = %v", changed)
	}
}

func TestCommitExportsOnlyTheConstruction(t *testing.T) {
	dir := gitRepo(t)
	p, _ := setup(t, dir)
	ctx := context.Background()
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	r := &build.Runner{Builder: &fakeBuilder{dir: dir}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if err := build.Merge(ctx, p, "cs", false); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "notes.txt", "not part of it\n")
	hash, err := build.Commit(ctx, dir, []string{"src/combat/crit.ts", "src/combat/damage.ts"}, "支援暴擊")
	if err != nil || hash == "" {
		t.Fatalf("commit = %q, %v", hash, err)
	}
	out, _ := exec.Command("git", "-C", dir, "show", "--name-only", "--format=%s", "HEAD").Output()
	if got := strings.Fields(string(out)); strings.Join(got, ",") != "支援暴擊,src/combat/crit.ts,src/combat/damage.ts" {
		t.Errorf("commit = %v", got)
	}
	status, _ := exec.Command("git", "-C", dir, "status", "--porcelain").Output()
	if !strings.Contains(string(status), "src/map/grid.ts") || !strings.Contains(string(status), "notes.txt") {
		t.Errorf("other changes were committed too:\n%s", status)
	}
	if _, err := build.Commit(ctx, plainFolder(t), []string{"a"}, "x"); err == nil {
		t.Error("committed in a folder without Git")
	}
}
