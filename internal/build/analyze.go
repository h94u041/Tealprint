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

	"tealprint/internal/docs"
	"tealprint/internal/graph"
	"tealprint/internal/llm"
	"tealprint/internal/policy"
)

// 逆向標記 (spec 33): which part of which line is about which files. The program
// goes first and costs nothing: it follows what the lines point at. What it could
// not place can go to the AI, only when you press for it. Either way the result is
// a proposal, and only what you confirm counts as matched. Nothing runs by itself:
// opening a project does not start it.

// SituationAnalyze: spending tokens on reading the project.
const SituationAnalyze = "analyze"

func init() {
	situationText[SituationAnalyze] = "逆向標記的 AI 部分會花 token 讀專案：你選擇開始"
}

// How much of the code the AI is given: the start of a few files of each folder.
const (
	analyzeHeadLines  = 40
	analyzePerFolder  = 3
	analyzeMaxFiles   = 80
	analyzeMaxListing = 1500
	analyzeMaxLines   = 1500
)

// ReverseReport says how the program's part went.
type ReverseReport struct {
	Proposed  int `json:"proposed"`  // correspondences written, waiting for you
	OpenLines int `json:"openLines"` // lines nothing was found for
	OpenFiles int `json:"openFiles"` // files nothing was found for
}

// ReverseMark is the part that costs nothing: it reads what the lines point at and
// proposes each correspondence, for you to decide on.
func ReverseMark(ctx context.Context, p Project, actor string) (ReverseReport, error) {
	if building(p) {
		return ReverseReport{}, fmt.Errorf("%w：施工中不做逆向標記，等施工結束", ErrState)
	}
	if _, err := SyncLines(ctx, p, actor, "同步文檔的行標記"); err != nil {
		return ReverseReport{}, err
	}
	repo := p.Tig()
	res, err := repo.Reverse(ctx)
	if err != nil {
		return ReverseReport{}, err
	}
	written, err := repo.ProposeReverse(ctx, res.Candidates, tig.ByTool, tig.ViaReverse, actor)
	var paths []string
	for _, d := range written {
		if d.Mark.Path != "" && !slices.Contains(paths, d.Mark.Path) {
			paths = append(paths, d.Mark.Path)
		}
	}
	err = errors.Join(err, recordMarked(ctx, p, paths, actor, "逆向標記寫上行標記"))
	ForgetPicture(p)
	return ReverseReport{Proposed: len(written), OpenLines: len(res.OpenLines), OpenFiles: len(res.OpenFiles)}, err
}

// ReverseMatch says which part of a line the program could not place is about
// which files.
type ReverseMatch struct {
	Line  string   `json:"line"`
	Quote string   `json:"quote"`
	Files []string `json:"files"`
	Why   string   `json:"why"`
}

// NewSentence is code no line talks about: a sentence for it, and why.
type NewSentence struct {
	Sentence string   `json:"sentence"`
	Under    string   `json:"under"`
	Files    []string `json:"files"`
	Why      string   `json:"why"`
}

// AnalyzeAnswer is what the AI answers with.
type AnalyzeAnswer struct {
	Matches   []ReverseMatch `json:"matches"`
	Sentences []NewSentence  `json:"sentences"`
}

// AnalyzeSchema is the shape of AnalyzeAnswer.
var AnalyzeSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"matches", "sentences"},
	"properties": map[string]any{
		"matches": map[string]any{"type": "array", "items": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"line", "quote", "files", "why"},
			"properties": map[string]any{
				"line":  map[string]any{"type": "string"},
				"quote": map[string]any{"type": "string"},
				"files": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"why":   map[string]any{"type": "string"},
			},
		}},
		"sentences": map[string]any{"type": "array", "items": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"sentence", "under", "files", "why"},
			"properties": map[string]any{
				"sentence": map[string]any{"type": "string"},
				"under":    map[string]any{"type": "string"},
				"files":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"why":      map[string]any{"type": "string"},
			},
		}},
	},
}

const analyzeSystem = `你在幫一個專案找出文檔和既有程式的對應。你會拿到：還沒對上程式的文句（每句有編號）、還沒有文句講到的檔案、幾個檔案的開頭。

回答兩種東西：
- matches：哪一句（line 填編號）、這句裡的哪一段（quote，要和原文一字不差。只有這句講了好幾件事、這些檔案只做到其中一件時才填，而且要是完整的一段話，不是關鍵字、指令或檔名；其他情況一律留空）、對應哪些檔案（files）、為什麼（why，說出你在檔案裡看到的根據）。
- sentences：只有文檔完全沒講到的程式才寫。sentence 是一句完整的話，寫這些程式做什麼，只有一行，不含 Markdown 標記，用和文檔相同的語言（文檔還沒有內容就用繁體中文）；under 是它要放的小節標題，文檔已有合適的小節就用它；files 和 why 同上。

規則：
- 你的答案全部是提議，使用者會逐項確認。沒把握就不要寫，寧可少。
- 能對到已有的文句就用 matches，不要另外寫一句意思相同的 sentences。
- files 只能用清單裡的路徑。一個檔案可以對到多句，一句也可以對到多個檔案。
- 依功能判斷，不要依資料夾機械分組。
- 你只看到部分檔案的開頭；看不出做什麼的檔案就不要寫，不要編造細節。`

