// Package geminicli is Gemini CLI as an agent whose commands TealPrint runs
// (R1): its custom commands (.gemini/commands/*.toml, the project's and the
// user's). Its own slash commands need its terminal, and it keeps no
// conversation TealPrint can continue, so each command is one prompt.
package geminicli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	gc "tealprint/capabilities/llm/geminicli"
	"tealprint/internal/agentcmd"
)

type Agent struct {
	Home string
	Find func() (string, error)
}

func New() *Agent {
	home, _ := os.UserHomeDir()
	return &Agent{Home: home}
}

func (*Agent) Name() string { return "Gemini CLI" }

func (a *Agent) bin() (string, error) {
	if a.Find != nil {
		return a.Find()
	}
	return gc.Find()
}

func (a *Agent) Available() bool { _, err := a.bin(); return err == nil }

func (a *Agent) dirs(root string) []string {
	d := []string{filepath.Join(root, ".gemini", "commands")}
	if a.Home != "" {
		d = append(d, filepath.Join(a.Home, ".gemini", "commands"))
	}
	return d
}

func (a *Agent) Commands(root string) []agentcmd.Command {
	var lists [][]agentcmd.Command
	for i, dir := range a.dirs(root) {
		source := "project"
		if i > 0 {
			source = "user"
		}
		lists = append(lists, agentcmd.Scan(dir, ".toml", source, func(path string) (string, string) {
			desc, _ := field(path, "description")
			return desc, ""
		}))
	}
	return agentcmd.Merge(lists...)
}

// Run expands the command's prompt ({{args}}: what follows its name) and asks Gemini CLI once.
func (a *Agent) Run(ctx context.Context, root, _, _, line string) (agentcmd.Result, error) {
	bin, err := a.bin()
	if err != nil {
		return agentcmd.Result{}, err
	}
	name := agentcmd.Name(line)
	rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "/"+name))
	var prompt string
	for _, dir := range a.dirs(root) {
		if p, ok := field(filepath.Join(dir, filepath.FromSlash(strings.ReplaceAll(name, ":", "/"))+".toml"), "prompt"); ok {
			prompt = p
			break
		}
	}
	if prompt == "" {
		return agentcmd.Result{}, fmt.Errorf("Gemini CLI 沒有 /%s 這個指令", name)
	}
	if strings.Contains(prompt, "{{args}}") {
		prompt = strings.ReplaceAll(prompt, "{{args}}", rest)
	} else if rest != "" {
		prompt += "\n\n" + rest
	}
	cmd := exec.CommandContext(ctx, bin, "-p", "照標準輸入的內容回答。", "--output-format", "json")
	cmd.Dir = root
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return agentcmd.Result{}, fmt.Errorf("Gemini CLI：%v %s", err, strings.TrimSpace(stderr.String()))
	}
	resp, err := gc.Parse(stdout.Bytes())
	if err != nil {
		return agentcmd.Result{}, err
	}
	if resp.Text == "" {
		return agentcmd.Result{}, errors.New("Gemini CLI 沒有回覆")
	}
	return agentcmd.Result{Text: resp.Text, Usage: resp.Usage, Model: resp.Model}, nil
}

// field reads a TOML string field: "…", '…' or a """…""" block.
func field(path, key string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		v = strings.TrimSpace(v)
		for _, q := range []string{`"""`, `'''`} {
			if strings.HasPrefix(v, q) {
				body := strings.TrimPrefix(v, q)
				if i := strings.Index(body, q); i >= 0 {
					return body[:i], true
				}
				var b strings.Builder
				b.WriteString(body)
				for sc.Scan() {
					l := sc.Text()
					if i := strings.Index(l, q); i >= 0 {
						b.WriteString("\n" + l[:i])
						return strings.TrimPrefix(b.String(), "\n"), true
					}
					b.WriteString("\n" + l)
				}
				return b.String(), true
			}
		}
		return strings.Trim(v, `"'`), true
	}
	return "", false
}
