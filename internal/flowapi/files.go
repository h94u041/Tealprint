package flowapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/h94u041/tig"
	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/verify"
)

// Files (spec 28): the project's files as tig tracks them, each with the
// block that owns it, and one file's content to read. Reading only: the code
// changes through requests, starting from a function or block you mark.

const (
	maxFiles      = 20000   // files listed
	maxFileBytes  = 1 << 20 // a file's content shown
	maxStartLines = 200     // lines of a marked function or block given to the AI
)

func (h handlers) mountFiles(s *api.Server) {
	s.Handle("GET /v1/projects/{pid}/files", api.ProjectUserOnly, h.files)
	s.Handle("GET /v1/projects/{pid}/files/content", api.ProjectUserOnly, h.fileContent)
}

type fileEntry struct {
	Path  string `json:"path"`
	Block string `json:"block,omitempty"`
}

func (h handlers) files(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	files, err := tig.Files(r.Context(), p.Root, p.Skip)
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	truncated := len(files) > maxFiles
	if truncated {
		files = files[:maxFiles]
	}
	owners := build.OwnersOf(r.Context(), p, files)
	out := make([]fileEntry, len(files))
	for i, f := range files {
		out[i] = fileEntry{Path: f, Block: owners[f]}
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"files": out, "truncated": truncated})
}

// projectFile resolves a path you gave to a regular file inside the project:
// no way out (also through links), not in .git.
func projectFile(root, rel string) (string, string, error) {
	clean, err := verify.ProjectPath(rel)
	if err != nil {
		return "", "", err
	}
	full := filepath.Join(root, filepath.FromSlash(clean))
	fi, err := os.Lstat(full)
	if err != nil || !fi.Mode().IsRegular() {
		return "", "", errors.New("找不到這個檔案")
	}
	realRoot, err1 := filepath.EvalSymlinks(root)
	real, err2 := filepath.EvalSymlinks(full)
	if err1 != nil || err2 != nil {
		return "", "", errors.New("找不到這個檔案")
	}
	if in, err := filepath.Rel(realRoot, real); err != nil || in == ".." || strings.HasPrefix(in, ".."+string(filepath.Separator)) {
		return "", "", errors.New("指向專案資料夾以外")
	}
	return full, clean, nil
}

// readText reads up to maxFileBytes of a file: whether it is binary, and
// whether there was more.
func readText(full string) (text string, binary, truncated bool, size int64, err error) {
	f, err := os.Open(full)
	if err != nil {
		return "", false, false, 0, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil {
		size = fi.Size()
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return "", false, false, size, err
	}
	head := data
	if len(head) > 8000 {
		head = head[:8000]
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return "", true, false, size, nil
	}
	if len(data) > maxFileBytes {
		data, truncated = data[:maxFileBytes], true
		if i := bytes.LastIndexByte(data, '\n'); i > 0 {
			data = data[:i+1]
		}
	}
	return strings.ToValidUTF8(strings.ReplaceAll(string(data), "\r\n", "\n"), "�"), false, truncated, size, nil
}

func (h handlers) fileContent(w http.ResponseWriter, r *http.Request) {
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	full, rel, err := projectFile(p.Root, r.URL.Query().Get("path"))
	if err != nil {
		api.WriteError(w, http.StatusNotFound, err)
		return
	}
	text, binary, truncated, size, err := readText(full)
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"path": rel, "block": build.OwnersOf(r.Context(), p, []string{rel})[rel], "blocks": build.BlocksOfFile(r.Context(), p, rel),
		"size": size, "binary": binary, "truncated": truncated, "text": text})
}

// anchor is where a request starts (spec 28): a function or block you marked
// in the code. It is where the work starts, not its limit.
type anchor struct {
	Intent string `json:"intent"` // anchorChange or anchorRequest
	Path   string `json:"path"`
	Start  int    `json:"start"`
	End    int    `json:"end"`
	Label  string `json:"label,omitempty"` // the function or block, as the code names it
}

// Intents of a mark in the code.
const (
	anchorChange  = "change"  // 對這段施工變更
	anchorRequest = "request" // 從這裡提出需求
)

// startRule tells the planner and the builder what a starting point is.
const startRule = "這是使用者指定的起點：從這裡開始了解與修改。它只是介入的起點，不是範圍的限制；需要時可以擴大到其他程式碼與積木。"

// requestStart is a request's starting point: what the UI shows, and the
// text the planner and the builder get.
type requestStart struct {
	Anchor map[string]any
	Text   string
}

// codeStart reads the marked lines as they are now and writes them down for
// the planner and the builder.
func codeStart(p build.Project, a anchor) (*requestStart, error) {
	if a.Intent != anchorChange && a.Intent != anchorRequest {
		return nil, fmt.Errorf("不認得的起點 %q", a.Intent)
	}
	full, rel, err := projectFile(p.Root, a.Path)
	if err != nil {
		return nil, err
	}
	text, binary, _, _, err := readText(full)
	if err != nil || binary {
		return nil, errors.New("這個檔案不能標記")
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if a.Start < 1 || a.End < a.Start || a.Start > len(lines) {
		return nil, errors.New("標記的行數不在檔案裡")
	}
	end := min(a.End, len(lines))
	shown := lines[a.Start-1 : min(end, a.Start-1+maxStartLines)]
	block := build.OwnersOf(context.Background(), p, []string{rel})[rel]
	var b strings.Builder
	what := "使用者要對這段程式碼施工變更。"
	if a.Intent == anchorRequest {
		what = "使用者要以這段程式碼為起點提出需求（做新的事）。"
	}
	fmt.Fprintf(&b, "%s%s\n- 檔案：%s，第 %d–%d 行", what, startRule, rel, a.Start, end)
	if a.Label != "" {
		fmt.Fprintf(&b, "（%s）", a.Label)
	}
	b.WriteString("\n")
	if block != "" {
		fmt.Fprintf(&b, "- 屬於積木：%s（%s）\n", build.BlockName(context.Background(), p, block), block)
	}
	fmt.Fprintf(&b, "```\n%s\n```\n", strings.Join(shown, "\n"))
	if len(shown) < end-a.Start+1 {
		fmt.Fprintf(&b, "（後面還有 %d 行，需要時讀檔案）\n", end-a.Start+1-len(shown))
	}
	at := map[string]any{"intent": a.Intent, "path": rel, "start": a.Start, "end": end}
	if a.Label != "" {
		at["label"] = a.Label
	}
	if block != "" {
		at["block"] = block
	}
	return &requestStart{Anchor: at, Text: b.String()}, nil
}
