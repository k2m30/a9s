package unit_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// t7aDevNextPageReaders are the functions that read IsTruncated as "a next
// page exists": the load-more and continuation decisions. Every other
// question about a count or a list being whole is PaginationMeta.LowerBound,
// which also counts a walk that could not list some of its rows.
var t7aDevNextPageReaders = map[string]bool{
	"core/app/list_body.go:applyResourcesLoaded":                   true,
	"core/runtime/executor.go:ExecuteTaskAt":                       true,
	"core/runtime/handlers_navigate.go:listSeedEntry":              true,
	"core/runtime/handlers_related.go:relatedFetchTasks":           true,
	"core/runtime/probes.go:ProbeResourceAvailability":             true,
	"core/runtime/rowstore_observe.go:resolveCachedPagePagination": true,
}

func TestT7aDev_CompletenessIsReadThroughLowerBound(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	for _, dir := range []string{"core/app", "core/runtime", "core/session", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				writes := map[ast.Expr]bool{}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					switch v := n.(type) {
					case *ast.AssignStmt:
						for _, lhs := range v.Lhs {
							writes[lhs] = true
						}
					case *ast.SelectorExpr:
						if v.Sel.Name == "IsTruncated" && !writes[v] && !t7aDevNextPageReaders[filepath.ToSlash(rel)+":"+fn.Name.Name] {
							t.Errorf("%s reads IsTruncated in %s; a count or list completeness question reads PaginationMeta.LowerBound", fset.Position(v.Pos()), fn.Name.Name)
						}
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
