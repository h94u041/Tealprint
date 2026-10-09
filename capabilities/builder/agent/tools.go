package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"tealprint/internal/build"
	"tealprint/internal/hands"
	"tealprint/internal/llm"
)

// Limits keep one tool result from flooding the conversation.
const (
	maxOutput   = 30_000 // characters of a tool result
	maxReadLine = 2000   // lines read_file returns by default
	maxEntries  = 1000   // files list_files returns
	maxMatches  = 200    // lines search returns
)

// skipDirs are never listed or searched: generated, vendored or Git data.
var skipDirs = map[string]bool{".git": true, "node_modules": true, "dist": true, "bin": true, "obj": true, "target": true,
	".venv": true, "venv": true, "__pycache__": true, ".next": true, "coverage": true, ".task": true}

func schema(required []string, props map[string]any) map[string]any {
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

func str(desc string) map[string]any  { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any  { return map[string]any{"type": "integer", "description": desc} }
func flag(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }

// localTools work inside the project folder only.
var localTools = []llm.Tool{
	{Name: "list_files", Description: "列出資料夾裡的檔案（相對專案根目錄）。會略過 .git、node_modules、dist 等。",
		Schema: schema([]string{}, map[string]any{"path": str("資料夾，空字串是專案根目錄"), "recursive": flag("是否包含子資料夾，預設 true")})},
	{Name: "read_file", Description: "讀檔案內容，每行前面有行號；大檔案用 offset/limit 分段讀。圖片檔（png、jpg、gif、webp）會直接給你看圖片。",
		Schema: schema([]string{"path"}, map[string]any{"path": str("檔案路徑"), "offset": num("從第幾行開始（1 起算）"), "limit": num("最多讀幾行")})},
	{Name: "write_file", Description: "建立或整個覆寫檔案，並標記它屬於哪個積木。修改既有檔案的一部分請用 edit_file。",
		Schema: schema([]string{"path", "content", "blocks"}, map[string]any{"label": str("用一句白話說明這個改動做了什麼（給使用者看，例如「加入暴擊倍率設定」）"), "path": str("檔案路徑"), "content": str("完整內容"), "blocks": blocksArg})},
	{Name: "edit_file", Description: "把檔案裡的 old_text 換成 new_text，並標記它屬於哪個積木。old_text 必須和檔案內容完全一致（包含縮排），且只出現一次，除非 replace_all 為 true。",
		Schema: schema([]string{"path", "old_text", "new_text", "blocks"}, map[string]any{"label": str("用一句白話說明這個改動做了什麼（給使用者看，例如「加入暴擊倍率設定」）"), "path": str("檔案路徑"), "old_text": str("要被取代的原文"), "new_text": str("新的內容"), "replace_all": flag("取代所有出現的地方"), "blocks": blocksArg})},
	{Name: "delete_file", Description: "刪除檔案，並標記它屬於哪個積木。",
		Schema: schema([]string{"path", "blocks"}, map[string]any{"label": str("用一句白話說明這個改動做了什麼（給使用者看，例如「加入暴擊倍率設定」）"), "path": str("檔案路徑"), "blocks": blocksArg})},
	{Name: "mark", Description: "標記檔案變更屬於哪些積木：指令造成、還沒標記的變更要用它補標；已標記的變更也可以再標給其他積木（重複標記代表這個改動也被那些功能包含）。",
		Schema: schema([]string{"paths", "blocks"}, map[string]any{"label": str("用一句白話說明這個改動做了什麼（給使用者看，例如「加入暴擊倍率設定」）"), "paths": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "檔案路徑"}, "blocks": blocksArg, "note": str("說明（選填）")})},
	{Name: "doc_mismatch", Description: "標記某個功能還不符合工作文檔（.tealprint/project.md 或這次的需求工作文檔），並寫出哪裡不符；做到符合之後用 conforms=true 取消標記。使用者會在積木圖的「不符文檔」檢視看到。",
		Schema: schema([]string{"block"}, map[string]any{"block": str("積木 id"), "reason": str("哪裡不符合文檔（一兩句話）"), "conforms": map[string]any{"type": "boolean", "description": "已經符合文檔：取消標記"}})},
	{Name: "search", Description: "用正規表示式搜尋檔案內容，回傳「檔案:行號: 內容」。",
		Schema: schema([]string{"pattern"}, map[string]any{"pattern": str("正規表示式（Go 語法）"), "path": str("只搜尋這個資料夾或檔案"), "glob": str("只搜尋符合的檔名，例如 *.go")})},
	{Name: "run_command", Description: "在專案根目錄執行一行指令，回傳輸出與結束碼。purpose 是 check（建置、測試、查看，不打算改東西）或 change（安裝或卸載套件、產生程式碼、格式化等會改東西的指令）；change 必須填 block。安裝與卸載套件一定算 change。指令造成的檔案變更會自動標記到 block。不要執行會等待輸入的指令。",
		Schema: schema([]string{"command", "purpose"}, map[string]any{"label": str("用一句白話說明這個改動做了什麼（給使用者看，例如「加入暴擊倍率設定」）"), "command": str("要執行的指令"), "purpose": map[string]any{"type": "string", "enum": []string{"check", "change"}}, "blocks": blocksArg, "timeout_seconds": num("逾時秒數，預設 120，最多 600")})},
	{Name: "declare_parameter", Description: "宣告功能裡可以調整的設定（色系、物理屬性、數值、開關…），使用者就能在積木的參數頁直接改，不必再請 AI 寫程式。line 是含有這個值的那一行程式碼（照抄），value 是那一行裡的值（照程式碼寫法，例如 9.8、#2de2e6、true）。",
		Schema: schema([]string{"block", "name", "label", "kind", "path", "line", "value"}, map[string]any{
			"block": str("這個參數屬於哪個積木（id）"), "name": str("英文短名，例如 gravity"), "label": str("給使用者看的名稱，例如 重力"),
			"kind": map[string]any{"type": "string", "enum": []string{"color", "number", "integer", "boolean", "choice", "text"}},
			"path": str("檔案路徑"), "line": str("含有這個值的那一行程式碼"), "value": str("那一行裡的值"),
			"group": str("分組，例如 色系、物理、數值"), "unit": str("單位，例如 m/s²、秒"), "note": str("說明（選填）"),
			"min": map[string]any{"type": "number"}, "max": map[string]any{"type": "number"}, "step": map[string]any{"type": "number"},
			"options": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "choice 類的選項"},
		})},
	{Name: "ask_user", Description: "用選項問使用者一個問題，並等使用者回答（會暫停施工）。需求不清楚、有好幾種合理做法、或要做的事超出預期時使用；選項寫成使用者看得懂的白話，使用者也可以自己輸入。",
		Schema: schema([]string{"text", "options"}, map[string]any{"text": str("問題"), "options": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "2 到 4 個選項"}})},
	{Name: "finish", Description: "完成施工時呼叫：說明做了什麼、怎麼驗證、還有什麼沒做。呼叫後就結束。",
		Schema: schema([]string{"summary"}, map[string]any{"summary": str("給使用者看的施工說明（繁體中文）")})},
}

