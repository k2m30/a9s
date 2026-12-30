package aws

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// t12CauseArgs names, per recorder, the argument that carries a cause.
var t12CauseArgs = map[string]int{"notInspected": 0, "markUninspected": 2, "leaveLocked": 3, "markLocked": 2}

// t12CauseProducers are the functions a cause may be built by; each returns
// a cause that has a sentence, or passes one through.
var t12CauseProducers = map[string]bool{
	"checkListIncomplete": true, "checkECRImageScan": true, "ecrScanUnread": true,
	"checkOf": true, "projectMarks": true, "Or": true, "Error": true, "joinCauses": true,
}

// hasSentence reports whether cause reads a sentence of its own, never the
// one a mark with no known cause falls back to.
func hasSentence(cause string) bool {
	return cause != "" && NotInspectedSentence(cause) != notAnsweredSentence
}

// Every cause the package can record reads a sentence of its own: a
// constant has one, a cause built by a function belongs to a family with
// one, and a literal is an operation name. A new cause that is none of them
// fails here instead of reading the fallback sentence.
func TestT12Backlog_EveryEmittedCauseHasASentence(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	consts := map[string]string{}
	var parsed []*ast.File
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, f)
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, name := range vs.Names {
					if i < len(vs.Values) {
						if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							consts[name.Name], _ = strconv.Unquote(lit.Value)
						}
					}
				}
			}
		}
	}
	for _, f := range parsed {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var name string
			switch fn := call.Fun.(type) {
			case *ast.Ident:
				name = fn.Name
			case *ast.SelectorExpr:
				name = fn.Sel.Name
			}
			i, records := t12CauseArgs[name]
			if !records || i >= len(call.Args) {
				return true
			}
			at := fset.Position(call.Pos())
			switch arg := call.Args[i].(type) {
			case *ast.BasicLit:
				cause, _ := strconv.Unquote(arg.Value)
				if !isOperationName(cause) {
					t.Errorf("%s: %s records the literal %q, which is no operation name; declare it with a sentence", at, name, cause)
				}
			case *ast.Ident:
				if cause, isConst := consts[arg.Name]; isConst && !hasSentence(cause) {
					t.Errorf("%s: %s records %s = %q, which has no sentence", at, name, arg.Name, cause)
				}
			case *ast.CallExpr:
				var producer string
				switch fn := arg.Fun.(type) {
				case *ast.Ident:
					producer = fn.Name
				case *ast.SelectorExpr:
					producer = fn.Sel.Name
				}
				if !t12CauseProducers[producer] {
					t.Errorf("%s: %s records a cause built by %s, which no family recognises", at, name, producer)
				}
			}
			return true
		})
	}
	for _, cause := range []string{
		checkListIncomplete("sg"),
		checkECRImageScan("FAILED"),
		checkECRImageNotScanned,
		UnusableAnswerErr{Call: "DescribeStreamSummary", Field: "stream summary"}.Error(),
		signalFault{signal: "GetFunction", value: "slip"}.Error(),
		"DescribeInstanceStatus",
	} {
		if !hasSentence(cause) {
			t.Errorf("cause %q reads the fallback sentence", cause)
		}
	}
}

// t12FieldSignals is a writer of field "state" and a reader whose verdict
// needs it, raising its code on every row whose state it reads.
func t12FieldSignals() (writer, reader *Signal[int]) {
	writer = &Signal[int]{
		Name:   "writer",
		Codes:  []domain.FindingCode{"x.writer"},
		Fields: []string{"state"},
		Read:   func(context.Context, SignalPass, resource.Resource) (int, error) { return 1, nil },
		Judge: func(out *IssueEnricherResult, r resource.Resource, _ int) error {
			out.FieldUpdates[r.ID] = map[string]string{"state": "Active"}
			return nil
		},
	}
	reader = &Signal[int]{
		Name:  "reader",
		Codes: []domain.FindingCode{"x.reader"},
		Read:  func(context.Context, SignalPass, resource.Resource) (int, error) { return 0, nil },
		Judge: func(out *IssueEnricherResult, r resource.Resource, _ int) error {
			if _, known := r.Fields["state"]; !known {
				return fieldUnknown("state")
			}
			setWave2Finding(out, r.ID, "x.reader", nil)
			return nil
		},
	}
	return writer, reader
}

