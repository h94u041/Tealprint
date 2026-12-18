package diagnose

import (
	"fmt"
	"regexp"
	"strings"
)

// Buttons run their command in cmd.exe on Windows (sh elsewhere). Commands
// written for sh, as an AI that learned on Linux tends to write them, are what
// cmd will not take: these checks name them and, when the way to write it for
// cmd is certain, give the command written that way.

var cmdBuiltins = map[string]bool{}

func init() {
	for _, w := range strings.Fields("assoc break call cd chdir cls color copy date del dir echo endlocal erase exit for ftype goto if md mkdir mklink move path pause popd prompt pushd rd rem ren rename rmdir set setlocal shift start time title type ver verify vol") {
		cmdBuiltins[w] = true
	}
}

// What a tool from sh is called in cmd.
var cmdFor = map[string]string{
	"rm": "del（資料夾用 rmdir /s /q）", "cp": "copy（資料夾用 xcopy /e /i）", "mv": "move", "ls": "dir", "cat": "type",
	"grep": "findstr", "which": "where", "touch": "type nul > 檔名", "sleep": "timeout /t 秒數", "export": "set",
	"open": "start", "pwd": "cd", "clear": "cls", "chmod": "（Windows 不需要）", "source": "call",
}

// Programs that run a command line of their own: what follows is theirs, not cmd's.
var delegates = map[string]bool{"powershell": true, "powershell.exe": true, "pwsh": true, "pwsh.exe": true, "bash": true, "bash.exe": true, "sh": true, "wsl": true, "wsl.exe": true, "cmd": true, "cmd.exe": true}

var (
	assign   = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)=(.*)$`)
	dollar   = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?`)
	subshell = regexp.MustCompile(`\$\(`)
	single   = regexp.MustCompile(`(^|\s)'([^'"]*)'(\s|$)`)
	bareSet  = regexp.MustCompile(`(?i)^set\s+([A-Za-z_][A-Za-z0-9_]*)=([^"]*)$`)
)

// part is one command of a line, and what joins it to the next.
type part struct {
	text string
	sep  string
}

