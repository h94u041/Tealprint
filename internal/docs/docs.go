// Package docs is TealPrint's working documents (spec 7, 工作文檔): before it
// works on a project, TealPrint clarifies by questions and writes down what it
// is going to do. Two layers: the project document (every project has one;
// handed to another agent it should let them rebuild 90% of the software)
// and request documents (when a request needed clarifying).
//
// A document is a file under .tealprint/ and a Document node; every version is
// a DocumentWritten event with its content stored as an object, so the record
// has the full history. Edits made to the file outside TealPrint are noticed
// and recorded as the user's versions.
package docs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/llm"
	"tealprint/internal/plan"
	"tealprint/internal/store"
)

// Where the documents live in the project.
const (
	ProjectPath = ".tealprint/tealprint.md"
	// OldProjectPath is where the project document was before it was renamed.
	OldProjectPath = ".tealprint/project.md"
	WorkDir        = ".tealprint/work"
	// FootprintDir holds a file per construction: what happened to it (spec 36).
	FootprintDir = ".tealprint/footprint"
)

// Kinds and statuses of documents.
const (
	KindProject  = "project"
	KindInferred = "inferred"
	KindRequest  = "request"
	// KindDetail is a document the main one links to, directly or not.
	KindDetail = "detail"
	// KindActions keeps the buttons that were pressed. It is not design: tig does
	// not mark it, and editing it asks nothing.
	KindActions = "actions"

	StatusAsking  = "asking"  // questions are out
	StatusWriting = "writing" // the model is writing
	StatusWritten = "written"
	StatusFailed  = "failed"
	// StatusNew: nothing asked yet. The main document is only the title Seed wrote.
	StatusNew = "new"
)

// Env is what writing documents needs.
type Env struct {
	Engine  *engine.Engine
	Objects store.Objects
	Root    string
	Files   []string // the project's files, for the model to see
	LLM     plan.Completer
}

// ProjectDoc is the project document node, or nil.
func ProjectDoc(g *graph.Graph) *graph.Node {
	for _, n := range g.Nodes() {
		if n.Type == "Document" && n.Attrs["kind"] == KindProject {
			return n
		}
	}
	return nil
}

// Written reports whether the project has a written working document;
// construction waits for it (spec 7).
func Written(g *graph.Graph) bool {
	n := ProjectDoc(g)
	return n != nil && version(n) > 0
}

func version(n *graph.Node) int {
	v, _ := n.Attrs["version"].(float64)
	return int(v)
}

func str(v any) string { s, _ := v.(string); return s }

func command(typ string, rev int, payload any) engine.Command {
	raw, _ := json.Marshal(payload)
	return engine.Command{Type: typ, ExpectedRevision: rev, Payload: raw}
}

// Save writes a new version of a document: the file, its content as an
// object, and a DocumentWritten event by actor.
func Save(ctx context.Context, en *engine.Engine, objects store.Objects, root, docID, content, actor, reason string) (int, error) {
	d, ok := en.Projection().Detail(docID)
	if !ok || d.Node.Type != "Document" {
		return 0, fmt.Errorf("unknown document %s", docID)
	}
	path := str(d.Node.Attrs["path"])
	full := filepath.Join(root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return 0, err
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return 0, err
	}
	return record(ctx, en, objects, d.Node, content, actor, reason)
}

func record(ctx context.Context, en *engine.Engine, objects store.Objects, n graph.Node, content, actor, reason string) (int, error) {
	hash, err := objects.PutObject(ctx, []byte(content))
	if err != nil {
		return 0, err
	}
	v := version(&n) + 1
	if _, err := en.Execute(ctx, actor, []engine.Command{command(engine.UpdateNode, n.Revision, map[string]any{"id": n.ID, "attrs": map[string]any{
		"version": v, "object": hash, "status": StatusWritten, "error": nil,
	}})}); err != nil {
		return 0, err
	}
	raw, _ := json.Marshal(map[string]any{"document": n.ID, "path": n.Attrs["path"], "version": v, "object": hash, "reason": reason})
	_, err = en.Record(ctx, []events.Draft{{ID: ids.New(), Type: "DocumentWritten", Stream: events.StreamAction, Actor: actor, Payload: raw}})
	return v, err
}

