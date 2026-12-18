package flowapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"tealprint/internal/api"
	"tealprint/internal/build"
	dg "tealprint/internal/diagnose"
	"tealprint/internal/docs"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/hands"
	"tealprint/internal/policy"
	"tealprint/internal/verify"
)

// Troubleshooting (spec 5.14): one way to find out why something does not
// work, wherever it is: a button, a request the AI did not answer, a
// construction, tig. A report says what was checked and what was seen, and
// offers fixes; nothing changes until a fix is pressed, and only a fix the
// report you saw offered can be pressed.

// Kinds of things that can be looked into.
const (
	troubleButton  = "button"
	troubleRequest = "request"
	troubleBuild   = "build"
	troubleTig     = "tig"
	troubleAI      = "ai"
)

func (h handlers) mountTrouble(s *api.Server) {
	s.Handle("POST /v1/projects/{pid}/diagnose", api.ProjectUserOnly, h.troubleshoot)
	s.Handle("POST /v1/projects/{pid}/diagnose/fix", api.ProjectUserOnly, h.troubleFix)
}

type troubleReq struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Fix  string `json:"fix,omitempty"`
}

func readTrouble(w http.ResponseWriter, r *http.Request) (troubleReq, bool) {
	var req troubleReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return req, false
	}
	return req, true
}

func (h handlers) troubleshoot(w http.ResponseWriter, r *http.Request) {
	req, ok := readTrouble(w, r)
	if !ok {
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	rep, err := h.report(ctx, p, req.Kind, req.ID)
	if err != nil {
		api.WriteError(w, http.StatusNotFound, err)
		return
	}
	rep.Done()
	h.reports.Put(p.ID, *rep)
	api.WriteJSON(w, http.StatusOK, rep)
}

func (h handlers) report(ctx context.Context, p build.Project, kind, id string) (*dg.Report, error) {
	switch kind {
	case troubleButton:
		return h.buttonReport(ctx, p, id)
	case troubleRequest:
		return h.requestReport(ctx, p, id)
	case troubleBuild:
		return h.buildReport(ctx, p, id)
	case troubleTig:
		return h.tigReport(ctx, p), nil
	case troubleAI:
		rep := dg.New(troubleAI, "", "呼叫 AI")
		h.aiChecks(ctx, p, rep, true)
		return rep, nil
	}
	return nil, fmt.Errorf("不知道怎麼查「%s」", kind)
}

// --- buttons ---

// subject is what a button or a verification runs.
type subject struct {
	spec  verify.Spec
	kept  bool
	built bool // a construction's verification, not a button
}

// subjectOf finds what an ID stands for: a kept button, a button a request
// came back with, a construction's verification, or something still running.
func (h handlers) subjectOf(p build.Project, id string) (subject, bool) {
	for _, s := range keptButtons(p) {
		if verify.ButtonID(p.ID, s) == id {
			return subject{spec: s, kept: true}, true
		}
	}
	var found subject
	ok := false
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		if n, has := g.Node(id); has && n.Type == "Verification" {
			found, ok = subject{spec: specOf(*n), built: true}, true
			return
		}
		for _, n := range g.Nodes() {
			if n.Type != "Request" {
				continue
			}
			for _, s := range answeredActions(*n) {
				if verify.ButtonID(p.ID, s) == id {
					found, ok = subject{spec: s}, true
					return
				}
			}
		}
	})
	if ok {
		return found, true
	}
	for _, l := range h.d.Verify.Running(p.ID) {
		if l.ID == id {
			return subject{spec: verify.Spec{Kind: l.Kind, Title: l.Title, Command: l.Command, Open: l.Open}}, true
		}
	}
	return subject{}, false
}