// split cuts a line at && || & | outside double quotes.
func split(line string) []part {
	var parts []part
	var cur strings.Builder
	quoted := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == '"' {
			quoted = !quoted
		}
		// 2>&1 and ^& are not joints.
		redirect := i > 0 && (line[i-1] == '>' || line[i-1] == '<' || line[i-1] == '^')
		if !quoted && !redirect && (c == '&' || c == '|') {
			sep := string(c)
			if i+1 < len(line) && line[i+1] == c {
				sep += string(c)
				i++
			}
			parts = append(parts, part{text: strings.TrimSpace(cur.String()), sep: sep})
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	return append(parts, part{text: strings.TrimSpace(cur.String())})
}

func join(parts []part) string {
	var b strings.Builder
	for i, p := range parts {
		b.WriteString(p.text)
		if p.sep != "" && i < len(parts)-1 {
			b.WriteString(" " + p.sep + " ")
		}
	}
	return b.String()
}

// words splits on spaces, keeping double-quoted words whole.
func words(s string) []string {
	var out []string
	var cur strings.Builder
	quoted := false
	for _, c := range s {
		switch {
		case c == '"':
			quoted = !quoted
			cur.WriteRune(c)
		case (c == ' ' || c == '\t') && !quoted:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(c)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '\'' && s[len(s)-1] == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}

// program is the first word of a command: what cmd runs.
func program(text string) string {
	w := words(text)
	if len(w) == 0 {
		return ""
	}
	return unquote(w[0])
}

// Syntax checks a button's command for the shell it runs in. found says
// whether a program can be run from the project's folder. fixed is the
// command written for that shell, "" when nothing certain can be rewritten.
func Syntax(command string, windows bool, found func(string) bool) (fs []Finding, fixed string) {
	parts := split(command)
	first := ""
	for _, p := range parts {
		if prog := program(stripEnv(p.text)); prog != "" {
			first = strings.ToLower(prog)
			break
		}
	}
	delegated := delegates[first]
	changed := false
	var envs, exports, dollars, quotes, dots, bare []string
	missing := map[string]bool{}
	for i, p := range parts {
		text := p.text
		if windows {
			if vars, rest, ok := envPrefix(text); ok {
				envs = append(envs, text)
				text = setLine(vars, rest)
				changed = true
			} else if vars, ok := exportLine(text); ok {
				exports = append(exports, text)
				text = setLine(vars, "")
				changed = true
			} else if m := bareSet.FindStringSubmatch(text); m != nil && i < len(parts)-1 {
				// set A=1 && x: cmd keeps the space before && in the value.
				bare = append(bare, text)
				text = setLine([][2]string{{m[1], strings.TrimRight(m[2], " \t")}}, "")
				changed = true
			}
			if !delegated {
				if subshell.MatchString(text) {
					dollars = append(dollars, text)
				} else if dollar.MatchString(text) {
					dollars = append(dollars, text)
					text = dollar.ReplaceAllString(text, "%$1%")
					changed = true
				}
				if single.MatchString(text) {
					quotes = append(quotes, text)
					text = single.ReplaceAllString(text, `$1"$2"$3`)
					changed = true
				}
			}
			if strings.HasPrefix(program(text), "./") {
				dots = append(dots, text)
				text = strings.Replace(text, "./", `.\`, 1)
				changed = true
			}
		}
		parts[i].text = text
		prog := program(stripEnv(stripSet(text)))
		if prog == "" || strings.ContainsAny(prog, "%$") || (windows && cmdBuiltins[strings.ToLower(prog)]) {
			continue
		}
		if found != nil && !found(prog) {
			missing[prog] = true
		}
	}
	if len(envs) > 0 {
		fs = append(fs, Finding{Check: "cmd.env", Title: "指令的寫法", Status: Bad,
			Seen:  envs[0],
			Cause: fmt.Sprintf("「名稱=值 指令」是 Linux／macOS 的寫法，Windows 的 cmd 會把「%s」當成程式名稱，指令一開始就失敗。cmd 要寫成 set \"名稱=值\" && 指令。", firstWord(envs[0]))})
	}
	if len(exports) > 0 {
		fs = append(fs, Finding{Check: "cmd.export", Title: "指令的寫法", Status: Bad, Seen: exports[0],
			Cause: "export 是 sh 的指令，cmd 沒有；cmd 用 set \"名稱=值\"。"})
	}
	if len(bare) > 0 {
		fs = append(fs, Finding{Check: "cmd.set", Title: "指令的寫法", Status: Warn, Seen: bare[0],
			Cause: "cmd 的 set 名稱=值 && … 會把 && 前面的空白也算進值裡（值變成「1 」），程式讀到的可能不是你要的；要寫成 set \"名稱=值\"。"})
	}
	if len(dollars) > 0 {
		cause := "cmd 不認 $名稱，環境變數要寫成 %名稱%。"
		if subshell.MatchString(strings.Join(dollars, " ")) {
			cause = "$( … ) 是 sh 的寫法，cmd 沒有這種用法，要改寫指令。"
		}
		fs = append(fs, Finding{Check: "cmd.dollar", Title: "指令的寫法", Status: Warn, Seen: dollars[0], Cause: cause})
	}
	if len(quotes) > 0 {
		fs = append(fs, Finding{Check: "cmd.quote", Title: "指令的寫法", Status: Warn, Seen: quotes[0],
			Cause: "cmd 不把單引號當成引號，'…' 會連引號一起傳給程式；要用雙引號。"})
	}
	if len(dots) > 0 {
		fs = append(fs, Finding{Check: "cmd.dot", Title: "指令的寫法", Status: Bad, Seen: dots[0],
			Cause: "cmd 不認 ./ 開頭的路徑，要寫成 .\\。"})
	}
	for _, prog := range sortedKeys(missing) {
		cause := fmt.Sprintf("「%s」不在 PATH 裡，也不在專案資料夾，也不是 cmd 的內建指令：沒有安裝，或安裝了但這台電腦找不到它。", prog)
		if alt, ok := cmdFor[strings.ToLower(prog)]; ok && windows {
			cause = fmt.Sprintf("「%s」是 sh 的指令，cmd 沒有；cmd 用 %s。", prog, alt)
		}
		fs = append(fs, Finding{Check: "cmd.missing." + prog, Title: "找得到要執行的程式", Status: Bad, Seen: prog, Cause: cause})
	}
	if changed {
		fixed = join(parts)
	}
	return fs, fixed
}

func firstWord(s string) string {
	if w := words(s); len(w) > 0 {
		return w[0]
	}
	return s
}

// envPrefix reads "A=1 B=2 cmd args": the assignments sh puts before a command.
func envPrefix(text string) (vars [][2]string, rest string, ok bool) {
	w := words(text)
	i := 0
	for ; i < len(w); i++ {
		m := assign.FindStringSubmatch(w[i])
		if m == nil {
			break
		}
		vars = append(vars, [2]string{m[1], unquote(m[2])})
	}
	if len(vars) == 0 {
		return nil, "", false
	}
	return vars, strings.Join(w[i:], " "), true
}

// exportLine reads "export A=1 B=2".
func exportLine(text string) (vars [][2]string, ok bool) {
	w := words(text)
	if len(w) < 2 || w[0] != "export" {
		return nil, false
	}
	for _, x := range w[1:] {
		m := assign.FindStringSubmatch(x)
		if m == nil {
			return nil, false
		}
		vars = append(vars, [2]string{m[1], unquote(m[2])})
	}
	return vars, true
}

// setLine writes assignments for cmd, then the command.
func setLine(vars [][2]string, rest string) string {
	var out []string
	for _, v := range vars {
		out = append(out, fmt.Sprintf(`set "%s=%s"`, v[0], v[1]))
	}
	if rest != "" {
		out = append(out, rest)
	}
	return strings.Join(out, " && ")
}

func stripEnv(text string) string {
	if _, rest, ok := envPrefix(text); ok {
		return rest
	}
	return text
}

// stripSet skips the set "A=1" && a fixed line starts with, to the program.
func stripSet(text string) string {
	for _, p := range split(text) {
		if !strings.EqualFold(program(p.text), "set") {
			return p.text
		}
	}
	return ""
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