var blocksArg = map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "minItems": 1,
	"description": "這個改動屬於哪些積木（積木 id）。每個實際改動都必須標記；同一個改動被幾個功能包含，就把它們都標上"}

// workspace runs the local tools for one project folder.
type workspace struct {
	root    string
	shell   func(command string) []string
	harness *mcp.ClientSession // TealPrint's own tools; nil without MCP
	blocks  []build.BlockRef
	on      func(build.Action)
	// unmarked are changes commands made that no block accounts for yet;
	// marked are the changes already marked (they can be marked again).
	unmarked map[string]string
	// permit asks TealPrint before every command; env has no secrets.
	permit func(ctx context.Context, command string) build.Permission
	// declare adds a parameter to a block (nil: parameters cannot be declared).
	declare func(ctx context.Context, block string, d build.ParameterDecl) (string, error)
	conform func(ctx context.Context, block, reason string) error
	env     []string
	// label is the human label the current tool call gave its change.
	label  string
	marked map[string]string
}

func defaultShell(command string) []string {
	if runtime.GOOS == "windows" {
		return []string{"cmd", "/C", command}
	}
	return []string{"sh", "-c", command}
}

// resolve turns a model-given path into one inside the project, or fails.
func (w *workspace) resolve(p string) (string, error) {
	p = strings.TrimSpace(p)
	full := filepath.Clean(filepath.Join(w.root, filepath.FromSlash(p)))
	if filepath.IsAbs(p) {
		full = filepath.Clean(p)
	}
	rel, err := filepath.Rel(w.root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s 不在專案資料夾裡", p)
	}
	if rel == ".git" || strings.HasPrefix(rel, ".git"+string(filepath.Separator)) {
		return "", errors.New("不能碰 .git；Git 由 TealPrint 管理")
	}
	// Links and junctions inside the project could lead out of it: the file
	// tools never go through one.
	if err := noLinks(w.root, full); err != nil {
		return "", fmt.Errorf("%s %w", p, err)
	}
	return full, nil
}

