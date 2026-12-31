package unit_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"
)

// Every DetailEnrich in the catalog names a function that is one call of the
// engine, so no type can answer a denied read, a disk-seeded row or a second
// open by rules of its own.
func TestT261_EveryDetailEnrichIsAnEngineDeclaration(t *testing.T) {
	files, err := filepath.Glob("../../core/aws/*.go")
	if err != nil {
		t.Fatal(err)
	}
	engine := map[string]bool{}
	named := map[string]string{}
	fset := token.NewFileSet()
	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if n.Body == nil || len(n.Body.List) == 0 {
					return true
				}
				ret, ok := n.Body.List[len(n.Body.List)-1].(*ast.ReturnStmt)
				if !ok || len(ret.Results) != 1 {
					return true
				}
				call, ok := ret.Results[0].(*ast.CallExpr)
				if !ok {
					return true
				}
				fn, ok := call.Fun.(*ast.Ident)
				engine[n.Name.Name] = ok && fn.Name == "enrichDetail" && !t261Branches(n.Body)
			case *ast.KeyValueExpr:
				if key, ok := n.Key.(*ast.Ident); ok && key.Name == "DetailEnrich" {
					id, _ := n.Value.(*ast.Ident)
					if id == nil {
						t.Errorf("%s: DetailEnrich is not a named engine declaration", fset.Position(n.Pos()))
						return true
					}
					named[id.Name] = fset.Position(n.Pos()).String()
				}
			}
			return true
		})
	}
	if len(named) == 0 {
		t.Fatal("no DetailEnrich found in core/aws")
	}
	for name, at := range named {
		if !engine[name] {
			t.Errorf("%s: %s does not only call enrichDetail", at, name)
		}
	}
}

// t261Branches reports whether body has a return of its own before its last
// statement, which would answer the detail without the engine.
func t261Branches(body *ast.BlockStmt) bool {
	for _, stmt := range body.List[:len(body.List)-1] {
		if _, assign := stmt.(*ast.AssignStmt); !assign {
			return true
		}
	}
	return false
}
