package gocode

import (
	"bytes"
	"go/ast"
	"go/printer"
	"go/token"
	"strings"
)

// shapeOf adds a file's public interface to its package's shape: every
// exported function, type, method, constant and variable, with what the
// package's users depend on (types and signatures, not parameter names or
// bodies). Unexported struct fields and interface methods are left out.
func shapeOf(fset *token.FileSet, f *ast.File, shapes map[string]map[string]string, dir string) {
	if f.Name != nil && f.Name.Name == "main" {
		return // a command has no users
	}
	shape := shapes[dir]
	if shape == nil {
		shape = map[string]string{}
		shapes[dir] = shape
	}
	p := &shaper{fset: fset}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if !d.Name.IsExported() {
				continue
			}
			if d.Recv == nil {
				shape[d.Name.Name] = "func" + p.typeParams(d.Type.TypeParams) + p.signature(d.Type)
				continue
			}
			recv := receiverType(d.Recv)
			if recv == "" || !ast.IsExported(recv) {
				continue
			}
			ptr := ""
			if _, ok := d.Recv.List[0].Type.(*ast.StarExpr); ok {
				ptr = "*"
			}
			shape[recv+"."+d.Name.Name] = "func (" + ptr + recv + ") " + d.Name.Name + p.signature(d.Type)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch sp := spec.(type) {
				case *ast.TypeSpec:
					if !sp.Name.IsExported() {
						continue
					}
					eq := " "
					if sp.Assign.IsValid() {
						eq = " = "
					}
					shape[sp.Name.Name] = "type " + sp.Name.Name + p.typeParams(sp.TypeParams) + eq + p.typ(sp.Type)
				case *ast.ValueSpec:
					kind := "var"
					if d.Tok == token.CONST {
						kind = "const"
					}
					for _, n := range sp.Names {
						if !n.IsExported() {
							continue
						}
						line := kind + " " + n.Name
						if sp.Type != nil {
							line += " " + p.typ(sp.Type)
						}
						shape[n.Name] = line
					}
				}
			}
		}
	}
}

type shaper struct{ fset *token.FileSet }

func receiverType(recv *ast.FieldList) string {
	if recv == nil || len(recv.List) == 0 {
		return ""
	}
	t := recv.List[0].Type
	if s, ok := t.(*ast.StarExpr); ok {
		t = s.X
	}
	switch x := t.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.IndexExpr: // generic receiver T[K]
		if id, ok := x.X.(*ast.Ident); ok {
			return id.Name
		}
	case *ast.IndexListExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			return id.Name
		}
	}
	return ""
}

// typ prints a type, keeping only what users see of structs and interfaces.
func (p *shaper) typ(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StructType:
		var parts []string
		for _, fld := range t.Fields.List {
			ty := p.typ(fld.Type)
			if len(fld.Names) == 0 { // embedded
				if ast.IsExported(embeddedName(fld.Type)) {
					parts = append(parts, ty)
				}
				continue
			}
			for _, n := range fld.Names {
				if n.IsExported() {
					part := n.Name + " " + ty
					if fld.Tag != nil {
						part += " " + fld.Tag.Value
					}
					parts = append(parts, part)
				}
			}
		}
		return "struct{" + strings.Join(parts, "; ") + "}"
	case *ast.InterfaceType:
		var parts []string
		for _, m := range t.Methods.List {
			if len(m.Names) == 0 { // embedded interface or type union
				parts = append(parts, p.typ(m.Type))
				continue
			}
			ft, ok := m.Type.(*ast.FuncType)
			for _, n := range m.Names {
				if n.IsExported() && ok {
					parts = append(parts, n.Name+p.signature(ft))
				}
			}
		}
		return "interface{" + strings.Join(parts, "; ") + "}"
	case *ast.FuncType:
		return "func" + p.signature(t)
	case *ast.StarExpr:
		return "*" + p.typ(t.X)
	case *ast.ArrayType:
		if t.Len == nil {
			return "[]" + p.typ(t.Elt)
		}
		return "[" + p.print(t.Len) + "]" + p.typ(t.Elt)
	case *ast.MapType:
		return "map[" + p.typ(t.Key) + "]" + p.typ(t.Value)
	case *ast.ChanType:
		switch t.Dir {
		case ast.SEND:
			return "chan<- " + p.typ(t.Value)
		case ast.RECV:
			return "<-chan " + p.typ(t.Value)
		}
		return "chan " + p.typ(t.Value)
	}
	return p.print(e)
}

func embeddedName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return embeddedName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.IndexExpr:
		return embeddedName(t.X)
	case *ast.IndexListExpr:
		return embeddedName(t.X)
	}
	return ""
}

// signature is "(params) results" with types only: renaming a parameter does
// not change the shape.
func (p *shaper) signature(ft *ast.FuncType) string {
	s := "(" + p.fields(ft.Params) + ")"
	if ft.Results == nil || len(ft.Results.List) == 0 {
		return s
	}
	res := p.fields(ft.Results)
	if len(ft.Results.List) == 1 && len(ft.Results.List[0].Names) <= 1 {
		return s + " " + res
	}
	return s + " (" + res + ")"
}

func (p *shaper) fields(fl *ast.FieldList) string {
	if fl == nil {
		return ""
	}
	var parts []string
	for _, fld := range fl.List {
		ty := p.typ(fld.Type)
		n := len(fld.Names)
		if n == 0 {
			n = 1
		}
		for i := 0; i < n; i++ {
			parts = append(parts, ty)
		}
	}
	return strings.Join(parts, ", ")
}

func (p *shaper) typeParams(fl *ast.FieldList) string {
	if fl == nil || len(fl.List) == 0 {
		return ""
	}
	var parts []string
	for _, fld := range fl.List {
		c := p.typ(fld.Type)
		for range fld.Names {
			parts = append(parts, c) // names do not matter, constraints do
		}
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func (p *shaper) print(e ast.Expr) string {
	var b bytes.Buffer
	printer.Fprint(&b, p.fset, e)
	return b.String()
}
