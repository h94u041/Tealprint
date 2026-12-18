package verify

import (
	"net"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestButtonReadsBackWhatWasWritten(t *testing.T) {
	for _, s := range []Spec{
		{Kind: KindService, Title: "開發伺服器", Command: "npm run dev", Open: "http://localhost:8080", Dir: "web", Where: "看首頁"},
		{Kind: KindCommand, Title: "測試", Command: `go test ./... -run "A: B"`},
		{Kind: KindApp, Title: "程式", Command: "./app.exe"},
		{Kind: KindOpen, Title: "報告", Open: "out/report.html"},
		{Kind: KindSteps, Title: "登入", Steps: []Step{{Do: "按登入", Expect: "看到首頁"}, {Do: "登出"}}},
	} {
		got := ParseButtons("前面\n\n" + ButtonBlock(s) + "\n後面")
		if len(got) != 1 || !reflect.DeepEqual(got[0], s) {
			t.Errorf("%s:\nwrote %+v\nread  %+v", s.Title, s, got)
		}
	}
}

func TestButtonThatIsNotOne(t *testing.T) {
	for name, text := range map[string]string{
		"the fence never closes: it is still being written": "```tealprint\nkind: service\ncommand: npm run de",
		"a key nobody knows":      "```tealprint\nkind: service\ncommand: x\nrun: y\n```",
		"a line that is no field": "```tealprint\nkind: service\ncommand: x\nhello\n```",
		"a kind nobody knows":     "```tealprint\nkind: deploy\ncommand: x\n```",
		"no command":              "```tealprint\nkind: service\ntitle: x\n```",
		"open leaves the project": "```tealprint\nkind: open\nopen: ../secret.txt\n```",
		"a scheme is not a file":  "```tealprint\nkind: open\nopen: file:///C:/x\n```",
		"dir leaves the project":  "```tealprint\nkind: command\ncommand: x\ndir: ../..\n```",
		"another language":        "```go\nkind: service\ncommand: x\n```",
		"open with a command":     "```tealprint\nkind: open\nopen: a.html\ncommand: x\n```",
	} {
		if got := ParseButtons(text); len(got) != 0 {
			t.Errorf("%s: read %+v", name, got)
		}
	}
}

func TestButtonWithNoNameIsCalledByWhatItDoes(t *testing.T) {
	got := ParseButtons("```tealprint\nkind: service\ncommand: npm run dev\n```\n")
	if len(got) != 1 || got[0].Title != "npm run dev" {
		t.Fatalf("%+v", got)
	}
}

func TestButtonIDIsWhatItDoes(t *testing.T) {
	a := Spec{Kind: KindService, Title: "甲", Command: "x", Open: "http://localhost:1"}
	b := a
	b.Title, b.Where = "乙", "換了說明"
	if ButtonID("p", a) != ButtonID("p", b) {
		t.Error("a different name is the same button")
	}
	if ButtonID("p", a) == ButtonID("q", a) {
		t.Error("two projects share a run")
	}
	c := a
	c.Command = "y"
	if ButtonID("p", a) == ButtonID("p", c) {
		t.Error("a different command is a different button")
	}
}

func TestWithoutButton(t *testing.T) {
	a := Spec{Kind: KindCommand, Title: "甲", Command: "a"}
	b := Spec{Kind: KindCommand, Title: "乙", Command: "b"}
	text := "# 按鍵\n\n" + ButtonBlock(a) + "\n" + ButtonBlock(b)
	out, removed := WithoutButton(text, func(s Spec) bool { return s.Command == "a" })
	if !removed || strings.Contains(out, "command: a") || !strings.Contains(out, "command: b") || !strings.HasPrefix(out, "# 按鍵\n\n```") {
		t.Fatalf("%v\n%s", removed, out)
	}
	if _, removed := WithoutButton(text, func(Spec) bool { return false }); removed {
		t.Error("nothing matched")
	}
}

func TestLocalPort(t *testing.T) {
	for open, want := range map[string]int{
		"http://localhost:8080":     8080,
		"http://127.0.0.1:3000/app": 3000,
		"http://[::1]:5000":         5000,
		"http://localhost":          80,
		"https://localhost":         443,
		"https://example.com:8080":  0,
		"http://192.168.1.2:8080":   0,
		"out/report.html":           0,
		"":                          0,
	} {
		if got := LocalPort(open); got != want {
			t.Errorf("%q: %d, want %d", open, got, want)
		}
	}
}

func TestOnPort(t *testing.T) {
	for _, c := range []struct {
		command, want string
		inCommand     bool
	}{
		{"npx vite --port 8080", "npx vite --port 9090", true},
		{"npx vite --port=8080", "npx vite --port=9090", true},
		{"python -m http.server 8080", "python -m http.server 9090", true},
		{"php -S localhost:8080 -t public", "php -S localhost:9090 -t public", true},
		{`serve "8080"`, `serve "9090"`, true},
		{"npm run dev", "npm run dev", false},
		{"node app18080.js", "node app18080.js", false},
		{"node 8080.js", "node 8080.js", false},
	} {
		got, in := OnPort(Spec{Command: c.command, Open: "http://localhost:8080/app"}, 8080, 9090)
		if got.Command != c.want || in != c.inCommand {
			t.Errorf("%q: %q %v", c.command, got.Command, in)
		}
		if got.Open != "http://localhost:9090/app" {
			t.Errorf("address: %q", got.Open)
		}
	}
}

func TestTakenAndFreePort(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	if !Taken(port) {
		t.Error("something is on it")
	}
	free := FreePort(port)
	if free <= port || Taken(free) {
		t.Errorf("free port %d after %d", free, port)
	}
	l.Close()
	if Taken(port) {
		t.Error("nothing is on it now")
	}
}

func TestReplaceable(t *testing.T) {
	if why := Replaceable(Holder{PID: 1234, Name: "node.exe"}); why != "" {
		t.Error(why)
	}
	for _, h := range []Holder{{PID: 0, Name: ""}, {PID: 1234, Name: ""}, {PID: 4, Name: "System"}, {PID: 900, Name: "svchost.exe"}, {PID: 55, Name: "tealprint-core.exe"}, {PID: 77, Name: "TealPrint-Desktop.exe"}} {
		if Replaceable(h) == "" {
			t.Errorf("%+v may not be stopped", h)
		}
	}
}

func TestListeners(t *testing.T) {
	netstat := strings.Join([]string{
		"Active Connections",
		"",
		"  Proto  Local Address          Foreign Address        State           PID",
		"  TCP    0.0.0.0:8080           0.0.0.0:0              LISTENING       1234",
		"  TCP    [::]:8080              [::]:0                 LISTENING       1234",
		"  TCP    127.0.0.1:8080         127.0.0.1:53321        ESTABLISHED     5555",
		"  TCP    127.0.0.1:18080        0.0.0.0:0              LISTENING       6666",
		"  TCP    0.0.0.0:9000           0.0.0.0:0              ABHÖREN         7777",
		"  UDP    0.0.0.0:8080           *:*                                    8888",
	}, "\r\n")
	if got := listeners(netstat, 8080); !reflect.DeepEqual(got, []int{1234}) {
		t.Errorf("8080: %v", got)
	}
	if got := listeners(netstat, 9000); !reflect.DeepEqual(got, []int{7777}) {
		t.Errorf("a translated state: %v", got)
	}
	if got := listeners(netstat, 53321); got != nil {
		t.Errorf("a connection is not a listener: %v", got)
	}
}

func TestTaskName(t *testing.T) {
	if got := taskName(`"node.exe","1234","Console","1","50,000 K"` + "\r\n"); got != "node.exe" {
		t.Error(got)
	}
	if got := taskName("資訊: 沒有執行中的工作符合指定的準則。\r\n"); got != "" {
		t.Error(got)
	}
}

func TestHolderOfThisProcess(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	h, ok := HolderOf(l.Addr().(*net.TCPAddr).Port)
	if !ok {
		t.Skip("cannot tell on this platform")
	}
	if Replaceable(h) == "" {
		t.Errorf("held by this very process, must not be stopped: %+v", h)
	}
}

func TestListenTable(t *testing.T) {
	netstat := strings.Join([]string{
		"  Proto  Local Address          Foreign Address        State           PID",
		"  TCP    0.0.0.0:3664           0.0.0.0:0              LISTENING       1234",
		"  TCP    [::]:3664              [::]:0                 LISTENING       1234",
		"  TCP    127.0.0.1:5173         0.0.0.0:0              LISTENING       1234",
		"  TCP    127.0.0.1:3664         127.0.0.1:53321        ESTABLISHED     1234",
		"  TCP    0.0.0.0:9000           0.0.0.0:0              ABHÖREN         7777",
		"  UDP    0.0.0.0:8080           *:*                                    8888",
	}, "\r\n")
	got := listenTable(netstat)
	if !reflect.DeepEqual(got[1234], []int{3664, 5173}) || !reflect.DeepEqual(got[7777], []int{9000}) || got[8888] != nil {
		t.Fatalf("%v", got)
	}
}

func TestListeningOfThisProcess(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ports, ok := ListeningOf(os.Getpid())
	if !ok {
		t.Skip("cannot tell on this platform")
	}
	if port := l.Addr().(*net.TCPAddr).Port; !slices.Contains(ports, port) {
		t.Fatalf("listening on %d, saw %v", port, ports)
	}
}

func TestReplaceButton(t *testing.T) {
	a := Spec{Kind: KindService, Title: "伺服器", Command: "CHATBOSS_DEV=1 go run ./cmd/server", Open: "http://localhost:8080/dev"}
	b := Spec{Kind: KindCommand, Title: "測試", Command: "go test ./..."}
	text := "# 按鍵\r\n\r\n說明\r\n\r\n" + strings.ReplaceAll(ButtonBlock(a)+"\n"+ButtonBlock(b)+"\n結尾\n", "\n", "\r\n")
	fixed := a
	fixed.Command, fixed.Open = `set "CHATBOSS_DEV=1" && go run ./cmd/server`, "http://localhost:3664/dev"
	out, ok := ReplaceButton(text, func(s Spec) bool { return s.Command == a.Command }, fixed)
	if !ok {
		t.Fatal("not replaced")
	}
	got := ParseButtons(out)
	if len(got) != 2 || !reflect.DeepEqual(got[0], fixed) || !reflect.DeepEqual(got[1], b) {
		t.Fatalf("%+v\n%s", got, out)
	}
	if !strings.HasPrefix(out, "# 按鍵\n\n說明\n\n```") || !strings.HasSuffix(out, "結尾\n") {
		t.Fatalf("the rest moved:\n%s", out)
	}
	if _, ok := ReplaceButton(text, func(Spec) bool { return false }, fixed); ok {
		t.Error("nothing matched")
	}
}
