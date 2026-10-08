package build_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/capabilities/resolver/gocode"
	"tealprint/capabilities/store/memory"
	"tealprint/internal/build"
	"tealprint/internal/capability"
	"tealprint/internal/drift"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

func gitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	write(t, dir, "src/combat/damage.ts", "export const crit = 1;\n")
	write(t, dir, "src/map/grid.ts", "export const size = 8;\n")
	write(t, dir, "notes.txt", "draft\n")
	run("add", "src")
	run("commit", "-q", "-m", "init")
	write(t, dir, "src/map/grid.ts", "export const size = 9; // local edit before construction\n")
	return dir
}

func write(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		return "<missing>"
	}
	return string(data)
}

// fakeBuilder edits files like a builder would.
type fakeBuilder struct {
	dir     string
	prompts []string
}

func (f *fakeBuilder) Name() string { return "fake" }
func (f *fakeBuilder) Build(_ context.Context, job build.Job, on func(build.Action)) (build.Outcome, error) {
	f.prompts = append(f.prompts, job.Prompt)
	on(build.Action{Kind: "tool", Tool: "Edit", Summary: "src/combat/damage.ts"})
	put(f.dir, "src/combat/damage.ts", "export const crit = 2;\n")
	put(f.dir, "src/combat/crit.ts", "export const rate = 0.1;\n")
	put(f.dir, "src/map/grid.ts", "export const size = 10;\n") // out of scope
	return build.Outcome{Summary: "加入暴擊"}, nil
}

// put writes a file the way a builder would (no *testing.T available there).
func put(dir, rel, content string) {
	p := filepath.Join(dir, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(content), 0o644)
}

type tokens struct{ issued, revoked int }

func (t *tokens) IssueToken(string, string) string { t.issued++; return "tok" }
func (t *tokens) RevokeToken(string)               { t.revoked++ }

func cmd(typ string, rev int, payload any) engine.Command {
	raw, _ := json.Marshal(payload)
	return engine.Command{Type: typ, ExpectedRevision: rev, Payload: raw}
}

func setup(t *testing.T, dir string) (build.Project, *engine.Engine) {
	t.Helper()
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	ctx := context.Background()
	must := func(actor string, cmds ...engine.Command) {
		if _, err := en.Execute(ctx, actor, cmds); err != nil {
			t.Fatal(err)
		}
	}
	must(events.ActorUser,
		cmd(engine.CreateNode, 0, map[string]any{"id": "combat", "type": "Block", "attrs": map[string]any{"name": "戰鬥", "status": "constructed"}}),
		cmd(engine.CreateNode, 0, map[string]any{"id": "map", "type": "Block", "attrs": map[string]any{"name": "地圖", "status": "constructed"}}),
		cmd(engine.CreateNode, 0, map[string]any{"id": "a1", "type": "Artifact", "attrs": map[string]any{"path": "src/combat"}}),
		cmd(engine.CreateNode, 0, map[string]any{"id": "a2", "type": "Artifact", "attrs": map[string]any{"path": "src/map"}}),
		cmd(engine.CreateEdge, 0, map[string]any{"type": "binds", "from": "combat", "to": "a1"}),
		cmd(engine.CreateEdge, 0, map[string]any{"type": "binds", "from": "map", "to": "a2"}),
		cmd(engine.CreateNode, 0, map[string]any{"id": "req", "type": "Request", "attrs": map[string]any{"text": "支援暴擊"}}),
		cmd(engine.CreateNode, 0, map[string]any{"id": "rule", "type": "Constraint", "attrs": map[string]any{"text": "暴擊倍率不能超過 3"}}),
		cmd(engine.CreateEdge, 0, map[string]any{"type": "constrains", "from": "rule", "to": "combat"}),
	)
	// The proposal comes from the AI.
	must(events.ActorTealPrint,
		cmd(engine.CreateNode, 0, map[string]any{"id": "cs", "type": "ChangeSet", "attrs": map[string]any{
			"goal": "支援暴擊", "status": policy.StatusProposed,
			"items":     []map[string]any{{"block": "combat", "degree": "notable", "summary": "加入暴擊", "targetStatus": "constructed"}},
			"newBlocks": []map[string]any{{"ref": "N1", "name": "暴擊設定", "description": "機率與倍率", "parent": "combat", "files": []string{}, "status": "planned"}},
			"doneWhen":  []string{"暴擊時傷害加倍"},
		}}),
	)
	p := build.Project{ID: "p", Root: dir, Engine: en, Objects: st, Scan: func() (drift.Code, error) {
		return gocode.Scan(dir, gocode.GenericOptions())
	}}
	return p, en
}

