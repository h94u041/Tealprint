package diagnose

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// What a program said when it failed. The lines are matched as the programs
// print them, in English and in the Chinese Windows prints; only the lines
// that matched are shown.

type outRule struct {
	check  string
	re     *regexp.Regexp
	status string
	title  string
	cause  func(m []string) string
	// many: keep up to this many matching lines (a compiler lists every error).
	many int
}

var outRules = []outRule{
	{check: "out.notfound", re: regexp.MustCompile(`'(.+?)' (?:不是內部或外部命令|is not recognized as an internal or external command)`), status: Bad, title: "找得到要執行的程式",
		cause: func(m []string) string {
			return fmt.Sprintf("cmd 找不到「%s」：它不是程式，或沒有安裝，或不在 PATH 裡。", m[1])
		}},
	{check: "out.notfound", re: regexp.MustCompile(`(?:^|\s)(\S+): (?:command not found|not found)\s*$`), status: Bad, title: "找得到要執行的程式",
		cause: func(m []string) string {
			return fmt.Sprintf("找不到「%s」：沒有安裝，或不在 PATH 裡。", m[1])
		}},
	{check: "out.port", re: regexp.MustCompile(`(?i)(only one usage of each socket address|address already in use|EADDRINUSE|通訊端位址.*只允許使用一次|一次只能用一個通訊端位址)`), status: Bad, title: "埠沒有被占用",
		cause: func([]string) string { return "程式要用的埠已經有別的程式在用，所以它起不來。" }},
	{check: "out.compile", re: regexp.MustCompile(`^(?:\.?[\\/])?[\w./\\-]+\.go:\d+:\d+: .+`), status: Bad, title: "程式編譯得過", many: 5,
		cause: func([]string) string { return "Go 編譯失敗：程式碼有錯，要改程式。" }},
	{check: "out.module", re: regexp.MustCompile(`(?i)(no required module provides package|cannot find package|go: cannot find main module|cannot find module '([^']+)'|MODULE_NOT_FOUND|ModuleNotFoundError: No module named '([^']+)')`), status: Bad, title: "依賴都裝好了",
		cause: func(m []string) string {
			name := m[2] + m[3]
			if name != "" {
				return fmt.Sprintf("找不到套件「%s」：還沒安裝依賴（例如 npm install、pip install、go mod download），或名字寫錯。", name)
			}
			return "找不到要用的套件：還沒安裝依賴，或路徑不對。"
		}},
	{check: "out.npm", re: regexp.MustCompile(`^npm (?:ERR!|error) (.+)`), status: Bad, title: "npm 沒有報錯", many: 3,
		cause: func([]string) string { return "npm 報錯了，看下面那幾行。" }},
	{check: "out.panic", re: regexp.MustCompile(`^(panic: .+|Traceback \(most recent call last\):|Unhandled exception.*|Exception in thread .+)`), status: Bad, title: "程式沒有當掉",
		cause: func([]string) string {
			return "程式執行到一半當掉了，看下面那一行和它之後的輸出。"
		}},
	{check: "out.denied", re: regexp.MustCompile(`(?i)(存取被拒|access is denied|permission denied|EACCES)`), status: Bad, title: "有權限",
		cause: func([]string) string {
			return "沒有權限：檔案被別的程式鎖住、在受保護的資料夾，或埠需要系統管理員。"
		}},
	{check: "out.path", re: regexp.MustCompile(`(?i)(系統找不到指定的(?:路徑|檔案)|the system cannot find the (?:path|file) specified|no such file or directory|ENOENT)`), status: Bad, title: "檔案與路徑存在",
		cause: func([]string) string {
			return "要用的檔案或資料夾不存在：路徑寫錯，或還沒產生。"
		}},
}

var lastError = regexp.MustCompile(`(?i)^(error|錯誤|fatal|致命)\b`)

// Output reads a run's output for the reasons it failed. Nothing matched:
// the last line that says it is an error, if any.
func Output(out string) []Finding {
	lines := strings.Split(strings.ReplaceAll(out, "\r", ""), "\n")
	var fs []Finding
	seen := map[string]int{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		for _, r := range outRules {
			m := r.re.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			if at, ok := seen[r.check]; ok {
				if len(fs[at].Lines) < max(r.many, 1) {
					fs[at].Lines = append(fs[at].Lines, Clip(line, 200))
				}
				break
			}
			for len(m) < 4 {
				m = append(m, "")
			}
			seen[r.check] = len(fs)
			fs = append(fs, Finding{Check: r.check, Title: r.title, Status: r.status, Cause: r.cause(m), Lines: []string{Clip(line, 200)}})
			break
		}
	}
	if len(fs) == 0 {
		for i := len(lines) - 1; i >= 0; i-- {
			if l := strings.TrimSpace(lines[i]); lastError.MatchString(l) {
				fs = append(fs, Finding{Check: "out.error", Title: "輸出裡沒有錯誤", Status: Warn, Cause: "程式說它出錯了，看這一行。", Lines: []string{Clip(l, 200)}})
				break
			}
		}
	}
	return fs
}

var (
	// A log line's own time and date are not ports (23 in 23:57:19).
	clockOrDate = regexp.MustCompile(`\b\d{1,2}:\d{2}(?::\d{2})?(?:[.,]\d+)?\b|\b\d{4}[/-]\d{1,2}[/-]\d{1,2}\b`)
	colonPort   = regexp.MustCompile(`:(\d{2,5})\b`)
	wordPort    = regexp.MustCompile(`(?i)\bport\s*:?\s*(\d{2,5})\b`)
)

// PortIn is the port a line names ("listen tcp :3664: bind: …" is 3664); 0 when none.
func PortIn(line string) int {
	line = clockOrDate.ReplaceAllString(line, " ")
	for _, re := range []*regexp.Regexp{colonPort, wordPort} {
		for _, m := range re.FindAllStringSubmatchIndex(line, -1) {
			// 127 in 127.0.0.1 is an address, not a port.
			if m[3] < len(line) && line[m[3]] == '.' {
				continue
			}
			if n, err := strconv.Atoi(line[m[2]:m[3]]); err == nil && n > 0 && n < 65536 {
				return n
			}
		}
	}
	return 0
}

var listenSaid = regexp.MustCompile(`(?i)(?:listen\w*|監聽|serving)\D{0,40}?(?:https?://[\w.\-\[\]]+:|[\s:])(\d{2,5})\b|https?://(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1?\]):(\d{2,5})`)

// SaidPorts are the ports a program said it listens on, in the order it said them.
func SaidPorts(out string) []int {
	var ports []int
	seen := map[int]bool{}
	for _, m := range listenSaid.FindAllStringSubmatch(out, -1) {
		s := m[1] + m[2]
		if n, err := strconv.Atoi(s); err == nil && n > 0 && n < 65536 && !seen[n] {
			seen[n] = true
			ports = append(ports, n)
		}
	}
	return ports
}