// noLinks fails when any existing part of path below root is a link,
// junction or other reparse point.
func noLinks(root, path string) error {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	cur := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "." || part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			return nil // does not exist yet: nothing to follow
		}
		if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return errors.New("經過連結或目錄連接點，可能指到專案資料夾以外，不允許")
		}
	}
	return nil
}

func (w *workspace) rel(full string) string {
	r, _ := filepath.Rel(w.root, full)
	return filepath.ToSlash(r)
}

// run executes one local tool; the string is the result shown to the model.
func (w *workspace) run(ctx context.Context, name string, input json.RawMessage) (string, error) {
	var in struct {
		Path           string   `json:"path"`
		Recursive      *bool    `json:"recursive"`
		Offset         int      `json:"offset"`
		Limit          int      `json:"limit"`
		Content        string   `json:"content"`
		OldText        string   `json:"old_text"`
		NewText        string   `json:"new_text"`
		ReplaceAll     bool     `json:"replace_all"`
		Pattern        string   `json:"pattern"`
		Glob           string   `json:"glob"`
		Command        string   `json:"command"`
		TimeoutSeconds int      `json:"timeout_seconds"`
		Block          string   `json:"block"`
		Blocks         []string `json:"blocks"`
		Purpose        string   `json:"purpose"`
		Paths          []string `json:"paths"`
		Note           string   `json:"note"`
		Label          string   `json:"label"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("參數不是有效的 JSON：%w", err)
	}
	w.label = strings.TrimSpace(in.Label) // the human label of the change this call makes
	switch name {
	case "list_files":
		return w.list(in.Path, in.Recursive == nil || *in.Recursive)
	case "read_file":
		return w.read(in.Path, in.Offset, in.Limit)
	case "write_file":
		block, err := w.resolveBlocks(in.Blocks, in.Block)
		if err != nil {
			return "", err
		}
		full, err := w.resolve(in.Path)
		if err != nil {
			return "", err
		}
		old, existed := os.ReadFile(full)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(full, []byte(in.Content), 0o644); err != nil {
			return "", err
		}
		m := build.Mark{Op: build.OpAdd, Path: w.rel(full), Detail: clip(in.Content)}
		if existed == nil {
			m.Op, m.Detail = build.OpModify, diff(m.Path, string(old), in.Content)
		}
		hint := w.mark("write_file", block, m)
		return fmt.Sprintf("已寫入 %s（%d 位元組），標記為「%s」%s", m.Path, len(in.Content), names(block), hint), nil
	case "edit_file":
		block, err := w.resolveBlocks(in.Blocks, in.Block)
		if err != nil {
			return "", err
		}
		return w.edit(block, in.Path, in.OldText, in.NewText, in.ReplaceAll)
	case "delete_file":
		block, err := w.resolveBlocks(in.Blocks, in.Block)
		if err != nil {
			return "", err
		}
		full, err := w.resolve(in.Path)
		if err != nil {
			return "", err
		}
		old, err := os.ReadFile(full)
		if err != nil {
			return "", err
		}
		if err := os.Remove(full); err != nil {
			return "", err
		}
		detail := "刪除前的內容：\n" + clip(string(old))
		if isBinary(old) {
			detail = "刪除了二進位檔"
		}
		hint := w.mark("delete_file", block, build.Mark{Op: build.OpDelete, Path: w.rel(full), Detail: detail})
		return fmt.Sprintf("已刪除 %s，標記為「%s」%s", w.rel(full), names(block), hint), nil
	case "mark":
		block, err := w.resolveBlocks(in.Blocks, in.Block)
		if err != nil {
			return "", err
		}
		var done []string
		for _, p := range in.Paths {
			p = filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(p), "./"))
			op, ok := w.unmarked[p]
			if !ok {
				if op, ok = w.marked[p]; !ok {
					return "", fmt.Errorf("%s 不是這次施工改過的檔案", p)
				}
			}
			w.mark("mark", block, build.Mark{Op: op, Path: p, Note: in.Note, Detail: w.fileDetail(p, op, "（之前的指令）")})
			done = append(done, p)
		}
		return fmt.Sprintf("已把 %s 標記為「%s」", strings.Join(done, "、"), names(block)), nil
	case "search":
		return w.search(in.Pattern, in.Path, in.Glob)
	case "declare_parameter":
		return w.declareParameter(ctx, input)
	case "doc_mismatch":
		return w.docMismatch(ctx, input)
	case "run_command":
		return w.runCommand(ctx, in.Command, in.Purpose, in.Blocks, in.Block, in.TimeoutSeconds)
	}
	return "", fmt.Errorf("沒有 %s 這個工具", name)
}

func (w *workspace) list(path string, recursive bool) (string, error) {
	dir, err := w.resolve(path)
	if err != nil {
		return "", err
	}
	var out []string
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p == dir {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			if !recursive {
				out = append(out, w.rel(p)+"/")
				return filepath.SkipDir
			}
			return nil
		}
		if len(out) >= maxEntries {
			return fs.SkipAll
		}
		out = append(out, w.rel(p))
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(out)
	if len(out) == 0 {
		return "（沒有檔案）", nil
	}
	text := strings.Join(out, "\n")
	if len(out) >= maxEntries {
		text += fmt.Sprintf("\n（只列出前 %d 個，請指定子資料夾）", maxEntries)
	}
	return text, nil
}

func (w *workspace) read(path string, offset, limit int) (string, error) {
	full, err := w.resolve(path)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	if offset < 1 {
		offset = 1
	}
	if limit < 1 {
		limit = maxReadLine
	}
	lines := strings.Split(string(data), "\n")
	var b strings.Builder
	for i := offset - 1; i < len(lines) && i < offset-1+limit; i++ {
		fmt.Fprintf(&b, "%6d\t%s\n", i+1, strings.TrimSuffix(lines[i], "\r"))
		if b.Len() > maxOutput {
			fmt.Fprintf(&b, "（內容太長，從第 %d 行之後用 offset 繼續讀）\n", i+2)
			break
		}
	}
	if end := offset - 1 + limit; end < len(lines) && b.Len() <= maxOutput {
		fmt.Fprintf(&b, "（檔案共 %d 行，還有後面）\n", len(lines))
	}
	if b.Len() == 0 {
		return "（空檔案）", nil
	}
	return b.String(), nil
}

func (w *workspace) edit(block []build.BlockRef, path, oldText, newText string, all bool) (string, error) {
	full, err := w.resolve(path)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	content := string(data)
	// Files with Windows line endings: match the model's \n text against \r\n.
	crlf := strings.Contains(content, "\r\n")
	if crlf && !strings.Contains(oldText, "\r\n") {
		oldText = strings.ReplaceAll(oldText, "\n", "\r\n")
		newText = strings.ReplaceAll(newText, "\n", "\r\n")
	}
	n := strings.Count(content, oldText)
	switch {
	case oldText == "":
		return "", errors.New("old_text 不能是空的；建立新檔請用 write_file")
	case n == 0:
		return "", errors.New("找不到 old_text；請先用 read_file 確認原文（包含縮排）")
	case n > 1 && !all:
		return "", fmt.Errorf("old_text 出現 %d 次；請多帶一些上下文讓它唯一，或設定 replace_all", n)
	}
	if all {
		content = strings.ReplaceAll(content, oldText, newText)
	} else {
		content = strings.Replace(content, oldText, newText, 1)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return "", err
	}
	hint := w.mark("edit_file", block, build.Mark{Op: build.OpModify, Path: w.rel(full), Detail: diff(w.rel(full), string(data), content)})
	return fmt.Sprintf("已修改 %s（%d 處），標記為「%s」%s", w.rel(full), map[bool]int{true: n, false: 1}[all], names(block), hint), nil
}

func (w *workspace) search(pattern, path, glob string) (string, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", fmt.Errorf("正規表示式有誤：%w", err)
	}
	start, err := w.resolve(path)
	if err != nil {
		return "", err
	}
	var out []string
	err = filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] && p != start {
				return filepath.SkipDir
			}
			return nil
		}
		if glob != "" {
			if ok, _ := filepath.Match(glob, d.Name()); !ok {
				return nil
			}
		}
		if info, err := d.Info(); err != nil || info.Size() > 2<<20 {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for line := 1; sc.Scan(); line++ {
			text := sc.Text()
			if bytes.IndexByte([]byte(text), 0) >= 0 {
				return nil // binary
			}
			if re.MatchString(text) {
				if len(text) > 300 {
					text = text[:300] + "…"
				}
				out = append(out, fmt.Sprintf("%s:%d: %s", w.rel(p), line, strings.TrimSpace(text)))
				if len(out) >= maxMatches {
					return fs.SkipAll
				}
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(out) == 0 {
		return "（沒有符合的內容）", nil
	}
	text := strings.Join(out, "\n")
	if len(out) >= maxMatches {
		text += fmt.Sprintf("\n（只列出前 %d 筆，請縮小範圍）", maxMatches)
	}
	return text, nil
}

// runCommand runs a command and marks what it changed: the command itself
// when it is meant to change things, and every file it touched.
func (w *workspace) runCommand(ctx context.Context, command, purpose string, blockList []string, blockArg string, timeout int) (string, error) {
	op := commandOp(command, purpose)
	var block []build.BlockRef
	if op != "" || strings.TrimSpace(blockArg) != "" || len(blockList) > 0 {
		var err error
		if block, err = w.resolveBlocks(blockList, blockArg); err != nil {
			return "", fmt.Errorf("會改變東西的指令（安裝、卸載、產生程式碼等）%w", err)
		}
	}
	// The hand rules decide first (and may ask the user).
	if perm := w.allow(ctx, command); !perm.OK {
		return "", errors.New(perm.Reason)
	}
	before := w.snapshot()
	out, code, err := w.command(ctx, command, timeout)
	if err != nil {
		return "", err
	}
	changed := changes(before, w.snapshot())
	if op != "" {
		w.mark("run_command", block, build.Mark{Op: op, Command: command, ExitCode: code, Detail: out})
	}
	var notes []string
	for _, p := range sortedKeys(changed) {
		if len(block) > 0 {
			w.mark("run_command", block, build.Mark{Op: changed[p], Path: p, Command: command, Detail: w.fileDetail(p, changed[p], command)})
			continue
		}
		w.unmarked[p] = changed[p]
		notes = append(notes, fmt.Sprintf("%s（%s）", p, opText(changed[p])))
	}
	result := fmt.Sprintf("%s\n（結束碼 %d）", out, code)
	if len(notes) > 0 {
		result += "\n這個指令改了以下檔案但沒有標記積木，請用 mark 標記：" + strings.Join(notes, "、")
	} else if len(changed) > 0 {
		result += fmt.Sprintf("\n指令改了 %d 個檔案，已標記為「%s」", len(changed), names(block))
	}
	return result, nil
}

func (w *workspace) command(ctx context.Context, command string, timeout int) (string, int, error) {
	if strings.TrimSpace(command) == "" {
		return "", 0, errors.New("command 不能是空的")
	}
	if timeout <= 0 {
		timeout = 120
	}
	if timeout > 600 {
		timeout = 600
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	argv := w.shell(command)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = w.root
	cmd.Env = w.env
	cmd.Stdin = nil
	hide(cmd)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	text := clip(out.String())
	code := 0
	var exit *exec.ExitError
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return fmt.Sprintf("%s\n（逾時 %d 秒，已停止）", text, timeout), -1, nil
	case errors.As(err, &exit):
		code = exit.ExitCode()
	case err != nil:
		return "", 0, err
	}
	return text, code, nil
}

// clip keeps the end of long output, where errors usually are.
func clip(s string) string {
	if len(s) <= maxOutput {
		return s
	}
	cut := len(s) - maxOutput
	for cut < len(s) && !utf8Start(s[cut]) {
		cut++
	}
	return fmt.Sprintf("（前面 %d 位元組省略）\n", cut) + s[cut:]
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// allow asks TealPrint whether a command may run. Without TealPrint to ask
// (a builder run on its own) the standard rules apply and asking means no.
func (w *workspace) allow(ctx context.Context, command string) build.Permission {
	if w.permit != nil {
		return w.permit(ctx, command)
	}
	v := hands.Decide(command, hands.Settings{Level: hands.Standard, Root: w.root})
	if v.Decision == hands.Allow {
		return build.Permission{OK: true, Class: v.Class, Reason: v.Reason}
	}
	return build.Permission{Class: v.Class, Reason: "沒有得到允許：" + v.Reason}
}

// declareParameter is the declare_parameter tool.
func (w *workspace) declareParameter(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		build.ParameterDecl
		Block string `json:"block"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("參數不是有效的 JSON：%w", err)
	}
	block, err := w.resolveBlock(in.Block)
	if err != nil {
		return "", err
	}
	if _, err := w.resolve(in.Path); err != nil {
		return "", err
	}
	if w.declare == nil {
		return "", errors.New("這次施工不能宣告參數")
	}
	if _, err := w.declare(ctx, block.ID, in.ParameterDecl); err != nil {
		return "", err
	}
	return fmt.Sprintf("已把「%s」宣告為「%s」的參數（暫定，使用者確認後可以在參數頁調整）", in.Label, block.Name), nil
}

