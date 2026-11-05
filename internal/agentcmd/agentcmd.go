// Package agentcmd runs an agent's own commands from TealPrint (R1–R4): the
// slash commands of Claude Code (/compact, /context, …), a project's and the
// user's own commands and skills, and Remote Control — on the project's
// conversation, the one TealPrint keeps for the project.
//
// An Agent lists its commands and runs one; one that can hand its
// conversation to a phone or claude.ai is also a Remote. Claude Code is the
// default; Gemini CLI has its custom commands only.
package agentcmd

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"tealprint/internal/llm"
)

// Command is one command an agent can run.
type Command struct {
	// Name without the slash; a command in a subfolder is "folder:name".
	Name        string `json:"name"`
	Description string `json:"description"`
	// Source: builtin, project, user or skill.
	Source string `json:"source"`
	// Args: what it takes after its name, when it takes something.
	Args string `json:"args,omitempty"`
}

// Result is what running a command brought.
type Result struct {
	Text    string
	Session string
	Usage   llm.Usage
	Model   string
}

// Agent is a coding agent on this computer whose commands TealPrint runs.
type Agent interface {
	Name() string
	// Available reports whether it is installed.
	Available() bool
	Commands(root string) []Command
	// Run runs a command line ("/compact 只留決定") in the project folder, on
	// the session (none: a new one, named label).
	Run(ctx context.Context, root, session, label, line string) (Result, error)
}

// Remote is an agent whose conversation can be continued from elsewhere.
type Remote interface {
	Agent
	// Connect starts Remote Control in the folder on the session (none: a
	// new one) under the name, in a process TealPrint holds; it returns once
	// the agent has the link for claude.ai and the phone.
	Connect(root, session, name string, on RemoteEvents) (Link, error)
}

// Link is a Remote Control that is on.
type Link interface {
	// URL opens the conversation on claude.ai and in the Claude app.
	URL() string
	Session() string
	// Answer answers what the agent asked (Ask.ID): may it do this?
	Answer(id string, allow bool) error
	Stop() error
}

// RemoteEvents is what TealPrint hears from a Remote Control.
type RemoteEvents struct {
	// Ask: the agent wants to use a tool, the user decides (here or on the phone).
	Ask func(Ask)
	// Settled: an ask was answered elsewhere (on the phone) or is moot.
	Settled func(id string)
	// Bridge: how the link to claude.ai stands (ready, connected, reconnecting, failed…).
	Bridge func(state string)
	// Turn: a turn of the conversation ended (sent from the phone, or here).
	Turn func(Turn)
	// Ended: the process ended (err: why, when it was not stopped).
	Ended func(err error)
}

// Ask is a tool the agent wants to use.
type Ask struct {
	ID          string `json:"id"`
	Tool        string `json:"tool"`
	Description string `json:"description,omitempty"`
	// Detail: what it would do (the command, the file).
	Detail string    `json:"detail,omitempty"`
	At     time.Time `json:"at"`
}

// Turn is one exchange of the conversation as the agent reported it.
type Turn struct {
	Session string
	Sent    string
	Reply   string
	Usage   llm.Usage
	Model   string
	Error   string
}

// Pick is the first agent that is installed; Claude Code comes first.
func Pick(agents ...Agent) Agent {
	for _, a := range agents {
		if a != nil && a.Available() {
			return a
		}
	}
	return nil
}

// Name of a command line: "/compact keep it" → "compact".
func Name(line string) string {
	f := strings.Fields(strings.TrimSpace(line))
	if len(f) == 0 {
		return ""
	}
	return strings.TrimPrefix(f[0], "/")
}

// Scan lists command files under dir with the extension: the name is the
// path without it, folders joined by ":"; the description is the
// frontmatter's, else the first line of text.
func Scan(dir, ext, source string, describe func(path string) (desc, args string)) []Command {
	var out []Command
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ext) {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		name := strings.ReplaceAll(filepath.ToSlash(strings.TrimSuffix(rel, ext)), "/", ":")
		desc, args := describe(path)
		out = append(out, Command{Name: name, Description: desc, Source: source, Args: args})
		return nil
	})
	return out
}

// Frontmatter reads a Markdown file's description and argument hint.
func Frontmatter(path string) (desc, args string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	in := false
	for i := 0; sc.Scan() && i < 60; i++ {
		line := strings.TrimSpace(sc.Text())
		switch {
		case i == 0 && line == "---":
			in = true
		case in && line == "---":
			in = false
		case in:
			k, v, ok := strings.Cut(line, ":")
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			if ok && k == "description" {
				desc = v
			} else if ok && k == "argument-hint" {
				args = v
			}
		case desc == "" && line != "" && !strings.HasPrefix(line, "#"):
			desc = line
		}
		if desc != "" && !in {
			break
		}
	}
	return clip(desc, 120), args
}

// Merge keeps the first command of each name, sorted by source then name.
func Merge(lists ...[]Command) []Command {
	seen := map[string]bool{}
	var out []Command
	for _, l := range lists {
		for _, c := range l {
			if !seen[c.Name] {
				seen[c.Name] = true
				out = append(out, c)
			}
		}
	}
	order := map[string]int{"builtin": 0, "project": 1, "skill": 2, "user": 3}
	sort.SliceStable(out, func(i, j int) bool {
		if order[out[i].Source] != order[out[j].Source] {
			return order[out[i].Source] < order[out[j].Source]
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
