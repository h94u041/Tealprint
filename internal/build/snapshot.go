package build

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/h94u041/tig"
	"tealprint/internal/docs"
	"tealprint/internal/store"
)

// Snapshots (spec 7, 8; R8) are tig's (internal/tig): content-addressed
// objects, one tree object per folder, a chain of snapshot records taken at
// key moments. Git is not needed; a Git project can export a confirmed
// construction as a commit.
//
// Snapshots from before (Head, Saved, Sizes: HEAD plus the files that already
// differed from it) still load, and are compared and restored through Git.

type Snapshot struct {
	// Tree is the root tree object; ID the tig snapshot record, when there is one.
	Tree string `json:"tree,omitempty"`
	ID   string `json:"id,omitempty"`

	// The earlier Git-based snapshot.
	Head  string            `json:"head,omitempty"`
	Saved map[string]string `json:"saved,omitempty"` // path -> object hash; "" means the file did not exist
	Sizes map[string]int64  `json:"sizes,omitempty"`
}

// ProjectFiles lists the project's files (tig.Files).
func ProjectFiles(ctx context.Context, root string, skip []string) ([]string, error) {
	return tig.Files(ctx, root, withoutFootprints(skip))
}

// withoutFootprints leaves TealPrint's records out of what counts as the project:
// writing one is not a change anyone has to look at.
func withoutFootprints(skip []string) []string {
	return append(slices.Clone(skip), docs.FootprintDir)
}

func isGitRepo(ctx context.Context, root string) bool {
	out, err := git(ctx, root, "rev-parse", "--is-inside-work-tree")
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

// IsGitRepo reports whether the project folder is in a Git repository.
func IsGitRepo(ctx context.Context, root string) bool { return isGitRepo(ctx, root) }

// TakeSnapshot records the project's files as they are now (a manual scan).
func TakeSnapshot(ctx context.Context, p Project) (Snapshot, error) {
	return Snap(ctx, p, tig.ReasonScan, "")
}

// Snap records the project as it is now in tig, for a reason (a key moment).
func Snap(ctx context.Context, p Project, reason, actor string) (Snapshot, error) {
	s, _, err := p.Tig().Take(ctx, reason, actor)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Tree: s.Tree, ID: s.ID}, nil
}

// Changed lists the files that differ from the snapshot.
func Changed(ctx context.Context, p Project, snap Snapshot) ([]string, error) {
	if snap.Tree == "" {
		return gitChanged(ctx, p.Root, snap)
	}
	cs, err := p.Tig().Changed(ctx, snap.Tree)
	return tig.Paths(cs), err
}

// Restore puts the given files back to how they were at the snapshot.
func Restore(ctx context.Context, p Project, snap Snapshot, paths []string) error {
	if snap.Tree == "" {
		return gitRestore(ctx, p.Root, snap, p.Objects, paths)
	}
	return p.Tig().Restore(ctx, snap.Tree, paths)
}

// snapshotContent is a file's content at the snapshot, and whether it existed.
func snapshotContent(ctx context.Context, p Project, snap Snapshot, rel string) ([]byte, bool) {
	if snap.Tree == "" {
		return gitContent(ctx, p.Root, snap, p.Objects, rel)
	}
	return p.Tig().Content(ctx, snap.Tree, rel)
}

// withFiles is the snapshot with the given files as they are now (gone ones
// removed); every other file keeps its snapshot content.
func withFiles(ctx context.Context, p Project, snap Snapshot, paths []string) (Snapshot, error) {
	tree, err := p.Tig().With(ctx, snap.Tree, paths)
	if err != nil {
		return snap, err
	}
	return Snapshot{Tree: tree}, nil
}

// Commit exports files of a construction to Git as one commit: only those
// files, whatever else is staged.
func Commit(ctx context.Context, root string, paths []string, message string) (string, error) {
	if !isGitRepo(ctx, root) {
		return "", errors.New("這個專案資料夾不是 Git repo")
	}
	if len(paths) == 0 {
		return "", errors.New("這次施工沒有改到檔案")
	}
	args := append([]string{"add", "-A", "--"}, paths...)
	if _, err := git(ctx, root, args...); err != nil {
		return "", err
	}
	args = append([]string{"commit", "-m", message, "--"}, paths...)
	if _, err := git(ctx, root, args...); err != nil {
		return "", err
	}
	out, err := git(ctx, root, "rev-parse", "HEAD")
	return strings.TrimSpace(string(out)), err
}

// ---- The earlier Git-based snapshot (still loaded, never taken) ----

