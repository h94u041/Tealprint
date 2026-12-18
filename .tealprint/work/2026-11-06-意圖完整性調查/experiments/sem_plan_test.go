package plan_test

// 暫存實驗，用 go test -overlay 掛進去，不寫進 repo。
// 問題：要新增帳號刪除時，既有的訂單刪除、過期清除只共用 src/db.js，它們會不會被固定？

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/h94u041/tig"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/plan"
)

var semTig = os.Getenv("TIGWX")

func TestSemParallelIntents(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	const order, purge = "管理者可以刪除訂單。", "系統每天清除過期的工作階段。"
	put := func(name, text string) {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("README.md", "# Shop\n\n## 訂單\n\n"+order+"\n\n## 維護\n\n"+purge+"\n")
	for _, f := range []string{"order", "purge", "db"} {
		put("src/"+f+".js", "// "+f+"\n")
	}
	run := func(args ...string) {
		c := exec.Command(semTig, args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	run("init")
	run("describe", "-f", "src/order.js", "-f", "src/db.js", order)
	run("describe", "-f", "src/purge.js", "-f", "src/db.js", purge)

	a, err := tig.Open(dir).Analyze(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	rel := a.Relations(ctx)
	files := []string{"README.md", "src/order.js", "src/purge.js", "src/db.js"}

	try := func(name, listed string) {
		en, st := setup(t)
		raw, _ := json.Marshal(map[string]any{"id": "semreq", "type": "Request", "attrs": map[string]any{"text": "新增帳號刪除功能"}})
		if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: raw}}); err != nil {
			t.Fatal(err)
		}
		out := `{"goal":"新增帳號刪除","risk":"low","degree":"notable","sentences":[{"text":"使用者可以刪除自己的帳號。","under":"帳號"}],"related":[],"files":[` + listed + `],
			"doneWhen":[],"verifyHow":[],"checks":[],"questions":[],"gaps":[],"base":{"kind":"accepted","on":""}}`
		id, err := plan.Propose(ctx, &scripted{answer: out}, en, st, plan.Input{RequestID: "semreq", Text: "新增帳號刪除功能", Relations: rel, Files: files})
		if err != nil {
			t.Fatal(err)
		}
		d, _ := en.Projection().Detail(id)
		pins, _ := json.Marshal(d.Node.Attrs["pins"])
		var list []map[string]any
		json.Unmarshal(pins, &list)
		fmt.Printf("== %s：固定了 %d 個意圖\n", name, len(list))
		for _, p := range list {
			fmt.Printf("   %v  %v\n", p["ref"], p["text"])
		}
	}
	try("規劃者沒有列共用檔案", ``)
	try("規劃者把 src/db.js 列進 files", `"src/db.js"`)
}
