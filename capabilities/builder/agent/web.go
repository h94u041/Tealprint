package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"tealprint/internal/build"
	"tealprint/internal/llm"
)

// What Claude Code can do that the built-in builder could not (item 2b):
// read a web page, search the web, and send a helper (a subagent) to look
// into something while it keeps its own context small. Going on the network
// is a command like any other: the hands rules decide, and by default they ask.

var webTools = []llm.Tool{
	{Name: "web_fetch", Description: "讀一個網頁（文件、API 說明、錯誤訊息的解法），回傳去掉標記的文字。會連到網路，TealPrint 可能先問使用者。",
		Schema: schema([]string{"url"}, map[string]any{"url": str("http 或 https 網址")})},
	{Name: "web_search", Description: "在網路上搜尋，回傳前幾筆結果的標題、網址與摘要；要看內容再用 web_fetch。會連到網路，TealPrint 可能先問使用者。",
		Schema: schema([]string{"query"}, map[string]any{"query": str("搜尋的字詞")})},
	{Name: "task", Description: "派一個子代理去查一件事（讀程式碼、搜尋、查網路），它只能讀不能改，查完回報結論。適合要讀很多檔案才能回答的問題：結論回來，你的上下文不會被塞滿。",
		Schema: schema([]string{"description", "prompt"}, map[string]any{
			"description": str("三到八個字說明這件事（給使用者看）"),
			"prompt":      str("交代子代理的事：要查什麼、回報什麼；它看不到你的對話，要寫清楚"),
		})},
}

// searchURL is where web_search asks (a variable for tests): DuckDuckGo's
// page without scripts, which needs no key.
var searchURL = "https://html.duckduckgo.com/html/"

var webClient = &http.Client{Timeout: 25 * time.Second}

const pageLimit = 20000 // characters of a page given back

func (w *workspace) webFetch(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		URL string `json:"url"`
	}
	json.Unmarshal(input, &in)
	u, err := url.Parse(strings.TrimSpace(in.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("不是 http 或 https 網址：%q", in.URL)
	}
	if p := w.allow(ctx, "curl "+u.String()); !p.OK {
		return "", fmt.Errorf("TealPrint 不允許：%s", p.Reason)
	}
	body, kind, err := get(ctx, u.String())
	if err != nil {
		return "", err
	}
	text := body
	if strings.Contains(kind, "html") || strings.HasPrefix(strings.TrimSpace(body), "<") {
		text = pageText(body)
	}
	return fmt.Sprintf("%s\n\n%s", u.String(), cut(text, pageLimit)), nil
}

func (w *workspace) webSearch(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Query string `json:"query"`
	}
	json.Unmarshal(input, &in)
	q := strings.TrimSpace(in.Query)
	if q == "" {
		return "", fmt.Errorf("搜尋的字詞是空的")
	}
	target := searchURL + "?" + url.Values{"q": {q}}.Encode()
	if p := w.allow(ctx, "curl "+target); !p.OK {
		return "", fmt.Errorf("TealPrint 不允許：%s", p.Reason)
	}
	body, _, err := get(ctx, target)
	if err != nil {
		return "", err
	}
	results := searchResults(body)
	if len(results) == 0 {
		return "沒有找到結果（或搜尋服務沒有回應）；可以換個字詞，或直接 web_fetch 已知的文件網址。", nil
	}
	var b strings.Builder
	for i, r := range results {
		fmt.Fprintf(&b, "%d. %s\n   %s\n   %s\n", i+1, r.title, r.url, r.snippet)
	}
	return b.String(), nil
}

func get(ctx context.Context, target string) (body, kind string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (TealPrint builder)")
	req.Header.Set("Accept-Language", "zh-TW,zh;q=0.9,en;q=0.8")
	resp, err := webClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", "", err
	}
	if resp.StatusCode >= 400 {
		return "", "", fmt.Errorf("%s 回應 %d", target, resp.StatusCode)
	}
	return string(raw), resp.Header.Get("Content-Type"), nil
}

var (
	dropped    = regexp.MustCompile(`(?is)<(script|style|noscript|svg|head)\b.*?</(script|style|noscript|svg|head)>`)
	breaks     = regexp.MustCompile(`(?i)<(br|/p|/div|/li|/h[1-6]|/tr|/pre|/section|/article)\b[^>]*>`)
	tags       = regexp.MustCompile(`(?s)<[^>]+>`)
	blankLines = regexp.MustCompile(`\n\s*\n\s*\n+`)
	spaces     = regexp.MustCompile(`[ \t\r\f\v]+`)
)

