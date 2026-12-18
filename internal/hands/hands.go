// Package hands holds the rules for the agent's hands (TealPrint's guiding
// principle: absolute control over everything the agent does). Every command
// the agent wants to run is classified here and gets a verdict: allowed,
// asked (the user answers a question first) or denied. Commands also run with
// an environment stripped of secrets.
package hands

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Decisions.
const (
	Allow = "allow"
	Ask   = "ask"
	Deny  = "deny"
)

// Levels are how much the user lets the agent do without asking.
const (
	Strict   = "strict"   // only reading is free; everything else asks
	Standard = "standard" // reading, building, testing and formatting are free
	Trusted  = "trusted"  // installing and removing packages is free too
)

// Levels lists the levels for settings screens.
var Levels = []string{Strict, Standard, Trusted}

// Modes are how the user lets the agent work right now (item 2), as Claude
// Code has them; they sit over the level and can change during construction.
// The rules that are never relaxed (secrets, Git, the system, outside the
// project) hold in every mode.
const (
	ModeDefault     = ""            // the level decides; what it does not allow is asked
	ModeAcceptEdits = "acceptEdits" // editing files and making folders is not asked
	ModePlan        = "plan"        // read only: no writing, no commands that change anything
	ModeBypass      = "bypass"      // nothing is asked
)

// Modes lists the modes for settings screens.
var Modes = []string{ModeDefault, ModeAcceptEdits, ModePlan, ModeBypass}

// Classes of commands.
const (
	ClassRead      = "read"      // looks, changes nothing
	ClassBuild     = "build"     // build, test, lint, format
	ClassPackage   = "package"   // installs or removes packages
	ClassNetwork   = "network"   // reaches the network
	ClassGitWrite  = "git-write" // changes Git history or state
	ClassOutside   = "outside"   // touches something outside the project
	ClassSystem    = "system"    // administers the machine or other processes
	ClassUnknown   = "unknown"
	ClassForbidden = "forbidden" // never allowed (secrets, TealPrint's data, hidden scripts)
)

// Verdict is the decision for one command.
type Verdict struct {
	Decision string `json:"decision"`
	Class    string `json:"class"`
	Reason   string `json:"reason"`
}

// Settings are one project's rules.
type Settings struct {
	Level string
	// Mode is the permission mode (Modes).
	Mode string
	// Allowed are commands the user said to stop asking about (exact text).
	Allowed []string
	// Root is the project folder; Home is TealPrint's data folder.
	Root, Home string
}

func re(s string) *regexp.Regexp { return regexp.MustCompile("(?i)" + s) }

