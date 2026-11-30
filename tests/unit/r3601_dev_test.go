// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/smithy-go"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/tests/unit"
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

// r3601NoManagedParam answers DescribeNetworkInterfaces the way a Region that
// does not know IncludeManagedResources does: HTTP 400 UnknownParameter.
type r3601NoManagedParam struct {
	awsclient.EC2DescribeNetworkInterfacesAPI
}

func (f r3601NoManagedParam) DescribeNetworkInterfaces(ctx context.Context, in *ec2.DescribeNetworkInterfacesInput, opts ...func(*ec2.Options)) (*ec2.DescribeNetworkInterfacesOutput, error) {
	if in.IncludeManagedResources != nil {
		return nil, &smithy.OperationError{ServiceID: "EC2", OperationName: "DescribeNetworkInterfaces",
			Err: &smithy.GenericAPIError{Code: "UnknownParameter", Message: "The parameter IncludeManagedResources is not recognized", Fault: smithy.FaultClient}}
	}
	return f.EC2DescribeNetworkInterfacesAPI.DescribeNetworkInterfaces(ctx, in, opts...)
}

// A Region that rejects IncludeManagedResources still lists its network
// interfaces, by ID too, and the list says AWS-managed ones may be missing.
func TestR3601Dev_ENIListLoadsWhereTheManagedParameterIsUnknown(t *testing.T) {
	api := r3601NoManagedParam{demo.NewServiceClients().EC2}
	page, err := awsclient.FetchNetworkInterfacesPage(context.Background(), api, "")
	if err != nil || len(page.Resources) == 0 {
		t.Fatalf("FetchNetworkInterfacesPage: %d rows, err %v", len(page.Resources), err)
	}
	if page.Pagination == nil || !page.Pagination.RowsMissing {
		t.Errorf("pagination %+v: the list reads as complete while AWS-managed interfaces were not asked for", page.Pagination)
	}
	want := page.Resources[0].ID
	rows, err := awsclient.FetchNetworkInterfacesByIDs(context.Background(), api, []string{want})
	if err != nil || !slices.ContainsFunc(rows, func(r resource.Resource) bool { return r.ID == want }) {
		t.Errorf("FetchNetworkInterfacesByIDs(%s): %d rows, err %v", want, len(rows), err)
	}
}

func r3601Cell(t *testing.T, short, key string, fields map[string]string) string {
	t.Helper()
	td := r3601Type(t, short)
	return app.ExtractCellValue(app.ColumnDef{Key: key, Title: key, Kind: td.ColumnKind(key, "")}, &td, resource.Resource{ID: "acme", Fields: fields})
}

// A value the background check read and found absent reads "-"; a cell the
// check has not written yet reads blank.
func TestR3601Dev_AnsweredAbsentReadsADash(t *testing.T) {
	cases := []struct{ short, key string }{{"role", "last_used"}, {"logs", "last_event_at"}, {"iam-user", "mfa"}}
	for _, c := range cases {
		if got := r3601Cell(t, c.short, c.key, map[string]string{c.key: ""}); got != domain.NotApplicable {
			t.Errorf("%s %s answered with no value reads %q, want %q", c.short, c.key, got, domain.NotApplicable)
		}
		if got := r3601Cell(t, c.short, c.key, map[string]string{}); got != "" {
			t.Errorf("%s %s not yet written reads %q, want blank", c.short, c.key, got)
		}
	}
	if got := r3601Cell(t, "iam-user", "mfa", map[string]string{"mfa": "false"}); got != "No" {
		t.Errorf("iam-user MFA false reads %q, want No", got)
	}
}

// Every bool the background check writes is a bool in the catalog, so it
// reads Yes or No, and it writes no "n/a": a value it found absent is empty.
func TestR3601Dev_EnricherBoolsAreDeclaredBools(t *testing.T) {
	byType, cache := buildVisibilityTypeCache(t)
	clients := demo.NewServiceClients()
	writes := 0
	for typ, rows := range byType {
		if _, ok := awsclient.Wave2EnricherFor(typ); !ok {
			continue
		}
		td := r3601Type(t, typ)
		res := unit.ProbeWave2(t, typ, clients, rows, cache)
		for id, fields := range res.FieldUpdates {
			for k, v := range fields {
				writes++
				switch {
				case v == "n/a":
					t.Errorf("%s/%s writes %s = %q; a value found absent is empty", typ, id, k, v)
				case (v == "true" || v == "false") && td.FieldKinds[k] != domain.KindBool:
					t.Errorf("%s/%s writes the bool %s = %q, which FieldKinds does not declare KindBool", typ, id, k, v)
				}
			}
		}
	}
	if writes < 200 {
		t.Fatalf("read %d field writes; the bench is not the demo", writes)
	}
}

