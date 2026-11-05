package verify

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"tealprint/internal/hands"
)

func TestCheck(t *testing.T) {
	rules := hands.Settings{Level: hands.Standard, Root: t.TempDir()}
	ok := []Spec{
		{Title: "跑測試", Kind: KindCommand, Command: "go test ./...", Where: "輸出最後一行是 ok"},
		{Title: "打開遊戲", Kind: KindService, Command: "npx vite --port 5173", Open: "http://localhost:5173", Where: "瀏覽器打開遊戲畫面"},
		{Title: "打開頁面", Kind: KindService, Command: "npx vite", Open: "web/index.html", Where: "畫面"},
		{Title: "轉回六面同色", Kind: KindSteps, Where: "遊戲畫面", Steps: []Step{{Do: "按打亂", Expect: "方塊被打亂"}}},
		{Title: "玩命令列版", Kind: KindCommand, Command: "node cli.js", Interactive: true, Where: "命令列視窗"},
		{Title: "打開桌面版", Kind: KindApp, Command: "go run ./cmd/cube", Where: "跳出來的視窗"},
		{Title: "看報告", Kind: KindOpen, Open: "coverage/index.html", Where: "覆蓋率報告"},
		{Title: "看網站", Kind: KindOpen, Open: "https://example.com/", Where: "網站"},
		{Title: "要套件", Kind: KindService, Command: "npx vite", Open: "http://localhost:5173", Where: "畫面", Requires: []Require{
			{What: "Node.js", Check: "node --version", How: "到 https://nodejs.org 下載安裝"},
			{What: "專案的套件", Check: "npm ls vite", Install: "npm install"},
		}},
	}
	for _, s := range ok {
		if err := Check(s, rules); err != nil {
			t.Errorf("%s: %v", s.Title, err)
		}
	}
	bad := map[string]Spec{
		"沒有名稱":    {Kind: KindCommand, Command: "go test", Where: "x"},
		"沒有位置":    {Title: "t", Kind: KindCommand, Command: "go test"},
		"沒有指令":    {Title: "t", Kind: KindService, Where: "x"},
		"兩行指令":    {Title: "t", Kind: KindCommand, Command: "go test\ngo vet", Where: "x"},
		"一定拒絕":    {Title: "t", Kind: KindCommand, Command: "git push", Where: "x"},
		"沒有步驟":    {Title: "t", Kind: KindSteps, Where: "x"},
		"不認得的種類":  {Title: "t", Kind: "magic", Where: "x"},
		"開到外面":    {Title: "t", Kind: KindService, Command: "npx vite", Open: "../secret.txt", Where: "x"},
		"開到 .git": {Title: "t", Kind: KindService, Command: "npx vite", Open: ".git/config", Where: "x"},
		"互動的服務":   {Title: "t", Kind: KindService, Command: "npx vite", Interactive: true, Where: "x"},
		"程式沒有指令":  {Title: "t", Kind: KindApp, Where: "x"},
		"打開沒有東西":  {Title: "t", Kind: KindOpen, Where: "x"},
		"打開還要執行":  {Title: "t", Kind: KindOpen, Open: "a.html", Command: "npx vite", Where: "x"},
		"需要的沒名稱":  {Title: "t", Kind: KindCommand, Command: "go test", Where: "x", Requires: []Require{{Check: "go version"}}},
		"需要的沒檢查":  {Title: "t", Kind: KindCommand, Command: "go test", Where: "x", Requires: []Require{{What: "Go"}}},
		"安裝一定拒絕":  {Title: "t", Kind: KindCommand, Command: "go test", Where: "x", Requires: []Require{{What: "x", Check: "go version", Install: "git pull"}}},
		"不知道怎麼裝":  {Title: "t", Kind: KindCommand, Command: "go test", Where: "x", Requires: []Require{{What: "Go", Check: "go version"}}},
	}
	for name, s := range bad {
		if Check(s, rules) == nil {
			t.Errorf("%s: should be refused", name)
		}
	}
}

func waitState(t *testing.T, m *Manager, id, want string) Status {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if s, ok := m.Status(id); ok && s.State == want {
			return s
		}
		time.Sleep(50 * time.Millisecond)
	}
	s, _ := m.Status(id)
	t.Fatalf("%s: state %q, want %q (output %q)", id, s.State, want, s.Output)
	return s
}