func (h handlers) buttonReport(ctx context.Context, p build.Project, id string) (*dg.Report, error) {
	sub, ok := h.subjectOf(p, id)
	if !ok {
		return nil, errors.New("找不到這個按鍵或驗證")
	}
	spec := sub.spec
	rep := dg.New(troubleButton, id, spec.Title)
	st, ran := h.d.Verify.Status(id)
	open := spec.Open
	if ran && st.Open != "" {
		open = st.Open
	}
	root := p.Root
	if spec.Dir != "" {
		root = filepath.Join(p.Root, filepath.FromSlash(spec.Dir))
	}
	running := ran && (st.State == verify.StateRunning || st.State == verify.StateReady)
	rep.Add(runFinding(spec, st, ran))
	if ran {
		if d := diagnosisOf(id, st); d != nil && d.Summary != "" {
			status := dg.Info
			if d.Cause == causeBug || d.Cause == causeMissing {
				status = dg.Bad
			}
			rep.Add(dg.Finding{Check: "run.ai", Title: "AI 讀過失敗的輸出", Status: status, Seen: d.Summary})
		}
	}

	// How it is written: what the shell will not take.
	if spec.Command != "" {
		fs, fixed := dg.Syntax(spec.Command, runtime.GOOS == "windows", finder(root))
		if fixed != "" && len(fs) > 0 {
			fs[0].Fixes = append(fs[0].Fixes, dg.Fix{Label: "改成 cmd 的寫法並重新執行", Says: "按鍵的指令改成：" + fixed, Kind: dg.FixEdit, Args: map[string]string{"command": fixed}})
		}
		for i := range fs {
			if strings.HasPrefix(fs[i].Check, "cmd.missing.") {
				fs[i].Fixes = append(fs[i].Fixes, askFix())
			}
		}
		if len(fs) == 0 {
			fs = []dg.Finding{{Check: "cmd", Title: "指令的寫法", Status: dg.OK, Seen: spec.Command}}
		}
		rep.Add(fs...)
	}

	// What it said.
	if ran && strings.TrimSpace(st.Output) != "" {
		for _, f := range dg.Output(st.Output) {
			if f.Check == "out.port" {
				if port := dg.PortIn(f.Lines[0]); port > 0 {
					f.Seen = fmt.Sprintf("%d 埠", port)
					if hd, ok := verify.HolderOf(port); ok {
						f.Seen = fmt.Sprintf("%d 埠被「%s」（PID %d）占用", port, hd.Name, hd.PID)
						f.Fixes = h.holderFixes(port, hd)
					}
				}
			} else if f.Check != "out.notfound" || len(f.Fixes) == 0 {
				f.Fixes = append(f.Fixes, askFix())
			}
			rep.Add(f)
		}
	}

	// Where it listens, and what its address says.
	want := verify.LocalPort(open)
	pid := h.d.Verify.PID(id)
	var ports []int
	known := false
	if spec.Kind == verify.KindService && running && pid > 0 {
		ports, known = verify.ListeningOf(pid)
		if !known {
			ports = dg.SaidPorts(st.Output)
		}
		if want > 0 {
			rep.Add(portFinding(open, want, ports, known, time.Since(st.Started)))
		}
	}
	if verify.IsURL(open) && (running || spec.Kind == verify.KindOpen) {
		a := dg.Ask(ctx, open)
		rep.Add(addressFinding(open, a))
		if a.Dial == "" && want > 0 && known && len(ports) > 0 && !slices.Contains(ports, want) {
			if hd, ok := verify.HolderOf(want); ok {
				rep.Add(dg.Finding{Check: "addr.other", Title: "位址是這個程式的", Status: dg.Bad,
					Seen:  fmt.Sprintf("%d 埠是「%s」（PID %d）在聽", want, hd.Name, hd.PID),
					Cause: "回應這個位址的是別的程式，頁面看到的是它的畫面，不是這個按鍵啟動的。", Fixes: h.holderFixes(want, hd)})
			}
		}
		if spec.Kind == verify.KindService && st.State == verify.StateReady {
			if refusal := verify.FrameRefusal(ctx, open); refusal != "" {
				rep.Add(dg.Finding{Check: "addr.frame", Title: "能放在 TealPrint 裡看", Status: dg.Info, Seen: refusal,
					Cause: "這個網頁不讓別的頁面嵌入它；按「在瀏覽器打開」看。"})
			}
		}
	}
	if spec.Kind == verify.KindOpen && open != "" && !verify.IsURL(open) {
		if _, err := os.Stat(filepath.Join(p.Root, filepath.FromSlash(open))); err != nil {
			rep.Add(dg.Finding{Check: "open.file", Title: "要打開的檔案存在", Status: dg.Bad, Seen: open, Cause: "專案裡沒有這個檔案：路徑寫錯，或還沒產生。"})
		} else {
			rep.Add(dg.Finding{Check: "open.file", Title: "要打開的檔案存在", Status: dg.OK, Seen: open})
		}
	}
	return rep, nil
}

func runFinding(spec verify.Spec, st verify.Status, ran bool) dg.Finding {
	f := dg.Finding{Check: "run", Title: "執行的情形"}
	if spec.Kind == verify.KindOpen || spec.Kind == verify.KindSteps {
		f.Status, f.Seen = dg.Info, "這個按鍵不執行指令"
		return f
	}
	if !ran {
		f.Status, f.Seen = dg.Info, "還沒按過：按下去之後，才查得到它跑起來的情形"
		return f
	}
	took := st.Ended.Sub(st.Started)
	switch st.State {
	case verify.StateRunning:
		f.Status, f.Seen = dg.OK, fmt.Sprintf("執行中，已跑 %s", ago(time.Since(st.Started)))
		if st.Error != "" {
			f.Status, f.Seen = dg.Bad, st.Error
		} else if spec.Kind == verify.KindService && verify.IsURL(st.Open) {
			f.Seen += "，還在等位址回應"
		}
	case verify.StateReady:
		f.Status, f.Seen = dg.OK, "已啟動"
		if spec.Kind == verify.KindService && verify.IsURL(st.Open) {
			f.Seen = "已啟動，位址有回應"
		}
	case verify.StatePassed:
		f.Status, f.Seen = dg.OK, "跑完了，結束碼 0"
	case verify.StateStopped:
		f.Status, f.Seen = dg.Info, "你停止了它"
	case verify.StateClosed:
		f.Status, f.Seen = dg.Info, "程式關掉了"
	default:
		f.Status = dg.Bad
		f.Seen = fmt.Sprintf("結束了，結束碼 %d", st.Exit)
		if took < 3*time.Second {
			f.Seen = fmt.Sprintf("啟動後 %s 就結束，結束碼 %d", ago(took), st.Exit)
			f.Cause = "一開始就結束，通常是指令本身不對，或程式一啟動就出錯：看下面幾項。"
		}
		if st.Error != "" {
			f.Lines = []string{dg.Clip(st.Error, 200)}
		}
	}
	return f
}

