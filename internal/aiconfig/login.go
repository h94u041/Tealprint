package aiconfig

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"tealprint/capabilities/llm/codexcli"
	"tealprint/capabilities/llm/geminicli"
	"tealprint/internal/api"
	"tealprint/internal/llm"
)

// Signing in to a model account on the web (item 1b). Every login is the
// service's own: Claude through `claude auth login`, ChatGPT through
// `codex login`, Google through the Gemini CLI, OpenRouter through its OAuth
// (PKCE) page. TealPrint never stands in for another product's login; it
// starts theirs, waits, and adds the service as a model when it is done.

// Login is one account and where it stands.
type Login struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	Installed bool   `json:"installed"`
	LoggedIn  bool   `json:"loggedIn"`
	// Added: a model that uses this login is in the list.
	Added bool `json:"added"`
	// Running: a login is waiting for the browser.
	Running bool   `json:"running"`
	Install string `json:"install,omitempty"`
	Note    string `json:"note,omitempty"`
	Error   string `json:"error,omitempty"`
}

// The providers the logins add.
var loginProviders = map[string]llm.ProviderSettings{
	"claude":     {Name: "claude-code", Kind: "anthropic", Auth: llm.AuthClaudeLogin},
	"codex":      {Name: "chatgpt", Kind: llm.KindCodexCLI},
	"gemini":     {Name: "gemini-cli", Kind: llm.KindGeminiCLI, Auth: llm.AuthLocal},
	"openrouter": {Name: "openrouter", Kind: "openai-compatible", BaseURL: "https://openrouter.ai/api/v1", Model: "anthropic/claude-opus-5.5"},
}

type logins struct {
	g       *llm.Gateway
	mu      sync.Mutex
	running map[string]bool
	errs    map[string]string
	pkce    map[string]string // OpenRouter state -> code verifier
}

func mountLogins(s *api.Server, g *llm.Gateway) {
	l := &logins{g: g, running: map[string]bool{}, errs: map[string]string{}, pkce: map[string]string{}}
	sharedLogins.Store(l)
	s.Handle("GET /v1/settings/llm/logins", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		api.WriteJSON(w, http.StatusOK, l.list(r.Context()))
	})
	s.Handle("POST /v1/settings/llm/logins/{name}", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		out, err := l.start(r.PathValue("name"), "http://"+r.Host)
		if err != nil {
			api.WriteError(w, http.StatusBadRequest, err)
			return
		}
		api.WriteJSON(w, http.StatusOK, out)
	})
	// The browser comes back here from OpenRouter: no token, the state is the check.
	s.Handle("GET /v1/oauth/openrouter/callback", api.Callback, l.openRouterBack)
}

func (l *logins) added(name string) bool {
	want := loginProviders[name]
	for _, p := range l.g.View().Providers {
		if p.Kind == want.Kind && p.Auth == want.Auth && (name != "openrouter" || p.BaseURL == want.BaseURL && p.HasKey) {
			return true
		}
	}
	return false
}

// add puts the login's service in the model list, once.
func (l *logins) add(name string, key *string) error {
	if l.added(name) && key == nil {
		return nil
	}
	ps := loginProviders[name]
	if err := l.g.PutProvider(ps, key); err != nil {
		return err
	}
	if l.g.View().Default == "" {
		return l.g.SetDefault(ps.Name)
	}
	return nil
}

