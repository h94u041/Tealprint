package verify

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func writeAt(t *testing.T, root, rel string, at time.Time) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestProducedIsWhatChangedSinceTheRunStarted(t *testing.T) {
	root := t.TempDir()
	start := time.Now()
	old := start.Add(-time.Hour)
	writeAt(t, root, "src/main.go", old)
	writeAt(t, root, "out/report.html", start.Add(2*time.Second))
	writeAt(t, root, "out/chart.svg", start.Add(time.Second))
	for _, skipped := range []string{".git/index", ".tealprint/actions.md", ".tig/HEAD", ".tig/objects/f3/f34d", ".some-tool/state", "node_modules/x/y.js", "web/node_modules/z.js", "vendor/a.go"} {
		writeAt(t, root, skipped, start.Add(time.Second))
	}
	got := Produced(root, start)
	if want := []string{"out/report.html", "out/chart.svg"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v (newest first, without what says nothing about a result)", got, want)
	}
}

func TestProducedStaysShort(t *testing.T) {
	root := t.TempDir()
	start := time.Now()
	for i := range maxProduced + 5 {
		writeAt(t, root, fmt.Sprintf("out/%d.txt", i), start.Add(time.Second))
	}
	if got := Produced(root, start); len(got) != maxProduced {
		t.Fatalf("%d files listed, at most %d", len(got), maxProduced)
	}
	if got := Produced(t.TempDir(), start); got != nil {
		t.Fatalf("nothing changed: %v", got)
	}
}

// A command that wrote a file says so when it ends; what keeps running says nothing.
func TestARunReportsWhatItProduced(t *testing.T) {
	root := t.TempDir()
	m := NewManager()
	command := "echo made > made.txt"
	if err := m.Start(context.Background(), Job{ID: "a", Project: "p", Root: root, Kind: KindCommand, Command: command}); err != nil {
		t.Fatal(err)
	}
	if !m.Wait("a", 20*time.Second) {
		t.Fatal("it did not end")
	}
	st, _ := m.Status("a")
	if !slices.Equal(st.Produced, []string{"made.txt"}) {
		t.Fatalf("produced: %v (%s)", st.Produced, st.Output)
	}
	if m.Focus("a") {
		t.Fatal("something that ended has no window to go to")
	}
	if m.Focus("nothing") {
		t.Fatal("something that never ran has no window to go to")
	}
}
