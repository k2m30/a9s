package unit_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/resource"
)

var t7aSignalTypes = []string{"lambda", "dbi", "glue", "ec2", "vpc"}

type t7aSignalDecl struct {
	name   string
	codes  []string
	fields []string
}

func t7aStrings(t *testing.T, owner string, v reflect.Value) []string {
	t.Helper()
	if v.Kind() != reflect.Slice {
		t.Fatalf("%s is a %s, want a slice", owner, v.Kind())
	}
	out := make([]string, 0, v.Len())
	for i := range v.Len() {
		e := v.Index(i)
		if e.Kind() != reflect.String {
			t.Fatalf("%s holds %s values, want strings", owner, e.Kind())
		}
		out = append(out, e.String())
	}
	return out
}

// Reflection reads a generic Signal[T] behind an interface the same way as a
// plain struct.
func t7aSignalsOf(t *testing.T, short string) []t7aSignalDecl {
	t.Helper()
	e, ok := awsclient.Wave2EnricherFor(short)
	if !ok {
		t.Fatalf("%s has no Wave 2 enricher", short)
	}
	list := reflect.ValueOf(e).FieldByName("Signals")
	if !list.IsValid() {
		t.Fatalf("%s: awsclient.IssueEnricher has no Signals field; a converted type declares its Wave 2 reads there", short)
	}
	if list.Kind() != reflect.Slice || list.Len() == 0 {
		t.Fatalf("%s declares no signals", short)
	}
	var out []t7aSignalDecl
	for i := range list.Len() {
		s := list.Index(i)
		for s.Kind() == reflect.Interface || s.Kind() == reflect.Pointer {
			s = s.Elem()
		}
		if s.Kind() != reflect.Struct {
			t.Fatalf("%s signal %d is a %s, want a struct with Name, Codes and Fields", short, i, s.Kind())
		}
		name, codes, fields := s.FieldByName("Name"), s.FieldByName("Codes"), s.FieldByName("Fields")
		if !name.IsValid() || !codes.IsValid() || !fields.IsValid() {
			t.Fatalf("%s signal %d (%s) lacks one of Name, Codes, Fields", short, i, s.Type())
		}
		d := t7aSignalDecl{name: name.String()}
		d.codes = t7aStrings(t, short+"."+d.name+".Codes", codes)
		d.fields = t7aStrings(t, short+"."+d.name+".Fields", fields)
		out = append(out, d)
	}
	return out
}

func t7aSorted(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

// A converted type's catalog field list and Wave 2 code list are its
// signals' declarations and nothing beside them, and a code belongs to one
// signal: the fold replaces a code by the answer of the signal that raises
// it, which needs exactly one such signal.
func TestT7a_ConvertedTypeListsAreItsSignals(t *testing.T) {
	for _, short := range t7aSignalTypes {
		t.Run(short, func(t *testing.T) {
			td := resource.FindResourceType(short)
			if td == nil {
				t.Fatalf("%s not registered", short)
			}
			signals := t7aSignalsOf(t, short)
			var codes, fields, names []string
			owner := map[string]string{}
			for _, s := range signals {
				if s.name == "" {
					t.Errorf("a %s signal has no name", short)
				}
				names = append(names, s.name)
				for _, c := range s.codes {
					if prev, dup := owner[c]; dup && prev != s.name {
						t.Errorf("%s: code %s is declared by signals %s and %s", short, c, prev, s.name)
					}
					owner[c] = s.name
				}
				codes = append(codes, s.codes...)
				fields = append(fields, s.fields...)
			}
			if len(t7aSorted(names)) != len(names) {
				t.Errorf("%s: signal names repeat: %v", short, names)
			}
			var catalogCodes []string
			for _, def := range td.Findings {
				if def.Source == "wave2" {
					catalogCodes = append(catalogCodes, string(def.Code))
				}
			}
			if got, want := t7aSorted(codes), t7aSorted(catalogCodes); !slices.Equal(got, want) {
				t.Errorf("%s: signals declare codes %v, the catalog's Wave 2 findings are %v", short, got, want)
			}
			if got, want := t7aSorted(fields), t7aSorted(td.IssueEnricherFieldKeys); !slices.Equal(got, want) {
				t.Errorf("%s: signals declare fields %v, IssueEnricherFieldKeys is %v", short, got, want)
			}
		})
	}
}

var t7aSkeletonHelpers = []string{
	"capAtEnrichmentCap", "fieldOnlyCap", "ForEachRow", "ForEachParallel",
	"MarkSkipped", "MarkUnusable", "markUninspected", "markUnreached",
	"mergeRowResult", "newRowResult", "walkAccountPages", "AggregateFailures",
}

// A converted type's issue-enrichment file calls none of the bookkeeping
// helpers directly.
func TestT7a_ConvertedTypesCallNoSkeletonHelper(t *testing.T) {
	fset := token.NewFileSet()
	for _, short := range t7aSignalTypes {
		path := filepath.Join("..", "..", "core", "aws", short+"_issue_enrichment.go")
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fn := call.Fun
			if ix, ok := fn.(*ast.IndexExpr); ok {
				fn = ix.X
			}
			if ix, ok := fn.(*ast.IndexListExpr); ok {
				fn = ix.X
			}
			var name string
			switch f := fn.(type) {
			case *ast.Ident:
				name = f.Name
			case *ast.SelectorExpr:
				name = f.Sel.Name
			}
			if slices.Contains(t7aSkeletonHelpers, name) {
				t.Errorf("%s calls %s; a converted type's reads are run by the signal framework", fset.Position(call.Pos()), name)
			}
			return true
		})
	}
}