// Version is one version of a document.
type Version struct {
	Version int       `json:"version"`
	Object  string    `json:"object"`
	Actor   string    `json:"actor"`
	Reason  string    `json:"reason"`
	At      time.Time `json:"at"`
	Seq     int64     `json:"seq"`
}

// Versions lists a document's versions, oldest first.
func Versions(ctx context.Context, log events.Log, docID string) ([]Version, error) {
	var out []Version
	err := log.Read(ctx, 0, func(e events.Event) error {
		if e.Type != "DocumentWritten" {
			return nil
		}
		var f map[string]any
		if json.Unmarshal(e.Payload, &f) != nil || f["document"] != docID {
			return nil
		}
		v, _ := f["version"].(float64)
		out = append(out, Version{Version: int(v), Object: str(f["object"]), Actor: e.Actor, Reason: str(f["reason"]), At: e.At, Seq: e.Seq})
		return nil
	})
	return out, err
}

// Content is a document's current recorded content.
func Content(ctx context.Context, objects store.Objects, n *graph.Node) string {
	h := str(n.Attrs["object"])
	if h == "" {
		return ""
	}
	data, err := objects.GetObject(ctx, h)
	if err != nil {
		return ""
	}
	return string(data)
}

// Edit is a document that changed outside TealPrint.
type Edit struct {
	// Kind is the document's kind.
	Kind     string `json:"kind,omitempty"`
	Document string `json:"document"`
	Path     string `json:"path"`
	Version  int    `json:"version"`
	Before   string `json:"-"`
	After    string `json:"-"`
	// MarksOnly: only tig's marks at the line ends changed. Not a word is different,
	// so nobody edited anything and there is nothing to ask about.
	MarksOnly bool `json:"marksOnly,omitempty"`
}

// tigMark is how tig marks a line (see tig's lines.go): a tag people do not write.
var tigMark = regexp.MustCompile(`[ \t]*<tig(?:[ \t]+[A-Za-z][A-Za-z0-9_-]*="[^"\n]*")*[ \t]*/>`)

// sameWords reports whether two versions say the same, tig's marks aside. Writing a
// mark also trims the spaces at the end of its line, so those do not count either.
func sameWords(a, b string) bool {
	words := func(s string) string {
		lines := strings.Split(tigMark.ReplaceAllString(normalize(s), ""), "\n")
		for i, l := range lines {
			lines[i] = strings.TrimRight(l, " \t")
		}
		return strings.Join(lines, "\n")
	}
	return words(a) == words(b)
}

// Sync notices documents edited outside TealPrint and records each as a
// version by the user; when only tig's marks moved, as a version by TealPrint.
// A project document file with no node yet (written by someone else, or cloned)
// is taken in as the first version.
func Sync(ctx context.Context, en *engine.Engine, objects store.Objects, root string) ([]Edit, error) {
	var docs []graph.Node
	hasProject := false
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Document" {
				docs = append(docs, *n)
				if n.Attrs["kind"] == KindProject {
					hasProject = true
				}
			}
		}
	})
	if !hasProject {
		main := MainDoc(root)
		if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(main))); err == nil {
			id := ids.New()
			if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{command(engine.CreateNode, 0, map[string]any{"id": id, "type": "Document", "attrs": map[string]any{
				"name": "專案工作文檔", "kind": KindProject, "path": main, "status": StatusWriting,
			}})}); err != nil {
				return nil, err
			}
			d, _ := en.Projection().Detail(id)
			if _, err := record(ctx, en, objects, d.Node, string(data), events.ActorUser, "從專案裡的檔案讀入"); err != nil {
				return nil, err
			}
		}
	}
	var edits []Edit
	for _, n := range docs {
		if version(&n) == 0 {
			if err := takeSeedEdit(ctx, en, objects, root, n); err != nil {
				return edits, err
			}
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(str(n.Attrs["path"]))))
		if err != nil {
			continue // a deleted document stays on record
		}
		before := Content(ctx, objects, &n)
		if normalize(before) == normalize(string(data)) {
			continue
		}
		actor, reason, marksOnly := events.ActorUser, "在 TealPrint 以外修改", sameWords(before, string(data))
		if marksOnly {
			actor, reason = events.ActorTealPrint, "tig 更新了行標記"
		}
		v, err := record(ctx, en, objects, n, string(data), actor, reason)
		if err != nil {
			return edits, err
		}
		edits = append(edits, Edit{Kind: str(n.Attrs["kind"]), Document: n.ID, Path: str(n.Attrs["path"]), Version: v, Before: before, After: string(data), MarksOnly: marksOnly})
	}
	return edits, nil
}

