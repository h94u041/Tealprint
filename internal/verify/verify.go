// Package verify is how you check a stage yourself (spec 28): after a
// construction the builder leaves verifications — a command to run, a
// service to start and open, a program with a window of its own, something
// to open, or steps to follow — and you run each with one click. What a
// verification runs goes through the hands rules like any command the
// builder runs; this package checks what the builder left and runs it, one
// run per verification, keeping the last of its output. What a verification
// needs first (spec 29) is checked by commands of its own, and installed by
// others when missing.
package verify

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os/exec"
	"path"
	"runtime"
	"strings"
	"sync"
	"time"

	"tealprint/internal/hands"
)

// Kinds of verification.
const (
	KindCommand = "command" // runs and ends; its exit code says passed or failed
	KindService = "service" // keeps running until stopped; opened once it is up
	KindApp     = "app"     // a program with a window of its own; closing it is not failing
	KindOpen    = "open"    // nothing runs: a web address or a file of the project is opened
	KindSteps   = "steps"   // things you do and what you should see
)

// Spec is a verification as the builder leaves it.
type Spec struct {
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	Command string `json:"command,omitempty"`
	// Interactive is a command you type into: it runs in a console window of its own.
	Interactive bool `json:"interactive,omitempty"`
	// Open is what to open once it is up: a web address, or a file in the project.
	Open string `json:"open,omitempty"`
	// Where says in one sentence where you look.
	Where string `json:"where"`
	// Dir is the folder it runs in, inside the project ("": the project's root).
	Dir string `json:"dir,omitempty"`
	// Requires is what must be there before it runs.
	Requires  []Require `json:"requires,omitempty"`
	Steps     []Step    `json:"steps,omitempty"`
	Blocks    []string  `json:"blocks,omitempty"`
	Principle string    `json:"principle,omitempty"` // how it works, in one sentence
}

// Step is one thing to do and what you should see.
type Step struct {
	Do     string `json:"do"`
	Expect string `json:"expect"`
}

// Require is one thing a verification needs: how to tell it is there (a
// command that succeeds), and how to get it — a command, or how you do it
// yourself.
type Require struct {
	What    string `json:"what"`
	Check   string `json:"check,omitempty"`
	Install string `json:"install,omitempty"`
	How     string `json:"how,omitempty"`
}

// Line reports what is wrong with one command line the builder left.
func Line(what, command string, rules hands.Settings) error {
	if strings.TrimSpace(command) == "" {
		return fmt.Errorf("%s要有指令", what)
	}
	if strings.ContainsAny(command, "\r\n") {
		return fmt.Errorf("%s只能有一行", what)
	}
	if v := hands.Decide(command, rules); v.Decision == hands.Deny {
		return fmt.Errorf("%s「%s」一定會被 TealPrint 拒絕（%s），請換一個", what, command, v.Reason)
	}
	return nil
}

// Check reports what is wrong with a verification the builder left: what it
// is missing, or a command the hands rules would never run.
func Check(s Spec, rules hands.Settings) error {
	if strings.TrimSpace(s.Title) == "" {
		return errors.New("驗證要有名稱（title）")
	}
	if strings.TrimSpace(s.Where) == "" {
		return errors.New("驗證要寫出使用者去哪裡看（where）")
	}
	if s.Interactive && s.Kind != KindCommand {
		return errors.New("只有 command 驗證可以是互動的（interactive）")
	}
	switch s.Kind {
	case KindCommand, KindService, KindApp:
		if err := Line(s.Kind+" 驗證的指令（command）", s.Command, rules); err != nil {
			return err
		}
	case KindOpen:
		if strings.TrimSpace(s.Open) == "" {
			return errors.New("open 驗證要寫出打開什麼（open）")
		}
		if s.Command != "" {
			return errors.New("open 驗證不執行指令：要先啟動東西的話用 service")
		}
	case KindSteps:
		if len(s.Steps) == 0 {
			return errors.New("步驟驗證要至少一個步驟（steps）")
		}
		for _, st := range s.Steps {
			if strings.TrimSpace(st.Do) == "" {
				return errors.New("每個步驟都要寫要做什麼（do）")
			}
		}
	default:
		return fmt.Errorf("不認得的驗證種類 %q：用 command、service、app、open 或 steps", s.Kind)
	}
	if s.Open != "" && !IsURL(s.Open) {
		if _, err := ProjectPath(s.Open); err != nil {
			return fmt.Errorf("open 要是網址（http://…）或專案裡的檔案：%w", err)
		}
	}
	for _, r := range s.Requires {
		if err := CheckRequire(r, rules); err != nil {
			return err
		}
	}
	return nil
}

