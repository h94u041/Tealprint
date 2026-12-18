package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/h94u041/tig"

	"tealprint/internal/docs"
	"tealprint/internal/events"
	"tealprint/internal/store"
)

// tig is what the design and the code are bound with (spec 31): a sentence of
// the main document names tig commits by their hashids, a commit names the
// changes that carried its intent out. tig owns the format and the rules;
// what is TealPrint's own goes in a commit's x- fields.
const (
	extraChangeSet = "x-changeset"
	extraUndoes    = tig.ExtraUndoes
	extraPath      = "x-path"
)

// BaselineIntent is the commit for what a project was before it joined tig.
const BaselineIntent = "加入 tig 之前就有的程式碼"

// tigObjects keeps what is written in the project's .tig, and still reads what
// the project's earlier snapshots left in TealPrint's home.
type tigObjects struct {
	own  tig.Dir
	home store.Objects
}

func (o tigObjects) PutObject(ctx context.Context, data []byte) (string, error) {
	return o.own.PutObject(ctx, data)
}

func (o tigObjects) GetObject(ctx context.Context, hash string) ([]byte, error) {
	data, err := o.own.GetObject(ctx, hash)
	if err == nil || o.home == nil {
		return data, err
	}
	return o.home.GetObject(ctx, hash)
}

func (o tigObjects) PutFile(ctx context.Context, file string) (string, int64, error) {
	return o.own.PutFile(ctx, file)
}

// Joined reports whether the project has joined tig (it has a .tig folder).
func (p Project) Joined() bool {
	if p.TigShared != "" {
		return true
	}
	return p.Root != "" && tig.Open(p.Root).Exists()
}

// Tig is the project's tig: its .tig folder once it has joined. A workspace
// shares the project's objects and keeps its heads to itself. A project that
// has not joined keeps everything in TealPrint's home, as before.
func (p Project) Tig() *tig.Repo {
	dir, objects, ledger := p.Cache, p.TigShared, ""
	if objects == "" {
		if !p.Joined() {
			return p.homeTig()
		}
		dir = filepath.Join(p.Root, ".tig")
		objects = filepath.Join(dir, "objects")
	} else {
		ledger = filepath.Join(filepath.Dir(objects), "ledger")
	}
	return &tig.Repo{Root: p.Root, Skip: withoutFootprints(p.Skip), Objects: tigObjects{own: tig.Dir(objects), home: p.Objects}, Dir: dir, LedgerDir: ledger}
}

// homeTig is the snapshots kept in TealPrint's home.
func (p Project) homeTig() *tig.Repo {
	adoptOldHead(p.Cache)
	return &tig.Repo{Root: p.Root, Skip: withoutFootprints(p.Skip), Objects: p.Objects, Dir: p.Cache}
}

// adoptOldHead carries the head over from where TealPrint kept it before tig
// was a module of its own, so the old snapshots stay on the chain.
func adoptOldHead(dir string) {
	if dir == "" {
		return
	}
	head := filepath.Join(dir, "HEAD")
	if _, err := os.Stat(head); !errors.Is(err, os.ErrNotExist) {
		return
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "tig-head")); err == nil {
		if err := os.WriteFile(head, raw, 0o644); err != nil {
			log.Printf("tig: carry the head over in %s: %v", dir, err)
		}
	}
}

// TigStatus says where the project stands with tig.
type TigStatus struct {
	Joined   bool   `json:"joined"`
	Root     string `json:"root"`
	HasFiles bool   `json:"hasFiles"`
	Commits  int    `json:"commits"`
	Baseline string `json:"baseline,omitempty"` // the short ID of the baseline commit
	// Unconfirmed is the correspondences written down that nobody has agreed with:
	// they count in Commits and match nothing yet.
	Unconfirmed int `json:"unconfirmed,omitempty"`
}