func ago(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%.1f 秒", d.Seconds())
	case d < time.Minute:
		return fmt.Sprintf("%d 秒", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d 分鐘", int(d.Minutes()))
	}
	return fmt.Sprintf("%.1f 小時", d.Hours())
}

func portFinding(open string, want int, ports []int, known bool, age time.Duration) dg.Finding {
	f := dg.Finding{Check: "port", Title: "程式在按鍵寫的埠上聽"}
	list := make([]string, len(ports))
	for i, p := range ports {
		list[i] = strconv.Itoa(p)
	}
	switch {
	case slices.Contains(ports, want):
		f.Status, f.Seen = dg.OK, fmt.Sprintf("程式在 %d 聽", want)
	case len(ports) > 0:
		f.Status = dg.Bad
		f.Seen = fmt.Sprintf("程式在 %s 聽，不是 %d", strings.Join(list, "、"), want)
		f.Cause = fmt.Sprintf("按鍵寫的位址是 %d，但這個程式（包括它啟動的程式）聽的是 %s，所以 %d 等不到回應，網頁不會出現。", want, strings.Join(list, "、"), want)
		if !known {
			f.Status = dg.Warn
			f.Cause = fmt.Sprintf("程式的輸出說它聽的是 %s，不是按鍵寫的 %d。", strings.Join(list, "、"), want)
		}
		to := addressOn(open, ports[0])
		f.Fixes = []dg.Fix{{Label: fmt.Sprintf("改用 %d 並重新啟動", ports[0]), Says: "按鍵的位址改成 " + to, Kind: dg.FixEdit, Args: map[string]string{"open": to}}}
	case age < 20*time.Second:
		f.Status, f.Seen = dg.Info, "還沒在任何埠上聽：可能還在編譯或啟動，等一下再查一次"
	default:
		f.Status = dg.Warn
		f.Seen = fmt.Sprintf("跑了 %s，還沒在任何埠上聽", ago(age))
		f.Cause = "它可能不是網頁服務、卡在啟動，或在等你輸入；看輸出。"
	}
	return f
}

func addressOn(open string, port int) string {
	u, err := url.Parse(open)
	if err != nil {
		return open
	}
	u.Host = net.JoinHostPort(u.Hostname(), strconv.Itoa(port))
	return u.String()
}

func addressFinding(open string, a dg.Answer) dg.Finding {
	f := dg.Finding{Check: "addr", Title: "位址有回應", Seen: open, Status: dg.Bad}
	switch {
	case a.Dial == "refused":
		f.Cause = fmt.Sprintf("%d 埠沒有程式在聽（連線被拒）。", a.Port)
	case a.Dial == "timeout":
		f.Cause = fmt.Sprintf("連 %d 埠逾時：程式卡住，或被防火牆擋住。", a.Port)
	case a.Dial == "dns":
		f.Cause = "查不到這個主機名稱。"
	case a.Dial != "":
		f.Cause = "連不上：" + a.Dial
	case a.Err != "":
		f.Cause = a.Err
	case a.Status >= 500:
		f.Cause = fmt.Sprintf("程式收到了，但回應伺服器錯誤（%d）：看輸出裡的錯誤。", a.Status)
	case a.Status == http.StatusNotFound:
		f.Status = dg.Warn
		f.Cause = "找不到這個路徑（404）。"
		if a.Root >= 200 && a.Root < 400 {
			f.Cause = fmt.Sprintf("首頁有回應（%d），但這個路徑不存在（404）：路徑寫錯，或要先打開某個設定才有（例如開發模式）。", a.Root)
		}
	case a.Status == http.StatusUnauthorized || a.Status == http.StatusForbidden:
		f.Status = dg.Warn
		f.Cause = fmt.Sprintf("要登入或沒有權限（%d）。", a.Status)
	default:
		f.Status, f.Seen = dg.OK, fmt.Sprintf("%s 回應 %d", open, a.Status)
	}
	return f
}