// CheckRequire reports what is wrong with one thing the builder says a
// verification needs.
func CheckRequire(r Require, rules hands.Settings) error {
	what := strings.TrimSpace(r.What)
	if what == "" {
		return errors.New("每個需要的東西都要寫出是什麼（what）")
	}
	if err := Line("「"+what+"」的檢查（check）", r.Check, rules); err != nil {
		return err
	}
	if r.Install != "" {
		if err := Line("「"+what+"」的安裝（install）", r.Install, rules); err != nil {
			return err
		}
	} else if strings.TrimSpace(r.How) == "" {
		return fmt.Errorf("「%s」沒有安裝指令（install），要寫出使用者自己安裝的方法（how）", what)
	}
	return nil
}

// IsURL reports whether what to open is a web address.
func IsURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// ProjectPath cleans a path inside the project (slashes, no way out).
func ProjectPath(p string) (string, error) {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if p == "" || strings.Contains(p, "\x00") || strings.HasPrefix(p, "/") || (len(p) > 1 && p[1] == ':') {
		return "", errors.New("要是專案裡的相對路徑")
	}
	p = path.Clean(p)
	if p == ".." || strings.HasPrefix(p, "../") {
		return "", errors.New("指向專案資料夾以外")
	}
	if p == ".git" || strings.HasPrefix(p, ".git/") || strings.Contains(p, "/.git/") {
		return "", errors.New("不能碰 .git 資料夾")
	}
	if p == ".tig" || strings.HasPrefix(p, ".tig/") {
		return "", errors.New("不能碰 .tig 資料夾")
	}
	return p, nil
}

// States of a run.
const (
	StateRunning = "running" // started; a service not up yet
	StateReady   = "ready"   // a service that is up (its address answers)
	StatePassed  = "passed"  // a command that ended with 0
	StateFailed  = "failed"  // ended otherwise, or a service that ended by itself
	StateStopped = "stopped" // you stopped it
	StateClosed  = "closed"  // a program you closed (it ended by itself without an error)
)

// Limits of a run.
const (
	MaxOutput      = 64 << 10         // the last of the output kept
	CommandTimeout = 10 * time.Minute // a command that runs longer fails
	ReadyTimeout   = 2 * time.Minute  // how long a service may take to answer
	CheckTimeout   = 30 * time.Second // a check of what a verification needs
)

// Status is a run as you see it.
type Status struct {
	State   string    `json:"state"`
	Exit    int       `json:"exit"`
	Output  string    `json:"output"`
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended,omitzero"`
	Error   string    `json:"error,omitempty"`
	// Console: it runs in a console window of its own; its output is there.
	Console bool `json:"console,omitempty"`
	// What it actually runs and where it is: a port may have been moved.
	Command string `json:"command,omitempty"`
	Open    string `json:"open,omitempty"`
	// Note is something done about this run you should know of.
	Note string `json:"note,omitempty"`
	// Produced is what a command left behind: the files it changed (see Produced).
	Produced []string `json:"produced,omitempty"`
}

// Live is something running that you can stop.
type Live struct {
	ID      string
	Title   string
	Kind    string
	Command string
	Open    string
}

type run struct {
	project string
	root    string
	pid     int
	kind    string
	title   string
	cancel  context.CancelFunc
	done    chan struct{}
	stopped bool
	status  Status
	out     tail
}

// Manager runs verifications: at most one run per verification. Runs end
// with their context (closing TealPrint stops them).
type Manager struct {
	mu   sync.Mutex
	runs map[string]*run
	// probe says whether a service's address answers; tests replace it.
	probe func(addr string) bool
}

// NewManager makes an empty manager.
func NewManager() *Manager { return &Manager{runs: map[string]*run{}, probe: dial} }

func dial(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err == nil {
		c.Close()
	}
	return err == nil
}

// Job is one run to start.
type Job struct {
	ID, Project, Root string
	// Home is the project's root when it runs in a folder inside it: what it
	// leaves behind is named from there ("": Root).
	Home          string
	Kind, Command string
	Open          string
	Env           []string
	// Console runs it in a console window of its own (an interactive command);
	// Title names that window.
	Console bool
	Title   string
	// Note is told to whoever looks at the run.
	Note string
}

// ErrRunning is a verification already running.
var ErrRunning = errors.New("這個驗證正在執行")