// An Attention row that states yes or no reads Yes or No, the way the list
// column of the same fact does (domain.FormatValue).
func TestR3601Dev_AttentionYesNoReadsLikeTheColumn(t *testing.T) {
	byType, cache := buildVisibilityTypeCache(t)
	clients := demo.NewServiceClients()
	rowsSeen := 0
	for typ, rows := range byType {
		for _, r := range r3601Wave2Rows(t, r3601Type(t, typ), rows, cache, clients) {
			for code, detail := range r.AttentionDetails {
				for _, row := range detail.Rows {
					rowsSeen++
					if row.Value == "yes" || row.Value == "no" {
						t.Errorf("%s/%s %s: %q reads %q, want %q", typ, r.ID, code, row.Label, row.Value, domain.FormatValue(domain.KindBool, strconv.FormatBool(row.Value == "yes"), time.Time{}))
					}
				}
			}
		}
	}
	if rowsSeen < 100 {
		t.Fatalf("read %d Attention rows; the bench is not the demo", rowsSeen)
	}
}

// r3601CodeLeaves walks t and returns the dotted path of every SDK enum leaf
// whose type AWS names as a code or a reason. A state or status AWS spells as
// a code (VpcCidrBlockStateCode, ActivityStatusCode, or the Code of a
// peering connection's Status) is a state enum, which reads in words.
func r3601CodeLeaves(t reflect.Type, prefix string, seen map[reflect.Type]bool, out *[]string) {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		t = t.Elem()
	}
	name := t.Name()
	parent := ""
	if i := strings.LastIndex(prefix, "."); i >= 0 {
		parent = prefix[:i]
		parent = parent[strings.LastIndex(parent, ".")+1:]
	}
	isCode := strings.HasSuffix(name, "Code") || strings.HasSuffix(name, "ReasonEnum")
	isState := strings.HasSuffix(name, "StateCode") || strings.HasSuffix(name, "StatusCode") || parent == "Status" || parent == "State"
	switch {
	case t.Kind() == reflect.String && t.PkgPath() != "" && isCode && !isState:
		*out = append(*out, prefix)
	case t.Kind() == reflect.Struct && !seen[t]:
		seen[t] = true
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			path := f.Name
			if prefix != "" {
				path = prefix + "." + f.Name
			}
			r3601CodeLeaves(f.Type, path, seen, out)
		}
		delete(seen, t)
	}
}

// Every SDK field whose enum AWS names a code or a reason reaches the screen
// as AWS wrote it: it is on the production exception list.
func TestR3601Dev_EveryAWSCodeLeafIsVerbatim(t *testing.T) {
	leaves := 0
	for _, td := range append(catalog.All(), catalog.AllChildren()...) {
		for _, rt := range td.RowTypes {
			var paths []string
			r3601CodeLeaves(rt, "", map[reflect.Type]bool{}, &paths)
			for _, p := range paths {
				leaves++
				if !td.Verbatim(p) {
					t.Errorf("%s: %s (%s) is an AWS code, not on catalog.VerbatimPaths", td.ShortName, p, rt.Name())
				}
			}
		}
	}
	if leaves < 5 {
		t.Fatalf("found %d code leaves; the walk is not reading RowTypes", leaves)
	}
}

