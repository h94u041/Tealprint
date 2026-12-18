package plan

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

// The planner reads no code, so a button it writes can wait on a port the
// program never listens on (twitchfuture listened on 3664; the button waited on
// 8080). Hints are the few places in the code that say where a program
// listens: only the expression itself is told, never the line around it or the
// file, and nothing is read from files that hold secrets by convention.

const (
	maxHints     = 20
	maxHintFiles = 4000
	maxHintSize  = 256 << 10
)

// hintRule finds one kind of expression; keep is the part that is told.
type hintRule struct {
	re   *regexp.Regexp
	keep int // submatch to tell; 0: all of it
}

var hintRules = []hintRule{
	// getenv("CHATBOSS_ADDR", ":3664"), os.Getenv("PORT")
	{re: regexp.MustCompile(`(?i)\bgetenv\(\s*"[A-Z0-9_]*(?:ADDR|PORT|HOST|LISTEN|URL_BASE|BASE_URL)[A-Z0-9_]*"(?:\s*,\s*"[^"]{0,40}")?\s*\)`)},
	// process.env.PORT || 3000
	{re: regexp.MustCompile(`process\.env\.[A-Z0-9_]*(?:PORT|HOST|ADDR)[A-Z0-9_]*(?:\s*(?:\|\||\?\?)\s*["']?[\w.:]{1,40}["']?)?`)},
	// os.environ.get("PORT", 5000)
	{re: regexp.MustCompile(`os\.environ(?:\.get\(|\[)\s*["'][A-Z0-9_]*(?:PORT|HOST|ADDR)[A-Z0-9_]*["'](?:\s*,\s*[^)\]]{1,30})?[)\]]`)},
	// http.ListenAndServe(":8080", …), app.listen(3000)
	{re: regexp.MustCompile(`\b(?:ListenAndServe(?:TLS)?|[Ll]isten)\(\s*(?:"[^"]{0,40}"|'[^']{0,40}'|[\w.]{1,40})`)},
	// Addr: ":3664", addr = "127.0.0.1:8080"
	{re: regexp.MustCompile(`(?i)\b(?:addr|address|listen)\s*[:=]\s*"[\w.\-\[\]]*:\d{2,5}"`)},
	// app.run(port=5000), uvicorn.run(app, port=8000)
	{re: regexp.MustCompile(`\b(?:run|serve)\([^)]{0,60}\bport\s*=\s*\d{2,5}`)},
	// port: 5173, PORT = 8000, "port": 3000
	{re: regexp.MustCompile(`(?i)["']?\b(?:server\.)?port["']?\s*[:=]\s*\d{2,5}\b`)},
	// --port 8080, -p 3000:3000
	{re: regexp.MustCompile(`--port[= ]\d{2,5}\b`)},
	// EXPOSE 8080
	{re: regexp.MustCompile(`^\s*EXPOSE\s+\d{2,5}`)},
	// http://localhost:3664/dev
	{re: regexp.MustCompile(`https?://(?:localhost|127\.0\.0\.1|0\.0\.0\.0):\d{2,5}[\w/\-.]{0,40}`)},
}

// envName finds the names a program reads from its environment: only the name is told.
var envName = regexp.MustCompile(`(?:(?i:\bgetenv\w*)\(\s*|\bLookupEnv\(\s*|process\.env\.|os\.environ(?:\.get\(|\[)\s*)["']?([A-Z][A-Z0-9_]{2,40})\b`)

// secretName: a name or file that may hold a secret is left out.
var secretName = regexp.MustCompile(`(?i)(key|secret|token|pass|pwd|credential|auth|cookie|session|private|cert|dsn|database_url|db_url)`)

var hintExts = map[string]bool{".go": true, ".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".mts": true, ".py": true, ".rb": true,
	".java": true, ".kt": true, ".rs": true, ".cs": true, ".php": true, ".toml": true, ".yml": true, ".yaml": true, ".json": true, ".ini": true, ".cfg": true}

