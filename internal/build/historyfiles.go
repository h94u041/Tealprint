package build

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// The files of a block's history and their diffs. A construction shows the
// whole change between tig's snapshots before and after it, like a Git
// commit, each file with the builder's steps; changes recorded as made
// outside TealPrint, the project's Git commits and what tig found at its key
// moments join the history too, as far as they touch the block's files.

const (
	gitHistoryMax = 100 // commits read for a block
	tigHistoryMax = 200 // snapshots read for a block
	diffContext   = 3   // unchanged lines kept around a change
	diffMaxBytes  = 1 << 20
)

// DiffQuery says where a file's diff comes from: two tig trees, a Git
// commit, or the marks (steps) that made it.
type DiffQuery struct {
	Path          string
	Before, After string
	Commit        string
	Marks         []int64
}

var hashPattern = regexp.MustCompile(`^[0-9a-f]{7,128}$`)

// HistoryDiff is one file's diff in a block's history, with long unchanged
// stretches folded.
func HistoryDiff(ctx context.Context, p Project, q DiffQuery) (string, error) {
	if q.Path == "" || strings.HasPrefix(q.Path, "-") || strings.HasPrefix(q.Path, "/") || strings.Contains(q.Path, "..") || strings.ContainsRune(q.Path, '\\') {
		return "", fmt.Errorf("%w：檔案路徑不合法", ErrResolution)
	}
	for _, h := range []string{q.Before, q.After, q.Commit} {
		if h != "" && !hashPattern.MatchString(h) {
			return "", fmt.Errorf("%w：不是合法的雜湊", ErrResolution)
		}
	}
	switch {
	case q.Commit != "":
		out, err := git(ctx, p.Root, "-c", "core.quotepath=off", "show", "--format=", "--no-color", "--no-ext-diff", "--no-renames", q.Commit, "--", q.Path)
		if err != nil {
			return "", fmt.Errorf("讀不到這個 commit 的差異：%w", err)
		}
		return gitHunks(string(out)), nil
	case q.Before != "" || q.After != "":
		var before, after []byte
		if q.Before != "" {
			before, _ = p.Tig().Content(ctx, q.Before, q.Path)
		}
		if q.After != "" {
			after, _ = p.Tig().Content(ctx, q.After, q.Path)
		}
		return textDiff(q.Path, before, after), nil
	case len(q.Marks) > 0:
		marks, err := ReadMarks(ctx, p.Engine.Log())
		if err != nil {
			return "", err
		}
		bySeq := map[int64]MarkRecord{}
		for _, m := range marks {
			bySeq[m.Seq] = m
		}
		var parts []string
		for i, seq := range q.Marks {
			m, ok := bySeq[seq]
			if !ok || m.Path() != q.Path {
				continue
			}
			text := str(m.Fields["preview"])
			if hash := str(m.Fields["detail"]); hash != "" {
				if raw, err := p.Objects.GetObject(ctx, hash); err == nil {
					text = string(raw)
				}
			}
			switch str(m.Fields["op"]) {
			case OpAdd:
				text = prefixLines(text, "+")
			case OpDelete:
				text = prefixLines(text, "-")
			default:
				text = compactDiff(text, diffContext)
			}
			if len(q.Marks) > 1 {
				text = fmt.Sprintf("@@ 第 %d 步：%s @@\n", i+1, m.Label()) + text
			}
			parts = append(parts, text)
		}
		return strings.Join(parts, "\n"), nil
	}
	return "", fmt.Errorf("%w：沒有說差異從哪裡來", ErrResolution)
}

// textDiff compares two versions of a file.
func textDiff(path string, before, after []byte) string {
	if len(before) > diffMaxBytes || len(after) > diffMaxBytes {
		return "@@ 檔案太大，不顯示差異 @@\n"
	}
	if binary(before) || binary(after) {
		return "@@ 二進位檔案，無法顯示差異 @@\n"
	}
	return compactDiff(LineDiff(path, string(before), string(after)), diffContext)
}

func binary(b []byte) bool {
	return len(b) > 0 && (!utf8.Valid(b) || strings.ContainsRune(string(b[:min(len(b), 8000)]), 0))
}

func prefixLines(text, sign string) string {
	text = strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var b strings.Builder
	for _, l := range strings.Split(text, "\n") {
		b.WriteString(sign + l + "\n")
	}
	return b.String()
}

// compactDiff drops the --- and +++ lines and folds unchanged stretches
// longer than the context around the changes into one "@@" line.
func compactDiff(d string, n int) string {
	lines := strings.Split(strings.TrimSuffix(d, "\n"), "\n")
	var body []string
	for i, l := range lines {
		if i < 2 && (strings.HasPrefix(l, "--- ") || strings.HasPrefix(l, "+++ ")) {
			continue
		}
		body = append(body, l)
	}
	keep := make([]bool, len(body))
	for i, l := range body {
		if strings.HasPrefix(l, "+") || strings.HasPrefix(l, "-") {
			for j := max(0, i-n); j <= min(len(body)-1, i+n); j++ {
				keep[j] = true
			}
		}
	}
	var b strings.Builder
	skipped := 0
	flush := func() {
		if skipped > 0 {
			fmt.Fprintf(&b, "@@ 未變的 %d 行 @@\n", skipped)
			skipped = 0
		}
	}
	for i, l := range body {
		if !keep[i] {
			skipped++
			continue
		}
		flush()
		b.WriteString(l + "\n")
	}
	flush()
	return b.String()
}

// gitHunks keeps the hunks of `git show` output, without its headers.
func gitHunks(out string) string {
	if i := strings.Index(out, "\n@@"); i >= 0 {
		return out[i+1:]
	}
	if strings.HasPrefix(out, "@@") {
		return out
	}
	if strings.Contains(out, "Binary files") {
		return "@@ 二進位檔案，無法顯示差異 @@\n"
	}
	return "@@ 這個 commit 裡沒有這個檔案的差異 @@\n"
}