func (l *logins) list(ctx context.Context) []Login {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	l.mu.Lock()
	running, errs := map[string]bool{}, map[string]string{}
	for k, v := range l.running {
		running[k] = v
	}
	for k, v := range l.errs {
		errs[k] = v
	}
	l.mu.Unlock()

	claude := Login{Name: "claude", Label: "Claude（訂閱）", Install: "npm install -g @anthropic-ai/claude-code", Note: "用 Claude Code 的登入；Pro、Max 方案"}
	if bin, err := claudeBin(); err == nil {
		claude.Installed = true
		out, _ := hidden(ctx, bin, "auth", "status", "--json").Output()
		var st struct {
			LoggedIn bool `json:"loggedIn"`
		}
		_ = json.Unmarshal(jsonPart(out), &st)
		claude.LoggedIn = st.LoggedIn
	}
	codex := Login{Name: "codex", Label: "ChatGPT（訂閱）", Install: "npm install -g @openai/codex", Note: "用 Codex CLI 的 ChatGPT 登入；Plus、Pro 方案；能規劃與回答，不能施工"}
	if bin, err := codexcli.Find(); err == nil {
		codex.Installed = true
		out, err := hidden(ctx, bin, "login", "status").CombinedOutput()
		codex.LoggedIn = err == nil && !strings.Contains(strings.ToLower(string(out)), "not logged in")
	}
	gemini := Login{Name: "gemini", Label: "Google（Gemini）", Install: "npm install -g @google/gemini-cli", Note: "用 Gemini CLI 的 Google 登入；能規劃與回答，不能施工"}
	if _, err := geminicli.Find(); err == nil {
		gemini.Installed = true
		if home, err := os.UserHomeDir(); err == nil {
			_, err := os.Stat(filepath.Join(home, ".gemini", "oauth_creds.json"))
			gemini.LoggedIn = err == nil
		}
	}
	router := Login{Name: "openrouter", Label: "OpenRouter", Installed: true, Note: "在 OpenRouter 網頁登入，自動產生 key；一個 key 用多家模型"}
	router.LoggedIn = l.added("openrouter")

	out := []Login{claude, codex, gemini, router}
	for i := range out {
		n := out[i].Name
		out[i].Running, out[i].Error = running[n], errs[n]
		out[i].Added = l.added(n)
	}
	return out
}

// started is what the screen does next: open the page, or look at the window.
type started struct {
	URL     string `json:"url,omitempty"`
	Message string `json:"message"`
}

func (l *logins) start(name, base string) (started, error) {
	if _, ok := loginProviders[name]; !ok {
		return started{}, fmt.Errorf("沒有「%s」這種登入", name)
	}
	l.mu.Lock()
	if l.running[name] && name != "openrouter" {
		l.mu.Unlock()
		return started{}, errors.New("這個登入已經在等瀏覽器了")
	}
	delete(l.errs, name)
	l.mu.Unlock()

	// Signed in already (outside TealPrint, or in the Gemini window): only add it.
	if name != "openrouter" {
		for _, x := range l.list(context.Background()) {
			if x.Name == name && x.LoggedIn {
				if err := l.add(name, nil); err != nil {
					return started{}, err
				}
				return started{Message: "已登入，已加入模型清單"}, nil
			}
		}
	}

	switch name {
	case "claude", "codex":
		var bin string
		var err error
		var args []string
		if name == "claude" {
			bin, err = claudeBin()
			args = []string{"auth", "login", "--claudeai"}
		} else {
			bin, err = codexcli.Find()
			args = []string{"login"}
		}
		if err != nil {
			return started{}, err
		}
		return l.runLogin(name, bin, args)
	case "gemini":
		bin, err := geminicli.Find()
		if err != nil {
			return started{}, err
		}
		// The Gemini CLI signs in from its own screen: a window of its own.
		if err := openConsole(bin); err != nil {
			return started{}, err
		}
		return started{Message: "已開啟 Gemini CLI 的視窗：選「Login with Google」，在瀏覽器登入後關掉那個視窗即可"}, nil
	default:
		return l.openRouterStart(base)
	}
}

var urlIn = regexp.MustCompile(`https://\S+`)

