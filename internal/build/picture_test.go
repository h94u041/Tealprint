package build_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"tealprint/internal/blocks"
	"tealprint/internal/build"
	"tealprint/internal/events"
)

// The picture comes from tig (spec 32): a construction's commit and the
// sentence naming it are one block, a sentence with no hashid is dashed, and
// the set handed to the next construction follows the relations.
func TestThePictureComesFromTig(t *testing.T) {
	ctx := context.Background()
	p, block := setupTigProject(t)
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	write(t, p.Root, tigMain, "# 專案\n\n攻擊可以暴擊。\n")
	r := tigRunner(build.Binding{Commits: []build.BindCommit{
		{Intent: "加入暴擊", Paths: []string{"src/combat/a.ts"}, Sentences: []build.BindSentence{{Text: "攻擊可以暴擊。"}}},
	}})
	proposeAndRun(t, r, p, block)
	write(t, p.Root, tigMain, readMain(t, p)+"\n\n還沒做的功能。\n")
	build.ForgetPicture(p)

	pic, rel := build.PictureOf(ctx, p)
	if rel == nil {
		t.Fatal("no relations")
	}
	owners := pic.Of("", "src/combat/a.ts")
	if len(owners) == 0 || owners[0].Dashed() || !strings.HasPrefix(owners[0].ID, "t-") {
		t.Fatalf("the built file's block = %+v\npicture = %+v", owners, pic)
	}
	b := owners[0]
	if len(b.Commits) != 1 || len(b.Sentences) == 0 || b.Sentences[0].Text != "攻擊可以暴擊。" {
		t.Fatalf("block = %+v", b)
	}
	dashed := false
	for _, o := range pic.Blocks {
		if o.Dashed() {
			dashed = true
			for _, s := range o.Sentences {
				if len(s.IDs) > 0 {
					t.Errorf("a dashed block has a marked sentence: %+v", s)
				}
			}
		}
	}
	if !dashed {
		t.Errorf("the sentence not built yet is not dashed: %+v", pic.Blocks)
	}

	// What the block holds is the set: nothing else goes to the builder.
	set, err := build.BlockSet(ctx, p, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(set.Files, "src/combat/a.ts") || len(set.Commits) != 1 {
		t.Errorf("set = %+v", set)
	}
	if !strings.Contains(build.AboutBlock(ctx, p, b.ID), "攻擊可以暴擊。") {
		t.Errorf("about = %s", build.AboutBlock(ctx, p, b.ID))
	}

	// The screens read the same picture.
	node, ok := build.NodeOf(ctx, p, b.ID)
	if !ok || node.Node.Attrs["kind"] != blocks.KindBuilt {
		t.Errorf("node = %+v", node)
	}
	if !build.HasBlock(ctx, p, b.ID) || build.HasBlock(ctx, p, "nope") {
		t.Error("HasBlock")
	}
}
