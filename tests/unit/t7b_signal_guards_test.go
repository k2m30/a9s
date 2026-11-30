package unit_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/resource"
)

// Every type with a Wave 2 pass declares its reads as signals, and its
// catalog field list and Wave 2 code list are what those signals declare and
// nothing beside them. A code belongs to one signal: the fold replaces a code
// by the answer of the signal that raises it, which needs exactly one such
// signal.
func TestT7b_EveryWave2TypeListsAreItsSignals(t *testing.T) {
	for _, w := range awsclient.AllWave2() {
		t.Run(w.ShortName, func(t *testing.T) {
			td := resource.TypeDef(w.ShortName)
			if td == nil {
				t.Fatalf("%s not registered", w.ShortName)
			}
			signals := t7aSignalsOf(t, w.ShortName)
			var codes, fields, names []string
			owner := map[string]string{}
			for _, s := range signals {
				if s.name == "" {
					t.Errorf("a %s signal has no name", w.ShortName)
				}
				names = append(names, s.name)
				for _, c := range s.codes {
					if prev, dup := owner[c]; dup && prev != s.name {
						t.Errorf("%s: code %s is declared by signals %s and %s", w.ShortName, c, prev, s.name)
					}
					owner[c] = s.name
				}
				codes = append(codes, s.codes...)
				fields = append(fields, s.fields...)
			}
			if len(t7aSorted(names)) != len(names) {
				t.Errorf("%s: signal names repeat: %v", w.ShortName, names)
			}
			var catalogCodes []string
			for _, def := range td.Findings {
				if def.Source == "wave2" {
					catalogCodes = append(catalogCodes, string(def.Code))
				}
			}
			if got, want := t7aSorted(codes), t7aSorted(catalogCodes); !slices.Equal(got, want) {
				t.Errorf("%s: signals declare codes %v, the catalog's Wave 2 findings are %v", w.ShortName, got, want)
			}
			if got, want := t7aSorted(fields), t7aSorted(td.IssueEnricherFieldKeys); !slices.Equal(got, want) {
				t.Errorf("%s: signals declare fields %v, IssueEnricherFieldKeys is %v", w.ShortName, got, want)
			}
		})
	}
}

func t7bEnricherFiles(t *testing.T, w awsclient.Wave2Entry) []string {
	t.Helper()
	var files []string
	for _, s := range w.Enricher.Signals {
		judge := reflect.ValueOf(s).Elem().FieldByName("Judge")
		if !judge.IsValid() || judge.IsNil() {
			continue
		}
		if fn := runtime.FuncForPC(judge.Pointer()); fn != nil {
			if file, _ := fn.FileLine(fn.Entry()); (strings.HasSuffix(file, "_issue_enrichment.go") || strings.HasPrefix(filepath.Base(file), strings.ReplaceAll(w.ShortName, "-", "_")+".")) && !slices.Contains(files, file) {
				files = append(files, file)
			}
		}
	}
	own := filepath.Join("..", "..", "core", "aws", strings.ReplaceAll(w.ShortName, "-", "_")+"_issue_enrichment.go")
	if abs, err := filepath.Abs(own); err == nil {
		if _, statErr := os.Stat(abs); statErr == nil && !slices.Contains(files, abs) {
			files = append(files, abs)
		}
	}
	if len(files) == 0 {
		t.Fatalf("%s: no source file found for its Wave 2 pass", w.ShortName)
	}
	return files
}

func t7bCallName(call *ast.CallExpr) string {
	fn := call.Fun
	if ix, ok := fn.(*ast.IndexExpr); ok {
		fn = ix.X
	}
	if ix, ok := fn.(*ast.IndexListExpr); ok {
		fn = ix.X
	}
	switch f := fn.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		return f.Sel.Name
	}
	return ""
}

// t7bSyncPrimitives are the hand-written locks and once-reads a signal's
// shared read replaces.
var t7bSyncPrimitives = []string{"Mutex", "RWMutex", "Once", "OnceValue", "OnceValues", "OnceFunc"}

