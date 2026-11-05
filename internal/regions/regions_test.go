package regions

import (
	"reflect"
	"testing"
)

// The same cases as the file view's (code.test.ts), so both agree.
func TestBraces(t *testing.T) {
	src := []string{
		"package main",
		"",
		"// Turn says { not a brace }",
		"func Turn(",
		"\ta int,",
		") int {",
		"\ts := \"}\"",
		"\tif a > 1 {",
		"\t\treturn 2",
		"\t}",
		"\treturn 1",
		"}",
	}
	got := Find(src, Of("main.go"))
	want := []Region{{4, 12, "func Turn("}, {8, 10, "if a > 1"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("regions = %v", got)
	}
	allman := []string{"class Cube", "{", "  void Spin()", "  {", "  }", "}"}
	if got := Find(allman, LangC); !reflect.DeepEqual(got, []Region{{1, 6, "class Cube"}, {3, 5, "void Spin()"}}) {
		t.Fatalf("allman = %v", got)
	}
}

func TestIndentsAndSections(t *testing.T) {
	py := []string{"def a():", "    x = 1", "", "    if x:", "        pass", "def b():", "    pass"}
	var spans [][2]int
	for _, r := range Find(py, LangPy) {
		spans = append(spans, [2]int{r.Start, r.End})
	}
	if !reflect.DeepEqual(spans, [][2]int{{1, 5}, {4, 5}, {6, 7}}) {
		t.Fatalf("python = %v", spans)
	}
	md := []string{"# T", "", "## A", "a", "", "## B", "b", "### B1", "c"}
	if got := Find(md, Of("README.md")); !reflect.DeepEqual(got, []Region{{1, 9, "T"}, {3, 4, "A"}, {6, 9, "B"}, {8, 9, "B1"}}) {
		t.Fatalf("markdown = %v", got)
	}
}

func TestAt(t *testing.T) {
	js := Lines("export const COLORS = [\"白\", \"黃\"];\r\n\r\nexport function turn(state, move) {\r\n  const next = state.slice();\r\n  return next;\r\n}\r\n")
	r, ok := At(js, Of("src/cube.js"), 3)
	if !ok || r.Start != 3 || r.End != 6 {
		t.Fatalf("function = %v %v", r, ok)
	}
	if r, _ := At(js, LangC, 1); r.Start != 1 || r.End != 1 {
		t.Fatalf("one line = %v", r)
	}
	if _, ok := At(js, LangC, 0); ok {
		t.Fatal("line 0 is no line")
	}
	if Text(js, Region{Start: 4, End: 5}) != "  const next = state.slice();\n  return next;" {
		t.Fatalf("text = %q", Text(js, Region{Start: 4, End: 5}))
	}
	if Hash("a") == Hash("b") || len(Hash("a")) != 16 {
		t.Fatal("hash")
	}
}