var (
	streams  = regexp.MustCompile(`\d?>&\d`)
	splitter = regexp.MustCompile(`\s*(&&|\|\||;|\||&)\s*`)

	readCmd    = re(`^(dir|ls|type|cat|more|head|tail|echo|where|which|findstr|grep|rg|find|tree|wc|pwd|cd|ver|go\s+(env|version|list|doc)|node\s+(-v|--version)|npm\s+(ls|list|view|outdated|-v|--version)|python\s+(-V|--version)|git\s+(status|diff|log|show|blame|branch|rev-parse|ls-files))\b`)
	buildCmd   = re(`^(go\s+(build|test|vet|fmt|run|generate|mod\s+(tidy|download|verify))|gofmt|goimports|staticcheck|golangci-lint|npm\s+(run|start|test|ci|exec)|npx\s+(tsc|eslint|prettier|vitest|jest|vite)|pnpm\s+(run|start|test)|yarn\s+(run|start|test|build|lint)|tsc|eslint|prettier|vitest|jest|node\s+[\w./\\-]+|python\s+-m\s+(pytest|unittest|black|ruff|mypy)|pytest|ruff|black|mypy|cargo\s+(build|test|check|fmt|clippy|run)|dotnet\s+(build|test|format|run)|mvn|gradle|\.[\\/]gradlew|make|cmake)\b`)
	packageCmd = re(`^((npm|pnpm|yarn|bun)\s+(i|install|add|uninstall|remove|rm|un)|go\s+(get|install)|(pip3?|python\s+-m\s+pip)\s+(install|uninstall)|uv\s+(add|remove|pip)|cargo\s+(add|remove|install|uninstall)|dotnet\s+(add|remove)|gem\s+(install|uninstall)|composer\s+(require|remove))\b`)
	networkCmd = re(`\b(curl|wget|invoke-webrequest|iwr|invoke-restmethod|irm|ssh|scp|sftp|ftp|telnet|nc|ncat|bitsadmin|certutil\s+-urlcache)\b`)
	gitWrite   = re(`\bgit\s+(commit|push|pull|fetch|reset|checkout|switch|restore|clean|rebase|merge|cherry-pick|revert|stash|tag|config|remote|rm|mv|am|apply|branch\s+-[dDmM]|update-ref|reflog|gc|prune|filter-branch|worktree|submodule|init|clone)\b`)
	systemCmd  = re(`\b(shutdown|restart-computer|stop-computer|format\s+[a-z]:|diskpart|bcdedit|reg(\.exe)?\s+(add|delete|import)|regedit|schtasks|sc(\.exe)?\s+(create|delete|config|stop)|net\s+(user|localgroup|share|stop)|netsh|takeown|icacls|cacls|runas|setx|vssadmin|cipher|sudo|mkfs|mount|mklink|ln\s+-s|junction)\b|new-item\b.*-itemtype\s+(junction|symboliclink|hardlink)`)
	processCmd = re(`\b(kill|taskkill|stop-process|attrib|chmod|chown|wmic)\b`)
	encoded    = re(`(-enc(odedcommand)?\b|frombase64string|\biex\b|invoke-expression)`)
	nested     = re(`(\bpowershell(\.exe)?\b|\bpwsh\b|\bcmd(\.exe)?\s+/[ck]\b|\bbash\s+-c\b|\bsh\s+-c\b|\bwsl\b)`)
	secretsRef = re(`(%[a-z_]*(token|key|secret|password)[a-z_]*%|\$env:[a-z_]*(token|key|secret|password)|\$\{?[a-z_]*(token|key|secret|password)|(^|[\s&|;])(env|printenv|set)\s*($|[&|;])|get-childitem\s+env:|\bgci\s+env:)`)
	absPath    = re(`(^|[\s"'=(])([a-z]:[\\/][^\s"'|&;<>]*|\\\\[^\s"'|&;<>]+|~[\\/][^\s"'|&;<>]*|%[a-z]+%[^\s"'|&;<>]*|\$env:[a-z]+[^\s"'|&;<>]*|/(etc|usr|var|home|root|tmp)\b[^\s"'|&;<>]*)`)
	fileCmd    = re(`^(mkdir|md|touch|mv|move|cp|copy|ren|rename|new-item|ni)\b`)
	upPath     = regexp.MustCompile(`(^|[\s"'=(\\/])\.\.([\\/]|$|\s)`)
)

var rank = map[string]int{Allow: 0, Ask: 1, Deny: 2}

// Decide classifies a command line and decides what happens to it. A line
// with several commands (&&, |, ;) gets the strictest verdict of its parts.
func Decide(command string, s Settings) Verdict {
	command = strings.TrimSpace(command)
	if command == "" {
		return Verdict{Deny, ClassUnknown, "空的指令"}
	}
	// Whole-line checks first: the rules that are never relaxed.
	if v, bad := forbidden(command, s); bad {
		return v
	}
	for _, a := range s.Allowed {
		if a == command && s.Mode != ModePlan {
			return Verdict{Allow, ClassBuild, "你允許過這個指令"}
		}
	}
	worst := Verdict{Allow, ClassRead, "只是讀取"}
	// 2>&1 and >&2 join output streams; they are not separate commands.
	line := streams.ReplaceAllString(command, " ")
	for _, part := range splitter.Split(line, -1) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		v := decidePart(part, s)
		if rank[v.Decision] > rank[worst.Decision] || (rank[v.Decision] == rank[worst.Decision] && worst.Class == ClassRead && v.Class != ClassRead) {
			worst = v
		}
	}
	switch {
	case s.Mode == ModePlan && (worst.Decision != Allow || worst.Class != ClassRead):
		return Verdict{Deny, worst.Class, "唯讀規劃模式：只能讀，不能執行會改變東西的指令（" + worst.Reason + "）"}
	case s.Mode == ModeBypass && worst.Decision == Ask:
		return Verdict{Allow, worst.Class, "全部允許模式：" + worst.Reason}
	}
	return worst
}