// analyzeInput is what the AI reads: the lines and files the program could not
// place, and how a few of those files start. Lines are told apart by L and a number.
func analyzeInput(p Project, lines []tig.OpenLine, files []string) string {
	var b strings.Builder
	b.WriteString("## 還沒對上程式的文句\n")
	for i, l := range lines[:min(len(lines), analyzeMaxLines)] {
		fmt.Fprintf(&b, "L%d %s\n", i+1, l.Text)
	}
	shown := files[:min(len(files), analyzeMaxListing)]
	fmt.Fprintf(&b, "\n## 還沒有文句講到的檔案（%d 個）\n%s\n", len(files), strings.Join(shown, "\n"))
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
		head := strings.SplitN(string(data), "\n", analyzeHeadLines+1)
		fmt.Fprintf(&b, "\n### %s\n%s\n", f, strings.Join(head[:min(len(head), analyzeHeadLines)], "\n"))
	}
	return b.String()
}

// AnalysisReport says how the AI's part went.
type AnalysisReport struct {
	Matched int `json:"matched"` // lines it proposed files for
	Added   int `json:"added"`   // new sentences it proposed
	// Left is the files it read and said nothing about. Saying nothing is not the same
	// as there being nothing to say, so whoever reads the report is told which.
	Left []string `json:"left,omitempty"`
}

// Total is everything it proposed.
func (r AnalysisReport) Total() int { return r.Matched + r.Added }

// Analyze is the part that costs tokens: the AI reads what the program could not
// place. It runs when you press for it, and it can run again: what has been said
// about is left out, and only what is still open goes to it.
func Analyze(ctx context.Context, p Project, complete func(context.Context, llm.Request) (llm.Response, error), actor string) (AnalysisReport, error) {
	if building(p) {
		return AnalysisReport{}, fmt.Errorf("%w：施工中不做逆向標記，等施工結束", ErrState)
	}
	if _, err := SyncLines(ctx, p, actor, "同步文檔的行標記"); err != nil {
		return AnalysisReport{}, err
	}
	res, err := p.Tig().Reverse(ctx)
	if err != nil {
		return AnalysisReport{}, err
	}
	if len(res.OpenFiles) == 0 {
		return AnalysisReport{}, nil // nothing left for a line to be about
	}
	resp, err := complete(ctx, llm.Request{
		Task:      llm.TaskPlan,
		System:    analyzeSystem,
		Messages:  []llm.Message{{Role: "user", Text: analyzeInput(p, res.OpenLines, res.OpenFiles)}},
		MaxTokens: 16000,
		Schema:    AnalyzeSchema,
	})
	if err != nil {
		return AnalysisReport{}, err
	}
	var out AnalyzeAnswer
	if err := json.Unmarshal([]byte(resp.Text), &out); err != nil {
		return AnalysisReport{}, fmt.Errorf("逆向標記：AI 的回答不是有效的 JSON：%w", err)
	}
	return WriteAnalysis(ctx, p, out, res.OpenLines, res.OpenFiles, actor)
}

// keepFiles is the files of an answer that were on the list.
func keepFiles(files, allowed []string) []string {
	var out []string
	for _, f := range files {
		f = filepath.ToSlash(f)
		if slices.Contains(allowed, f) && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// WriteAnalysis writes what the AI answered as proposals. What names a line it was
// not given, or a file that was not on the list, is left out.
func WriteAnalysis(ctx context.Context, p Project, answer AnalyzeAnswer, lines []tig.OpenLine, allowed []string, actor string) (AnalysisReport, error) {
	repo := p.Tig()
	var report AnalysisReport
	var problems []error
	var written []string
	said := map[string]bool{}
	note := func(d tig.Described) {
		if d.Mark.Path != "" && !slices.Contains(written, d.Mark.Path) {
			written = append(written, d.Mark.Path)
		}
	}
	for _, m := range answer.Matches {
		var n int
		if _, err := fmt.Sscanf(m.Line, "L%d", &n); err != nil || n < 1 || n > len(lines) {
			continue
		}
		line := lines[n-1]
		files := keepFiles(m.Files, allowed)
		if len(files) == 0 {
			continue
		}
		quote := strings.TrimSpace(m.Quote)
		if quote == "" || !strings.Contains(line.Text, quote) {
			quote = line.Text
		}
		d, err := repo.Describe(ctx, tig.DescribeInput{Path: line.Path, Sentence: quote, Line: line.Line, Files: files, Link: tig.LinkProposed, By: tig.ByAI, Via: ViaAnalysis, Actor: actor, Reason: m.Why})
		if err != nil {
			problems = append(problems, err)
			continue
		}
		report.Matched++
		note(d)
		for _, f := range files {
			said[f] = true
		}
	}
	for _, s := range answer.Sentences {
		sentence := strings.TrimSpace(s.Sentence)
		files := keepFiles(s.Files, allowed)
		if sentence == "" || strings.ContainsAny(sentence, "\r\n") || len(files) == 0 {
			continue
		}
		d, err := repo.Describe(ctx, tig.DescribeInput{Path: docs.MainDoc(p.Root), Sentence: sentence, Under: s.Under, Files: files, Link: tig.LinkProposed, By: tig.ByAI, Via: ViaAnalysis, Actor: actor, Reason: s.Why})
		if err != nil {
			problems = append(problems, err)
			continue
		}
		report.Added++
		note(d)
		for _, f := range files {
			said[f] = true
		}
	}
	if err := recordMarked(ctx, p, written, actor, "逆向標記寫上行標記"); err != nil {
		problems = append(problems, err)
	}
	for _, f := range allowed {
		if !said[filepath.ToSlash(f)] {
			report.Left = append(report.Left, filepath.ToSlash(f))
		}
	}
	ForgetPicture(p)
	return report, errors.Join(problems...)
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