// docMismatch marks a feature as not (or again) conforming to the working document.
func (w *workspace) docMismatch(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Block    string `json:"block"`
		Reason   string `json:"reason"`
		Conforms bool   `json:"conforms"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("參數不是有效的 JSON：%w", err)
	}
	block, err := w.resolveBlock(in.Block)
	if err != nil {
		return "", err
	}
	if w.conform == nil {
		return "", errors.New("這次施工不能標記文檔符合與否")
	}
	reason := in.Reason
	if in.Conforms {
		reason = ""
	} else if strings.TrimSpace(reason) == "" {
		return "", errors.New("請寫出哪裡不符合文檔")
	}
	if err := w.conform(ctx, block.ID, reason); err != nil {
		return "", err
	}
	if reason == "" {
		return fmt.Sprintf("「%s」已標成符合文檔", block.Name), nil
	}
	return fmt.Sprintf("已把「%s」標成還不符合文檔：%s", block.Name, reason), nil
}

// maxImage is the largest picture read_file hands to the model.
const maxImage = 5 << 20

func (w *workspace) isImage(input json.RawMessage) bool {
	var in struct {
		Path string `json:"path"`
	}
	json.Unmarshal(input, &in)
	_, ok := llm.ImageTypes[strings.ToLower(filepath.Ext(in.Path))]
	return ok
}

// readImage is read_file for a picture: the model sees the picture itself.
func (w *workspace) readImage(input json.RawMessage) (string, []llm.Image, error) {
	var in struct {
		Path string `json:"path"`
	}
	json.Unmarshal(input, &in)
	full, err := w.resolve(in.Path)
	if err != nil {
		return "", nil, err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "", nil, err
	}
	if len(data) > maxImage {
		return "", nil, fmt.Errorf("圖片太大（%d KB，最多 %d KB）", len(data)>>10, maxImage>>10)
	}
	img := llm.Image{MediaType: llm.ImageTypes[strings.ToLower(filepath.Ext(full))], Data: data}
	return fmt.Sprintf("圖片 %s（%d KB）", w.rel(full), len(data)>>10), []llm.Image{img}, nil
}