var skipDirs = map[string]bool{"node_modules": true, "vendor": true, "dist": true, "build": true, "out": true, "target": true, "bin": true, "obj": true,
	"coverage": true, "testdata": true, "test": true, "tests": true, "__tests__": true, "fixtures": true, "migrations": true}

func hintFile(name string) bool {
	low := strings.ToLower(name)
	if strings.HasPrefix(low, ".") || secretName.MatchString(low) || strings.Contains(low, "lock") {
		return false
	}
	if strings.HasSuffix(low, "_test.go") || strings.Contains(low, ".test.") || strings.Contains(low, ".spec.") || low == "package.json" || low == "tsconfig.json" {
		return false
	}
	return hintExts[filepath.Ext(low)] || low == "dockerfile" || strings.HasPrefix(low, "dockerfile.")
}

// Hints is where the project's code says it listens, and the environment
// variables it reads: the expressions only, at most maxHints of them.
func Hints(root string) string {
	var lines []string
	seen := map[string]bool{}
	envs := map[string]bool{}
	files := 0
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || skipDirs[strings.ToLower(name)]) {
				return filepath.SkipDir
			}
			return nil
		}
		if len(lines) >= maxHints || files >= maxHintFiles {
			return filepath.SkipAll
		}
		if !d.Type().IsRegular() || !hintFile(name) {
			return nil
		}
		if info, err := d.Info(); err != nil || info.Size() > maxHintSize {
			return nil
		}
		files++
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for n := 1; sc.Scan(); n++ {
			text := sc.Text()
			if len(text) > 400 {
				continue // minified
			}
			for _, m := range envName.FindAllStringSubmatch(text, -1) {
				if !secretName.MatchString(m[1]) {
					envs[m[1]] = true
				}
			}
			for _, r := range hintRules {
				m := r.re.FindStringSubmatch(text)
				if m == nil {
					continue
				}
				expr := strings.TrimSpace(m[r.keep])
				if secretName.MatchString(expr) && !strings.Contains(strings.ToLower(expr), "port") {
					continue
				}
				if !seen[rel+expr] && len(lines) < maxHints {
					seen[rel+expr] = true
					lines = append(lines, fmt.Sprintf("- %s:%d　%s", rel, n, expr))
				}
				break
			}
		}
		return nil
	})
	if len(lines) == 0 && len(envs) == 0 {
		return ""
	}
	var b strings.Builder
	if len(lines) > 0 {
		b.WriteString("### 程式裡說它在哪裡聽的地方（只列那一段）\n")
		b.WriteString(strings.Join(lines, "\n"))
		b.WriteString("\n")
	}
	if len(envs) > 0 {
		names := make([]string, 0, len(envs))
		for n := range envs {
			names = append(names, n)
		}
		sort.Strings(names)
		if len(names) > 30 {
			names = names[:30]
		}
		fmt.Fprintf(&b, "### 程式讀的環境變數（只列名字）\n%s\n", strings.Join(names, "、"))
	}
	return b.String()
}

// Environment is where buttons and checks run, so their commands are written for it.
func Environment() string {
	if runtime.GOOS == "windows" {
		return strings.Join([]string{
			"- 作業系統：Windows。按鍵與 checks 的指令用 cmd.exe 執行（cmd /C 指令），工作目錄是專案資料夾（有 dir 時是那個資料夾）。",
			"- 設環境變數要寫 set \"名稱=值\" && 指令；不能寫「名稱=值 指令」或 export，cmd 會把「名稱=值」當成程式名稱，一開始就失敗。",
			"- 讀環境變數寫 %名稱%，不是 $名稱；引號用雙引號；路徑用 .\\ 不是 ./ 開頭的程式。",
			"- 沒有 rm、cp、mv、ls、cat、grep、which、sleep 這些指令；要用 cmd 的 del、copy、move、dir、type、findstr、where、timeout，或交給 npm、go 這些程式自己做。",
		}, "\n")
	}
	return "- 作業系統：" + runtime.GOOS + "。按鍵與 checks 的指令用 sh -c 執行，工作目錄是專案資料夾（有 dir 時是那個資料夾）。"
}
