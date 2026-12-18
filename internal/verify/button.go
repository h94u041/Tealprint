package verify

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// A button is a verification anyone can write into what they say: a fenced
// block of Markdown. TealPrint draws it as a button; any other Markdown tool
// shows a block of text that still reads. Pressing it is how a service gets
// started: TealPrint runs it, an agent only ever writes it.
//
//	```tealprint
//	kind: service
//	title: 開發伺服器
//	command: npm run dev
//	open: http://localhost:8080
//	```

// ButtonLang is the fence's language.
const ButtonLang = "tealprint"

// ButtonRules tells an agent how to offer something instead of doing it.
const ButtonRules = "你不啟動服務，也不替使用者執行要一直跑的程式。要使用者啟動服務、執行指令、打開東西或親自檢查時，在回覆裡留一個按鍵；使用者按了，由 TealPrint 程式自己執行並管理（啟動、狀態、輸出、停止），結果顯示在 TealPrint 的驗證頁，照手的規則，埠被占用時會問使用者，不經過 AI：\n" +
	"```" + ButtonLang + "\nkind: service\ntitle: 開發伺服器\ncommand: npm run dev\nopen: http://localhost:8080\n```\n" +
	"kind 是 service（一直跑）、command（跑完就結束）、app（有自己的視窗）、open（只打開網址或專案裡的檔案，寫在 open）、steps（要使用者照做並檢查，每步一行 step: 要做什麼 => 應該看到什麼）。command 只能一行；不在專案根目錄執行時加 dir:。可以加 where: 說明結果裡要看什麼。不要說你不能執行，也不要叫使用者自己開終端機或瀏覽器；看不出指令就問，不要編。"

const stepArrow = "=>"

// anyScheme is javascript:, file: and the like: nothing a button may open.
var anyScheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

var (
	buttonOpen = regexp.MustCompile("^ {0,3}```" + ButtonLang + `\s*$`)
	fenceClose = regexp.MustCompile("^ {0,3}```\\s*$")
)

// ParseButton reads a button's lines. It reports false when they are not a
// button: then they are only text.
func ParseButton(lines []string) (Spec, bool) {
	var s Spec
	for _, line := range lines {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			if strings.TrimSpace(line) == "" {
				continue
			}
			return Spec{}, false
		}
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "kind":
			s.Kind = value
		case "title":
			s.Title = value
		case "command":
			s.Command = value
		case "open":
			s.Open = value
		case "dir":
			s.Dir = value
		case "where":
			s.Where = value
		case "step":
			do, expect, _ := strings.Cut(value, stepArrow)
			s.Steps = append(s.Steps, Step{Do: strings.TrimSpace(do), Expect: strings.TrimSpace(expect)})
		default:
			return Spec{}, false
		}
	}
	s = Button(s)
	return s, CheckButton(s) == nil
}

// ParseButtons is every button in a text. One whose fence never closes is left
// out: it is still being written.
func ParseButtons(text string) []Spec {
	var out []Spec
	var body []string
	in := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		switch {
		case !in && buttonOpen.MatchString(line):
			in, body = true, nil
		case in && fenceClose.MatchString(line):
			in = false
			if s, ok := ParseButton(body); ok {
				out = append(out, s)
			}
		case in:
			body = append(body, line)
		}
	}
	return out
}

// Button is a spec with only what a button has, tidied. A button with no name
// is called by what it does.
func Button(s Spec) Spec {
	out := Spec{Kind: strings.TrimSpace(s.Kind), Title: strings.TrimSpace(s.Title), Command: strings.TrimSpace(s.Command),
		Open: strings.TrimSpace(s.Open), Dir: strings.TrimSpace(s.Dir), Where: strings.TrimSpace(s.Where), Steps: s.Steps}
	if out.Title == "" {
		out.Title = out.Command
	}
	if out.Title == "" {
		out.Title = out.Open
	}
	return out
}

