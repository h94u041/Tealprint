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
}

// DefaultSkipDirs are generated or vendored directories, never source.
var DefaultSkipDirs = []string{".git", "node_modules", "dist", "bin", "bindings", ".task", "testdata", "vendor"}

// outputDirs are common build-output folder names. Only generic scans skip
// them: in a Go project a folder named "build" can be a real package.
var outputDirs = []string{"build", "out", "target", ".next", "coverage"}

// GenericOptions scans common source files of any language. Only Go gets
// dependency facts; other languages are checked for ownership only (spec 3.5).
func GenericOptions() Options {
	return Options{SkipDirs: outputDirs, TextRoots: []TextRoot{{Exts: []string{
		".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".vue", ".svelte", ".css", ".scss",
		".py", ".java", ".kt", ".cs", ".rs", ".rb", ".php", ".swift", ".c", ".h", ".cpp", ".hpp",
	}}}}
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

	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && (skip[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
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
			f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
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
	})
	return code, err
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
