package gocode

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShapes(t *testing.T) {
	root := t.TempDir()
	write := func(rel, text string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o644)
	}
	write("go.mod", "module example\n")
	write("combat/damage.go", `package combat

import "fmt"

// Damage is one hit.
type Damage struct {
	Amount int `+"`json:\"amount\"`"+`
	secret string
}

type Dealer interface {
	Deal(target string, d Damage) error
	internal()
}

const MaxCrit = 3
var Debug bool
var hidden = 1

func Crit(base, times int) (int, error) { return base * times, fmt.Errorf("x") }
func helper() {}

func (d *Damage) Double() Damage { return *d }
func (d Damage) inner() {}

func Map[K comparable, V any](m map[K]V) []K { return nil }
`)
	write("combat/damage_test.go", "package combat\n\nfunc TestOnly() {}\n")
	write("cmd/app/main.go", "package main\n\nfunc Exported() {}\n")
	write("broken/b.go", "package broken\n\nimport \"example/combat\"\n\nfunc F( {\n")

	code, err := Scan(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"Damage":        "type Damage struct{Amount int `json:\"amount\"`}",
		"Dealer":        "type Dealer interface{Deal(string, Damage) error}",
		"MaxCrit":       "const MaxCrit",
		"Debug":         "var Debug bool",
		"Crit":          "func(int, int) (int, error)",
		"Damage.Double": "func (*Damage) Double() Damage",
		"Map":           "func[comparable, any](map[K]V) []K",
	}
	got := code.Shapes["combat"]
	if len(got) != len(want) {
		t.Errorf("shape has %d names: %v", len(got), got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if len(code.Shapes["cmd/app"]) != 0 {
		t.Errorf("a command has a shape: %v", code.Shapes["cmd/app"])
	}
	// A file that does not parse: its imports still count, its shape is unknown.
	if !code.Unparsed["broken"] || len(code.Imports["broken/b.go"]) != 1 {
		t.Errorf("broken: unparsed %v, imports %v", code.Unparsed["broken"], code.Imports["broken/b.go"])
	}
	// Renaming a parameter does not change the shape.
	write("combat/damage.go", `package combat

type Damage struct {
	Amount int `+"`json:\"amount\"`"+`
}

func Crit(x, y int) (int, error) { return x * y, nil }
`)
	code2, _ := Scan(root, Options{})
	if code2.Shapes["combat"]["Crit"] != want["Crit"] {
		t.Errorf("renamed parameters changed the shape: %q", code2.Shapes["combat"]["Crit"])
	}
}