// StatusOfTig reads the project's status.
func StatusOfTig(ctx context.Context, p Project) (TigStatus, error) {
	st := TigStatus{Joined: p.Joined(), Root: docs.MainDoc(p.Root)}
	files, err := tig.Files(ctx, p.Root, p.Skip)
	if err != nil {
		return st, err
	}
	st.HasFiles = slices.ContainsFunc(files, func(f string) bool { return !strings.HasPrefix(f, ".tealprint/") })
	if !st.Joined {
		return st, nil
	}
	commits, err := p.Tig().Commits(ctx)
	if err != nil {
		return st, err
	}
	all := commits.All()
	st.Commits = len(all)
	l, err := p.Tig().Ledger(ctx)
	if err != nil {
		return st, err
	}
	agreed := map[string]bool{}
	for _, i := range l.Intents() {
		for _, e := range l.LinksOf(i.ID) {
			if l.LinkState(e) == tig.LinkConfirmed {
				agreed[e.Work] = true
			}
		}
	}
	for _, w := range all {
		switch {
		case w.Result == tig.ResultBaseline:
			st.Baseline = commits.Short(w.ID)
		case w.Result == tig.ResultDescribed && !agreed[w.ID]:
			st.Unconfirmed++
		}
	}
	return st, nil
}

// JoinTig gives the project its .tig. It writes no document: documents and
// commits come with the constructions after it. With force, you say it all at
// once: what the project already is becomes one commit, and every line of the
// documents gets a mark and goes with it.
func JoinTig(ctx context.Context, p Project, force bool, actor string) (TigStatus, error) {
	if err := tig.Open(p.Root).Init(tigConfig(p)); err != nil {
		return TigStatus{}, err
	}
	if err := keepOutside(p); err != nil {
		return TigStatus{}, err
	}
	repo := p.Tig()
	if _, _, err := repo.Take(ctx, tig.ReasonOpen, actor); err != nil {
		return TigStatus{}, err
	}
	if force {
		res, err := repo.InitForce(ctx, tig.InitForceInput{Config: tigConfig(p), Baseline: BaselineIntent, By: tig.ByHuman, Actor: actor})
		if err != nil {
			return TigStatus{}, err
		}
		if err := recordMarked(ctx, p, res.Docs, actor, "全部算成一個 hashid，每一行寫上行標記"); err != nil {
			return TigStatus{}, err
		}
		ForgetPicture(p)
	}
	return StatusOfTig(ctx, p)
}

// tigConfig is a new project's. What TealPrint writes about its constructions is not
// part of the project's design, and anything reading this .tig has to know that too.
func tigConfig(p Project) tig.Config {
	return tig.Config{Root: docs.MainDoc(p.Root), Inferred: docs.InferredDoc, Outside: []string{docs.WorkDir, docs.FootprintDir, docs.ActionsDoc}}
}

// keepOutside adds those to a project that joined before they were there.
func keepOutside(p Project) error {
	repo := tig.Open(p.Root)
	cfg, err := repo.Config()
	if err != nil {
		return err
	}
	changed := false
	for _, dir := range []string{docs.WorkDir, docs.FootprintDir, docs.ActionsDoc} {
		if !slices.Contains(cfg.Outside, dir) {
			cfg.Outside, changed = append(cfg.Outside, dir), true
		}
	}
	if !changed {
		return nil
	}
	return repo.SetConfig(cfg)
}

// SetMainDoc changes which document is the main one.
func SetMainDoc(ctx context.Context, p Project, path string) error {
	if !p.Joined() {
		return fmt.Errorf("%w：專案還沒有加入 tig", ErrState)
	}
	clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	if !tig.IsMarkdown(clean) || filepath.IsAbs(path) || clean == ".." || strings.HasPrefix(clean, "../") || clean == ".tig" || strings.HasPrefix(clean, ".tig/") {
		return fmt.Errorf("%w：主文檔要是專案裡的 Markdown 檔", ErrState)
	}
	if err := docs.MoveMain(ctx, p.Engine, p.Root, clean); err != nil {
		return err
	}
	repo := tig.Open(p.Root)
	cfg, err := repo.Config()
	if err != nil {
		return err
	}
	cfg.Root = clean
	return repo.SetConfig(cfg)
}