// A verdict that needs a field another signal writes carries the writer's
// cause when the writer did not answer, and the on-demand check that reruns
// the capped writer reruns the verdict and judges it on what was read.
func TestT12Backlog_DependentVerdictFollowsItsWriter(t *testing.T) {
	writer, reader := t12FieldSignals()
	// The writer alone is capped: the reader's rows are fewer than the cap.
	rows := make([]resource.Resource, EnrichmentCap+1)
	for i := range rows {
		rows[i] = resource.Resource{ID: "r-" + strconv.Itoa(i), Type: "x", Fields: map[string]string{}}
	}
	reader.Applies = func(_ SignalPass, r resource.Resource) bool {
		return r.ID == "r-0" || r.ID == "r-"+strconv.Itoa(EnrichmentCap)
	}
	signals := []signal{writer, reader}
	sweep, _ := runSignals(context.Background(), &ServiceClients{}, rows, nil, signals...)
	last := "r-" + strconv.Itoa(EnrichmentCap)
	if got := sweep.Marks[last]; !slices.Equal(got["writer"], []string{CheckCap}) || !slices.Equal(got["reader"], []string{CheckCap}) {
		t.Fatalf("sweep marks %s %v, want the writer at the cap and the reader with the writer's cause", last, got)
	}
	if _, marked := sweep.Marks["r-0"]; marked || len(sweep.Findings["r-0"]) == 0 {
		t.Errorf("r-0 was read by both: marks %v, findings %v", sweep.Marks["r-0"], sweep.Findings["r-0"])
	}

	check, _ := runSignalsOnDemand(context.Background(), &ServiceClients{}, signals, rows[EnrichmentCap], nil, sweep.Marks[last])
	if len(check.Marks[last]) != 0 {
		t.Errorf("after the row check %s marks %v, want none", last, check.Marks[last])
	}
	found := false
	for _, f := range check.Findings[last] {
		found = found || f.Code == "x.reader"
	}
	if !found {
		t.Errorf("after the row check %s carries %v, want the reader's verdict", last, check.Findings[last])
	}
}

// A codeless writer left at the cap marks nothing, and the verdict that
// needs its field still carries the bound it stopped at, never an empty
// cause.
func TestT12Backlog_DependentVerdictOfACodelessWriterCarriesItsBound(t *testing.T) {
	writer, reader := t12FieldSignals()
	writer.Codes = nil
	rows := make([]resource.Resource, EnrichmentCap+1)
	for i := range rows {
		rows[i] = resource.Resource{ID: "r-" + strconv.Itoa(i), Type: "x", Fields: map[string]string{}}
	}
	last := "r-" + strconv.Itoa(EnrichmentCap)
	reader.Applies = func(_ SignalPass, r resource.Resource) bool { return r.ID == last }
	sweep, _ := runSignals(context.Background(), &ServiceClients{}, rows, nil, writer, reader)
	if got := sweep.Marks[last]["reader"]; !slices.Equal(got, []string{CheckCap}) {
		t.Errorf("reader mark = %q, want the codeless writer's bound %q", got, CheckCap)
	}
}

// A judge that calls a field unknown which no signal left unanswered is a
// slip in the judge, recorded the way a panicking judge is: the row is
// marked with the fault and the failure is reported, never a mark with no
// cause. The rows are judged on the pass's worker goroutines.
func TestT12Backlog_UnknownFieldNoSignalLeftIsASlip(t *testing.T) {
	faultsPanic = false
	t.Cleanup(func() { faultsPanic = true })
	reader := &Signal[int]{
		Name:  "reader",
		Codes: []domain.FindingCode{"x.reader"},
		Read:  func(context.Context, SignalPass, resource.Resource) (int, error) { return 0, nil },
		Judge: func(*IssueEnricherResult, resource.Resource, int) error { return fieldUnknown("state") },
	}
	rows := []resource.Resource{{ID: "r-0", Type: "x"}, {ID: "r-1", Type: "x"}, {ID: "r-2", Type: "x"}}
	res, err := runSignals(context.Background(), &ServiceClients{}, rows, nil, reader)
	if err == nil || !strings.Contains(err.Error(), signalFaultPrefix+"reader") {
		t.Errorf("error = %v, want the slip recorded as a fault", err)
	}
	for _, r := range rows {
		if cause := res.Marks[r.ID]["reader"]; !slices.ContainsFunc(cause, isSignalFault) {
			t.Errorf("%s reader mark = %q, want the fault", r.ID, cause)
		}
	}
}