func git(ctx context.Context, root string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// dirtyPaths lists files that differ from HEAD or are untracked.
func dirtyPaths(ctx context.Context, root string) ([]string, error) {
	out, err := git(ctx, root, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	var paths []string
	fields := bytes.Split(out, []byte{0})
	for i := 0; i < len(fields); i++ {
		f := string(fields[i])
		if len(f) < 4 {
			continue
		}
		status, path := f[:2], f[3:]
		paths = append(paths, path)
		if status[0] == 'R' || status[0] == 'C' { // the next field is the original path
			i++
			if i < len(fields) && len(fields[i]) > 0 {
				paths = append(paths, string(fields[i]))
			}
		}
	}
	return paths, nil
}

func contentHash(root, p string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), true
}

// gitChanged lists the files that differ from a Git-based snapshot, also
// when HEAD moved since (the user committed in between).
func gitChanged(ctx context.Context, root string, snap Snapshot) ([]string, error) {
	now, err := dirtyPaths(ctx, root)
	if err != nil {
		return nil, err
	}
	candidates := map[string]bool{}
	for _, p := range now {
		candidates[p] = true
	}
	for p := range snap.Saved {
		candidates[p] = true
	}
	var changed []string
	seen := map[string]bool{}
	for p := range candidates {
		saved, wasDirty := snap.Saved[p]
		current, exists := contentHash(root, p)
		switch {
		case !wasDirty:
			changed = append(changed, p) // clean before, dirty now
		case saved == "" && exists, saved != "" && current != saved:
			changed = append(changed, p)
		default:
			continue
		}
		seen[p] = true
	}
	head := ""
	if out, err := git(ctx, root, "rev-parse", "HEAD"); err == nil {
		head = strings.TrimSpace(string(out))
	}
	if snap.Head != "" && head != "" && head != snap.Head {
		if out, err := git(ctx, root, "diff", "--name-only", "-z", snap.Head, head); err == nil {
			for _, p := range bytes.Split(out, []byte{0}) {
				rel := string(p)
				if rel == "" || seen[rel] {
					continue
				}
				if _, wasDirty := snap.Saved[rel]; wasDirty {
					continue // compared with its saved content already
				}
				before, existed := gitContent(ctx, root, snap, nil, rel)
				after, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
				if existed != (err == nil) || (existed && normalize(before) != normalize(after)) {
					changed = append(changed, rel)
					seen[rel] = true
				}
			}
		}
	}
	sort.Strings(changed)
	return changed, nil
}

func gitRestore(ctx context.Context, root string, snap Snapshot, objects store.Objects, paths []string) error {
	for _, p := range paths {
		full := filepath.Join(root, filepath.FromSlash(p))
		if saved, wasDirty := snap.Saved[p]; wasDirty {
			if saved == "" {
				if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
				continue
			}
			data, err := objects.GetObject(ctx, saved)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(full, data, 0o644); err != nil {
				return err
			}
			continue
		}
		// Clean at snapshot: HEAD has the old content, or the file did not exist.
		if snap.Head != "" {
			if blob, err := git(ctx, root, "cat-file", "blob", snap.Head+":"+p); err == nil {
				if err := restoreFromHead(ctx, root, snap, p, full, blob); err != nil {
					return err
				}
				continue
			}
		}
		if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// restoreFromHead writes the exact bytes a clean file had: the blob as stored,
// or the blob with CRLF line endings (Git's autocrlf on checkout), whichever
// matches the size recorded at snapshot time. Without a recorded size it falls
// back to git checkout.
func restoreFromHead(ctx context.Context, root string, snap Snapshot, p, full string, blob []byte) error {
	if size, ok := snap.Sizes[p]; ok {
		lf := bytes.ReplaceAll(blob, []byte("\r\n"), []byte("\n"))
		crlf := bytes.ReplaceAll(lf, []byte("\n"), []byte("\r\n"))
		for _, candidate := range [][]byte{blob, crlf} {
			if int64(len(candidate)) == size {
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					return err
				}
				return os.WriteFile(full, candidate, 0o644)
			}
		}
	}
	_, err := git(ctx, root, "checkout", snap.Head, "--", p)
	return err
}

func gitContent(ctx context.Context, root string, snap Snapshot, objects store.Objects, rel string) ([]byte, bool) {
	if saved, wasDirty := snap.Saved[rel]; wasDirty {
		if saved == "" || objects == nil {
			return nil, saved != ""
		}
		data, err := objects.GetObject(ctx, saved)
		return data, err == nil
	}
	if snap.Head == "" {
		return nil, false
	}
	blob, err := git(ctx, root, "cat-file", "blob", snap.Head+":"+path.Clean(rel))
	if err != nil {
		return nil, false
	}
	return blob, true
}
