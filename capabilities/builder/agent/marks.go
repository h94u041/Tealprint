package agent

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"tealprint/internal/build"
)

// Every change the agent makes is marked with the block it belongs to (the
// iron rule): file tools refuse to run without a block, changes a command
// makes are found by comparing the folder before and after, and the agent
// cannot finish while a change is unmarked.

// resolveBlock accepts a block id or its exact name.
func (w *workspace) resolveBlock(v string) (build.BlockRef, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return build.BlockRef{}, fmt.Errorf("必須用 block 標記這個改動屬於哪個積木（填積木 id，清單在任務說明的「可以標記的積木」）")
	}
	for _, b := range w.blocks {
		if b.ID == v {
			return b, nil
		}
	}
	var found []build.BlockRef
	for _, b := range w.blocks {
		if b.Name == v {
			found = append(found, b)
		}
	}
	if len(found) == 1 {
		return found[0], nil
	}
	return build.BlockRef{}, fmt.Errorf("沒有 id 或名稱是「%s」的積木；請用任務說明裡的積木 id。若需要的積木不存在，用 raise_blueprint_gap 提出", v)
}

// resolveBlocks reads the blocks of a change: the "blocks" list, plus a
// single "block" for models that send one. At least one is required.
func (w *workspace) resolveBlocks(list []string, single string) ([]build.BlockRef, error) {
	if strings.TrimSpace(single) != "" {
		list = append(list, single)
	}
	if len(list) == 0 {
		_, err := w.resolveBlock("")
		return nil, err
	}
	var out []build.BlockRef
	seen := map[string]bool{}
	for _, v := range list {
		b, err := w.resolveBlock(v)
		if err != nil {
			return nil, err
		}
		if !seen[b.ID] {
			seen[b.ID] = true
			out = append(out, b)
		}
	}
	return out, nil
}

func names(blocks []build.BlockRef) string {
	var out []string
	for _, b := range blocks {
		out = append(out, b.Name)
	}
	return strings.Join(out, "」「")
}

// mark reports one actual change and the blocks that contain it. It returns
// a short note when the change reaches a feature outside this construction's scope.
func (w *workspace) mark(tool string, blocks []build.BlockRef, m build.Mark) string {
	if m.Label == "" {
		m.Label = w.label
	}
	summary := m.Path
	if summary == "" {
		summary = m.Command
	}
	ids := make([]string, len(blocks))
	for i, b := range blocks {
		ids[i] = b.ID
	}
	w.on(build.Action{Kind: "mark", Tool: tool, Summary: summary, Blocks: ids, Mark: &m})
	if m.Path != "" {
		delete(w.unmarked, m.Path)
		w.marked[m.Path] = m.Op
	}
	var outside []string
	for _, b := range blocks {
		if !b.InScope && w.scoped() {
			outside = append(outside, b.Name)
		}
	}
	if len(outside) == 0 {
		return ""
	}
	return fmt.Sprintf("（提示：這個改動牽涉到這次範圍外的「%s」，會提示使用者）", strings.Join(outside, "」「"))
}

// scoped reports whether this construction has a scope (some blocks are in it).
func (w *workspace) scoped() bool {
	for _, b := range w.blocks {
		if b.InScope {
			return true
		}
	}
	return false
}

// fileState is what a command could change about a file.
type fileState struct {
	size int64
	mod  time.Time
}

// snapshot records the files a command might change (generated and
// dependency folders are skipped; their manifests are not).
func (w *workspace) snapshot() map[string]fileState {
	out := map[string]fileState{}
	filepath.WalkDir(w.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != w.root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if info, err := d.Info(); err == nil {
			out[w.rel(p)] = fileState{info.Size(), info.ModTime()}
		}
		return nil
	})
	return out
}

