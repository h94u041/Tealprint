// Package gocode is the Go Resolver capability: it scans a project and extracts
// the code facts the drift check needs. It parses import declarations only, so
// it needs no Go toolchain and never runs project code.
package gocode

import (
	"bufio"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"tealprint/internal/drift"
)

// TextRoot adds non-Go source files under Dir (repo-relative; empty means the
// whole project) with the given extensions. They are checked for ownership but
// not for dependencies.
type TextRoot struct {
	Dir  string
	Exts []string
}

// Options configures a scan.
type Options struct {
	TextRoots []TextRoot
	// SkipDirs are directory names never descended into.
	SkipDirs []string
	// AllFiles includes every file the project owns, not only source code:
	// everything belongs to a block (spec 9). In a Git repository the files
	// are Git's (tracked, and new ones .gitignore does not exclude), so what
	// can be regenerated (build outputs, installed packages) stays out.
	AllFiles bool
}

// DefaultSkipDirs are generated or vendored directories, never source.
var DefaultSkipDirs = []string{".git", "node_modules", "dist", "bin", "bindings", ".task", "testdata", "vendor"}

// outputDirs are common build-output folder names. Only generic scans skip
// them: in a Go project a folder named "build" can be a real package.
var outputDirs = []string{"build", "out", "target", ".next", "coverage"}

// GenericOptions scans every file of a project of any language. Only Go gets
// dependency facts; everything else is checked for ownership only (spec 3.5, 9).
func GenericOptions() Options {
	return Options{SkipDirs: outputDirs, AllFiles: true}
}

// Scan reads the project at root. A project without go.mod is scanned for
// files only.
func Scan(root string, opt Options) (drift.Code, error) {
	module, err := modulePath(filepath.Join(root, "go.mod"))
	if errors.Is(err, os.ErrNotExist) {
		module, err = "", nil
	}
	if err != nil {
		return drift.Code{}, err
	}
	skip := map[string]bool{}
	for _, d := range append(append([]string{}, DefaultSkipDirs...), opt.SkipDirs...) {
		skip[d] = true
	}
	code := drift.Code{PackageOf: map[string]string{}, Imports: map[string][]string{}}
	fset := token.NewFileSet()

	add := func(rel string) error {
		if strings.HasSuffix(rel, ".go") && module != "" {
			code.Files = append(code.Files, rel)
			dir := path.Dir(rel)
			if dir == "." {
				dir = ""
			}
			code.PackageOf[rel] = dir
			if strings.HasSuffix(rel, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.ImportsOnly)
			if err != nil {
				return fmt.Errorf("gocode: %s: %w", rel, err)
			}
			for _, imp := range f.Imports {
				ip, _ := strconv.Unquote(imp.Path.Value)
				if ip == module {
					code.Imports[rel] = append(code.Imports[rel], "")
				} else if strings.HasPrefix(ip, module+"/") {
					code.Imports[rel] = append(code.Imports[rel], strings.TrimPrefix(ip, module+"/"))
				}
			}
			return nil
		}
		if opt.AllFiles {
			code.Files = append(code.Files, rel)
			return nil
		}
		for _, tr := range opt.TextRoots {
			if dir := strings.TrimSuffix(tr.Dir, "/"); dir == "" || strings.HasPrefix(rel, dir+"/") {
				for _, ext := range tr.Exts {
					if strings.HasSuffix(rel, ext) {
						code.Files = append(code.Files, rel)
						return nil
					}
				}
			}
		}
		return nil
	}
	skipped := func(rel string) bool {
		parts := strings.Split(rel, "/")
		for _, p := range parts[:len(parts)-1] {
			if skip[p] {
				return true
			}
		}
		return false
	}

	if opt.AllFiles {
		if files, gerr := gitFiles(root); gerr == nil {
			for _, rel := range files {
				if skipped(rel) {
					continue
				}
				if err := add(rel); err != nil {
					return code, err
				}
			}
			return code, nil
		}
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			// Hidden folders hold tools' own data, except when every file counts.
			if rel != "." && (skip[d.Name()] || (!opt.AllFiles && strings.HasPrefix(d.Name(), "."))) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return add(rel)
	})
	return code, err
}

// gitFiles lists the files Git sees in root: tracked ones that still exist,
// and untracked ones .gitignore does not exclude.
func gitFiles(root string) ([]string, error) {
	out, err := exec.Command("git", "-C", root, "ls-files", "-co", "--exclude-standard", "-z").Output()
	if err != nil {
		return nil, err
	}
	var files []string
	seen := map[string]bool{}
	for _, rel := range strings.Split(string(out), "\x00") {
		if rel == "" || seen[rel] {
			continue
		}
		seen[rel] = true
		if fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel))); err == nil && fi.Mode().IsRegular() {
			files = append(files, rel)
		}
	}
	return files, nil
}

func modulePath(goMod string) (string, error) {
	f, err := os.Open(goMod)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if rest, ok := strings.CutPrefix(line, "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`), nil
		}
	}
	return "", fmt.Errorf("gocode: no module line in %s", goMod)
}
