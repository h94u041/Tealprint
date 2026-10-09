package drift

import (
	"path"
	"strings"
)

// Everything a project owns belongs to a block (spec 9). Code goes to the
// feature it implements; files that are not code go, until someone decides
// otherwise, into default blocks by kind.

// CodeExts are the source-code extensions TealPrint knows.
var CodeExts = []string{
	".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".vue", ".svelte", ".css", ".scss",
	".py", ".java", ".kt", ".cs", ".rs", ".rb", ".php", ".swift", ".c", ".h", ".cpp", ".hpp",
}

// IsCode reports whether a path is source code (as opposed to settings, documents or data).
func IsCode(rel string) bool {
	if FileKind(rel) == KindSettings {
		return false // vite.config.ts and the like configure; they are not features
	}
	for _, ext := range CodeExts {
		if strings.HasSuffix(rel, ext) {
			return true
		}
	}
	return false
}

// Kinds of files that are not features.
const (
	KindSettings = "settings" // build, package and tool settings
	KindDocs     = "docs"     // documents
	KindOther    = "other"    // anything else: assets, data, notes (not yet judged)
	KindWorkDocs = "workdocs" // TealPrint's working documents (.tealprint/)
)

var settingsNames = map[string]bool{
	"go.mod": true, "go.sum": true, "go.work": true, "go.work.sum": true,
	"package.json": true, "package-lock.json": true, "pnpm-lock.yaml": true, "yarn.lock": true, "bun.lockb": true,
	"Makefile": true, "Dockerfile": true, "Taskfile.yml": true, "Taskfile.yaml": true, "Procfile": true,
	"Cargo.toml": true, "Cargo.lock": true, "pyproject.toml": true, "Pipfile": true, "Pipfile.lock": true, "setup.cfg": true,
	"Gemfile": true, "Gemfile.lock": true, "composer.json": true, "composer.lock": true,
	"pom.xml": true, "build.gradle": true, "build.gradle.kts": true, "settings.gradle": true, "settings.gradle.kts": true,
}

var settingsExts = []string{".toml", ".yml", ".yaml", ".ini", ".cfg", ".conf", ".lock", ".csproj", ".sln", ".props"}

var docsExts = []string{".md", ".mdx", ".txt", ".rst", ".adoc"}

// FileKind sorts a file that no feature owns into a default block.
func FileKind(rel string) string {
	base := path.Base(rel)
	lower := strings.ToLower(base)
	switch {
	case strings.HasPrefix(rel, ".tealprint/"):
		return KindWorkDocs
	case strings.HasPrefix(rel, ".github/") || strings.HasPrefix(rel, ".vscode/") || strings.HasPrefix(rel, ".devcontainer/"):
		return KindSettings
	case settingsNames[base], strings.HasPrefix(base, "."), strings.HasPrefix(lower, "requirements") && strings.HasSuffix(lower, ".txt"):
		// dotfiles: .gitignore, .editorconfig, .npmrc, .prettierrc …
		return KindSettings
	case strings.HasPrefix(lower, "tsconfig") || strings.HasPrefix(lower, "jsconfig") || strings.Contains(lower, ".config.") ||
		strings.HasPrefix(lower, "eslint.config") || strings.HasPrefix(lower, "docker-compose"):
		return KindSettings
	}
	for _, ext := range settingsExts {
		if strings.HasSuffix(lower, ext) {
			return KindSettings
		}
	}
	if strings.HasPrefix(rel, "docs/") || strings.HasPrefix(lower, "license") || strings.HasPrefix(lower, "copying") ||
		strings.HasPrefix(lower, "changelog") || strings.HasPrefix(lower, "readme") {
		return KindDocs
	}
	for _, ext := range docsExts {
		if strings.HasSuffix(lower, ext) {
			return KindDocs
		}
	}
	return KindOther
}
