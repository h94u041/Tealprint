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
	"path/filepath"
	"sort"
	"strings"

	"tealprint/internal/store"
)

// Snapshot is the working tree before a construction: HEAD plus the content of
// every file that already differed from HEAD (spec 7, v1 construction). Files
// clean at snapshot time can be restored from HEAD.
type Snapshot struct {
	Head  string            `json:"head"`
	Saved map[string]string `json:"saved"` // path -> object hash; "" means the file did not exist
	// Sizes of tracked files that were clean, so a restore can pick the exact
	// bytes when Git converts line endings on checkout (core.autocrlf).
	Sizes map[string]int64 `json:"sizes"`
}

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

// TakeSnapshot records the working tree. The project must be a Git repo.
func TakeSnapshot(ctx context.Context, root string, objects store.Objects) (Snapshot, error) {
	if out, err := git(ctx, root, "rev-parse", "--is-inside-work-tree"); err != nil || strings.TrimSpace(string(out)) != "true" {
		return Snapshot{}, errors.New("施工需要 Git：這個專案資料夾不是 Git repo（請先執行 git init）")
	}
	snap := Snapshot{Saved: map[string]string{}, Sizes: map[string]int64{}}
	if out, err := git(ctx, root, "rev-parse", "HEAD"); err == nil {
		snap.Head = strings.TrimSpace(string(out))
	}
	paths, err := dirtyPaths(ctx, root)
	if err != nil {
		return Snapshot{}, err
	}
	if out, err := git(ctx, root, "ls-files", "-z"); err == nil {
		for _, p := range bytes.Split(out, []byte{0}) {
			if len(p) == 0 {
				continue
			}
			if st, err := os.Stat(filepath.Join(root, filepath.FromSlash(string(p)))); err == nil {
				snap.Sizes[string(p)] = st.Size()
			}
		}
	}
	for _, p := range paths {
		delete(snap.Sizes, p)
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
		if errors.Is(err, os.ErrNotExist) {
			snap.Saved[p] = ""
			continue
		}
		if err != nil {
			return Snapshot{}, err
		}
		h, err := objects.PutObject(ctx, data)
		if err != nil {
			return Snapshot{}, err
		}
		snap.Saved[p] = h
	}
	return snap, nil
}

func contentHash(root, p string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), true
}

// Changed lists the files that differ from the snapshot.
func Changed(ctx context.Context, root string, snap Snapshot) ([]string, error) {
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
	for p := range candidates {
		saved, wasDirty := snap.Saved[p]
		current, exists := contentHash(root, p)
		switch {
		case !wasDirty:
			changed = append(changed, p) // clean before, dirty now
		case saved == "" && exists, saved != "" && current != saved:
			changed = append(changed, p)
		}
	}
	sort.Strings(changed)
	return changed, nil
}

// Restore puts the given files back to how they were at the snapshot.
func Restore(ctx context.Context, root string, snap Snapshot, objects store.Objects, paths []string) error {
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