func normalize(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// Start makes (or reopens) the project document for asking, before the
// model is called: the document is there to follow at once.
func Start(ctx context.Context, en *engine.Engine, root string) (string, error) {
	var doc *graph.Node
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		if n := ProjectDoc(g); n != nil {
			c := *n
			doc = &c
		}
	})
	if doc != nil {
		if doc.Attrs["status"] == StatusAsking && doc.Attrs["error"] == nil {
			return doc.ID, nil
		}
		_, err := en.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, doc.Revision, map[string]any{"id": doc.ID, "attrs": map[string]any{"status": StatusAsking, "error": nil}})})
		return doc.ID, err
	}
	docID := ids.New()
	_, err := en.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.CreateNode, 0, map[string]any{"id": docID, "type": "Document", "attrs": map[string]any{
		"name": "專案工作文檔", "kind": KindProject, "path": MainDoc(root), "status": StatusAsking,
	}})})
	return docID, err
}

// Ask starts (or reopens) the project document: the model reads the project
// and asks what it needs to know. The questions go on the document.
func Ask(ctx context.Context, env Env) (string, error) {
	docID, err := Start(ctx, env.Engine, env.Root)
	if err != nil {
		return "", err
	}
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "## 專案的檔案\n%s\n\n", orNone(plan.Listing(env.Files, plan.MaxListing)))
	fmt.Fprintf(&prompt, "## 說明文件\n%s\n\n", orNone(readme(env.Root)))
	if cur := current(ctx, env, docID); cur != "" {
		fmt.Fprintf(&prompt, "\n## 現在的工作文檔\n%s\n", cur)
	}
	resp, err := env.LLM.Complete(ctx, llm.Request{
		Task: llm.TaskPlan, System: askSystem, MaxTokens: 8000, Effort: "high", Schema: askSchema,
		Messages: []llm.Message{{Role: "user", Text: prompt.String()}},
	})
	plan.Record(ctx, env.Engine, env.Objects, docID, resp, err)
	if err != nil {
		fail(ctx, env.Engine, docID, err)
		return docID, err
	}
	var out struct {
		Summary   string     `json:"summary"`
		Questions []plan.Ask `json:"questions"`
	}
	if err := json.Unmarshal([]byte(resp.Text), &out); err != nil {
		err = fmt.Errorf("工作文檔：模型的回答不是有效的 JSON：%w", err)
		fail(ctx, env.Engine, docID, err)
		return docID, err
	}
	d, _ := env.Engine.Projection().Detail(docID)
	cmds := []engine.Command{command(engine.UpdateNode, d.Node.Revision, map[string]any{"id": docID, "attrs": map[string]any{
		"status": StatusAsking, "summary": out.Summary, "error": nil,
	}})}
	for _, q := range out.Questions {
		qid := ids.New()
		attrs := q.Attrs()
		attrs["kind"], attrs["status"], attrs["document"] = "doc", "open", docID
		cmds = append(cmds,
			command(engine.CreateNode, 0, map[string]any{"id": qid, "type": "Question", "attrs": attrs}),
			command(engine.CreateEdge, 0, map[string]any{"type": "asks_about", "from": qid, "to": docID}),
		)
	}
	_, err = env.Engine.Execute(ctx, events.ActorTealPrint, cmds)
	return docID, err
}