// pageText is what a page says, without its markup.
func pageText(page string) string {
	s := dropped.ReplaceAllString(page, "")
	s = breaks.ReplaceAllString(s, "\n")
	s = tags.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = spaces.ReplaceAllString(s, " ")
	s = blankLines.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

type result struct{ title, url, snippet string }

var (
	resultLink    = regexp.MustCompile(`(?s)<a[^>]*class="result__a"[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	resultSnippet = regexp.MustCompile(`(?s)class="result__snippet"[^>]*>(.*?)</a>`)
)

// searchResults reads DuckDuckGo's page: the links (unwrapped from its
// redirect) with their snippets.
func searchResults(page string) []result {
	links := resultLink.FindAllStringSubmatch(page, 8)
	snippets := resultSnippet.FindAllStringSubmatch(page, 8)
	var out []result
	for i, m := range links {
		href := html.UnescapeString(m[1])
		if u, err := url.Parse(href); err == nil {
			if real := u.Query().Get("uddg"); real != "" {
				href = real
			}
		}
		r := result{title: pageText(m[2]), url: href}
		if i < len(snippets) {
			r.snippet = pageText(snippets[i][1])
		}
		out = append(out, r)
	}
	return out
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "\n…（後面省略）"
	}
	return s
}

// helperTools are what a subagent may use: reading only.
var helperTools = func() []llm.Tool {
	var out []llm.Tool
	for _, t := range append(append([]llm.Tool(nil), localTools...), webTools...) {
		switch t.Name {
		case "list_files", "read_file", "search", "web_fetch", "web_search":
			out = append(out, t)
		}
	}
	out = append(out, llm.Tool{Name: "report", Description: "查完時呼叫：回報結論（給派你來的施工者看）。呼叫後就結束。",
		Schema: schema([]string{"conclusion"}, map[string]any{"conclusion": str("結論：找到什麼、在哪些檔案與行、還有什麼不確定")})})
	return out
}()

const helperSystem = `你是 TealPrint 施工者派出的子代理，只負責查一件事並回報。
- 你只能讀：list_files、read_file、search，以及 web_fetch、web_search（會連網路，TealPrint 可能先問使用者）。
- 不要猜：說出你看到的檔案與行號；查不到就說查不到。
- 查完呼叫 report 回報結論，寫得精簡，讓施工者不必再讀一次就能動手。`

const helperTurns = 25

// task runs a subagent: its own short conversation, reading only, and only
// its conclusion comes back to the builder.
func (b *Builder) task(ctx context.Context, w *workspace, input json.RawMessage, on func(build.Action)) (string, error) {
	var in struct {
		Description string `json:"description"`
		Prompt      string `json:"prompt"`
	}
	json.Unmarshal(input, &in)
	if strings.TrimSpace(in.Prompt) == "" {
		return "", fmt.Errorf("要交代子代理做什麼（prompt）")
	}
	label := "子代理「" + strings.TrimSpace(in.Description) + "」"
	msgs := []llm.Message{{Role: "user", Text: in.Prompt}}
	for turn := 0; turn < helperTurns; turn++ {
		resp, err := b.LLM.Complete(ctx, llm.Request{Task: llm.TaskBuild, System: helperSystem, Messages: msgs, Tools: helperTools, MaxTokens: 8000, Effort: "medium"})
		if err != nil {
			return "", err
		}
		u := resp.Usage
		on(build.Action{Kind: "usage", Usage: &u, Model: resp.Model, Billing: resp.Billing})
		msgs = append(msgs, llm.Message{Role: "assistant", Text: resp.Text, ToolCalls: resp.ToolCalls, Native: resp.Native})
		if len(resp.ToolCalls) == 0 {
			return label + "回報：\n" + strings.TrimSpace(resp.Text), nil
		}
		var results []llm.ToolResult
		for _, call := range resp.ToolCalls {
			if call.Name == "report" {
				var r struct {
					Conclusion string `json:"conclusion"`
				}
				json.Unmarshal(call.Input, &r)
				return label + "回報：\n" + strings.TrimSpace(r.Conclusion), nil
			}
			on(build.Action{Kind: "tool", Tool: call.Name, Summary: label + "：" + describe(call)})
			var out string
			switch call.Name {
			case "web_fetch":
				out, err = w.webFetch(ctx, call.Input)
			case "web_search":
				out, err = w.webSearch(ctx, call.Input)
			case "list_files", "read_file", "search":
				out, err = w.run(ctx, call.Name, call.Input)
			default:
				err = fmt.Errorf("子代理只能讀，不能用 %s", call.Name)
			}
			if err != nil {
				results = append(results, llm.ToolResult{CallID: call.ID, Content: err.Error(), IsError: true})
				continue
			}
			results = append(results, llm.ToolResult{CallID: call.ID, Content: out})
		}
		msgs = append(msgs, llm.Message{Role: "user", Results: results})
	}
	return label + fmt.Sprintf("超過 %d 回合還沒查完，已停止；請把問題切小一點再派。", helperTurns), nil
}
