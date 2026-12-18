package aiconfig

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"tealprint/internal/api"
	"tealprint/internal/diagnose"
	"tealprint/internal/llm"
)

// sharedLogins is the logins the routes use, so a check sees a login in progress.
var sharedLogins atomic.Pointer[logins]

// reach is how a host is tried; tests replace it.
var reach = diagnose.Reach

// Diagnose checks what calling an AI needs on this computer: which service is
// used, whether the program that calls it for you is installed and signed in,
// whether its host can be reached. Nothing is sent to the service and nothing
// is paid for.
func Diagnose(g *llm.Gateway) func(ctx context.Context) []diagnose.Finding {
	return func(ctx context.Context) []diagnose.Finding {
		l := sharedLogins.Load()
		if l == nil {
			l = &logins{g: g, running: map[string]bool{}, errs: map[string]string{}, pkce: map[string]string{}}
		}
		return checkAI(ctx, g.View(), l.list(ctx))
	}
}

func mountDiagnose(s *api.Server, g *llm.Gateway) {
	check := Diagnose(g)
	s.Handle("POST /v1/diagnose/ai", api.UserOnly, func(w http.ResponseWriter, r *http.Request) {
		rep := diagnose.New("ai", "", "呼叫 AI")
		rep.Add(check(r.Context())...)
		api.WriteJSON(w, http.StatusOK, rep.Done())
	})
}

// How a service is reached.
const (
	viaClaude = "claude" // Claude Code with its own sign-in
	viaToken  = "token"  // Claude Code with a subscription token kept here
	viaCodex  = "codex"
	viaGemini = "gemini"
	viaKey    = "key" // an API key
)

func viaOf(p llm.ProviderView) string {
	switch {
	case p.Kind == llm.KindCodexCLI:
		return viaCodex
	case p.Kind == llm.KindGeminiCLI:
		return viaGemini
	case p.Auth == llm.AuthClaudeLogin || p.Kind == llm.KindClaudeCode && p.Auth != llm.AuthSubscription:
		return viaClaude
	case p.Auth == llm.AuthSubscription:
		return viaToken
	}
	return viaKey
}

func hostOf(p llm.ProviderView) string {
	if p.BaseURL != "" {
		if u, err := url.Parse(p.BaseURL); err == nil && u.Hostname() != "" {
			return u.Host
		}
	}
	switch {
	case p.Kind == llm.KindCodexCLI:
		return "chatgpt.com"
	case p.Kind == llm.KindGeminiCLI || p.Kind == "gemini" || p.Kind == "google":
		return "generativelanguage.googleapis.com"
	case p.Kind == "openai":
		return "api.openai.com"
	case p.Kind == "anthropic" || p.Kind == llm.KindClaudeCode:
		return "api.anthropic.com"
	}
	return ""
}

func labelOf(v llm.View, p llm.ProviderView) string {
	for _, s := range v.Services {
		if s.Name == p.Service && s.Label != "" {
			return s.Label
		}
	}
	return p.Name
}

// used are the services something is sent to: the default and every route's.
func used(v llm.View) []llm.ProviderView {
	names := []string{}
	if v.Default != "" {
		names = append(names, v.Default)
	}
	for _, t := range v.Tasks {
		if r, ok := v.Routes[t]; ok && r.Provider != "" {
			names = append(names, r.Provider)
		}
	}
	var out []llm.ProviderView
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			continue
		}
		seen[n] = true
		for _, p := range v.Providers {
			if p.Name == n {
				out = append(out, p)
			}
		}
	}
	return out
}