// Questions are a document's questions: answered ones with their answers, and how many are open.
func Questions(en *engine.Engine, docID string) (answered []plan.Answer, open int) {
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, e := range g.Edges() {
			if e.Type != "asks_about" || e.To != docID {
				continue
			}
			q, ok := g.Node(e.From)
			if !ok || q.Attrs["kind"] != "doc" {
				continue
			}
			if a := str(q.Attrs["answer"]); a != "" {
				answered = append(answered, plan.Answer{Question: str(q.Attrs["text"]), Answer: a})
			} else if q.Attrs["status"] == "open" {
				open++
			}
		}
	})
	return answered, open
}

// SupplementQuestion is how a supplement reads among the answers.
const SupplementQuestion = "使用者補充"

// Supplement records what the user adds while TealPrint prepares the
// questions or writes the document (spec 25): an answer of its own, used
// whenever the document is written.
func Supplement(ctx context.Context, en *engine.Engine, docID, text string) error {
	qid := ids.New()
	_, err := en.Execute(ctx, events.ActorUser, []engine.Command{
		command(engine.CreateNode, 0, map[string]any{"id": qid, "type": "Question", "attrs": map[string]any{
			"kind": "doc", "supplement": true, "text": SupplementQuestion, "answer": text, "status": "answered", "document": docID,
		}}),
		command(engine.CreateEdge, 0, map[string]any{"type": "asks_about", "from": qid, "to": docID}),
	})
	return err
}

// Supplements is how many supplements a document has.
func Supplements(en *engine.Engine, docID string) (n int) {
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, e := range g.Edges() {
			if e.Type != "asks_about" || e.To != docID {
				continue
			}
			if q, ok := g.Node(e.From); ok && q.Attrs["supplement"] == true {
				n++
			}
		}
	})
	return n
}

// ErrOpenQuestions: the document is written after the questions are answered.
var ErrOpenQuestions = errors.New("還有工作文檔的問題沒有回答")

// Write writes the project document from the project and the answers.
func Write(ctx context.Context, env Env, docID string) error {
	answers, open := Questions(env.Engine, docID)
	if open > 0 {
		return ErrOpenQuestions
	}
	d, ok := env.Engine.Projection().Detail(docID)
	if !ok {
		return fmt.Errorf("unknown document %s", docID)
	}
	env.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, d.Node.Revision, map[string]any{"id": docID, "attrs": map[string]any{"status": StatusWriting, "error": nil}})})

	var prompt strings.Builder
	if len(answers) > 0 {
		prompt.WriteString("## 問答\n")
		for _, a := range answers {
			fmt.Fprintf(&prompt, "- 問：%s\n  答：%s\n", a.Question, a.Answer)
		}
		prompt.WriteString("\n")
	}
	fmt.Fprintf(&prompt, "## 專案的檔案\n%s\n\n", orNone(plan.Listing(env.Files, plan.MaxListing)))
	fmt.Fprintf(&prompt, "## 說明文件\n%s\n\n", orNone(readme(env.Root)))
	if cur := current(ctx, env, docID); cur != "" {
		fmt.Fprintf(&prompt, "\n## 現在的工作文檔（請更新它，保留仍然正確的內容）\n%s\n", cur)
	}
	resp, err := env.LLM.Complete(ctx, llm.Request{
		Task: llm.TaskPlan, System: writeSystem, MaxTokens: 32000, Effort: "high", Schema: writeSchema,
		Messages: []llm.Message{{Role: "user", Text: prompt.String()}},
	})
	plan.Record(ctx, env.Engine, env.Objects, docID, resp, err)
	if err != nil {
		fail(ctx, env.Engine, docID, err)
		return err
	}
	var out struct {
		Markdown string `json:"markdown"`
	}
	if err := json.Unmarshal([]byte(resp.Text), &out); err != nil || strings.TrimSpace(out.Markdown) == "" {
		err = fmt.Errorf("工作文檔：模型沒有寫出文檔")
		fail(ctx, env.Engine, docID, err)
		return err
	}
	_, err = Save(ctx, env.Engine, env.Objects, env.Root, docID, out.Markdown, events.ActorTealPrint, "問答後寫成")
	return err
}