// CheckButton reports what is wrong with a button's shape. Whether its command
// may run is for the hands rules, when it is pressed.
func CheckButton(s Spec) error {
	if s.Title == "" {
		return errors.New("按鍵要有名稱（title）")
	}
	switch s.Kind {
	case KindCommand, KindService, KindApp:
		if s.Command == "" {
			return fmt.Errorf("%s 按鍵要有指令（command）", s.Kind)
		}
	case KindOpen:
		if s.Open == "" {
			return errors.New("open 按鍵要寫出打開什麼（open）")
		}
		if s.Command != "" {
			return errors.New("open 按鍵不執行指令：要先啟動東西的話用 service")
		}
	case KindSteps:
		if len(s.Steps) == 0 {
			return errors.New("步驟按鍵要至少一個步驟（step）")
		}
		for _, st := range s.Steps {
			if st.Do == "" {
				return errors.New("每個步驟都要寫要做什麼")
			}
		}
	default:
		return fmt.Errorf("不認得的按鍵種類 %q：用 service、command、app、open 或 steps", s.Kind)
	}
	for _, field := range []string{s.Title, s.Command, s.Open, s.Dir, s.Where} {
		if strings.ContainsAny(field, "\r\n") {
			return errors.New("按鍵的每個欄位都只能有一行")
		}
	}
	if s.Open != "" && !IsURL(s.Open) {
		if anyScheme.MatchString(s.Open) {
			return errors.New("open 要是網址（http://…）或專案裡的檔案")
		}
		if _, err := ProjectPath(s.Open); err != nil {
			return fmt.Errorf("open 要是網址（http://…）或專案裡的檔案：%w", err)
		}
	}
	if s.Dir != "" {
		if _, err := ProjectPath(s.Dir); err != nil {
			return fmt.Errorf("dir %w", err)
		}
	}
	return nil
}

// ButtonBlock is a button written out, the way ParseButton reads it.
func ButtonBlock(s Spec) string {
	var b strings.Builder
	b.WriteString("```" + ButtonLang + "\n")
	line := func(key, value string) {
		if value != "" {
			b.WriteString(key + ": " + value + "\n")
		}
	}
	line("kind", s.Kind)
	line("title", s.Title)
	line("command", s.Command)
	line("open", s.Open)
	line("dir", s.Dir)
	line("where", s.Where)
	for _, st := range s.Steps {
		if st.Expect == "" {
			line("step", st.Do)
		} else {
			line("step", st.Do+" "+stepArrow+" "+st.Expect)
		}
	}
	b.WriteString("```\n")
	return b.String()
}

// ButtonID names what a button does in a project: pressing the same thing from
// two places is one run. It leaves out the title and what is only explained.
func ButtonID(project string, s Spec) string {
	sum := sha256.New()
	fmt.Fprintf(sum, "%s\x00%s\x00%s\x00%s\x00%s", project, s.Kind, s.Command, s.Open, s.Dir)
	for _, st := range s.Steps {
		fmt.Fprintf(sum, "\x00%s\x00%s", st.Do, st.Expect)
	}
	return "act-" + hex.EncodeToString(sum.Sum(nil))[:16]
}

// ReplaceButton is a text with the first button that matches written as with
// instead, where it was; false when none did.
func ReplaceButton(text string, match func(Spec) bool, with Spec) (string, bool) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		if !buttonOpen.MatchString(lines[i]) {
			continue
		}
		end := i + 1
		for end < len(lines) && !fenceClose.MatchString(lines[end]) {
			end++
		}
		if end >= len(lines) {
			break
		}
		if s, ok := ParseButton(lines[i+1 : end]); ok && match(s) {
			block := strings.Split(strings.TrimRight(ButtonBlock(with), "\n"), "\n")
			out := append(append(append([]string{}, lines[:i]...), block...), lines[end+1:]...)
			return strings.Join(out, "\n"), true
		}
		i = end
	}
	return text, false
}

// WithoutButton is a text without the buttons that match; false when none did.
func WithoutButton(text string, match func(Spec) bool) (string, bool) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var out []string
	removed := false
	for i := 0; i < len(lines); i++ {
		if buttonOpen.MatchString(lines[i]) {
			end := i + 1
			for end < len(lines) && !fenceClose.MatchString(lines[end]) {
				end++
			}
			if end < len(lines) {
				if s, ok := ParseButton(lines[i+1 : end]); ok && match(s) {
					removed = true
					i = end
					// The blank line left behind goes with it.
					if i+1 < len(lines) && strings.TrimSpace(lines[i+1]) == "" {
						i++
					}
					continue
				}
			}
		}
		out = append(out, lines[i])
	}
	return strings.Join(out, "\n"), removed
}