// Binding is what a builder reports at the end of a construction: which
// intents the changes carried out, and which sentences of the design say so.
type Binding struct {
	Commits []BindCommit `json:"commits" jsonschema:"這次的改動分成哪幾個意圖，每個意圖一個 commit"`
	Marks   []BindMark   `json:"marks,omitempty" jsonschema:"對到現有 hashid 的文句（沒有新的改動）"`
	Fold    []BindFold   `json:"fold,omitempty" jsonschema:"要收起折疊的 hashid（可選）"`
}

// BindCommit is one intent carried out.
type BindCommit struct {
	Intent    string         `json:"intent" jsonschema:"這批改動的意圖（一句話）"`
	Paths     []string       `json:"paths" jsonschema:"這個意圖改到的檔案；一個檔案可以屬於多個意圖"`
	Sentences []BindSentence `json:"sentences,omitempty" jsonschema:"它對到主文檔的哪些文句"`
}

// BindSentence is a sentence of a document, there already or to be added.
type BindSentence struct {
	Text  string `json:"text" jsonschema:"文句（一行，照抄文檔原文，不含行尾的 <tig …/> 標記）；文檔沒有這句時會記成推測，等使用者確認"`
	Under string `json:"under,omitempty" jsonschema:"新文句要放在哪個小節標題底下"`
	Doc   string `json:"doc,omitempty" jsonschema:"文檔路徑，預設是主文檔"`
}

// BindMark is a sentence naming commits that exist already.
type BindMark struct {
	Text    string   `json:"text" jsonschema:"文句（一行，不含行尾的 <tig …/> 標記）"`
	Under   string   `json:"under,omitempty" jsonschema:"新文句要放在哪個小節標題底下"`
	Doc     string   `json:"doc,omitempty" jsonschema:"文檔路徑，預設是主文檔"`
	Commits []string `json:"commits" jsonschema:"現有的 hashid；#1 代表這次回報的第一個 commit"`
}

// BindFold folds commits under a new one.
type BindFold struct {
	Intent  string   `json:"intent" jsonschema:"收起之後的意圖（一句話）"`
	Commits []string `json:"commits" jsonschema:"要收起的 hashid，至少兩個；#1 代表這次回報的第一個 commit"`
}

// Check says what is wrong with a report, for the builder to fix.
func (b Binding) Check() error {
	sentence := func(s string) error {
		if t := strings.TrimSpace(s); t == "" || strings.ContainsAny(t, "\r\n") {
			return fmt.Errorf("文句要是一行文字：%q", s)
		}
		return nil
	}
	if len(b.Commits) == 0 && len(b.Marks) == 0 {
		return errors.New("至少要有一個 commit 或一個文句")
	}
	for _, c := range b.Commits {
		if strings.TrimSpace(c.Intent) == "" {
			return errors.New("每個 commit 都要寫意圖")
		}
		if len(c.Paths) == 0 {
			return fmt.Errorf("「%s」沒有列出檔案", c.Intent)
		}
		for _, s := range c.Sentences {
			if err := sentence(s.Text); err != nil {
				return err
			}
		}
	}
	for _, m := range b.Marks {
		if err := sentence(m.Text); err != nil {
			return err
		}
		if len(m.Commits) == 0 {
			return fmt.Errorf("「%s」沒有列出 hashid", m.Text)
		}
	}
	for _, f := range b.Fold {
		if strings.TrimSpace(f.Intent) == "" || len(f.Commits) < 2 {
			return errors.New("折疊要寫意圖，並列出至少兩個 hashid")
		}
	}
	return nil
}

// CommitRef is a commit a construction wrote.
type CommitRef struct {
	ID     string `json:"id"`
	Short  string `json:"short"`
	Intent string `json:"intent"`
	// Bound says a sentence names it; if not, the design has not caught up with it.
	Bound bool `json:"bound"`
}

// markOf is one ChangeMarked of a construction.
type markOf struct {
	Op, Path, Command, Label, Note string
	Exit                           int
	Blocks                         []string
}