// A page whose fetch reports a denied DescribeKey still lands every row it
// built: the denied key is on the list as its details-denied row beside the
// error the page carries.
func TestR3601Dev_KMSDeniedRowReachesTheListBesideThePageError(t *testing.T) {
	clean, _ := unit.BindPage("kms")(awsclient.FetchKMSKeysPage(context.Background(), demo.NewServiceClients(), "")) //nolint:errcheck // the demo already carries a refused key; only the IDs are read here
	keyID := ""
	for _, r := range clean.Resources {
		if len(r.Findings) == 0 && r.Fields[awsclient.DegradedFindingField] == "" {
			keyID = r.ID
			break
		}
	}
	if keyID == "" {
		t.Fatal("no healthy demo kms key to refuse")
	}
	clients := demo.NewServiceClients()
	t576WrapClients(clients, &t576Injector{fail: r3601KMSDenied(keyID)})
	page, err := unit.BindPage("kms")(awsclient.FetchKMSKeysPage(context.Background(), clients, ""))
	if err == nil {
		t.Fatal("the denied DescribeKey left no error on the page")
	}
	ctrl := newTestControllerForProfile(t, "example-readonly", "us-east-1")
	_, _ = ctrl.Apply(app.Action{Kind: app.ActionCommand, Arg: "kms"})
	vs, _ := handlePage(ctrl, messages.ResourcesLoaded{
		ResourceType: "kms",
		Resources:    page.Resources,
		Pagination:   page.Pagination,
		Err:          err,
		Provenance:   messages.FetchProvenanceCanonicalList,
	})
	if vs.Body.List == nil {
		t.Fatal("the kms list did not render")
	}
	if got, want := len(vs.Body.List.Rows), len(page.Resources); got != want {
		t.Errorf("list holds %d rows, the page built %d", got, want)
	}
	i := slices.IndexFunc(vs.Body.List.Rows, func(r app.ListRow) bool { return r.ResourceID == keyID })
	if i < 0 {
		t.Fatalf("the denied key %s is not on the list", keyID)
	}
	if !slices.Contains(vs.Body.List.Rows[i].Cells, "details denied") {
		t.Errorf("the denied key's cells %q do not read details denied", vs.Body.List.Rows[i].Cells)
	}
}

// r3601DevInternal is r3601Internal with every inflection of "enrich"
// ("enriching" in a progress label).
var r3601DevInternal = regexp.MustCompile(`(?i)\bwave ?[12]\b|\bwave2\b|\benrich\w*|\brelated-fetch\b`)

// Every sentence core/app and core/runtime can show an operator (a string
// literal with a word break: a flash, a menu progress, a failure line) and
// every a9s fault names no a9s-internal term. Identifier-like literals
// ("wave2:", "enrich-row") are keys, never shown.
func TestR3601Dev_OperatorStringsNameNoInternalTerm(t *testing.T) {
	fset := token.NewFileSet()
	scanned := 0
	for _, dir := range []string{"../../core/app", "../../core/runtime", "../../core/aws"} {
		files, err := filepath.Glob(dir + "/*.go")
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			check := func(lit *ast.BasicLit) {
				s, err := strconv.Unquote(lit.Value)
				if err != nil || !strings.Contains(s, " ") {
					return
				}
				scanned++
				if m := r3601DevInternal.FindString(s); m != "" {
					t.Errorf("%s: %q names %q", fset.Position(lit.Pos()), s, m)
				}
			}
			ast.Inspect(f, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "A9sFault" || isIdent(n.Fun, "A9sFault") {
						for _, a := range n.Args {
							ast.Inspect(a, func(m ast.Node) bool {
								if lit, ok := m.(*ast.BasicLit); ok && lit.Kind == token.STRING {
									check(lit)
								}
								return true
							})
						}
					}
				case *ast.BasicLit:
					if n.Kind == token.STRING && !strings.HasSuffix(dir, "aws") {
						check(n)
					}
				}
				return true
			})
		}
	}
	if scanned < 100 {
		t.Fatalf("scanned %d operator strings; the scan is not reading core", scanned)
	}
}

// A type with its own state table keeps the word of a row that is not done
// yet, was cancelled or is unknown to the table, through its state finding:
// the Status cell is blank only for a row with no finding.
func TestR3601Dev_StateTableRowsKeepTheirWord(t *testing.T) {
	cases := []struct {
		short, raw, want string
		sev              domain.Severity
	}{
		{"ec2", "pending", "pending", domain.SevWarn},
		{"sfn_executions", "ABORTED", "aborted", domain.SevDim},
		{"ec2", "quiescing", "quiescing (unrecognised)", domain.SevWarn},
	}
	for _, c := range cases {
		td := r3601Type(t, c.short)
		f, ok := awsclient.StateFinding(c.short, c.raw)
		if !ok {
			t.Errorf("%s %s raises no state finding", c.short, c.raw)
			continue
		}
		r := resource.Resource{ID: "acme", Fields: map[string]string{td.StatusKey(): c.raw}, Findings: []domain.Finding{f}}
		if got := r3601StatusCell(td, r); got != c.want || f.Severity != c.sev {
			t.Errorf("%s %s: Status cell %q at %v, want %q at %v", c.short, c.raw, got, f.Severity, c.want, c.sev)
		}
	}
}