func TestCommands(t *testing.T) {
	m := NewManager()
	ctx := context.Background()
	root := t.TempDir()
	if err := m.Start(ctx, Job{ID: "ok", Project: "p", Root: root, Kind: KindCommand, Command: "echo verified", Env: os.Environ()}); err != nil {
		t.Fatal(err)
	}
	m.Wait("ok", 10*time.Second)
	if s := waitState(t, m, "ok", StatePassed); !strings.Contains(s.Output, "verified") || s.Exit != 0 {
		t.Fatalf("passed run: %+v", s)
	}
	if err := m.Start(ctx, Job{ID: "bad", Project: "p", Root: root, Kind: KindCommand, Command: "exit 3", Env: os.Environ()}); err != nil {
		t.Fatal(err)
	}
	m.Wait("bad", 10*time.Second)
	if s := waitState(t, m, "bad", StateFailed); s.Exit != 3 {
		t.Fatalf("failed run: %+v", s)
	}
	if _, ok := m.Status("never"); ok {
		t.Fatal("a verification that never ran has no status")
	}
}

func TestServiceReadyAndStop(t *testing.T) {
	m := NewManager()
	m.probe = func(addr string) bool { return addr == "localhost:5173" }
	long := "sleep 30"
	if runtime.GOOS == "windows" {
		long = "ping -n 30 127.0.0.1"
	}
	job := Job{ID: "svc", Project: "p", Root: t.TempDir(), Kind: KindService, Command: long, Open: "http://localhost:5173/", Env: os.Environ()}
	if err := m.Start(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "svc", StateReady)
	if err := m.Start(context.Background(), job); err != ErrRunning {
		t.Fatalf("a second start: %v", err)
	}
	if !m.Stop("svc") {
		t.Fatal("stop")
	}
	waitState(t, m, "svc", StateStopped)
	if m.Stop("svc") {
		t.Fatal("stopping a stopped run")
	}
}

func TestStopProject(t *testing.T) {
	m := NewManager()
	long := "sleep 30"
	if runtime.GOOS == "windows" {
		long = "ping -n 30 127.0.0.1"
	}
	for _, id := range []string{"a", "b"} {
		if err := m.Start(context.Background(), Job{ID: id, Project: "p", Root: t.TempDir(), Kind: KindService, Command: long, Env: os.Environ()}); err != nil {
			t.Fatal(err)
		}
		waitState(t, m, id, StateReady) // no address: up once started
	}
	m.StopProject("p")
	waitState(t, m, "a", StateStopped)
	waitState(t, m, "b", StateStopped)
}

// A program you close was not failing; one that ends with an error was.
func TestApp(t *testing.T) {
	m := NewManager()
	root := t.TempDir()
	for id, line := range map[string]string{"closed": "exit 0", "crashed": "exit 2"} {
		if err := m.Start(context.Background(), Job{ID: id, Project: "p", Root: root, Kind: KindApp, Command: line, Env: os.Environ()}); err != nil {
			t.Fatal(err)
		}
		m.Wait(id, 10*time.Second)
	}
	waitState(t, m, "closed", StateClosed)
	waitState(t, m, "crashed", StateFailed)
}

func TestRunCheck(t *testing.T) {
	root := t.TempDir()
	if r := RunCheck(context.Background(), root, "echo v20.11.0", os.Environ()); !r.OK || !strings.Contains(r.Output, "v20.11.0") {
		t.Fatalf("a check that passes: %+v", r)
	}
	if r := RunCheck(context.Background(), root, "exit 4", os.Environ()); r.OK || r.Exit != 4 {
		t.Fatalf("a check that fails: %+v", r)
	}
}

func TestLastLines(t *testing.T) {
	if s := lastLines("a\nbb\nccc\n", 5); s != "ccc" {
		t.Fatalf("lastLines = %q", s)
	}
	if s := lastLines(" short ", 50); s != "short" {
		t.Fatalf("lastLines = %q", s)
	}
}

func TestTail(t *testing.T) {
	var tl tail
	tl.Write([]byte(strings.Repeat("a", MaxOutput)))
	tl.Write([]byte("end"))
	s := tl.String()
	if !strings.HasPrefix(s, "…") || !strings.HasSuffix(s, "end") {
		t.Fatalf("tail: %q…", s[:20])
	}
}