func forbidden(command string, s Settings) (Verdict, bool) {
	lower := strings.ToLower(filepath.ToSlash(command))
	if s.Home != "" && strings.Contains(lower, strings.ToLower(filepath.ToSlash(s.Home))) {
		return Verdict{Deny, ClassForbidden, "碰到 TealPrint 自己的資料（紀錄、設定、key）"}, true
	}
	if strings.Contains(lower, "tealprint") && strings.Contains(lower, "appdata") {
		return Verdict{Deny, ClassForbidden, "碰到 TealPrint 自己的資料（紀錄、設定、key）"}, true
	}
	if secretsRef.MatchString(command) {
		return Verdict{Deny, ClassForbidden, "讀取環境變數或密鑰"}, true
	}
	if encoded.MatchString(command) {
		return Verdict{Deny, ClassForbidden, "編碼或動態執行的腳本（看不出實際會做什麼）"}, true
	}
	if gitWrite.MatchString(command) {
		return Verdict{Deny, ClassGitWrite, "會改變 Git 的歷史或狀態；施工前的快照與撤回靠 Git，由 TealPrint 管理"}, true
	}
	if systemCmd.MatchString(command) {
		return Verdict{Deny, ClassSystem, "系統管理指令"}, true
	}
	if strings.Contains(lower, ".git/") || strings.HasSuffix(lower, ".git") || strings.Contains(lower, " .git ") {
		return Verdict{Deny, ClassGitWrite, "直接碰 .git 資料夾"}, true
	}
	if strings.Contains(lower, ".tig/") || strings.Contains(lower, ".tig\\") || strings.HasSuffix(lower, " .tig") || strings.Contains(lower, " .tig ") {
		return Verdict{Deny, ClassGitWrite, "直接碰 .tig 資料夾；commit 由 TealPrint 寫"}, true
	}
	if outside(command, s.Root) {
		return Verdict{Deny, ClassOutside, "指向專案資料夾以外的路徑"}, true
	}
	return Verdict{}, false
}

// outside reports whether the command names a path outside the project.
func outside(command, root string) bool {
	if upPath.MatchString(command) {
		return true
	}
	for _, m := range absPath.FindAllStringSubmatch(command, -1) {
		p := m[2]
		if root != "" && !strings.ContainsAny(p, "%$~") {
			if rel, err := filepath.Rel(root, filepath.Clean(p)); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				continue // an absolute path inside the project
			}
		}
		return true
	}
	return false
}

func decidePart(part string, s Settings) Verdict {
	level := s.Level
	if level == "" {
		level = Standard
	}
	writes := strings.Contains(part, ">") // redirection writes a file (inside the project, checked above)
	switch {
	case nested.MatchString(part):
		return Verdict{Ask, ClassUnknown, "在指令裡再開一個 shell，看不出實際會做什麼"}
	case processCmd.MatchString(part):
		return Verdict{Ask, ClassSystem, "結束程序或改檔案權限"}
	case networkCmd.MatchString(part):
		return Verdict{Ask, ClassNetwork, "會連到網路"}
	case packageCmd.MatchString(part):
		if level == Trusted {
			return Verdict{Allow, ClassPackage, "安裝或移除套件（信任等級允許）"}
		}
		return Verdict{Ask, ClassPackage, "安裝或移除套件"}
	case s.Mode == ModeAcceptEdits && fileCmd.MatchString(part):
		return Verdict{Allow, ClassBuild, "接受編輯模式：建立、搬移、複製檔案不問"}
	case readCmd.MatchString(part) && !writes:
		return Verdict{Allow, ClassRead, "只是讀取"}
	case buildCmd.MatchString(part) || readCmd.MatchString(part):
		if level == Strict {
			return Verdict{Ask, ClassBuild, "建置、測試或寫入檔案（嚴格等級每次都問）"}
		}
		return Verdict{Allow, ClassBuild, "建置、測試或格式化"}
	}
	return Verdict{Ask, ClassUnknown, "不認得的指令"}
}

// secretEnv matches environment variables a command must not see.
var secretEnv = re(`^(TEALPRINT_|ANTHROPIC_|OPENAI_|OPENROUTER_|AWS_|AZURE_|GOOGLE_APPLICATION_CREDENTIALS|GH_|GITHUB_|GITLAB_|NPM_TOKEN|NODE_AUTH_TOKEN|HF_|HUGGING)|(TOKEN|SECRET|PASSWORD|PASSWD|API_?KEY|ACCESS_?KEY|PRIVATE_?KEY|CREDENTIAL)`)

// Env is the environment for the agent's commands and the project's tests:
// this process's environment without secrets.
func Env() []string {
	var out []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if name == "" || secretEnv.MatchString(name) {
			continue
		}
		out = append(out, kv)
	}
	return out
}
