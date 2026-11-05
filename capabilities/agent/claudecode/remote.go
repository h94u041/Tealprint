package claudecode

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	cc "tealprint/capabilities/llm/claudecode"
	"tealprint/internal/agentcmd"
	"tealprint/internal/llm"
)

// connectTimeout is how long Claude Code may take to give the link.
var connectTimeout = 90 * time.Second

// Connect starts Remote Control the way an editor's Claude Code does: Claude
// Code runs in stream-json mode, held by TealPrint with no window, and is
// asked over its control channel to turn Remote Control on. What it wants
// permission for comes back here (--permission-prompt-tool stdio) as well
// as to the phone; whichever answers first decides.
func (a *Agent) Connect(root, session, name string, on agentcmd.RemoteEvents) (agentcmd.Link, error) {
	bin, err := a.bin()
	if err != nil {
		return nil, err
	}
	args := []string{"--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--permission-prompt-tool", "stdio"}
	if session != "" {
		args = append(args, "--resume", session)
	} else {
		session = newUUID()
		args = append(args, "--session-id", session)
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = root
	cmd.Env = cc.Env(os.Environ(), "")
	hide(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr tail
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	l := &link{cmd: cmd, in: stdin, done: exited, session: session, on: on, asks: map[string]json.RawMessage{}, replies: map[string]chan reply{}}
	go func() {
		l.read(stdout)
		err := cmd.Wait()
		close(exited)
		l.mu.Lock()
		stopped := l.stopped
		for _, ch := range l.replies {
			close(ch)
		}
		l.replies = map[string]chan reply{}
		l.mu.Unlock()
		if on.Ended != nil {
			if stopped {
				on.Ended(nil)
			} else {
				msg := strings.TrimSpace(stderr.String())
				if msg == "" && err != nil {
					msg = err.Error()
				}
				if msg == "" {
					msg = "Claude Code 自己結束了"
				}
				on.Ended(errors.New(clip(msg)))
			}
		}
	}()

	fail := func(err error) (agentcmd.Link, error) {
		l.Stop()
		<-exited
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = fmt.Errorf("%v：%s", err, clip(msg))
		}
		return nil, err
	}
	if _, err := l.request(map[string]any{"subtype": "initialize"}, connectTimeout); err != nil {
		return fail(fmt.Errorf("Claude Code 沒有回應：%w", err))
	}
	res, err := l.request(map[string]any{"subtype": "remote_control", "enabled": true, "name": name}, connectTimeout)
	if err != nil {
		return fail(fmt.Errorf("Remote Control 沒有開起來：%w", err))
	}
	var got struct {
		SessionURL string `json:"session_url"`
		ConnectURL string `json:"connect_url"`
	}
	json.Unmarshal(res, &got)
	l.url = got.SessionURL
	if l.url == "" {
		l.url = got.ConnectURL
	}
	if l.url == "" {
		return fail(errors.New("Remote Control 沒有給連結"))
	}
	return l, nil
}

type reply struct {
	ok   bool
	data json.RawMessage
	err  string
}

type link struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	done    chan struct{} // closed when the process has ended
	url     string
	on      agentcmd.RemoteEvents
	mu      sync.Mutex
	session string
	stopped bool
	seq     int
	// asks: what Claude Code asked, by request id: the tool's input.
	asks    map[string]json.RawMessage
	replies map[string]chan reply
	sent    string // the last message of the conversation (from the phone)
}

func (l *link) URL() string { return l.url }

func (l *link) Session() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.session
}

func (l *link) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, err = l.in.Write(append(b, '\n'))
	return err
}

// request sends a control request and waits for its answer.
func (l *link) request(req map[string]any, timeout time.Duration) (json.RawMessage, error) {
	l.mu.Lock()
	l.seq++
	id := "tealprint-" + strconv.Itoa(l.seq)
	ch := make(chan reply, 1)
	l.replies[id] = ch
	l.mu.Unlock()
	if err := l.send(map[string]any{"type": "control_request", "request_id": id, "request": req}); err != nil {
		return nil, err
	}
	select {
	case r, ok := <-ch:
		if !ok {
			return nil, errors.New("Claude Code 結束了")
		}
		if !r.ok {
			return nil, errors.New(r.err)
		}
		return r.data, nil
	case <-time.After(timeout):
		return nil, errors.New("等太久了")
	}
}

func (l *link) Answer(id string, allow bool) error {
	l.mu.Lock()
	input, ok := l.asks[id]
	delete(l.asks, id)
	l.mu.Unlock()
	if !ok {
		return errors.New("這個詢問已經回答過了（可能在手機上）")
	}
	answer := map[string]any{"behavior": "deny", "message": "使用者在 TealPrint 拒絕了"}
	if allow {
		answer = map[string]any{"behavior": "allow", "updatedInput": input}
	}
	return l.send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": id, "response": answer}})
}