// holderFixes are the ways to free a port: stop TealPrint's own run that holds
// it, or stop another program the way 換掉 would.
func (h handlers) holderFixes(port int, hd verify.Holder) []dg.Fix {
	if live, ok := h.d.Verify.Owner(hd.PID); ok {
		return []dg.Fix{{Label: "停止「" + live.Title + "」", Says: fmt.Sprintf("停止 TealPrint 在跑的「%s」，它占著 %d 埠", live.Title, port), Kind: dg.FixStop, Args: map[string]string{"id": live.ID}}}
	}
	if verify.Replaceable(hd) != "" {
		return nil
	}
	return []dg.Fix{{Label: fmt.Sprintf("停止 %s（PID %d）", hd.Name, hd.PID), Says: fmt.Sprintf("結束占用 %d 埠的 %s（PID %d）和它啟動的程式", port, hd.Name, hd.PID),
		Kind: dg.FixHolder, Args: map[string]string{"port": strconv.Itoa(port), "pid": strconv.Itoa(hd.PID), "name": hd.Name}}}
}

func askFix() dg.Fix {
	return dg.Fix{Label: "交給 AI 修", Says: "把這份排錯報告當成需求送出：AI 會看過程式、提出怎麼改，你核准才會改", Kind: dg.FixAsk}
}

