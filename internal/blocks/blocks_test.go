package blocks_test

import (
	"strings"
	"testing"

	"tealprint/internal/blocks"
)

// Before anything is written, all code is one block no sentence reaches;
// documents are design, not code.
func TestWithoutRelationsAllCodeIsRest(t *testing.T) {
	pic := blocks.Derive(nil, []string{"src/a.go", "src/b.go", "README.md"})
	if len(pic.Blocks) != 1 || pic.Blocks[0].ID != blocks.RestID || pic.Blocks[0].Dashed() {
		t.Fatalf("picture = %+v", pic)
	}
	if got := strings.Join(pic.Blocks[0].Files, ","); got != "src/a.go,src/b.go" {
		t.Errorf("files = %s", got)
	}
	if bs := pic.Of("", "src/a.go"); len(bs) != 1 || bs[0].ID != blocks.RestID {
		t.Errorf("of a file = %+v", bs)
	}
	if bs := pic.Of("", "README.md"); len(bs) != 0 {
		t.Errorf("a document is in no block: %+v", bs)
	}
}

// Folders are what the inside of a block with no commits shows.
func TestFolders(t *testing.T) {
	fs := blocks.Folders([]string{"src/a.go", "src/b.go", "web/c.ts"})
	if len(fs) != 2 || fs[0].Path != "src" || len(fs[0].Files) != 2 || fs[1].Path != "web" {
		t.Fatalf("folders = %+v", fs)
	}
}