func checkAI(ctx context.Context, v llm.View, ls []Login) []diagnose.Finding {
	var fs []diagnose.Finding
	settings := diagnose.Fix{Label: "開啟 AI 設定", Says: "打開設定的 AI 模型分頁", Kind: diagnose.FixGo, Args: map[string]string{"to": "settings"}}
	ps := used(v)
	if len(ps) == 0 {
		return append(fs, diagnose.Finding{Check: "ai.default", Title: "選好了 AI 服務", Status: diagnose.Bad,
			Cause: "還沒有選要用哪個 AI 服務，規劃和施工都叫不到 AI。", Fixes: []diagnose.Fix{settings}})
	}
	login := map[string]Login{}
	for _, l := range ls {
		login[l.Name] = l
	}
	hosts := map[string]bool{}
	for _, p := range ps {
		label := labelOf(v, p)
		via := viaOf(p)
		how := map[string]string{viaClaude: "透過這台電腦的 Claude Code 與它的登入（訂閱）", viaToken: "透過 Claude Code 與存在 TealPrint 的訂閱 token", viaCodex: "透過這台電腦的 Codex CLI 與它的登入", viaGemini: "透過這台電腦的 Gemini CLI 與它的登入", viaKey: "用 API key"}[via]
		fs = append(fs, diagnose.Finding{Check: "ai.service." + p.Name, Title: "用哪個 AI 服務", Status: diagnose.Info, Seen: fmt.Sprintf("%s（%s）", label, how)})
		switch via {
		case viaClaude, viaToken, viaCodex, viaGemini:
			name := map[string]string{viaClaude: "claude", viaToken: "claude", viaCodex: "codex", viaGemini: "gemini"}[via]
			l := login[name]
			program := map[string]string{"claude": "Claude Code", "codex": "Codex CLI", "gemini": "Gemini CLI"}[name]
			if !l.Installed {
				f := diagnose.Finding{Check: "ai.installed." + name, Title: program + " 已安裝", Status: diagnose.Bad,
					Cause: fmt.Sprintf("這台電腦找不到 %s，TealPrint 要透過它呼叫 AI。", program)}
				if l.Install != "" {
					f.Fixes = []diagnose.Fix{{Label: "複製安裝指令", Says: "複製「" + l.Install + "」，貼到終端機執行", Kind: diagnose.FixCopy, Args: map[string]string{"text": l.Install}}}
				}
				fs = append(fs, f)
				continue
			}
			seen := "已安裝"
			if name == "claude" {
				if bin, err := claudeBin(); err == nil {
					seen = "已安裝：" + bin
					if out, err := versionOf(ctx, bin); err == nil {
						seen += "（" + out + "）"
					}
				}
			}
			fs = append(fs, diagnose.Finding{Check: "ai.installed." + name, Title: program + " 已安裝", Status: diagnose.OK, Seen: seen})
			switch {
			case via == viaToken:
				if !p.HasKey {
					fs = append(fs, diagnose.Finding{Check: "ai.token", Title: "訂閱 token 存好了", Status: diagnose.Bad,
						Cause: "選了用訂閱 token，但 TealPrint 裡沒有 token。", Fixes: []diagnose.Fix{settings}})
				} else {
					fs = append(fs, diagnose.Finding{Check: "ai.token", Title: "訂閱 token 存好了", Status: diagnose.OK})
				}
			case l.Running:
				fs = append(fs, diagnose.Finding{Check: "ai.login." + name, Title: program + " 已登入", Status: diagnose.Warn,
					Cause: "登入正在等瀏覽器：在瀏覽器完成登入後再查一次。"})
			case !l.LoggedIn:
				f := diagnose.Finding{Check: "ai.login." + name, Title: program + " 已登入", Status: diagnose.Bad,
					Cause: fmt.Sprintf("%s 還沒登入（或登入過期了），TealPrint 透過它呼叫的 AI 都會失敗。這和 API key 無關。", program)}
				if l.Error != "" {
					f.Lines = []string{diagnose.Clip(l.Error, 200)}
				}
				f.Fixes = []diagnose.Fix{{Label: "登入 " + program, Says: "開始 " + program + " 的登入，瀏覽器會打開登入頁", Kind: diagnose.FixLogin, Args: map[string]string{"name": name}}}
				fs = append(fs, f)
			default:
				fs = append(fs, diagnose.Finding{Check: "ai.login." + name, Title: program + " 已登入", Status: diagnose.OK})
			}
		default:
			if !p.HasKey && !strings.HasPrefix(hostOf(p), "localhost") && !strings.HasPrefix(hostOf(p), "127.0.0.1") {
				fs = append(fs, diagnose.Finding{Check: "ai.key." + p.Name, Title: label + " 有 API key", Status: diagnose.Bad,
					Cause: "這個服務要 API key，但還沒貼上。", Fixes: []diagnose.Fix{settings}})
			} else {
				fs = append(fs, diagnose.Finding{Check: "ai.key." + p.Name, Title: label + " 有 API key", Status: diagnose.OK, Seen: "已存（TealPrint 不會顯示 key）"})
			}
		}
		if h := hostOf(p); h != "" && !hosts[h] {
			hosts[h] = true
			fs = append(fs, reachFinding(ctx, h))
		}
	}
	return fs
}

func reachFinding(ctx context.Context, host string) diagnose.Finding {
	name := host
	if h, _, ok := strings.Cut(host, ":"); ok {
		name = h
	}
	f := diagnose.Finding{Check: "ai.reach." + host, Title: "連得到 " + name, Status: diagnose.OK}
	what := ""
	if strings.Contains(host, ":") || name == "localhost" || name == "127.0.0.1" {
		a := diagnose.Ask(ctx, "http://"+host)
		what = a.Dial
	} else {
		what = reach(ctx, name)
	}
	switch what {
	case "":
		return f
	case "dns":
		f.Cause = "查不到 " + name + " 的位址（DNS）：網路斷了，或 DNS 有問題。"
	case "timeout":
		f.Cause = "連 " + name + " 逾時：網路斷了、太慢，或被防火牆／代理擋住。"
	case "refused":
		f.Cause = name + " 拒絕連線：本機的服務沒有開，或位址不對。"
	default:
		f.Cause = "連不到 " + name + "。"
		f.Lines = []string{diagnose.Clip(what, 200)}
	}
	f.Status = diagnose.Bad
	return f
}

func versionOf(ctx context.Context, bin string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := hidden(ctx, bin, "--version").Output()
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return diagnose.Clip(line, 60), nil
}
