package plan

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeFile(t *testing.T, root, rel, text string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestManifestsTellHowAProjectStarts(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "package.json", `{"name":"x","scripts":{"dev":"vite --port 8080","test":"vitest"},"dependencies":{"secret-looking":"1.0.0"}}`)
	writeFile(t, root, "web/package.json", `{"scripts":{"start":"next start"}}`)
	writeFile(t, root, "Procfile", "web: node server.js\n")

	got := Manifests(root)
	for _, want := range []string{"dev: vite --port 8080", "test: vitest", "web/package.json", "start: next start", "web: node server.js"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "secret-looking") {
		t.Errorf("only the scripts of a package.json are read:\n%s", got)
	}
}

// What holds secrets, and what only pulls in other people's files, is never read.
func TestManifestsLeaveOutWhatTheyShouldNotRead(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".env", "API_KEY=do-not-read-this\n")
	writeFile(t, root, "web/.env", "API_KEY=do-not-read-this\n")
	writeFile(t, root, "node_modules/thing/package.json", `{"scripts":{"dev":"do-not-read-this"}}`)
	writeFile(t, root, "node_modules/package.json", `{"scripts":{"dev":"do-not-read-this"}}`)
	writeFile(t, root, "vendor/Makefile", "do-not-read-this:\n")
	writeFile(t, root, ".hidden/Procfile", "web: do-not-read-this\n")
	writeFile(t, root, "a/b/package.json", `{"scripts":{"dev":"do-not-read-this"}}`)
	writeFile(t, root, "notes.txt", "do-not-read-this\n")
	writeFile(t, root, "broken/package.json", `{not json`)

	if got := Manifests(root); got != "" {
		t.Fatalf("read what it should not:\n%s", got)
	}
}

func TestManifestsStayShort(t *testing.T) {
	root := t.TempDir()
	long := strings.Repeat("target:\n\techo 一二三\n", 400)
	writeFile(t, root, "Makefile", long)
	got := Manifests(root)
	if !strings.Contains(got, "### Makefile") || !strings.HasSuffix(strings.TrimSpace(got), "…") {
		t.Fatalf("a long file is cut and says so:\n%.200s", got)
	}
	if len(got) > maxManifest+64 {
		t.Fatalf("one file is at most %d bytes: %d", maxManifest, len(got))
	}
	for _, dir := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		writeFile(t, root, dir+"/Makefile", long)
	}
	if got := Manifests(root); len(got) > maxManifests {
		t.Fatalf("all of them are at most %d bytes: %d", maxManifests, len(got))
	}
}

// What twitchfuture's code says about where it listens, which the planner never
// saw: it wrote a button waiting on 8080 for a server on 3664.
func TestHintsTellWhereTheCodeListens(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "internal/server/config.go", "package server\n\nfunc load() Config {\n\treturn Config{\n\t\tAddr: getenv(\"CHATBOSS_ADDR\", \":3664\"),\n\t\tDev:  os.Getenv(\"CHATBOSS_DEV\") == \"1\",\n\t\tKey:  getenv(\"CHATBOSS_API_KEY\", \"sk-do-not-read-this\"),\n\t}\n}\n")
	writeFile(t, root, "web/server.js", "const port = process.env.PORT || 3000;\napp.listen(port);\n")
	writeFile(t, root, "app.py", "app.run(host='0.0.0.0', port=5000)\n")
	writeFile(t, root, "Dockerfile", "FROM golang\nEXPOSE 3664\n")
	got := Manifests(root)
	for _, want := range []string{
		`internal/server/config.go:5　getenv("CHATBOSS_ADDR", ":3664")`,
		"web/server.js:1　process.env.PORT || 3000",
		"web/server.js:2　listen(port",
		"app.py:1　run(host='0.0.0.0', port=5000",
		"Dockerfile:2　EXPOSE 3664",
		"CHATBOSS_ADDR、CHATBOSS_DEV、PORT",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "do-not-read-this") || strings.Contains(got, "API_KEY") {
		t.Errorf("a secret was told:\n%s", got)
	}
}

func TestHintsLeaveOutWhatTheyShouldNotRead(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".env", "PORT=1111\n")
	writeFile(t, root, "secrets.json", `{"port": 2222}`)
	writeFile(t, root, "node_modules/x/index.js", "app.listen(3333)\n")
	writeFile(t, root, "server_test.go", "http.ListenAndServe(\":4444\", nil)\n")
	writeFile(t, root, ".hidden/main.go", "http.ListenAndServe(\":5555\", nil)\n")
	writeFile(t, root, "notes.txt", "listen(6666)\n")
	if got := Hints(root); got != "" {
		t.Fatalf("read what it should not:\n%s", got)
	}
}

func TestHintsStayFew(t *testing.T) {
	root := t.TempDir()
	var b strings.Builder
	for i := range 100 {
		fmt.Fprintf(&b, "const a%d = \"http://localhost:%d/x\"\n", i, 4000+i)
	}
	writeFile(t, root, "urls.js", b.String())
	if got := Hints(root); strings.Count(got, "\n- ") > maxHints {
		t.Fatalf("too many:\n%s", got)
	}
}

func TestEnvironmentSaysHowCommandsRun(t *testing.T) {
	env := Environment()
	if runtime.GOOS == "windows" && (!strings.Contains(env, "cmd.exe") || !strings.Contains(env, `set "名稱=值" && 指令`)) {
		t.Fatalf("%s", env)
	}
	if runtime.GOOS != "windows" && !strings.Contains(env, "sh -c") {
		t.Fatalf("%s", env)
	}
}