// finder says whether cmd can run a program from a folder: on PATH, or there.
func finder(root string) func(string) bool {
	exts := []string{"", ".exe", ".cmd", ".bat", ".com"}
	exists := func(p string) bool {
		for _, e := range exts {
			if st, err := os.Stat(p + e); err == nil && !st.IsDir() {
				return true
			}
		}
		return false
	}
	return func(prog string) bool {
		if strings.ContainsAny(prog, `/\`) {
			if !filepath.IsAbs(prog) {
				prog = filepath.Join(root, prog)
			}
			return exists(prog)
		}
		if _, err := exec.LookPath(prog); err == nil {
			return true
		}
		return exists(filepath.Join(root, prog))
	}
}

// --- requests and AI ---

func (h handlers) requestReport(ctx context.Context, p build.Project, id string) (*dg.Report, error) {
	var n graph.Node
	found := false
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		if x, ok := g.Node(id); ok && x.Type == "Request" {
			n, found = *x, true
		}
	})
	if !found {
		return nil, errors.New("找不到這個需求")
	}
	text, _ := n.Attrs["text"].(string)
	rep := dg.New(troubleRequest, id, "需求「"+dg.Clip(text, 40)+"」")
	status, _ := n.Attrs["status"].(string)
	f := dg.Finding{Check: "req", Title: "AI 回覆了這個需求", Status: dg.OK, Seen: statusWords(status)}
	switch status {
	case policy.StatusFailed:
		msg, _ := n.Attrs["error"].(string)
		code, _ := n.Attrs["errorCode"].(string)
		f.Status, f.Cause = dg.Bad, llmCause(code, msg)
		f.Lines = []string{dg.Clip(msg, 300)}
		if codeOfText(msg) == codeBadModel {
			f.Lines = append(f.Lines, modelLines(msg)...)
			f.Fixes = modelFixes()
		}
		f.Fixes = append(f.Fixes, dg.Fix{Label: "再送一次", Says: "用同樣的話再送一次這個需求", Kind: dg.FixRetry, Args: map[string]string{"request": id}})
	case policy.StatusPlanning:
		f.Status = dg.Info
		if since, ok := n.Attrs["planningSince"].(string); ok {
			if t, err := time.Parse(time.RFC3339Nano, since); err == nil {
				f.Seen = "AI 正在想，已經 " + ago(time.Since(t))
				if time.Since(t) > 5*time.Minute {
					f.Status, f.Cause = dg.Warn, "想得比平常久很多：可能卡住了，可以取消再送一次。"
				}
			}
		}
	}
	rep.Add(f)
	h.aiChecks(ctx, p, rep, status != policy.StatusFailed)
	return rep, nil
}

func statusWords(s string) string {
	if w, ok := map[string]string{
		policy.StatusPlanning: "AI 正在想", policy.StatusWaiting: "AI 在等你回答問題", policy.StatusProposed: "AI 提出了做法，等你核准",
		policy.StatusApproved: "核准了，等施工", policy.StatusBuilding: "施工中", policy.StatusBuilt: "施工完成，等你確認", policy.StatusFailed: "失敗",
		policy.StatusConfirmed: "已確認", policy.StatusUndone: "已撤回", policy.StatusRejected: "沒有核准", statusAnswered: "AI 回覆了",
		policy.StatusDone: "完成", policy.StatusSuperseded: "被新的提案取代",
	}[s]; ok {
		return w
	}
	return s
}

// llmCause is what a failed AI call means for you, from its code or its words.
func llmCause(code, msg string) string {
	if code == "" {
		code = codeOfText(msg)
	}
	switch code {
	case "not_logged_in":
		program := "本機的 AI 程式"
		for _, name := range []string{"Claude Code", "Codex", "Gemini CLI"} {
			if strings.Contains(msg, name) {
				program = name
			}
		}
		return program + " 還沒登入（或登入過期了）。這和 API key 無關：登入它就好。"
	case "bad_key":
		return "API key 無效或已被撤銷，要到設定重新貼上。"
	case "no_credit":
		return "帳戶沒有額度了。訂閱（Pro/Max）不含 API 額度，要另外儲值，或改用訂閱的登入。"
	case "forbidden":
		return "這個 key 沒有權限用這個模型。"
	case "no_model":
		return "這個帳戶不能用這個模型，換一個。"
	case codeBadModel:
		model := "它要用的模型"
		if m := selectedModel.FindStringSubmatch(msg); m != nil && strings.TrimSpace(m[1]) != "" {
			model = "模型「" + strings.TrimSpace(m[1]) + "」"
		}
		return "Claude Code 不接受" + model + "：這一版 Claude Code 可能還不認得這個名稱，或你的帳戶不能用它。更新 Claude Code，或在 TealPrint 的模型選單替 Claude Code 選一個模型。"
	case "rate_limited":
		return "用量到上限或請求太頻繁，稍後再試。"
	case "overloaded":
		return "服務暫時過載，稍後再試或換一個模型。"
	case "not_configured", "need_key":
		return "還沒設定 AI 服務或 API key。"
	case "refused":
		return "模型拒絕了這個需求，換個說法再試。"
	case codeInterrupted:
		return "TealPrint 在 AI 想到一半時關掉了，要再送一次。"
	}
	if msg == "" {
		return "失敗了，沒有說原因。"
	}
	return "AI 呼叫失敗，看下面的原文。"
}

// selectedModel is how Claude Code says it does not take the model it was to
// use: "There's an issue with the selected model (fable). It may not exist or
// you may not have access to it."
var selectedModel = regexp.MustCompile(`(?i)issue with the selected model \(([^)]*)\)`)

// codeBadModel: the program refused the model's name (not the account's access to it).
const codeBadModel = "bad_model"

// claudeUpdate brings Claude Code installed with npm up to date.
const claudeUpdate = "npm install -g @anthropic-ai/claude-code@latest"

// modelFixes are the two ways out of codeBadModel. Nothing changes until one is
// pressed: copying the command runs nothing.
func modelFixes() []dg.Fix {
	return []dg.Fix{
		{Label: "複製更新指令", Says: "複製「" + claudeUpdate + "」，貼到終端機執行，把 Claude Code 更新到最新版（較新的版本認得較新的模型）", Kind: dg.FixCopy, Args: map[string]string{"text": claudeUpdate}},
		{Label: "到模型選單選模型", Says: "打開狀態列的模型選單，替 Claude Code 選一個它接受的模型", Kind: dg.FixGo, Args: map[string]string{"to": "models", "query": "Claude Code"}},
	}
}

// modelLines say where the refused model came from: Claude Code's own settings
// (no model was chosen in TealPrint), or TealPrint's model menu. Only the
// settings' model is read.
func modelLines(msg string) []string {
	refused := ""
	if m := selectedModel.FindStringSubmatch(msg); m != nil {
		refused = strings.TrimSpace(m[1])
	}
	own, path := claudeSettingsModel()
	switch {
	case refused != "" && refused == own:
		return []string{fmt.Sprintf("「%s」來自 Claude Code 自己的設定（%s）：TealPrint 的模型選單沒有替這項工作選模型時，Claude Code 就用它自己的。", own, path)}
	case refused != "":
		return []string{fmt.Sprintf("「%s」是 TealPrint 模型選單替這項工作選的，以 --model 交給 Claude Code。", refused)}
	}
	return nil
}

func claudeSettingsModel() (model, path string) {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", ""
		}
		dir = filepath.Join(home, ".claude")
	}
	path = filepath.Join(dir, "settings.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	var s struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(data, &s) != nil {
		return "", ""
	}
	return strings.TrimSpace(s.Model), path
}

func codeOfText(msg string) string {
	low := strings.ToLower(msg)
	switch {
	case selectedModel.MatchString(msg):
		return codeBadModel
	case strings.Contains(low, "not signed in") || strings.Contains(low, "not logged in") || strings.Contains(low, "/login"):
		return "not_logged_in"
	case strings.Contains(low, "api key is invalid"):
		return "bad_key"
	case strings.Contains(low, "no credit"):
		return "no_credit"
	case strings.Contains(low, "rate limited"):
		return "rate_limited"
	case strings.Contains(low, "overloaded"):
		return "overloaded"
	}
	return ""
}

// aiChecks are what calling an AI needs here and, with last, how the project's
// last call went (left out where the report already says how a call failed).
func (h handlers) aiChecks(ctx context.Context, p build.Project, rep *dg.Report, last bool) {
	if h.d.AI != nil {
		rep.Add(h.d.AI(ctx)...)
	}
	if !last {
		return
	}
	if f, ok := lastCall(ctx, p); ok {
		rep.Add(f)
	}
}

// tail reads the last n events of a project's record.
func tail(ctx context.Context, p build.Project, n int64, fn func(events.Event)) {
	head, _, err := p.Engine.Log().Head(ctx)
	if err != nil {
		return
	}
	after := max(head-n, 0)
	p.Engine.Log().Read(ctx, after, func(e events.Event) error {
		fn(e)
		return nil
	})
}

func lastCall(ctx context.Context, p build.Project) (dg.Finding, bool) {
	var last *events.Event
	tail(ctx, p, 3000, func(e events.Event) {
		if e.Type == "LLMCalled" {
			e := e
			last = &e
		}
	})
	if last == nil {
		return dg.Finding{}, false
	}
	var call struct {
		Error    string `json:"error"`
		Model    string `json:"model"`
		Provider string `json:"provider"`
	}
	json.Unmarshal(last.Payload, &call)
	at := last.At.Local().Format("01-02 15:04")
	if call.Error == "" {
		return dg.Finding{Check: "ai.last", Title: "這個專案最近一次呼叫 AI", Status: dg.OK, Seen: fmt.Sprintf("%s 成功（%s）", at, call.Model)}, true
	}
	f := dg.Finding{Check: "ai.last", Title: "這個專案最近一次呼叫 AI", Status: dg.Bad, Seen: at + " 失敗",
		Cause: llmCause("", call.Error), Lines: []string{dg.Clip(call.Error, 300)}}
	if codeOfText(call.Error) == codeBadModel {
		f.Lines = append(f.Lines, modelLines(call.Error)...)
		f.Fixes = modelFixes()
	}
	return f, true
}

// --- constructions ---

func (h handlers) buildReport(ctx context.Context, p build.Project, id string) (*dg.Report, error) {
	var cs graph.Node
	found := false
	var failed []string
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		if x, ok := g.Node(id); ok && x.Type == "ChangeSet" {
			cs, found = *x, true
		}
		for _, n := range g.Nodes() {
			if n.Type == "Verification" && fmt.Sprint(n.Attrs["changeSet"]) == id {
				if st, ran := h.d.Verify.Status(n.ID); ran && st.State == verify.StateFailed {
					failed = append(failed, specOf(*n).Title)
				}
			}
		}
	})
	if !found {
		return nil, errors.New("找不到這個施工")
	}
	goal, _ := cs.Attrs["goal"].(string)
	rep := dg.New(troubleBuild, id, "施工「"+dg.Clip(goal, 40)+"」")
	status, _ := cs.Attrs["status"].(string)
	f := dg.Finding{Check: "build.state", Title: "施工的情形", Status: dg.OK, Seen: statusWords(status)}
	msg, _ := cs.Attrs["error"].(string)
	code, _ := cs.Attrs["errorCode"].(string)
	if status == policy.StatusFailed || msg != "" {
		f.Status = dg.Bad
		f.Cause = "施工失敗了。"
		if code != "" || codeOfText(msg) != "" {
			f.Cause = llmCause(code, msg)
		}
		if msg != "" {
			f.Lines = []string{dg.Clip(msg, 300)}
		}
		f.Fixes = []dg.Fix{askFix()}
	}
	if status == policy.StatusBuilding {
		if active, busy := h.d.Runner.Active(p.ID); !busy || active != id {
			f.Status, f.Cause = dg.Warn, "顯示施工中，但現在沒有在施工：TealPrint 可能在施工途中關掉了。"
		}
	}
	rep.Add(f)
	if len(failed) > 0 {
		rep.Add(dg.Finding{Check: "build.verify", Title: "施工留下的驗證都通過", Status: dg.Warn, Seen: fmt.Sprintf("%d 個沒通過", len(failed)), Lines: failed,
			Fixes: []dg.Fix{{Label: "到驗證頁看", Says: "打開驗證頁，只看這個施工的", Kind: dg.FixGo, Args: map[string]string{"to": "verify", "id": id}}}})
	}
	var refused []string
	tail(ctx, p, 5000, func(e events.Event) {
		if e.Type != "HandGate" {
			return
		}
		var g struct {
			ChangeSet string `json:"changeSet"`
			Command   string `json:"command"`
			Decision  string `json:"decision"`
			Reason    string `json:"reason"`
			Answer    string `json:"answer"`
		}
		if json.Unmarshal(e.Payload, &g) != nil || g.ChangeSet != id {
			return
		}
		if g.Decision == hands.Deny || g.Answer == "deny" || g.Answer == "no" {
			line := dg.Clip(g.Command, 120)
			if g.Reason != "" {
				line += "（" + dg.Clip(g.Reason, 60) + "）"
			}
			refused = append(refused, line)
		}
	})
	if len(refused) > 0 {
		if len(refused) > 6 {
			refused = refused[len(refused)-6:]
		}
		rep.Add(dg.Finding{Check: "build.hands", Title: "沒有動作被手的規則擋下", Status: dg.Warn, Seen: fmt.Sprintf("擋下了 %d 個", len(refused)), Lines: refused,
			Cause: "施工者要做的事被規則擋下，施工可能因此做不完。要放行，調整專案的提問程度與規則。",
			Fixes: []dg.Fix{{Label: "看手的規則", Says: "打開專案設定裡手的規則", Kind: dg.FixGo, Args: map[string]string{"to": "hands"}}}})
	}
	if code != "" || codeOfText(msg) != "" {
		h.aiChecks(ctx, p, rep, false)
	}
	return rep, nil
}

// --- tig ---

func (h handlers) tigReport(ctx context.Context, p build.Project) *dg.Report {
	rep := dg.New(troubleTig, "", "tig 標記")
	st, err := build.StatusOfTig(ctx, p)
	if err != nil {
		rep.Add(dg.Finding{Check: "tig.status", Title: "讀得到 tig", Status: dg.Bad, Cause: "讀不到專案的 tig 狀態。", Lines: []string{dg.Clip(err.Error(), 300)}})
		return rep
	}
	if !st.Joined {
		rep.Add(dg.Finding{Check: "tig.status", Title: "專案用 tig", Status: dg.Info, Seen: "這個專案還沒有用 tig，沒有標記可以查"})
		return rep
	}
	seen := fmt.Sprintf("已啟用，%d 個 commit", st.Commits)
	if st.Baseline != "" {
		seen += "，基準 " + st.Baseline
	}
	rep.Add(dg.Finding{Check: "tig.status", Title: "專案用 tig", Status: dg.OK, Seen: seen})
	if st.Unconfirmed > 0 {
		rep.Add(dg.Finding{Check: "tig.unconfirmed", Title: "對應都確認過", Status: dg.Info, Seen: fmt.Sprintf("%d 個對應還沒有人確認", st.Unconfirmed)})
	}
	for _, name := range []string{"lock", "work.lock"} {
		if info, err := os.Stat(filepath.Join(p.Root, ".tig", name)); err == nil && time.Since(info.ModTime()) > 2*time.Minute {
			rep.Add(dg.Finding{Check: "tig.lock." + name, Title: "tig 沒有被鎖住", Status: dg.Warn, Seen: fmt.Sprintf(".tig/%s 留了 %s", name, ago(time.Since(info.ModTime()))),
				Cause: "上一個用 tig 的程式可能當掉了，鎖沒有解開；tig 過一陣子會自己接手。一直這樣的話，關掉其他用 tig 的程式再試。"})
		}
	}
	a, err := p.Tig().Analyze(ctx, "")
	if err != nil {
		rep.Add(dg.Finding{Check: "tig.analyze", Title: "標記分析得出來", Status: dg.Bad, Cause: "分析標記時出錯。", Lines: []string{dg.Clip(err.Error(), 300)}})
		return rep
	}
	problems := dg.Fix{Label: "到問題面板看", Says: "打開下方的問題面板", Kind: dg.FixGo, Args: map[string]string{"to": "problems"}}
	findingLines := func(n int, at func(i int) string) []string {
		var out []string
		for i := 0; i < n && i < 5; i++ {
			out = append(out, dg.Clip(at(i), 200))
		}
		return out
	}
	r := a.Report
	if len(r.Broken) > 0 {
		rep.Add(dg.Finding{Check: "tig.broken", Title: "沒有斷掉的標記", Status: dg.Bad, Seen: fmt.Sprintf("%d 個斷掉", len(r.Broken)),
			Cause: "文檔裡的標記指向不存在的東西：設計和程式的對應斷了。",
			Lines: findingLines(len(r.Broken), func(i int) string { return r.Broken[i].Message + place(r.Broken[i].Path, r.Broken[i].Line) }), Fixes: []dg.Fix{problems}})
	}
	if len(r.Stale) > 0 {
		rep.Add(dg.Finding{Check: "tig.stale", Title: "沒有過期的標記", Status: dg.Warn, Seen: fmt.Sprintf("%d 個過期", len(r.Stale)),
			Cause: "程式或文檔改過，標記還是舊的。",
			Lines: findingLines(len(r.Stale), func(i int) string { return r.Stale[i].Message + place(r.Stale[i].Path, r.Stale[i].Line) }), Fixes: []dg.Fix{problems}})
	}
	if len(r.Undesigned) > 0 {
		rep.Add(dg.Finding{Check: "tig.undesigned", Title: "程式都有設計", Status: dg.Info, Seen: fmt.Sprintf("%d 個檔案沒有對應的設計", len(r.Undesigned)),
			Lines: findingLines(len(r.Undesigned), func(i int) string { return r.Undesigned[i] })})
	}
	if r.Closed {
		rep.Add(dg.Finding{Check: "tig.closed", Title: "設計和程式對得上", Status: dg.OK, Seen: fmt.Sprintf("%d 份文檔、%d 個積木、%d 個標記", r.Docs, r.Blocks, r.Marks)})
	}
	return rep
}

// place is where a tig finding is, after its message: the page translates the
// message and keeps this as it is.
func place(path string, line int) string {
	if path == "" {
		return ""
	}
	if line > 0 {
		return fmt.Sprintf("（%s:%d）", path, line)
	}
	return "（" + path + "）"
}

// --- fixes ---

func (h handlers) troubleFix(w http.ResponseWriter, r *http.Request) {
	req, ok := readTrouble(w, r)
	if !ok {
		return
	}
	p, ok := h.project(w, r)
	if !ok {
		return
	}
	rep, ok := h.reports.Get(p.ID, req.Kind, req.ID)
	if !ok {
		api.WriteError(w, http.StatusConflict, errors.New("這份排錯報告過期了，請再按一次「排錯」"))
		return
	}
	fx, ok := rep.Fix(req.Fix)
	if !ok {
		api.WriteError(w, http.StatusNotFound, errors.New("報告裡沒有這個修法"))
		return
	}
	note := func(extra map[string]any) {
		payload := map[string]any{"kind": req.Kind, "subject": req.ID, "fix": fx.Kind, "label": fx.Label, "says": fx.Says, "by": "user"}
		for k, v := range extra {
			payload[k] = v
		}
		recordAction(r.Context(), p, "TroubleFixed", payload)
	}
	switch fx.Kind {
	case dg.FixEdit:
		sub, ok := h.subjectOf(p, req.ID)
		if !ok {
			api.WriteError(w, http.StatusNotFound, errors.New("找不到這個按鍵了"))
			return
		}
		next := sub.spec
		if c := fx.Args["command"]; c != "" {
			next.Command = c
		}
		if o := fx.Args["open"]; o != "" {
			next.Open = o
		}
		next = verify.Button(next)
		if err := verify.CheckButton(next); err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
		if err := h.rewriteButton(r.Context(), p, req.ID, next); err != nil {
			api.WriteError(w, http.StatusInternalServerError, err)
			return
		}
		h.d.Verify.Stop(req.ID)
		id := verify.ButtonID(p.ID, next)
		note(map[string]any{"button": id})
		api.WriteJSON(w, http.StatusOK, map[string]any{"done": true, "button": next, "id": id})
	case dg.FixStop:
		stopped := h.d.Verify.Stop(fx.Args["id"])
		note(map[string]any{"stopped": fx.Args["id"]})
		api.WriteJSON(w, http.StatusOK, map[string]any{"done": stopped})
	case dg.FixHolder:
		port, _ := strconv.Atoi(fx.Args["port"])
		pid, _ := strconv.Atoi(fx.Args["pid"])
		hd, ok := verify.HolderOf(port)
		if !ok || hd.PID != pid || hd.Name != fx.Args["name"] {
			api.WriteError(w, http.StatusConflict, fmt.Errorf("占用 %d 埠的程式已經不是報告說的那個了，請再按一次「排錯」", port))
			return
		}
		if why := verify.Replaceable(hd); why != "" {
			api.WriteError(w, http.StatusForbidden, errors.New(why+"，不能停止"))
			return
		}
		if err := verify.StopHolder(pid); err != nil {
			api.WriteError(w, http.StatusInternalServerError, err)
			return
		}
		recordAction(r.Context(), p, "PortReplaced", map[string]any{"id": req.ID, "port": port, "pid": pid, "name": hd.Name, "by": "user"})
		note(nil)
		api.WriteJSON(w, http.StatusOK, map[string]any{"done": true})
	default:
		api.WriteError(w, http.StatusBadRequest, errors.New("這個修法在畫面上做"))
	}
}

// rewriteButton writes a fixed button where the old one was in the buttons'
// document, or keeps it there when the old one was not kept. The old one is
// gone either way (the user's choice, 2026-11-20): every copy of it leaves the
// document, and one a construction or a request came with is marked replaced,
// so the page does not show it again beside the new one.
func (h handlers) rewriteButton(ctx context.Context, p build.Project, oldID string, next verify.Spec) error {
	old := func(s verify.Spec) bool { return verify.ButtonID(p.ID, s) == oldID }
	actionsMu.Lock()
	data, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(docs.ActionsDoc)))
	if err == nil {
		text, replaced := verify.ReplaceButton(string(data), old, next)
		if replaced {
			text, _ = verify.WithoutButton(text, old)
			err := h.writeButtons(ctx, p, text, "排錯：改寫按鍵「"+next.Title+"」")
			actionsMu.Unlock()
			return err
		}
	}
	actionsMu.Unlock()
	if err := h.keep(ctx, p, next); err != nil {
		return err
	}
	return markReplaced(ctx, p, oldID, verify.ButtonID(p.ID, next))
}

// markReplaced says on a construction's verification, or on the request that
// came with the button, that it was replaced by a fixed one.
func markReplaced(ctx context.Context, p build.Project, oldID, newID string) error {
	var cmd *engine.Command
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		if n, ok := g.Node(oldID); ok && n.Type == "Verification" {
			c := command(engine.UpdateNode, n.Revision, map[string]any{"id": n.ID, "attrs": map[string]any{"replacedBy": newID}})
			cmd = &c
			return
		}
		for _, n := range g.Nodes() {
			if n.Type != "Request" {
				continue
			}
			for _, s := range answeredActions(*n) {
				if verify.ButtonID(p.ID, s) == oldID {
					c := command(engine.UpdateNode, n.Revision, map[string]any{"id": n.ID, "attrs": map[string]any{"replaced": append(strsOf(n.Attrs["replaced"]), oldID)}})
					cmd = &c
					return
				}
			}
		}
	})
	if cmd == nil {
		return nil // it only ran: stopped, it is not listed any more
	}
	_, err := p.Engine.Execute(ctx, events.ActorUser, []engine.Command{*cmd})
	return err
}