// Start runs a verification in the background. ctx is how long it may live
// at most (TealPrint's own lifetime), not the request that started it.
func (m *Manager) Start(ctx context.Context, j Job) error {
	if j.Kind != KindCommand && j.Kind != KindService && j.Kind != KindApp {
		return fmt.Errorf("%s 驗證沒有要執行的指令", j.Kind)
	}
	console := j.Console && consoles
	m.mu.Lock()
	if r, ok := m.runs[j.ID]; ok && (r.status.State == StateRunning || r.status.State == StateReady) {
		m.mu.Unlock()
		return ErrRunning
	}
	var cancel context.CancelFunc
	if j.Kind == KindCommand && !console { // one you type into takes as long as you do
		ctx, cancel = context.WithTimeout(ctx, CommandTimeout)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	r := &run{project: j.Project, root: j.Root, kind: j.Kind, title: j.Title, cancel: cancel, done: make(chan struct{}), status: Status{State: StateRunning, Started: time.Now(), Console: console, Command: j.Command, Open: j.Open, Note: j.Note}}
	if j.Home != "" {
		r.root = j.Home
	}
	m.runs[j.ID] = r
	m.mu.Unlock()

	cmd := exec.Command(shell[0], append(shell[1:], j.Command)...)
	cmd.Dir, cmd.Env = j.Root, j.Env
	if console {
		prepareConsole(cmd, j.Title, j.Command)
	} else {
		cmd.Stdout, cmd.Stderr = &r.out, &r.out
		prepare(cmd, j.Command)
	}
	if err := cmd.Start(); err != nil {
		m.end(r, -1, "無法啟動："+err.Error())
		cancel()
		return nil
	}
	m.mu.Lock()
	r.pid = cmd.Process.Pid
	m.mu.Unlock()
	exited := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			killTree(cmd) // the whole tree: a service's own children too
		case <-exited:
		}
	}()
	if j.Kind == KindService && IsURL(j.Open) {
		go m.waitReady(ctx, r, j.Open)
	} else if j.Kind == KindService || j.Kind == KindApp {
		m.set(r, func(s *Status) { s.State = StateReady })
	}
	go func() {
		err := cmd.Wait()
		close(exited)
		code := 0
		if err != nil {
			code = -1
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				code = exit.ExitCode()
			}
		}
		msg := ""
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			msg = fmt.Sprintf("超過 %d 分鐘還沒結束，已經停止", int(CommandTimeout.Minutes()))
		}
		m.end(r, code, msg)
		cancel()
	}()
	return nil
}

// waitReady marks a service ready once its address answers.
func (m *Manager) waitReady(ctx context.Context, r *run, open string) {
	u, _ := url.Parse(open)
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	host := net.JoinHostPort(u.Hostname(), port)
	deadline := time.Now().Add(ReadyTimeout)
	for time.Now().Before(deadline) {
		if m.probe(host) {
			m.set(r, func(s *Status) {
				if s.State == StateRunning {
					s.State = StateReady
				}
			})
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(400 * time.Millisecond):
		}
	}
	m.set(r, func(s *Status) {
		if s.State == StateRunning {
			s.Error = fmt.Sprintf("%s 在 %d 分鐘內沒有回應；服務還在執行，看看輸出", open, int(ReadyTimeout.Minutes()))
		}
	})
}

func (m *Manager) set(r *run, f func(*Status)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f(&r.status)
}

// end records how a run ended. A service that ends by itself failed, unless
// you stopped it; a program that ends without an error was closed.
func (m *Manager) end(r *run, code int, msg string) {
	var produced []string
	if r.kind == KindCommand && r.root != "" {
		// Before anyone is told it ended, and not while holding the lock: this reads the disk.
		produced = Produced(r.root, r.status.Started)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r.status.Produced = produced
	s := &r.status
	s.Exit, s.Ended = code, time.Now()
	if msg != "" {
		s.Error = msg
	}
	switch {
	case r.stopped:
		s.State = StateStopped
	case r.kind == KindApp && code == 0 && msg == "":
		s.State = StateClosed
	case code == 0 && s.State == StateRunning && msg == "":
		s.State = StatePassed
	default:
		s.State = StateFailed
	}
	select {
	case <-r.done:
	default:
		close(r.done)
	}
}

// Stop ends a running verification; false when it is not running.
func (m *Manager) Stop(id string) bool {
	m.mu.Lock()
	r, ok := m.runs[id]
	if !ok || (r.status.State != StateRunning && r.status.State != StateReady) {
		m.mu.Unlock()
		return false
	}
	r.stopped = true
	m.mu.Unlock()
	r.cancel()
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
	}
	return true
}

// Owner is the run a process belongs to: the process it started, or one that
// process started. A program on a port is often one of TealPrint's own.
func (m *Manager) Owner(pid int) (Live, bool) {
	type cand struct {
		live Live
		pid  int
	}
	var runs []cand
	m.mu.Lock()
	for id, r := range m.runs {
		if r.pid > 0 && (r.status.State == StateRunning || r.status.State == StateReady) {
			runs = append(runs, cand{Live{ID: id, Title: r.title, Kind: r.kind, Command: r.status.Command, Open: r.status.Open}, r.pid})
		}
	}
	m.mu.Unlock()
	for _, c := range runs {
		if familyOf(c.pid)[uint32(pid)] {
			return c.live, true
		}
	}
	return Live{}, false
}

