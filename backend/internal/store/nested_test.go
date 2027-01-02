package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// The state has one lock: a function given to Read or Update that calls
// Read, Update or Log on the store again waits for itself, and the whole
// interface freezes. LogLocked is the one to call there.
func TestNoNestedStoreCalls(t *testing.T) {
	isStore := func(e ast.Expr) bool {
		switch x := e.(type) {
		case *ast.SelectorExpr:
			return x.Sel.Name == "store"
		}
		return false
	}
	call := func(n ast.Node) (*ast.CallExpr, string) {
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return nil, ""
		}
		if sel, ok := c.Fun.(*ast.SelectorExpr); ok && isStore(sel.X) {
			return c, sel.Sel.Name
		}
		return nil, ""
	}
	set := token.NewFileSet()
	seen := 0
	err := filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(set, p, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			c, name := call(n)
			if c == nil || (name != "Read" && name != "Update") {
				return true
			}
			for _, a := range c.Args {
				fn, ok := a.(*ast.FuncLit)
				if !ok {
					continue
				}
				seen++
				ast.Inspect(fn.Body, func(in ast.Node) bool {
					if _, ok := in.(*ast.GoStmt); ok {
						return false
					}
					if _, inner := call(in); inner == "Read" || inner == "Update" || inner == "Log" {
						t.Errorf("%s: store.%s inside store.%s waits for itself", set.Position(in.Pos()), inner, name)
					}
					return true
				})
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 100 {
		t.Fatalf("only %d closures seen: the check no longer looks at the right code", seen)
	}
}
