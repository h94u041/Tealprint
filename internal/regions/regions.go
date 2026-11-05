// Package regions finds the functions, blocks and sections of a file, with
// the same rules as the file view (desktop/frontend/src/workbench/code.ts):
// brace blocks with the statement that opens them, Python's indented blocks
// and Markdown's sections. 檢視 (spec 30) uses them to tell where a symbol's
// code begins and ends, without a model.
package regions

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"sort"
	"strings"
)

// Lang is how a file's regions are found.
type Lang string

const (
	LangC    Lang = "c"
	LangPy   Lang = "py"
	LangMD   Lang = "md"
	LangText Lang = "text"
)

var (
	cLike  = regexp.MustCompile(`(?i)\.(go|ts|tsx|js|jsx|mjs|cjs|java|kt|c|h|cc|cpp|hpp|cs|rs|swift|css|scss|less|json|php|dart|scala|glsl|vert|frag)$`)
	pyFile = regexp.MustCompile(`(?i)\.(py|pyw)$`)
	mdFile = regexp.MustCompile(`(?i)\.(md|markdown)$`)
)

// Of is the language of a path.
func Of(path string) Lang {
	switch {
	case cLike.MatchString(path):
		return LangC
	case pyFile.MatchString(path):
		return LangPy
	case mdFile.MatchString(path):
		return LangMD
	}
	return LangText
}

// Region is a span of lines, 1-based and inclusive.
type Region struct {
	Start int    `json:"start"`
	End   int    `json:"end"`
	Label string `json:"label"`
}

// Find lists a file's regions of two lines or more, outermost first.
func Find(lines []string, lang Lang) []Region {
	var out []Region
	switch lang {
	case LangC:
		out = braces(lines)
	case LangPy:
		out = indents(lines)
	case LangMD:
		out = sections(lines)
	}
	kept := out[:0]
	for _, r := range out {
		if r.End > r.Start {
			kept = append(kept, r)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool {
		if kept[i].Start != kept[j].Start {
			return kept[i].Start < kept[j].Start
		}
		return kept[i].End > kept[j].End
	})
	return kept
}

func labelOf(line string) string {
	s := strings.TrimSpace(line)
	s = strings.TrimSpace(strings.TrimSuffix(s, "{"))
	s = strings.TrimSpace(strings.TrimSuffix(s, ":"))
	if r := []rune(s); len(r) > 80 {
		s = string(r[:79]) + "…"
	}
	return s
}

var continues = regexp.MustCompile(`[,=+\-*/&|.:?<>!]\s*$`)
var lineComment = regexp.MustCompile(`//.*$`)
var closesStatement = regexp.MustCompile(`[;{}]\s*$`)

func braces(lines []string) []Region {
	var out []Region
	var open []int // the statement line of each open brace
	quote := byte(0)
	block := false // inside /* */
	parens := 0
	stmt := -1 // the line the current statement began on
	for i, line := range lines {
		for j := 0; j < len(line); j++ {
			c := line[j]
			next := byte(0)
			if j+1 < len(line) {
				next = line[j+1]
			}
			if block {
				if c == '*' && next == '/' {
					block = false
					j++
				}
				continue
			}
			if quote != 0 {
				if c == '\\' {
					j++
				} else if c == quote {
					quote = 0
				}
				continue
			}
			if c == '/' && next == '/' {
				break
			}
			if c == '/' && next == '*' {
				block = true
				j++
				continue
			}
			if c == '"' || c == '\'' || c == '`' {
				if stmt < 0 {
					stmt = i
				}
				quote = c
				continue
			}
			if c == ' ' || c == '\t' {
				continue
			}
			if stmt < 0 {
				stmt = i
			}
			switch c {
			case '(', '[':
				parens++
			case ')', ']':
				parens = max(0, parens-1)
			case '{':
				from := stmt
				if from < 0 {
					from = i
				}
				// Allman braces: a line with only the brace belongs to the line above.
				if from == i && strings.HasPrefix(strings.TrimLeft(line, " \t"), "{") {
					k := i - 1
					for k >= 0 && strings.TrimSpace(lines[k]) == "" {
						k--
					}
					if k >= 0 && !closesStatement.MatchString(lines[k]) {
						from = k
					}
				}
				open = append(open, from)
				stmt, parens = -1, 0
			case '}':
				if n := len(open); n > 0 {
					from := open[n-1]
					open = open[:n-1]
					out = append(out, Region{Start: from + 1, End: i + 1, Label: labelOf(lines[from])})
				}
				stmt = -1
			case ';':
				if parens == 0 {
					stmt = -1
				}
			}
		}
		// A string other than a template literal ends with its line.
		if quote != 0 && quote != '`' {
			quote = 0
		}
		// So does a statement (Go, JavaScript), unless the line goes on.
		if quote == 0 && !block && parens == 0 && !continues.MatchString(lineComment.ReplaceAllString(line, "")) {
			stmt = -1
		}
	}
	return out
}

var pyBlock = regexp.MustCompile(`^\s*(async\s+def|def|class|if|elif|else|for|while|with|try|except|finally|match|case)\b.*:\s*(#.*)?$`)

func indents(lines []string) []Region {
	var out []Region
	indent := func(s string) int { return len(s) - len(strings.TrimLeft(s, " \t")) }
	for i, line := range lines {
		if !pyBlock.MatchString(line) {
			continue
		}
		own, end := indent(line), i
		for k := i + 1; k < len(lines); k++ {
			if strings.TrimSpace(lines[k]) == "" {
				continue
			}
			if indent(lines[k]) <= own {
				break
			}
			end = k
		}
		out = append(out, Region{Start: i + 1, End: end + 1, Label: labelOf(line)})
	}
	return out
}

var heading = regexp.MustCompile(`^(#{1,6})\s`)

func sections(lines []string) []Region {
	type head struct{ at, level int }
	var heads []head
	fence := false
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			fence = !fence
		}
		if m := heading.FindStringSubmatch(l); !fence && m != nil {
			heads = append(heads, head{i, len(m[1])})
		}
	}
	var out []Region
	for k, h := range heads {
		end := len(lines) - 1
		for _, x := range heads[k+1:] {
			if x.level <= h.level {
				end = x.at - 1
				break
			}
		}
		for end > h.at && strings.TrimSpace(lines[end]) == "" {
			end--
		}
		out = append(out, Region{Start: h.at + 1, End: end + 1, Label: labelOf(strings.TrimLeft(lines[h.at], "# "))})
	}
	return out
}

// At is the code a symbol's line opens: the largest region starting on that
// line, else the line alone. Line is 1-based; 0 or out of range gives false.
func At(lines []string, lang Lang, line int) (Region, bool) {
	if line < 1 || line > len(lines) {
		return Region{}, false
	}
	best := Region{Start: line, End: line, Label: labelOf(lines[line-1])}
	for _, r := range Find(lines, lang) {
		if r.Start == line && r.End > best.End {
			best = r
		}
	}
	return best, true
}

// Text is the lines of a region joined.
func Text(lines []string, r Region) string {
	if r.Start < 1 || r.End > len(lines) || r.End < r.Start {
		return ""
	}
	return strings.Join(lines[r.Start-1:r.End], "\n")
}

// Hash is a short content hash, to tell later whether code changed.
func Hash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

// Lines splits a file's text into lines (CRLF too).
func Lines(text string) []string {
	return strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
}