// A type's Wave 2 files call none of the bookkeeping helpers and hold no lock
// or once-read of their own: the framework caps, loops, locks, marks, shares a
// keyed read and aggregates the failures for every signal.
func TestT7b_EveryWave2TypeCallsNoSkeletonHelper(t *testing.T) {
	helpers := append(slices.Clone(t7aSkeletonHelpers), "forEachFieldRow", "JoinAggregates")
	for _, w := range awsclient.AllWave2() {
		t.Run(w.ShortName, func(t *testing.T) {
			fset := token.NewFileSet()
			for _, path := range t7bEnricherFiles(t, w) {
				if filepath.Base(path) == "issue_signals.go" || filepath.Base(path) == "issue_enrichment.go" {
					t.Fatalf("%s: Wave 2 function lives in the framework file %s", w.ShortName, path)
				}
				file, err := parser.ParseFile(fset, path, nil, 0)
				if err != nil {
					t.Fatalf("parse %s: %v", path, err)
				}
				ast.Inspect(file, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.CallExpr:
						if name := t7bCallName(n); slices.Contains(helpers, name) {
							t.Errorf("%s calls %s; a signal's reads are run by the framework", fset.Position(n.Pos()), name)
						}
					case *ast.SelectorExpr:
						if x, ok := n.X.(*ast.Ident); ok && x.Name == "sync" && slices.Contains(t7bSyncPrimitives, n.Sel.Name) {
							t.Errorf("%s uses sync.%s; a read many rows share is a signal's Key", fset.Position(n.Pos()), n.Sel.Name)
						}
					}
					return true
				})
			}
		})
	}
}

// t7bDeletedSkeleton is the adapter and the per-enricher skeleton the signal
// framework replaces: once every type declares signals nothing calls them.
var t7bDeletedSkeleton = []string{
	"legacyRun", "capAtEnrichmentCap", "fieldOnlyCap", "ForEachRow", "forEachFieldRow",
	"MarkSkipped", "MarkUnusable", "SetTruncated",
}

func t7bProductionFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return files
}

// The tree runs every Wave 2 pass through its signals: no adapter for a pass
// without them is declared, and no production file calls a helper of the
// per-enricher skeleton.
func TestT7b_NoLegacyAdapterOrSkeletonCall(t *testing.T) {
	files := t7bProductionFiles(t, filepath.Join("..", "..", "core"))
	if len(files) < 100 {
		t.Fatalf("found %d production files under core/; the walk lost the tree", len(files))
	}
	fset := token.NewFileSet()
	for _, path := range files {
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, decl := range file.Decls {
			if fd, ok := decl.(*ast.FuncDecl); ok && fd.Name.Name == "legacyRun" {
				t.Errorf("%s declares legacyRun", fset.Position(fd.Pos()))
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if name := t7bCallName(call); slices.Contains(t7bDeletedSkeleton, name) {
					t.Errorf("%s calls %s", fset.Position(call.Pos()), name)
				}
			}
			return true
		})
	}
}

// A catalog literal's enricher field list is derived from its signals, never
// written out by hand beside them.
func TestT7b_EnricherFieldListsAreDerived(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "core", "aws", "catalog_*.go"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no catalog files: %v", err)
	}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		t.Run(filepath.Base(path), func(t *testing.T) {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				kv, ok := n.(*ast.KeyValueExpr)
				if !ok {
					return true
				}
				if key, ok := kv.Key.(*ast.Ident); !ok || key.Name != "IssueEnricherFieldKeys" {
					return true
				}
				if call, ok := kv.Value.(*ast.CallExpr); !ok || t7bCallName(call) != "signalFields" {
					t.Errorf("%s: IssueEnricherFieldKeys is written by hand; derive it with signalFields", fset.Position(kv.Pos()))
				}
				return true
			})
		})
	}
}