func marksOfConstruction(ctx context.Context, log events.Log, csID string) []markOf {
	var out []markOf
	log.Read(ctx, 0, func(e events.Event) error {
		if e.Type != "ChangeMarked" {
			return nil
		}
		var f struct {
			ChangeSet string   `json:"changeSet"`
			Op        string   `json:"op"`
			Path      string   `json:"path"`
			Command   string   `json:"command"`
			ExitCode  int      `json:"exitCode"`
			Label     string   `json:"label"`
			Note      string   `json:"note"`
			Blocks    []string `json:"blocks"`
		}
		if json.Unmarshal(e.Payload, &f) == nil && f.ChangeSet == csID {
			out = append(out, markOf{Op: f.Op, Path: f.Path, Command: f.Command, Label: f.Label, Note: f.Note, Exit: f.ExitCode, Blocks: f.Blocks})
		}
		return nil
	})
	return out
}

// bindGroups are the construction's commits to write: the builder's, with only
// the files that really changed, and whatever it left out as one more. With no
// report that is the whole construction, one commit no sentence names.
func bindGroups(goal string, changed []string, b Binding) []BindCommit {
	var out []BindCommit
	left := slices.Clone(changed)
	for _, c := range b.Commits {
		var paths []string
		for _, f := range c.Paths {
			f = filepath.ToSlash(f)
			if slices.Contains(changed, f) && !slices.Contains(paths, f) {
				paths = append(paths, f)
			}
		}
		if len(paths) == 0 {
			continue
		}
		left = slices.DeleteFunc(left, func(f string) bool { return slices.Contains(paths, f) })
		c.Paths = paths
		out = append(out, c)
	}
	if len(left) > 0 {
		out = append(out, BindCommit{Intent: goal, Paths: left})
	}
	return out
}

