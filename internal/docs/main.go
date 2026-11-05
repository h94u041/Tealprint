package docs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/h94u041/tig"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/store"
)

// MainDoc is the project's main document: the root in .tig/config when the
// project has one, otherwise .tealprint/tealprint.md.
func MainDoc(root string) string {
	r := tig.Open(root)
	if _, err := os.Stat(filepath.Join(r.Dir, "config")); err != nil {
		return ProjectPath
	}
	c, err := r.Config()
	if err != nil || c.Root == "" {
		return ProjectPath
	}
	return c.Root
}

// InferredDoc is where a project's guesses wait: sentences an AI inferred, which
// are not the design until you agree with them.
const InferredDoc = ".tealprint/inferred.md"

// InferredDocOf is the project's inferred document.
func InferredDocOf(root string) string {
	cfg, err := tig.Open(root).Config()
	if err != nil {
		return InferredDoc
	}
	return cfg.InferredDoc()
}

// Refresh records a document's content on disk as a new version, for a change
// TealPrint made to the file itself (hashids written into its sentences). A
// main document with no Document yet gets one; other files have none to update.
func Refresh(ctx context.Context, en *engine.Engine, objects store.Objects, root, path, actor, reason string) error {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		return err
	}
	var doc *graph.Node
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Document" && n.Attrs["path"] == path {
				c := *n
				doc = &c
			}
		}
	})
	if doc == nil {
		name, kind := "專案工作文檔", KindProject
		switch path {
		case MainDoc(root):
		case InferredDocOf(root):
			name, kind = "推測文檔", KindInferred
		default:
			return nil
		}
		id := ids.New()
		if _, err := en.Execute(ctx, events.ActorTealPrint, []engine.Command{command(engine.CreateNode, 0, map[string]any{"id": id, "type": "Document", "attrs": map[string]any{
			"name": name, "kind": kind, "path": path, "status": StatusWriting,
		}})}); err != nil {
			return err
		}
		d, _ := en.Projection().Detail(id)
		doc = &d.Node
	}
	if version(doc) == 0 && doc.Attrs["status"] == StatusAsking {
		return nil // its questions are still out: the first version comes from the answers
	}
	_, err = record(ctx, en, objects, *doc, string(data), actor, reason)
	return err
}

// MoveMain points the project's main document at another path. A file at the
// new path is used as it is; with none there, the old one moves there. The
// caller writes the new root into .tig/config afterwards.
func MoveMain(ctx context.Context, en *engine.Engine, root, to string) error {
	from := MainDoc(root)
	if from == to {
		return nil
	}
	oldFull := filepath.Join(root, filepath.FromSlash(from))
	newFull := filepath.Join(root, filepath.FromSlash(to))
	if _, err := os.Stat(newFull); errors.Is(err, os.ErrNotExist) {
		if _, err := os.Stat(oldFull); err == nil {
			if err := os.MkdirAll(filepath.Dir(newFull), 0o755); err != nil {
				return err
			}
			if err := os.Rename(oldFull, newFull); err != nil {
				return fmt.Errorf("移動主文檔：%w", err)
			}
		}
	}
	var cmds []engine.Command
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Document" && n.Attrs["kind"] == KindProject {
				cmds = append(cmds, command(engine.UpdateNode, n.Revision, map[string]any{"id": n.ID, "attrs": map[string]any{"path": to}}))
			}
		}
	})
	if len(cmds) == 0 {
		return nil
	}
	_, err := en.Execute(ctx, events.ActorUser, cmds)
	return err
}

// Sentence is a sentence of the design to write, and the section it goes in.
type Sentence struct {
	Text  string
	Under string
}

// AddSentences writes sentences into the main document, with no commit yet:
// that is what a dashed block is (spec 32). It is a new version of the document.
func AddSentences(ctx context.Context, en *engine.Engine, objects store.Objects, root string, sentences []Sentence, actor, reason string) error {
	if len(sentences) == 0 {
		return nil
	}
	path := MainDoc(root)
	full := filepath.Join(root, filepath.FromSlash(path))
	content, err := os.ReadFile(full)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	next := content
	for _, s := range sentences {
		if next, err = tig.AddSentence(path, next, s.Text, s.Under); err != nil {
			return err
		}
	}
	if bytes.Equal(next, content) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(full, next, 0o644); err != nil {
		return err
	}
	return Refresh(ctx, en, objects, root, path, actor, reason)
}

// AdoptInferred takes in an inferred document written outside TealPrint (an
// agent working through tig directly), so you can see what it guessed.
func AdoptInferred(ctx context.Context, en *engine.Engine, objects store.Objects, root, actor string) error {
	path := InferredDocOf(root)
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(path))); err != nil {
		return nil
	}
	known := false
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Document" && n.Attrs["path"] == path {
				known = true
			}
		}
	})
	if known {
		return nil
	}
	return Refresh(ctx, en, objects, root, path, actor, "收進推測文檔")
}