func fail(ctx context.Context, en *engine.Engine, docID string, err error) {
	if d, ok := en.Projection().Detail(docID); ok {
		en.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.UpdateNode, d.Node.Revision, map[string]any{"id": docID, "attrs": map[string]any{"status": StatusFailed, "error": err.Error()}})})
	}
}

func current(ctx context.Context, env Env, docID string) string {
	d, ok := env.Engine.Projection().Detail(docID)
	if !ok {
		return ""
	}
	return Content(ctx, env.Objects, &d.Node)
}

// readme is the start of the project's README, if there is one.
func readme(root string) string {
	for _, name := range []string{"README.md", "readme.md", "README.txt", "README"} {
		if data, err := os.ReadFile(filepath.Join(root, name)); err == nil {
			if len(data) > 8000 {
				data = data[:8000]
			}
			return string(data)
		}
	}
	return ""
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "（無）\n"
	}
	return s
}

// WriteRequestDoc is the second layer: a request that needed clarifying gets
// its own working document (the request, the questions and answers, the
// plan and when it is done). It is written from the record, no model call.
func WriteRequestDoc(ctx context.Context, en *engine.Engine, objects store.Objects, root, csID string, answers []plan.Answer) (string, error) {
	cs, ok := en.Projection().Detail(csID)
	if !ok || len(answers) == 0 {
		return "", nil
	}
	a := cs.Node.Attrs
	reqText := ""
	if req, ok := en.Projection().Detail(str(a["request"])); ok {
		reqText = str(req.Node.Attrs["text"])
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# 工作文檔：%s\n\n> 需求工作文檔（第二層）。由 TealPrint 在問答釐清後寫下；專案總文檔是 `%s`。\n> 日期：%s\n\n", str(a["goal"]), MainDoc(root), time.Now().Format("2006-01-02"))
	fmt.Fprintf(&b, "## 需求（原話）\n\n%s\n\n## 問答\n\n", reqText)
	for _, q := range answers {
		fmt.Fprintf(&b, "- **問**：%s\n  **答**：%s\n", q.Question, q.Answer)
	}
	b.WriteString("\n## 要做的事\n\n")
	items, _ := a["items"].([]any)
	for _, it := range items {
		m, _ := it.(map[string]any)
		fmt.Fprintf(&b, "- 「%s」：%s（修改程度：%s）\n", str(m["name"]), str(m["summary"]), str(m["degree"]))
	}
	sentences, _ := a["newSentences"].([]any)
	for _, s := range sentences {
		m, _ := s.(map[string]any)
		fmt.Fprintf(&b, "- 新的文句：%s\n", str(m["text"]))
	}
	b.WriteString("\n## 完成的標準\n\n")
	done, _ := a["doneWhen"].([]any)
	for _, d := range done {
		fmt.Fprintf(&b, "- %v\n", d)
	}
	slug := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>| `, r) {
			return '-'
		}
		return r
	}, str(a["goal"]))
	if len([]rune(slug)) > 30 {
		slug = string([]rune(slug)[:30])
	}
	path := fmt.Sprintf("%s/%s-%s.md", WorkDir, time.Now().Format("2006-01-02"), slug)
	id := ids.New()
	if _, err := en.Execute(ctx, events.ActorTealPrint, []engine.Command{
		command(engine.CreateNode, 0, map[string]any{"id": id, "type": "Document", "attrs": map[string]any{
			"name": "工作文檔：" + str(a["goal"]), "kind": KindRequest, "path": path, "status": StatusWriting, "changeSet": csID,
		}}),
	}); err != nil {
		return "", err
	}
	if _, err := Save(ctx, en, objects, root, id, b.String(), events.ActorTealPrint, "需求問答後寫成"); err != nil {
		return id, err
	}
	return id, nil
}

const askSystem = `你是 TealPrint 的工程師。TealPrint 拿到或開始一個專案時，先用問答釐清要做的事，寫出工作文檔，才開始作業。
現在你要讀這個專案（檔案清單、說明文件），提出開始作業前需要釐清的問題。

規則：
- 問 3 到 6 個問題，使用者會一題一題回答。
- 優先問會改變做法的事：這個軟體為誰、解決什麼；範圍與不做的事；必須遵守的限制（平台、效能、資料、安全）；怎樣算完成；現有程式碼哪些部分要保留、哪些可以重寫。
- 從檔案就看得出來的事不要問。
- summary：一兩句話說你目前對這個專案的理解。
- 用繁體中文。

` + plan.AskRules

const writeSystem = `你是 TealPrint 的工程師。根據問答、專案檔案與說明文件，寫出這個專案的工作文檔（Markdown，繁體中文）。

目標：把這份文檔交給另一個 agent，他就能複刻出這個專案 90% 以上的軟體。所以要具體、可以照著做，不要空泛。

建議的章節：
1. 目的：這個軟體為誰、解決什麼問題。
2. 範圍：做什麼、不做什麼。
3. 功能：每個功能做什麼、輸入與輸出、重要的規則與邊界情況。每個意圖寫成一句完整的文句，之後的施工會把它和程式碼綁在一起。
4. 架構：組成部分、它們之間怎麼溝通、資料怎麼流動、用到的技術與版本。
5. 資料與介面：資料結構、檔案格式、API、設定。
6. 限制與決策：必須遵守的限制，以及做過的決策和理由。
7. 怎樣算完成：驗收標準與要通過的測試。
8. 目前狀態：已經存在的部分，以及還沒做的部分。
9. 未決問題：還沒決定、要再問使用者的事。
`

var askSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"questions", "summary"},
	"properties": map[string]any{
		"summary":   map[string]any{"type": "string"},
		"questions": map[string]any{"type": "array", "items": plan.AskSchema},
	},
}

var writeSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"markdown"},
	"properties": map[string]any{
		"markdown": map[string]any{"type": "string"},
	},
}

// MigrateProjectDoc moves the project document from its old name
// (.tealprint/project.md) to .tealprint/tealprint.md, and points its
// Document at the new path. It reports the paths it moved, for the baseline.
func MigrateProjectDoc(ctx context.Context, en *engine.Engine, root string) ([]string, error) {
	oldFull := filepath.Join(root, filepath.FromSlash(OldProjectPath))
	newFull := filepath.Join(root, filepath.FromSlash(ProjectPath))
	var moved []string
	if _, err := os.Stat(oldFull); err == nil {
		if _, err := os.Stat(newFull); errors.Is(err, os.ErrNotExist) {
			if err := os.Rename(oldFull, newFull); err != nil {
				return nil, err
			}
			moved = []string{OldProjectPath, ProjectPath}
		}
	}
	var cmds []engine.Command
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Document" && n.Attrs["path"] == OldProjectPath {
				cmds = append(cmds, command(engine.UpdateNode, n.Revision, map[string]any{"id": n.ID, "attrs": map[string]any{"path": ProjectPath}}))
			}
		}
	})
	if len(cmds) > 0 {
		if _, err := en.Execute(ctx, events.ActorSeed, cmds); err != nil {
			return moved, err
		}
	}
	return moved, nil
}