// writeCommits writes the construction's commits on top of its two snapshots,
// the hashids into the sentences, and the folds. Failing here does not fail
// the construction: the code is there, what is missing is its binding.
func writeCommits(ctx context.Context, p Project, csID, actor string, before, after Snapshot, changed []string, b Binding) (refs []CommitRef, written []string, err error) {
	repo := p.Tig()
	smooth := p.Decide != nil
	// The construction may have edited documents: their lines first, so what
	// Mark finds is what the documents say now.
	synced, err := repo.Sync(ctx, actor)
	if err != nil {
		return refs, written, err
	}
	written = append(written, synced.Docs...)
	goal := csID
	if d, ok := p.Engine.Projection().Detail(csID); ok {
		if g := str(d.Node.Attrs["goal"]); g != "" {
			goal = g
		}
	}
	groups := bindGroups(goal, changed, b)
	marks := marksOfConstruction(ctx, p.Engine.Log(), csID)

	cs := map[string][]string{extraChangeSet: {csID}}
	var works []tig.Work
	for i, c := range groups {
		tree, err := repo.With(ctx, before.Tree, c.Paths)
		if err != nil {
			return refs, written, err
		}
		edit, err := repo.PutStep(ctx, tig.Step{Kind: tig.StepEdit, Before: before.Tree, After: tree, Note: c.Intent, Actor: actor, Extra: cs})
		if err != nil {
			return refs, written, err
		}
		steps := []string{edit.ID}
		for _, m := range marks {
			var s tig.Step
			switch {
			case m.Path != "" && slices.Contains(c.Paths, m.Path) && (m.Label != "" || m.Note != ""):
				s = tig.Step{Kind: tig.StepNote, Note: strings.TrimSpace(m.Label + " " + m.Note), Extra: map[string][]string{extraPath: {m.Path}}}
			case m.Command != "" && i == 0: // a command is the construction's, not one file's
				kind := tig.StepCommand
				if m.Op == OpInstall {
					kind = tig.StepInstall
				}
				exit := m.Exit
				s = tig.Step{Kind: kind, Command: m.Command, Exit: &exit, Note: m.Label}
			default:
				continue
			}
			s.Actor = actor
			done, err := repo.PutStep(ctx, s)
			if err != nil {
				return refs, written, err
			}
			steps = append(steps, done.ID)
		}
		w, err := repo.PutWork(ctx, tig.Work{Intent: c.Intent, Before: before.ID, After: after.ID, Steps: steps, Result: tig.ResultDone, Actor: actor, Extra: map[string][]string{extraChangeSet: {csID}}})
		if err != nil {
			return refs, written, err
		}
		works = append(works, w)
	}
	var problems []error
	// 暢通 (W1) answered for you already: its work stands without another look.
	if smooth {
		for _, w := range works {
			if _, err := repo.Accept(ctx, tig.AcceptInput{Work: w.ID, State: tig.WorkAccepted, By: tig.ByAI, Via: ViaSmooth, Actor: actor, Reason: "暢通模式"}); err != nil {
				problems = append(problems, err)
			}
		}
	}

	// #1 is the report's first commit, for what names one that was not written yet.
	ref := func(s string) string {
		if n, err := strconv.Atoi(strings.TrimPrefix(s, "#")); err == nil && strings.HasPrefix(s, "#") {
			if n >= 1 && n <= len(works) {
				return works[n-1].ID
			}
		}
		return s
	}
	note := func(doc string) {
		if !slices.Contains(written, doc) {
			written = append(written, doc)
		}
	}
	bound := map[string]bool{}
	mark := func(doc, text, under string, ids []string) {
		in := tig.MarkInput{Path: doc, Sentence: text, Under: under, IDs: ids, Inferred: true, By: tig.ByAI, Via: ViaBuilder, Actor: actor}
		if smooth {
			in.Inferred, in.State, in.Via = false, tig.IntentConfirmed, ViaSmooth
		}
		m, err := repo.Mark(ctx, in)
		if err != nil {
			problems = append(problems, err)
			return
		}
		note(m.Path)
		for _, id := range ids {
			bound[id] = true
		}
	}
	for i, c := range groups {
		for _, s := range c.Sentences {
			mark(s.Doc, s.Text, s.Under, []string{works[i].ID})
		}
	}
	for _, m := range b.Marks {
		ids := make([]string, 0, len(m.Commits))
		for _, c := range m.Commits {
			ids = append(ids, ref(c))
		}
		mark(m.Doc, m.Text, m.Under, ids)
	}
	for _, f := range b.Fold {
		ids := make([]string, 0, len(f.Commits))
		for _, c := range f.Commits {
			ids = append(ids, ref(c))
		}
		if _, err := repo.Fold(ctx, tig.FoldInput{Commits: ids, Intent: f.Intent, Actor: actor}); err != nil {
			problems = append(problems, err)
		}
	}

	if commits, err := repo.Commits(ctx); err == nil {
		for _, w := range works {
			refs = append(refs, CommitRef{ID: w.ID, Short: commits.Short(w.ID), Intent: w.Intent, Bound: bound[w.ID]})
		}
	}
	if err := recordMarked(ctx, p, written, actor, "施工寫上行標記"); err != nil {
		problems = append(problems, err)
	}
	return refs, written, errors.Join(problems...)
}

// recordMarked records the documents whose marks changed: a new version of
// each, a snapshot, and a baseline that does not call them external changes.
func recordMarked(ctx context.Context, p Project, written []string, actor, reason string) error {
	if len(written) == 0 {
		return nil
	}
	var problems []error
	for _, doc := range written {
		if err := docs.Refresh(ctx, p.Engine, p.Objects, p.Root, doc, actor, reason); err != nil {
			problems = append(problems, err)
		}
	}
	if _, err := Snap(ctx, p, tig.ReasonUpdate, actor); err != nil {
		problems = append(problems, err)
	}
	if err := AdvanceBaseline(ctx, p, written, reason); err != nil {
		problems = append(problems, err)
	}
	return errors.Join(problems...)
}

