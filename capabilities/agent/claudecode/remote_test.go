package claudecode_test

import (
	"bufio"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"tealprint/capabilities/agent/claudecode"
	"tealprint/internal/agentcmd"
)

// fakeRemoteControl is Claude Code in stream-json mode as far as Remote
// Control goes: it gives the link, someone writes from the phone, it asks
// to run a command, and reports the turn.
func fakeRemoteControl() {
	out := json.NewEncoder(os.Stdout)
	in := bufio.NewScanner(os.Stdin)
	seen := map[string]any{"args": os.Args[1:]}
	for in.Scan() {
		var m map[string]any
		json.Unmarshal(in.Bytes(), &m)
		switch m["type"] {
		case "control_request":
			req := m["request"].(map[string]any)
			res := map[string]any{}
			if req["subtype"] == "remote_control" && req["enabled"] == true {
				seen["name"] = req["name"]
				res["session_url"] = "https://claude.ai/code/session_x"
			}
			out.Encode(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": m["request_id"], "response": res}})
			if req["subtype"] == "remote_control" && req["enabled"] == false {
				seen["off"] = true
				b, _ := json.Marshal(seen)
				os.WriteFile(os.Getenv("FAKE_SEEN"), b, 0o644)
			}
			if req["subtype"] == "remote_control" && req["enabled"] == true {
				out.Encode(map[string]any{"type": "system", "subtype": "bridge_state", "state": "connected", "session_id": "s-1"})
				out.Encode(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "從手機：加一行"}, "session_id": "s-1"})
				out.Encode(map[string]any{"type": "control_request", "request_id": "ask-1", "request": map[string]any{"subtype": "can_use_tool", "tool_name": "Bash", "description": "寫檔", "input": map[string]any{"command": "echo hi"}}})
				out.Encode(map[string]any{"type": "control_request", "request_id": "ask-2", "request": map[string]any{"subtype": "can_use_tool", "tool_name": "Edit", "input": map[string]any{"file_path": "a.txt"}}})
				out.Encode(map[string]any{"type": "control_cancel_request", "request_id": "ask-2"}) // answered on the phone
			}
		case "control_response":
			seen["answer"] = m["response"]
			b, _ := json.Marshal(seen)
			os.WriteFile(os.Getenv("FAKE_SEEN"), b, 0o644)
			out.Encode(map[string]any{"type": "result", "result": "加好了", "session_id": "s-1", "usage": map[string]any{"input_tokens": 5, "output_tokens": 2}})
		}
	}
}

// Remote Control as the editor does it: no window, the link from Claude
// Code, what it asks comes here, turns from the phone are reported.
func TestConnect(t *testing.T) {
	self, _ := os.Executable()
	seenPath := t.TempDir() + "/seen.json"
	t.Setenv("TEALPRINT_FAKE_CLAUDE_RC", "1")
	t.Setenv("FAKE_SEEN", seenPath)
	a := &claudecode.Agent{Home: t.TempDir(), Find: func() (string, error) { return self, nil }}

	var mu sync.Mutex
	var asks, settled, bridge []string
	turns := make(chan agentcmd.Turn, 1)
	ended := make(chan error, 1)
	link, err := a.Connect(t.TempDir(), "s-1", "TealPrint · demo · 專案", agentcmd.RemoteEvents{
		Ask:     func(x agentcmd.Ask) { mu.Lock(); asks = append(asks, x.ID+"|"+x.Tool+"|"+x.Detail); mu.Unlock() },
		Settled: func(id string) { mu.Lock(); settled = append(settled, id); mu.Unlock() },
		Bridge:  func(s string) { mu.Lock(); bridge = append(bridge, s); mu.Unlock() },
		Turn:    func(x agentcmd.Turn) { turns <- x },
		Ended:   func(err error) { ended <- err },
	})
	if err != nil {
		t.Fatal(err)
	}
	if link.URL() != "https://claude.ai/code/session_x" {
		t.Fatalf("url %q", link.URL())
	}
	wait := func(ok func() bool) {
		for i := 0; i < 200 && !ok(); i++ {
			time.Sleep(10 * time.Millisecond)
		}
	}
	wait(func() bool { mu.Lock(); defer mu.Unlock(); return len(settled) == 1 })
	mu.Lock()
	if !slices.Equal(asks, []string{"ask-1|Bash|echo hi", "ask-2|Edit|a.txt"}) || !slices.Equal(settled, []string{"ask-2"}) || !slices.Equal(bridge, []string{"connected"}) {
		t.Fatalf("asks %v settled %v bridge %v", asks, settled, bridge)
	}
	mu.Unlock()
	if link.Answer("ask-2", true) == nil {
		t.Fatal("answered on the phone: no longer to answer")
	}
	if err := link.Answer("ask-1", true); err != nil {
		t.Fatal(err)
	}
	select {
	case turn := <-turns:
		if turn.Sent != "從手機：加一行" || turn.Reply != "加好了" || turn.Session != "s-1" || turn.Usage.InputTokens != 5 {
			t.Fatalf("turn %+v", turn)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no turn")
	}
	raw, _ := os.ReadFile(seenPath)
	var seen struct {
		Args   []string `json:"args"`
		Name   string   `json:"name"`
		Answer struct {
			RequestID string `json:"request_id"`
			Response  struct {
				Behavior     string         `json:"behavior"`
				UpdatedInput map[string]any `json:"updatedInput"`
			} `json:"response"`
		} `json:"answer"`
	}
	json.Unmarshal(raw, &seen)
	args := strings.Join(seen.Args, " ")
	if !strings.Contains(args, "--input-format stream-json") || !strings.Contains(args, "--permission-prompt-tool stdio") || !strings.Contains(args, "--resume s-1") || seen.Name != "TealPrint · demo · 專案" {
		t.Fatalf("seen %s", raw)
	}
	if seen.Answer.RequestID != "ask-1" || seen.Answer.Response.Behavior != "allow" || seen.Answer.Response.UpdatedInput["command"] != "echo hi" {
		t.Fatalf("answer %s", raw)
	}
	link.Stop()
	select {
	case err := <-ended:
		if err != nil {
			t.Fatalf("stopped: no error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not ended")
	}
	// Closed the way claude.ai hears it, not just cut off.
	raw, _ = os.ReadFile(seenPath)
	if !strings.Contains(string(raw), `"off":true`) {
		t.Fatalf("stop should turn Remote Control off first: %s", raw)
	}
}
