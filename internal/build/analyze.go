package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/h94u041/tig"

	"tealprint/internal/blocks"
	"tealprint/internal/docs"
	"tealprint/internal/graph"
	"tealprint/internal/llm"
	"tealprint/internal/policy"
)

// 分析拆解 (spec 32): the AI reads the code no sentence reaches and says what it
// does, a sentence and its files at a time. TealPrint writes each group as a commit
// reaching those files and marks the sentence with it, so the code stops being one
// lump: the groups become blocks like any other, and no block is kept apart from tig.

// SituationAnalyze: spending tokens on reading the project.
const SituationAnalyze = "analyze"

func init() {
	situationText[SituationAnalyze] = "分析拆解會花 token 讀專案：你選擇開始"
}

// How much of the code the AI is given: the start of a few files of each folder.
const (
	analyzeHeadLines  = 40
	analyzePerFolder  = 3
	analyzeMaxFiles   = 80
	analyzeMaxListing = 1500
)

// AnalysisGroup is one thing the code does: a sentence and the files doing it.
type AnalysisGroup struct {
	Intent   string   `json:"intent"`
	Sentence string   `json:"sentence"`
	Under    string   `json:"under"`
	Paths    []string `json:"paths"`
}

// AnalyzeSchema is what the AI answers with.
var AnalyzeSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"groups"},
	"properties": map[string]any{"groups": map[string]any{"type": "array", "items": map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"intent", "sentence", "under", "paths"},
		"properties": map[string]any{
			"intent":   map[string]any{"type": "string"},
			"sentence": map[string]any{"type": "string"},
			"under":    map[string]any{"type": "string"},
			"paths":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
	}}},
}

const analyzeSystem = `你在幫一個專案把還沒對照的舊程式拆解成文句。每一組是這個專案實際在做的一件事。

規則：
- 依功能分組，不要依資料夾機械分組；大約 5 到 30 組，小專案可以更少。
- sentence 是一句完整的繁體中文，寫這些程式做什麼，一行，不含 **；不要和文檔已有的文句重複。
- intent 是同一件事的短句，當作 commit 的意圖。
- under 是文句要放的小節標題：文檔已有合適的小節就用它，沒有就取一個短標題。
- paths 只能用清單裡的路徑。一個檔案可以屬於多組（例如共用的工具）。
- 你只看到部分檔案的開頭；看不出做什麼的檔案就依路徑判斷，不要編造細節。`

// analyzeInput is what the AI reads: the document's sentences, the files not bound
// yet and how a few of them start. It returns the files, for checking the answer.
func analyzeInput(ctx context.Context, p Project) (string, []string) {
	pic, rel := PictureOf(ctx, p)
	var files []string
	if rest, ok := pic.Block(blocks.RestID); ok {
		files = rest.Files
	}
	var b strings.Builder
	b.WriteString("## 文檔已有的文句\n")
	if rel != nil {
		last := ""
		for _, s := range rel.Sentences {
			if at := strings.Join(s.Heading, " > "); at != last {
				last = at
				fmt.Fprintf(&b, "\n%s\n", at)
			}
			fmt.Fprintf(&b, "- %s\n", s.Text)
		}
	}
	shown := files
	if len(shown) > analyzeMaxListing {
		shown = shown[:analyzeMaxListing]
	}
	fmt.Fprintf(&b, "\n## 還沒對照的檔案（%d 個）\n%s\n", len(files), strings.Join(shown, "\n"))
	b.WriteString("\n## 幾個檔案的開頭\n")
	inFolder := map[string]int{}
	read := 0
	for _, f := range files {
		dir := path.Dir(f)
		if inFolder[dir] >= analyzePerFolder || read >= analyzeMaxFiles {
			continue
		}
		data, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(f)))
		if err != nil || slices.Contains(data[:min(len(data), 512)], 0) {
			continue
		}
		inFolder[dir]++
		read++
		lines := strings.SplitN(string(data), "\n", analyzeHeadLines+1)
		fmt.Fprintf(&b, "\n### %s\n%s\n", f, strings.Join(lines[:min(len(lines), analyzeHeadLines)], "\n"))
	}
	return b.String(), files
}