// runLogin runs a CLI's own login, which opens the browser itself; the page's
// address is also given back, in case the browser did not open.
func (l *logins) runLogin(name, bin string, args []string) (started, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	cmd := hidden(ctx, bin, args...)
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		cancel()
		return started{}, err
	}
	l.mu.Lock()
	l.running[name] = true
	l.mu.Unlock()
	found := make(chan string, 1)
	var tail bytes.Buffer
	go func() {
		sc := bufio.NewScanner(pr)
		sent := false
		for sc.Scan() {
			line := sc.Text()
			if tail.Len() < 4000 {
				tail.WriteString(line + "\n")
			}
			if u := urlIn.FindString(line); u != "" && !sent {
				found <- strings.TrimRight(u, ".,)")
				sent = true
			}
		}
	}()
	go func() {
		defer cancel()
		err := cmd.Wait()
		pw.Close()
		l.mu.Lock()
		delete(l.running, name)
		l.mu.Unlock()
		if err == nil {
			err = l.add(name, nil)
		}
		if err != nil {
			l.mu.Lock()
			l.errs[name] = strings.TrimSpace(fmt.Sprintf("登入沒有完成：%v %s", err, lastLines(tail.String(), 3)))
			l.mu.Unlock()
		}
	}()
	select {
	case u := <-found:
		return started{URL: u, Message: "請在瀏覽器完成登入；完成後這裡會自動變成已登入"}, nil
	case <-time.After(6 * time.Second):
		return started{Message: "已開始登入：請在跳出的瀏覽器頁面完成"}, nil
	}
}

// openRouterStart is OpenRouter's OAuth with PKCE: the key comes back to the
// core, never through the screen.
func (l *logins) openRouterStart(base string) (started, error) {
	verifier, state := random(32), random(16)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	l.mu.Lock()
	l.pkce[state] = verifier
	l.running["openrouter"] = true
	l.mu.Unlock()
	back := base + "/v1/oauth/openrouter/callback?state=" + state
	u := "https://openrouter.ai/auth?" + url.Values{"callback_url": {back}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}.Encode()
	return started{URL: u, Message: "請在 OpenRouter 頁面登入並允許；完成後 key 會自動存好"}, nil
}

func (l *logins) openRouterBack(w http.ResponseWriter, r *http.Request) {
	state, code := r.URL.Query().Get("state"), r.URL.Query().Get("code")
	l.mu.Lock()
	verifier, ok := l.pkce[state]
	delete(l.pkce, state)
	delete(l.running, "openrouter")
	l.mu.Unlock()
	page := func(status int, text string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>TealPrint</title><body style="font:16px system-ui;padding:40px">%s</body>`, text)
	}
	if !ok || code == "" {
		page(http.StatusBadRequest, "這個登入連結已經用過或不是 TealPrint 開的；請回 TealPrint 再按一次登入。")
		return
	}
	key, err := openRouterKey(r.Context(), code, verifier)
	if err == nil {
		err = l.add("openrouter", &key)
	}
	if err != nil {
		l.mu.Lock()
		l.errs["openrouter"] = "登入沒有完成：" + err.Error()
		l.mu.Unlock()
		page(http.StatusBadGateway, "沒有拿到 OpenRouter 的 key："+htmlEscape(err.Error()))
		return
	}
	page(http.StatusOK, "OpenRouter 已登入，key 已加密存在這台電腦。可以關掉這個分頁回到 TealPrint。")
}

// openRouterURL is where codes become keys (a variable for tests).
var openRouterURL = "https://openrouter.ai/api/v1/auth/keys"

func openRouterKey(ctx context.Context, code, verifier string) (string, error) {
	body, _ := json.Marshal(map[string]string{"code": code, "code_verifier": verifier, "code_challenge_method": "S256"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, openRouterURL, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil || resp.StatusCode != http.StatusOK || out.Key == "" {
		return "", fmt.Errorf("OpenRouter 回應 %d", resp.StatusCode)
	}
	return out.Key, nil
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// claudeBin is the Claude Code the core uses: TEALPRINT_CLAUDE, else the PATH.
func claudeBin() (string, error) {
	if p := os.Getenv("TEALPRINT_CLAUDE"); p != "" {
		return p, nil
	}
	for _, name := range []string{"claude", "claude.exe", "claude.cmd"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("找不到 Claude Code（claude）；請先安裝：npm install -g @anthropic-ai/claude-code")
}

// openConsole runs a program in a window of its own, for a login that needs its screen.
func openConsole(bin string) error {
	if runtime.GOOS == "windows" {
		return exec.Command("cmd", "/c", "start", "TealPrint 登入", "cmd", "/k", bin).Start()
	}
	return fmt.Errorf("請在終端機執行 %s 並登入", bin)
}

func jsonPart(b []byte) []byte {
	if i := bytes.IndexByte(b, '{'); i >= 0 {
		return b[i:]
	}
	return b
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " ")
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}