func (l *link) Stop() error {
	l.mu.Lock()
	if l.stopped {
		l.mu.Unlock()
		return nil
	}
	l.stopped = true
	l.mu.Unlock()
	// Tell claude.ai first that it is closing, or the conversation there
	// waits for this computer to answer ("thinking") for ever.
	l.request(map[string]any{"subtype": "remote_control", "enabled": false}, 5*time.Second)
	l.in.Close() // Claude Code ends when its input does
	select {
	case <-l.done:
		return nil
	case <-time.After(5 * time.Second):
	}
	p := l.cmd.Process
	if runtime.GOOS == "windows" {
		kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid))
		hide(kill)
		if err := kill.Run(); err == nil {
			return nil
		}
	}
	err := p.Kill()
	select {
	case <-l.done: // it ended after all
		return nil
	case <-time.After(time.Second):
		return err
	}
}

// read follows what Claude Code says until it ends.
func (l *link) read(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var m struct {
			Type      string          `json:"type"`
			Subtype   string          `json:"subtype"`
			State     string          `json:"state"`
			SessionID string          `json:"session_id"`
			RequestID string          `json:"request_id"`
			Request   json.RawMessage `json:"request"`
			Response  struct {
				Subtype   string          `json:"subtype"`
				RequestID string          `json:"request_id"`
				Response  json.RawMessage `json:"response"`
				Error     string          `json:"error"`
			} `json:"response"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
			Result     string                     `json:"result"`
			IsError    bool                       `json:"is_error"`
			Usage      usage                      `json:"usage"`
			ModelUsage map[string]json.RawMessage `json:"modelUsage"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if m.SessionID != "" {
			l.mu.Lock()
			l.session = m.SessionID
			l.mu.Unlock()
		}
		switch m.Type {
		case "control_response":
			l.mu.Lock()
			ch := l.replies[m.Response.RequestID]
			delete(l.replies, m.Response.RequestID)
			l.mu.Unlock()
			if ch != nil {
				ch <- reply{ok: m.Response.Subtype == "success", data: m.Response.Response, err: m.Response.Error}
			}
		case "control_request":
			l.asked(m.RequestID, m.Request)
		case "control_cancel_request": // answered on the phone, or no longer needed
			l.mu.Lock()
			delete(l.asks, m.RequestID)
			l.mu.Unlock()
			if l.on.Settled != nil {
				l.on.Settled(m.RequestID)
			}
		case "system":
			if m.Subtype == "bridge_state" && l.on.Bridge != nil {
				l.on.Bridge(m.State)
			}
		case "user":
			if text := userText(m.Message.Content); text != "" {
				l.mu.Lock()
				l.sent = text
				l.mu.Unlock()
			}
		case "result":
			l.mu.Lock()
			t := agentcmd.Turn{Session: l.session, Sent: l.sent, Reply: strings.TrimSpace(m.Result), Usage: m.Usage.llm()}
			l.sent = ""
			l.mu.Unlock()
			for model := range m.ModelUsage {
				t.Model = model
			}
			if m.IsError {
				t.Error, t.Reply = t.Reply, ""
			}
			if l.on.Turn != nil {
				l.on.Turn(t)
			}
		}
	}
}

// asked: Claude Code asks TealPrint something. A tool's permission goes to
// the user; anything else TealPrint does not do, and says so.
func (l *link) asked(id string, raw json.RawMessage) {
	var req struct {
		Subtype     string          `json:"subtype"`
		ToolName    string          `json:"tool_name"`
		DisplayName string          `json:"display_name"`
		Description string          `json:"description"`
		Input       json.RawMessage `json:"input"`
	}
	json.Unmarshal(raw, &req)
	if req.Subtype != "can_use_tool" {
		l.send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": id, "error": "TealPrint 不支援 " + req.Subtype}})
		return
	}
	l.mu.Lock()
	l.asks[id] = req.Input
	l.mu.Unlock()
	tool := req.DisplayName
	if tool == "" {
		tool = req.ToolName
	}
	if l.on.Ask != nil {
		l.on.Ask(agentcmd.Ask{ID: id, Tool: tool, Description: req.Description, Detail: detail(req.Input), At: time.Now()})
	}
}

// detail is what a tool's input says it will do: the command, the file.
func detail(input json.RawMessage) string {
	var in map[string]any
	if json.Unmarshal(input, &in) != nil {
		return ""
	}
	for _, k := range []string{"command", "file_path", "path", "url", "pattern", "prompt"} {
		if s, ok := in[k].(string); ok && s != "" {
			return clip(s)
		}
	}
	b, _ := json.Marshal(in)
	return clip(string(b))
}

// userText is the text of a message someone sent; a tool's result is not one.
func userText(content json.RawMessage) string {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return strings.TrimSpace(s)
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	json.Unmarshal(content, &parts)
	var out []string
	for _, p := range parts {
		if p.Type == "text" {
			out = append(out, p.Text)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

type usage struct {
	Input       int64 `json:"input_tokens"`
	Output      int64 `json:"output_tokens"`
	CacheRead   int64 `json:"cache_read_input_tokens"`
	CacheCreate int64 `json:"cache_creation_input_tokens"`
}

func (u usage) llm() llm.Usage {
	return llm.Usage{InputTokens: u.Input, OutputTokens: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheCreate}
}

// tail keeps the end of what a process wrote to stderr.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 4096 {
		t.b = t.b[len(t.b)-4096:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}
