// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
)

// r3601AWSCodeName reports whether a Go name or a field key reads an AWS
// error or failure code (errorCode, ErrorCode, FailureCode, StopCode, an
// issue's Code, error_code). A status enum AWS spells StatusCode is a state.
func r3601AWSCodeName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, "code") && !strings.HasPrefix(lower, "status")
}

// An AWS error or failure code is the token an operator searches the docs
// and the logs for, so no surface turns one into words: no call of
// HumanizeStatusPhrase reads a code, and no type declares a code field for
// humanizing.
func TestR3601Dev_NoAWSCodeIsHumanized(t *testing.T) {
	fset := token.NewFileSet()
	calls := 0
	err := filepath.WalkDir("../../core", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "HumanizeStatusPhrase" {
				return true
			}
			calls++
			for _, arg := range call.Args {
				ast.Inspect(arg, func(n ast.Node) bool {
					if id, ok := n.(*ast.Ident); ok && r3601AWSCodeName(id.Name) {
						t.Errorf("%s: HumanizeStatusPhrase reads the AWS code %s", fset.Position(call.Pos()), id.Name)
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
	if calls < 10 {
		t.Fatalf("found %d HumanizeStatusPhrase calls; the scan is not reading core", calls)
	}
	for _, td := range append(catalog.All(), catalog.AllChildren()...) {
		for _, key := range td.HumanizeFields {
			if r3601AWSCodeName(key) {
				t.Errorf("%s humanizes the AWS code field %s", td.ShortName, key)
			}
		}
	}
}

// A mark repeats no cause however its signals' marks overlap, and each
// kind of cause keeps its own sentence beside the others.
func TestR3601Dev_MixedMarkSentence(t *testing.T) {
	sentence := awsclient.NotInspectedSentence("iam:GetRole denied, GetPolicy, iam:GetRole denied, " + awsclient.CheckCap)
	want := awsclient.NotInspectedSentence(awsclient.CheckCap) + " " +
		awsclient.NotInspectedSentence("iam:GetRole denied") + " " +
		awsclient.NotInspectedSentence("GetPolicy")
	if sentence != want {
		t.Errorf("sentence = %q, want %q", sentence, want)
	}
}