func TestApproveBuildCheckConfirm(t *testing.T) {
	dir := gitRepo(t)
	p, en := setup(t, dir)
	ctx := context.Background()

	needsBuild, err := build.Approve(ctx, en, "cs")
	if err != nil || !needsBuild {
		t.Fatalf("approve = (%v, %v)", needsBuild, err)
	}
	b := &fakeBuilder{dir: dir}
	tk := &tokens{}
	r := &build.Runner{Builder: b, Tokens: tk, MCPURL: func(string) string { return "http://mcp" }}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if tk.issued != 1 || tk.revoked != 1 {
		t.Errorf("token issued %d revoked %d", tk.issued, tk.revoked)
	}
	if !strings.Contains(b.prompts[0], "暴擊倍率不能超過 3") || !strings.Contains(b.prompts[0], "暴擊時傷害加倍") || !strings.Contains(b.prompts[0], "raise_blueprint_gap") {
		t.Errorf("prompt lacks memory, done-when or rules:\n%s", b.prompts[0])
	}

	d, _ := en.Projection().Detail("cs")
	if d.Node.Attrs["status"] != policy.StatusBuilt || !d.Node.Provisional {
		t.Fatalf("after build: status %v provisional %v", d.Node.Attrs["status"], d.Node.Provisional)
	}
	res := d.Node.Attrs["result"].(map[string]any)
	changed := strings.Join(toStrings(res["changedFiles"]), ",")
	if changed != "src/combat/crit.ts,src/combat/damage.ts,src/map/grid.ts" {
		t.Errorf("changed = %s", changed)
	}
	if oos := res["outOfScope"].(map[string]any); oos["src/map/grid.ts"] != "地圖" || len(oos) != 1 {
		t.Errorf("out of scope = %v", oos)
	}

	if err := build.Confirm(ctx, en, "cs"); err != nil {
		t.Fatal(err)
	}
	rule, _ := en.Projection().Detail("rule")
	if policy.Feedback(&rule.Node) != 1 {
		t.Errorf("memory feedback = %d, want 1", policy.Feedback(&rule.Node))
	}
	if err := build.Undo(ctx, p, "cs"); err == nil {
		t.Error("a confirmed construction was undone")
	}
}

func TestUndoRestoresTheWorkingTree(t *testing.T) {
	dir := gitRepo(t)
	p, en := setup(t, dir)
	ctx := context.Background()
	if _, err := build.Approve(ctx, en, "cs"); err != nil {
		t.Fatal(err)
	}
	r := &build.Runner{Builder: &fakeBuilder{dir: dir}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if err := build.Undo(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "src/combat/damage.ts"); got != "export const crit = 1;\n" {
		t.Errorf("committed file not restored: %q", got)
	}
	if got := read(t, dir, "src/map/grid.ts"); !strings.Contains(got, "local edit before construction") {
		t.Errorf("file dirty before construction not restored to its dirty state: %q", got)
	}
	if got := read(t, dir, "src/combat/crit.ts"); got != "<missing>" {
		t.Errorf("file created by construction not removed: %q", got)
	}
	if got := read(t, dir, "notes.txt"); got != "draft\n" {
		t.Errorf("untouched untracked file changed: %q", got)
	}
	d, _ := en.Projection().Detail("cs")
	if d.Node.Attrs["status"] != policy.StatusUndone {
		t.Errorf("status = %v", d.Node.Attrs["status"])
	}
}

func TestBuilderCannotApproveItsOwnWork(t *testing.T) {
	dir := gitRepo(t)
	_, en := setup(t, dir)
	_, err := en.Execute(context.Background(), events.ActorClaudeCode, []engine.Command{
		cmd(engine.UpdateNode, 1, map[string]any{"id": "cs", "attrs": map[string]any{"status": policy.StatusApproved}}),
	})
	if err == nil {
		t.Fatal("the builder approved a ChangeSet")
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}
