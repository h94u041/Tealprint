package plan

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// The planner reads no files, so it is told what a project says about how it
// starts: without that it could only guess a command. Only files named here are
// read, none of them holds secrets by convention, and .env never is.

const (
	maxManifest  = 1500 // of one file
	maxManifests = 9000 // of all of them, the hints from the code included
)

// startFiles are read from the top of each, whole lines.
var startFiles = []string{"README.md", "README", "Procfile", "Makefile", "justfile", "docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml", "vite.config.ts", "vite.config.js", "vite.config.mjs", "next.config.js", "next.config.mjs"}

// Manifests is what the project's files say about how it starts, for the prompt.
func Manifests(root string) string {
	dirs := []string{""}
	if entries, err := os.ReadDir(root); err == nil {
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && e.Name() != "node_modules" && e.Name() != "vendor" {
				dirs = append(dirs, e.Name())
			}
		}
	}
	sort.Strings(dirs)
	var b strings.Builder
	add := func(path, text string) bool {
		block := fmt.Sprintf("### %s\n%s\n", path, strings.TrimSpace(text))
		if b.Len()+len(block) > maxManifests {
			return false
		}
		b.WriteString(block)
		return true
	}
	// Where the code says it listens comes first: it is what a button's address
	// must match, and it is short.
	b.WriteString(Hints(root))
	for _, dir := range dirs {
		if scripts := npmScripts(filepath.Join(root, dir, "package.json")); scripts != "" {
			if !add(filepath.ToSlash(filepath.Join(dir, "package.json"))+" 的 scripts", scripts) {
				return b.String()
			}
		}
		for _, name := range startFiles {
			data, err := os.ReadFile(filepath.Join(root, dir, name))
			if err != nil {
				continue
			}
			if !add(filepath.ToSlash(filepath.Join(dir, name)), wholeLines(string(data), maxManifest)) {
				return b.String()
			}
		}
	}
	return b.String()
}

func npmScripts(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(data, &pkg) != nil || len(pkg.Scripts) == 0 {
		return ""
	}
	names := make([]string, 0, len(pkg.Scripts))
	for name := range pkg.Scripts {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		fmt.Fprintf(&b, "%s: %s\n", name, pkg.Scripts[name])
	}
	return wholeLines(b.String(), maxManifest)
}

// wholeLines is the start of a text, at most max bytes, ending at a line.
func wholeLines(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.ToValidUTF8(s, "") + "\n…"
}