// Analyze does 分析拆解: it asks the AI, then writes what it said. It returns how
// many groups were written.
func Analyze(ctx context.Context, p Project, complete func(context.Context, llm.Request) (llm.Response, error), actor string) (int, error) {
	if building(p) {
		return 0, fmt.Errorf("%w：施工中不做分析拆解，等施工結束", ErrState)
	}
	prompt, files := analyzeInput(ctx, p)
	if len(files) == 0 {
		return 0, nil
	}
	resp, err := complete(ctx, llm.Request{
		Task:      llm.TaskPlan,
		System:    analyzeSystem,
		Messages:  []llm.Message{{Role: "user", Text: prompt}},
		MaxTokens: 16000,
		Schema:    AnalyzeSchema,
	})
	if err != nil {
		return 0, err
	}
	var out struct {
		Groups []AnalysisGroup `json:"groups"`
	}
	if err := json.Unmarshal([]byte(resp.Text), &out); err != nil {
		return 0, fmt.Errorf("分析拆解：AI 的回答不是有效的 JSON：%w", err)
	}
	return WriteAnalysis(ctx, p, out.Groups, files, actor)
}

// building reports whether a construction is under way.
func building(p Project) bool {
	found := false
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "ChangeSet" && (n.Attrs["status"] == policy.StatusApproved || n.Attrs["status"] == policy.StatusBuilding) {
				found = true
				return
			}
		}
	})
	return found
}

// WriteAnalysis writes each group as a commit from nothing to its files, as the
// baseline is, and marks its sentence. Paths outside allowed are left out; a group
// left with no file or no sentence is dropped.
func WriteAnalysis(ctx context.Context, p Project, groups []AnalysisGroup, allowed []string, actor string) (int, error) {
	repo := p.Tig()
	snap, _, err := repo.Take(ctx, tig.ReasonUpdate, actor)
	if err != nil {
		return 0, err
	}
	empty, err := tig.WriteTree(ctx, repo.Objects, nil)
	if err != nil {
		return 0, err
	}
	var written []string
	var problems []error
	count := 0
	for _, g := range groups {
		sentence := strings.TrimSpace(g.Sentence)
		if sentence == "" || strings.ContainsAny(sentence, "\r\n") {
			continue
		}
		var paths []string
		for _, f := range g.Paths {
			f = filepath.ToSlash(f)
			if slices.Contains(allowed, f) && !slices.Contains(paths, f) {
				paths = append(paths, f)
			}
		}
		if len(paths) == 0 {
			continue
		}
		intent := strings.TrimSpace(g.Intent)
		if intent == "" {
			intent = sentence
		}
		tree, err := repo.With(ctx, empty, paths)
		if err != nil {
			return count, err
		}
		step, err := repo.PutStep(ctx, tig.Step{Kind: tig.StepEdit, Before: empty, After: tree, Note: intent, Actor: actor})
		if err != nil {
			return count, err
		}
		work, err := repo.PutWork(ctx, tig.Work{Intent: intent, After: snap.ID, Steps: []string{step.ID}, Result: tig.ResultDone, Actor: actor})
		if err != nil {
			return count, err
		}
		count++
		// It only says what the code already is: the code stands, and the sentence
		// is a guess until you agree with it.
		if _, err := repo.Accept(ctx, tig.AcceptInput{Work: work.ID, State: tig.WorkAccepted, By: tig.ByAI, Via: tig.ViaAnalysis, Actor: actor, Reason: "分析拆解：描述既有的程式碼"}); err != nil {
			problems = append(problems, err)
		}
		m, err := repo.Mark(ctx, tig.MarkInput{Path: docs.MainDoc(p.Root), Sentence: sentence, Under: g.Under, IDs: []string{work.ID}, Inferred: true, By: tig.ByAI, Via: tig.ViaAnalysis, Actor: actor})
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if !slices.Contains(written, m.Path) {
			written = append(written, m.Path)
		}
	}
	if err := recordMarked(ctx, p, written, actor, "分析拆解寫上行標記"); err != nil {
		problems = append(problems, err)
	}
	ForgetPicture(p)
	return count, errors.Join(problems...)
}