// changes compares two snapshots: path -> add, modify or delete.
func changes(before, after map[string]fileState) map[string]string {
	out := map[string]string{}
	for p, a := range after {
		b, ok := before[p]
		switch {
		case !ok:
			out[p] = build.OpAdd
		case a != b:
			out[p] = build.OpModify
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			out[p] = build.OpDelete
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var (
	installCmd   = regexp.MustCompile(`(?i)\b((npm|pnpm|yarn|bun)\s+(i|install|add)\b|go\s+(get|install)\b|(pip3?|python\s+-m\s+pip)\s+install\b|uv\s+(add|pip\s+install)\b|cargo\s+(add|install)\b|dotnet\s+add\b|gem\s+install\b|composer\s+require\b|winget\s+install\b|choco\s+install\b)`)
	uninstallCmd = regexp.MustCompile(`(?i)\b((npm|pnpm|yarn|bun)\s+(uninstall|remove|rm|un)\b|(pip3?|python\s+-m\s+pip)\s+uninstall\b|uv\s+remove\b|cargo\s+(remove|uninstall)\b|dotnet\s+remove\b|gem\s+uninstall\b|composer\s+remove\b|winget\s+uninstall\b|choco\s+uninstall\b)`)
)

// commandOp classifies a command; "" is a check that changes nothing by intent.
func commandOp(command, purpose string) string {
	switch {
	case uninstallCmd.MatchString(command):
		return build.OpUninstall
	case installCmd.MatchString(command):
		return build.OpInstall
	case purpose == "change":
		return build.OpCommand
	}
	return ""
}

// fileDetail is what a mark shows for a file a command changed.
func (w *workspace) fileDetail(path, op, command string) string {
	if op == build.OpDelete {
		return fmt.Sprintf("由指令「%s」刪除", command)
	}
	data, err := os.ReadFile(filepath.Join(w.root, filepath.FromSlash(path)))
	if err != nil || isBinary(data) {
		return fmt.Sprintf("由指令「%s」%s（二進位或無法讀取）", command, opText(op))
	}
	return fmt.Sprintf("由指令「%s」%s，目前內容：\n%s", command, opText(op), clip(string(data)))
}

func opText(op string) string {
	switch op {
	case build.OpAdd:
		return "新增"
	case build.OpDelete:
		return "刪除"
	}
	return "修改"
}

func isBinary(data []byte) bool {
	n := len(data)
	if n > 8000 {
		n = 8000
	}
	for _, c := range data[:n] {
		if c == 0 {
			return true
		}
	}
	return false
}

// diff is a unified diff of two texts, three lines of context.
func diff(path, before, after string) string {
	a := strings.Split(strings.ReplaceAll(before, "\r\n", "\n"), "\n")
	b := strings.Split(strings.ReplaceAll(after, "\r\n", "\n"), "\n")
	// Trim the common head and tail; edits are usually small.
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	midA, midB := a[pre:len(a)-suf], b[pre:len(b)-suf]
	if len(midA) == 0 && len(midB) == 0 {
		return "（內容沒有變）"
	}
	type line struct {
		op   byte // ' ', '-', '+'
		text string
	}
	var body []line
	if len(midA)*len(midB) > 4_000_000 {
		for _, l := range midA {
			body = append(body, line{'-', l})
		}
		for _, l := range midB {
			body = append(body, line{'+', l})
		}
	} else {
		// Longest common subsequence of the middle part.
		n, m := len(midA), len(midB)
		lcs := make([][]int32, n+1)
		for i := range lcs {
			lcs[i] = make([]int32, m+1)
		}
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				if midA[i] == midB[j] {
					lcs[i][j] = lcs[i+1][j+1] + 1
				} else if lcs[i+1][j] >= lcs[i][j+1] {
					lcs[i][j] = lcs[i+1][j]
				} else {
					lcs[i][j] = lcs[i][j+1]
				}
			}
		}
		i, j := 0, 0
		for i < n || j < m {
			switch {
			case i < n && j < m && midA[i] == midB[j]:
				body = append(body, line{' ', midA[i]})
				i, j = i+1, j+1
			case j < m && (i == n || lcs[i][j+1] >= lcs[i+1][j]):
				body = append(body, line{'+', midB[j]})
				j++
			default:
				body = append(body, line{'-', midA[i]})
				i++
			}
		}
	}
	ctxStart := pre - 3
	if ctxStart < 0 {
		ctxStart = 0
	}
	ctxEnd := len(a) - suf + 3
	if ctxEnd > len(a) {
		ctxEnd = len(a)
	}
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n@@ -%d +%d @@\n", path, path, ctxStart+1, ctxStart+1)
	for _, l := range a[ctxStart:pre] {
		out.WriteString(" " + l + "\n")
	}
	for _, l := range body {
		out.WriteString(string(l.op) + l.text + "\n")
	}
	for _, l := range a[len(a)-suf : ctxEnd] {
		out.WriteString(" " + l + "\n")
	}
	return clip(out.String())
}