// undoCommits records that a construction was undone: a commit with the change
// back, and the commits' links off their intents. The sentences stay, as design
// without code.
func undoCommits(ctx context.Context, p Project, csID string, pre Snapshot, actor string) error {
	if !p.Joined() {
		return nil
	}
	repo := p.Tig()
	commits, err := repo.Commits(ctx)
	if err != nil {
		return err
	}
	var undone []string
	goal := csID
	if d, ok := p.Engine.Projection().Detail(csID); ok {
		if g := str(d.Node.Attrs["goal"]); g != "" {
			goal = g
		}
	}
	for _, w := range commits.All() {
		if w.Result == tig.ResultDone && slices.Contains(w.Extra[extraChangeSet], csID) {
			undone = append(undone, w.ID)
		}
	}
	if len(undone) == 0 {
		return nil
	}
	post, err := Snap(ctx, p, tig.ReasonUpdate, actor)
	if err != nil {
		return err
	}
	if err := putEditCommit(ctx, repo, "撤回施工："+goal, tig.ResultRolledBack, pre, post, actor, map[string][]string{extraChangeSet: {csID}, extraUndoes: undone}); err != nil {
		return err
	}
	// The ledger forgets the links; the documents keep their words and their marks.
	return repo.Unmark(ctx, undone)
}

// putEditCommit writes a commit with one step: the change between two snapshots.
func putEditCommit(ctx context.Context, repo *tig.Repo, intent, result string, before, after Snapshot, actor string, extra map[string][]string) error {
	s, err := repo.PutStep(ctx, tig.Step{Kind: tig.StepEdit, Before: before.Tree, After: after.Tree, Note: intent, Actor: actor})
	if err != nil {
		return err
	}
	w, err := repo.PutWork(ctx, tig.Work{Intent: intent, Before: before.ID, After: after.ID, Steps: []string{s.ID}, Result: result, Actor: actor, Extra: extra})
	if err != nil {
		return err
	}
	// You asked for this one: undoing a construction, keeping an outside change.
	_, err = repo.Accept(ctx, tig.AcceptInput{Work: w.ID, State: tig.WorkAccepted, By: tig.ByHuman, Via: tig.ViaDirect, Actor: actor, Reason: intent})
	return err
}

// tigPrompt is the part of the builder's task about binding the design to the
// code; only for a project that joined tig.
func tigPrompt(p Project) string {
	if !p.Joined() {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n## 文句與程式碼的綁定（tig）\n主文檔是 %s。文檔行尾的 `<tig l=\"c3d4e5\"/>` 是 tig 的行標記：這行的意圖和 commit 記在 tig 的帳本裡。\n", docs.MainDoc(p.Root))
	b.WriteString(`- 施工結束前呼叫 bind_intent 回報：這次的改動分成哪幾個使用者意圖（一個意圖一個 commit，由你判斷），每個意圖改到哪些檔案、對到主文檔哪些文句。
- 文句照抄文檔原文，不含行尾的標記。文句不限數量，一句可以對到多個 hashid，一個 hashid 也可以對到多句。
- 不要自己寫行標記，也不要改動或刪除現有的標記；改到文句時保留標記，TealPrint 會換成新的。沒有回報的改動會變成一個沒有對到文句的 commit。
- 文句講的是現有 hashid 做到的事（例如加入 tig 之前就有的程式碼），放在 marks；同一件事累積太多 hashid 時可以用 fold 收起來，原有的 hashid 不會消失。
`)
	if p.Decide != nil {
		b.WriteString("- 文檔沒有合適的文句就寫一句新的，並給它該放的小節標題；這個專案是暢通模式，新文句直接寫進主文檔。\n")
	} else {
		b.WriteString("- 文檔沒有合適的文句就寫一句新的，並給它該放的小節標題；新文句會先放進推測文檔，等使用者確認才進主文檔。\n")
	}
	return b.String()
}

// outsideSet are the files changed beyond a construction's set. A construction
// with nothing in its set (all new) has no outside.
func outsideSet(p Project, csID string, changed []string) []string {
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		return nil
	}
	set := setFiles(cs)
	if len(set) == 0 {
		return nil
	}
	var out []string
	for _, f := range changed {
		if !slices.Contains(set, f) && !tig.IsMarkdown(f) {
			out = append(out, f)
		}
	}
	return out
}
