package flowapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/graph"
	"tealprint/internal/hands"
	"tealprint/internal/llm"
	"tealprint/internal/verify"
)

// Getting a verification ready (spec 29): what it needs is checked when you
// press it; what is missing is installed with you, one step at a time, under
// the hands rules. When a run fails, the AI reads its output right away: is
// something missing (it becomes one more step), or is it the program?

// States of a check.
const (
	checkOK        = "ok"        // it is there
	checkMissing   = "missing"   // the check failed
	checkAsk       = "ask"       // checking needs your permission
	checkDenied    = "denied"    // the rules do not let the check run
	checkUnchecked = "unchecked" // nothing to check it with (the AI's suggestion)
)

// checkOut is one thing a verification needs, as it is now.
type checkOut struct {
	Index int `json:"index"`
	verify.Require
	// AI: suggested by the AI from the output of a failed run.
	AI     bool   `json:"ai,omitempty"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Exit   int    `json:"exit,omitempty"`
	Output string `json:"output,omitempty"`
}

// requirements are what a verification needs: the builder's, then what the
// AI found missing in the run's output.
func requirements(spec verify.Spec, run *runOut) []verify.Require {
	out := append([]verify.Require(nil), spec.Requires...)
	if run != nil && run.Diagnosis != nil && run.Diagnosis.Cause == causeMissing {
		out = append(out, run.Diagnosis.Missing...)
	}
	return out
}

// needs are a verification and what it needs now.
func (h handlers) needs(v graph.Node) (verify.Spec, []verify.Require) {
	spec := specOf(v)
	var run *runOut
	if st, ran := h.d.Verify.Status(v.ID); ran {
		run = &runOut{Diagnosis: diagnosisOf(v.ID, st)}
	}
	return spec, requirements(spec, run)
}

// installID is the run of an install, next to the verification's own.
func installID(verification string, i int) string {
	return verification + "/requires/" + strconv.Itoa(i)
}

// checkAll checks what the builder says a verification needs, as far as the
// rules let the checks run without asking, all at once.
func (h handlers) checkAll(ctx context.Context, p build.Project, spec verify.Spec) []checkOut {
	out := make([]checkOut, len(spec.Requires))
	var wg sync.WaitGroup
	for i, need := range spec.Requires {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = checkOne(ctx, p, i, need, false)
		}()
	}
	wg.Wait()
	return out
}

// checkOne checks one thing; allowed: you already let the check run.
func checkOne(ctx context.Context, p build.Project, i int, need verify.Require, allowed bool) checkOut {
	c := checkOut{Index: i, Require: need}
	if need.Check == "" {
		c.State = checkUnchecked
		return c
	}
	if !allowed {
		switch v := hands.Decide(need.Check, p.Hands); v.Decision {
		case hands.Deny:
			c.State, c.Reason = checkDenied, v.Reason
			return c
		case hands.Ask:
			c.State, c.Reason = checkAsk, v.Reason
			return c
		}
	}
	res := verify.RunCheck(ctx, p.Root, need.Check, hands.Env())
	c.Exit, c.Output, c.State = res.Exit, res.Output, checkMissing
	if res.OK {
		c.State = checkOK
	}
	return c
}

func allPresent(checks []checkOut) bool {
	for _, c := range checks {
		if c.State != checkOK && c.State != checkUnchecked {
			return false
		}
	}
	return true
}

// require is the path's verification and the thing it needs at index {i}.
func (h handlers) require(w http.ResponseWriter, r *http.Request) (build.Project, graph.Node, verify.Spec, int, verify.Require, bool) {
	p, v, ok := h.verification(w, r)
	if !ok {
		return p, v, verify.Spec{}, 0, verify.Require{}, false
	}
	spec, all := h.needs(v)
	i, err := strconv.Atoi(r.PathValue("i"))
	if err != nil || i < 0 || i >= len(all) {
		api.WriteError(w, http.StatusNotFound, errors.New("這個驗證沒有這一項需要的東西"))
		return p, v, spec, 0, verify.Require{}, false
	}
	return p, v, spec, i, all[i], true
}

// checkRequire checks one thing again: after you installed it yourself, or
// once you allow the check to run.
func (h handlers) checkRequire(w http.ResponseWriter, r *http.Request) {
	req, ok := readAllow(w, r)
	if !ok {
		return
	}
	p, v, spec, i, need, ok := h.require(w, r)
	if !ok {
		return
	}
	if need.Check == "" {
		api.WriteError(w, http.StatusBadRequest, errors.New("這一項沒有檢查的指令：裝好之後直接再執行一次驗證"))
		return
	}
	if !h.gateCommand(w, r, p, v, need.Check, req.Allow, purposeCheck) {
		return
	}
	c := checkOne(r.Context(), h.tryIn(r.Context(), p, v), i, need, true)
	c.AI = i >= len(spec.Requires)
	api.WriteJSON(w, http.StatusOK, map[string]any{"check": c})
}

// installRequire installs one thing with its command, under the hands rules;
// it runs in the background like a verification (its run is installID).
func (h handlers) installRequire(w http.ResponseWriter, r *http.Request) {
	req, ok := readAllow(w, r)
	if !ok {
		return
	}
	p, v, _, i, need, ok := h.require(w, r)
	if !ok {
		return
	}
	if need.Install == "" {
		api.WriteError(w, http.StatusBadRequest, errors.New("這一項沒有安裝的指令：照自己安裝的方法裝好，再檢查一次"))
		return
	}
	if !h.gateCommand(w, r, p, v, need.Install, req.Allow, purposeInstall) {
		return
	}
	err := h.d.Verify.Start(h.d.Background, verify.Job{ID: installID(v.ID, i), Project: p.ID, Root: h.tryIn(r.Context(), p, v).Root, Kind: verify.KindCommand,
		Command: need.Install, Env: hands.Env()})
	if errors.Is(err, verify.ErrRunning) {
		api.WriteError(w, http.StatusConflict, errors.New("正在安裝"))
		return
	}
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"started": true})
}

// What the AI found a failed run's cause to be.
const (
	causeMissing = "missing" // something it needs is not there
	causeBug     = "bug"     // the program's fault
	causeUnknown = "unknown"
)

// diagnosis is the AI's reading of a failed run. A value is never changed
// once stored: a new one takes its place.
type diagnosis struct {
	run     time.Time        // the run it is about (when it started)
	Looking bool             `json:"looking,omitempty"`
	Cause   string           `json:"cause,omitempty"`
	Summary string           `json:"summary,omitempty"`
	Missing []verify.Require `json:"missing,omitempty"`
	Error   string           `json:"error,omitempty"`
}

// diagnoses are this run's readings, by verification.
var diagnoses sync.Map // verification id -> *diagnosis

// diagnosisOf is the reading of the verification's current run, if any.
func diagnosisOf(id string, st verify.Status) *diagnosis {
	if d, ok := diagnoses.Load(id); ok && d.(*diagnosis).run.Equal(st.Started) {
		return d.(*diagnosis)
	}
	return nil
}

// stageVerify is what the AI call on a verification's tail is for.
const stageVerify = "驗證失敗判斷"

// watch waits for a run to end. When it failed and left output to read, the
// AI reads it right away. One in a console window of its own leaves nothing
// to read; one you stopped did not fail.
func (h handlers) watch(p build.Project, v graph.Node, spec verify.Spec) {
	done := h.d.Verify.Done(v.ID)
	if done == nil || h.d.Planner == nil {
		return
	}
	select {
	case <-done:
	case <-h.d.Background.Done():
		return
	}
	st, _ := h.d.Verify.Status(v.ID)
	if st.State != verify.StateFailed || st.Console || strings.TrimSpace(st.Output) == "" {
		return
	}
	diagnose(h.d.Background, h.d.Planner, p, v, spec, st)
}

const maxDiagnosisOutput = 6 << 10 // the end of a failed run's output the AI reads

var diagnosisSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"cause", "summary", "missing"},
	"properties": map[string]any{
		"cause":   map[string]any{"type": "string", "enum": []string{causeMissing, causeBug, causeUnknown}},
		"summary": map[string]any{"type": "string"},
		"missing": map[string]any{"type": "array", "items": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"what", "check", "install", "how"},
			"properties": map[string]any{
				"what": map[string]any{"type": "string"}, "check": map[string]any{"type": "string"},
				"install": map[string]any{"type": "string"}, "how": map[string]any{"type": "string"},
			},
		}},
	},
}

const diagnosisSystem = `你是 TealPrint 的驗證判斷者。使用者按下一個驗證，它沒有通過。看它的內容、結束代碼與最後的輸出，判斷原因（cause）：
- missing：缺少執行需要的東西，例如工具或套件沒裝、找不到指令、版本太舊、執行環境不在。在 missing 一條一條列出缺的東西：
  - what：缺什麼（例如「Node.js」「專案的套件」）；
  - check：檢查有沒有的一行指令，成功（結束代碼 0）就是有（例如 node --version）；不知道就空字串；
  - install：在專案資料夾執行的一行安裝指令（例如 npm install；裝到系統的可以用 winget install）；不確定就空字串；
  - how：使用者自己安裝的方法或下載網址。
- bug：程式本身的問題（測試沒過、例外、邏輯錯誤）。missing 是空陣列。
- unknown：看不出來。missing 是空陣列。
summary 用一兩句話說明你的判斷與根據（引用輸出裡的關鍵訊息），給使用者看。
不要建議修改程式碼；不要給碰專案資料夾以外的檔案、Git 或 TealPrint 資料的指令。所有文字用繁體中文。`

// diagnose asks the AI why a run failed and keeps its answer for that run.
// The call is on the verification's tail, so it stays on the record.
func diagnose(ctx context.Context, model llm.Completer, p build.Project, v graph.Node, spec verify.Spec, st verify.Status) {
	looking := &diagnosis{run: st.Started, Looking: true}
	diagnoses.Store(v.ID, looking)

	var b strings.Builder
	fmt.Fprintf(&b, "## 驗證\n- 名稱：%s\n- 種類：%s\n", spec.Title, spec.Kind)
	if spec.Command != "" {
		fmt.Fprintf(&b, "- 指令：%s\n", spec.Command)
	}
	if spec.Open != "" {
		fmt.Fprintf(&b, "- 打開：%s\n", spec.Open)
	}
	fmt.Fprintf(&b, "- 去哪裡看：%s\n- 作業系統：%s\n", spec.Where, runtime.GOOS)
	for _, need := range spec.Requires {
		fmt.Fprintf(&b, "- 施工者寫的需要：%s（檢查 %s）\n", need.What, need.Check)
	}
	out := st.Output
	if len(out) > maxDiagnosisOutput {
		out = "…" + strings.ToValidUTF8(out[len(out)-maxDiagnosisOutput:], "")
	}
	fmt.Fprintf(&b, "\n## 這次執行\n- 結束代碼：%d\n", st.Exit)
	if st.Error != "" {
		fmt.Fprintf(&b, "- 錯誤：%s\n", st.Error)
	}
	fmt.Fprintf(&b, "- 最後的輸出：\n```\n%s\n```\n", strings.TrimRight(out, "\n"))

	final := &diagnosis{run: st.Started}
	resp, err := model.Complete(withTail(ctx, p, v.ID, stageVerify), llm.Request{
		Task: llm.TaskVerify, System: diagnosisSystem, MaxTokens: 4000, Effort: "low", Schema: diagnosisSchema,
		Messages: []llm.Message{{Role: "user", Text: b.String()}},
	})
	var got struct {
		Cause   string           `json:"cause"`
		Summary string           `json:"summary"`
		Missing []verify.Require `json:"missing"`
	}
	switch {
	case err != nil:
		final.Error = "AI 沒能判斷：" + err.Error()
	case json.Unmarshal([]byte(resp.Text), &got) != nil:
		final.Error = "AI 的回答不是預期的格式"
	default:
		final.Cause, final.Summary = got.Cause, strings.TrimSpace(got.Summary)
		if final.Cause == causeMissing {
			final.Missing = keepSuggestions(got.Missing, p.Hands)
		}
	}
	if err != nil {
		log.Printf("verification %s: diagnose: %v", v.ID, err)
	}
	// A newer run took its place meanwhile: this reading is not about it.
	diagnoses.CompareAndSwap(v.ID, looking, final)
}

// keepSuggestions keeps what the AI says is missing, without commands the
// hands rules would never run (installing it yourself is then the way).
func keepSuggestions(missing []verify.Require, rules hands.Settings) []verify.Require {
	var out []verify.Require
	for _, m := range missing {
		m.What, m.Check, m.Install, m.How = strings.TrimSpace(m.What), strings.TrimSpace(m.Check), strings.TrimSpace(m.Install), strings.TrimSpace(m.How)
		if m.What == "" {
			continue
		}
		if m.Check != "" && verify.Line("", m.Check, rules) != nil {
			m.Check = ""
		}
		if m.Install != "" && verify.Line("", m.Install, rules) != nil {
			m.Install = ""
		}
		out = append(out, m)
	}
	return out
}