// PID is the process a running verification started (0: not running).
func (m *Manager) PID(id string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok || (r.status.State != StateRunning && r.status.State != StateReady) {
		return 0
	}
	return r.pid
}

// Focus brings a running program's window forward; false when it has none, or is not running.
func (m *Manager) Focus(id string) bool {
	m.mu.Lock()
	r, ok := m.runs[id]
	running := ok && (r.status.State == StateRunning || r.status.State == StateReady)
	pid := 0
	if ok {
		pid = r.pid
	}
	m.mu.Unlock()
	return running && pid != 0 && bringToFront(pid)
}

// StopProject stops every run of a project (it was closed or removed).
func (m *Manager) StopProject(project string) {
	m.stopWhere(func(r *run) bool { return r.project == project })
}

// StopAll stops every run (TealPrint is closing).
func (m *Manager) StopAll() { m.stopWhere(func(*run) bool { return true }) }

func (m *Manager) stopWhere(match func(*run) bool) {
	m.mu.Lock()
	var ids []string
	for id, r := range m.runs {
		if match(r) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.Stop(id)
	}
}

// Status is a verification's last run (false: it never ran).
func (m *Manager) Status(id string) (Status, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok {
		return Status{}, false
	}
	s := r.status
	s.Output = r.out.String()
	return s, true
}

// ProjectOf is the project a run belongs to (false: it never ran).
func (m *Manager) ProjectOf(id string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok {
		return "", false
	}
	return r.project, true
}

// Running is what runs for a project right now.
func (m *Manager) Running(project string) []Live {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Live
	for id, r := range m.runs {
		if r.project == project && (r.status.State == StateRunning || r.status.State == StateReady) {
			out = append(out, Live{ID: id, Title: r.title, Kind: r.kind, Command: r.status.Command, Open: r.status.Open})
		}
	}
	return out
}

// OnPort is what TealPrint itself runs on a port (false: nothing).
func (m *Manager) OnPort(port int) (Live, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range m.runs {
		if (r.status.State == StateRunning || r.status.State == StateReady) && LocalPort(r.status.Open) == port {
			return Live{ID: id, Title: r.title, Kind: r.kind, Command: r.status.Command, Open: r.status.Open}, true
		}
	}
	return Live{}, false
}

// Wait waits until a run ended (tests).
func (m *Manager) Wait(id string, d time.Duration) bool {
	done := m.Done(id)
	if done == nil {
		return false
	}
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// Done is closed when the verification's current run ends (nil: it never ran).
func (m *Manager) Done(id string) <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.runs[id]; ok {
		return r.done
	}
	return nil
}

// CheckResult is how a check of what a verification needs came out.
type CheckResult struct {
	OK     bool   `json:"ok"`
	Exit   int    `json:"exit"`
	Output string `json:"output,omitempty"` // the last of it
}

// RunCheck runs a check right away and waits for it (at most CheckTimeout):
// it succeeds when what is checked is there.
func RunCheck(ctx context.Context, root, command string, env []string) CheckResult {
	return RunFor(ctx, root, command, env, CheckTimeout)
}

// RunFor runs a command and waits for it, at most limit.
func RunFor(ctx context.Context, root, command string, env []string, limit time.Duration) CheckResult {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var out tail
	cmd := exec.Command(shell[0], append(shell[1:], command)...)
	cmd.Dir, cmd.Env = root, env
	cmd.Stdout, cmd.Stderr = &out, &out
	prepare(cmd, command)
	if err := cmd.Start(); err != nil {
		return CheckResult{Exit: -1, Output: "無法啟動：" + err.Error()}
	}
	exited := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			killTree(cmd)
		case <-exited:
		}
	}()
	err := cmd.Wait()
	close(exited)
	res := CheckResult{OK: err == nil, Output: lastLines(out.String(), 2<<10)}
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		res.Exit = exit.ExitCode()
	case err != nil:
		res.Exit = -1
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		res.OK, res.Output = false, fmt.Sprintf("超過 %d 秒沒有結束", int(limit.Seconds()))
	}
	return res
}

// lastLines is the end of s, at most max bytes, starting at a line.
func lastLines(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	s = s[len(s)-max:]
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return strings.ToValidUTF8(s, "")
}

var shell = func() []string {
	if runtime.GOOS == "windows" {
		return []string{"cmd", "/C"}
	}
	return []string{"sh", "-c"}
}()

// tail keeps the last MaxOutput bytes written to it.
type tail struct {
	mu  sync.Mutex
	buf []byte
	cut bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - MaxOutput; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
		t.cut = true
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := readable(t.buf, t.cut)
	if t.cut {
		s = "…（前面的輸出省略）\n" + s
	}
	return s
}
