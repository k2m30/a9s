package unit_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// t7bRun is one Wave 2 pass over rows the way the runtime runs it, through
// demo clients that refuse what fail refuses.
func t7bRun(t *testing.T, e awsclient.IssueEnricher, rows []resource.Resource, cache resource.ResourceCache, fail func(service, op string, in any) error) t576Run {
	t.Helper()
	clients := demo.NewServiceClients()
	inj := &t576Injector{fail: fail}
	t576WrapClients(clients, inj)
	res, err := e.Run(context.Background(), clients, rows, cache, false, nil)
	return t576Run{res: res, err: err, calls: inj.calls}
}

func t7bVerdicts(fs []domain.Finding, codes []string) []string {
	var out []string
	for _, f := range fs {
		if slices.Contains(codes, string(f.Code)) {
			out = append(out, fmt.Sprintf("%s %q %v", f.Code, f.Phrase, f.Severity))
		}
	}
	slices.Sort(out)
	return out
}

// Each Wave 2 pass runs on the demo bench once with every read answering and
// once per operation it calls, that operation refused. A refusal costs the
// signals that made the call and nothing else:
//
//   - a row the refused request named is marked for a signal, with the call;
//   - every other signal of the row answers as in the all-answered run: its
//     findings are the same and the result says it answered, so the fold
//     replaces its codes;
//   - a refused signal raises no finding the all-answered run did not, and
//     the result does not claim it answered.
func TestT7b_RefusedReadCostsOnlyItsSignal(t *testing.T) {
	byType, cache := buildVisibilityTypeCache(t)
	parents := map[string]bool{}
	for _, td := range resource.AllResourceTypes() {
		parents[td.ShortName] = true
	}
	for _, w := range awsclient.AllWave2() {
		t.Run(w.ShortName, func(t *testing.T) {
			rows := byType[w.ShortName]
			if len(rows) == 0 {
				if parents[w.ShortName] {
					t.Fatalf("%s has no demo rows", w.ShortName)
				}
				t.Skipf("%s is a child type; its rows need a parent", w.ShortName)
			}
			signals := t7aSignalsOf(t, w.ShortName)
			reads := t576ReadsOf(cache, w.Enricher.Reads)
			base := t7bRun(t, w.Enricher, rows, reads, nil)
			if base.err != nil {
				t.Fatalf("all-answered demo run returned an error: %v", base.err)
			}

			type op struct{ service, name string }
			var ops []op
			for _, c := range base.calls {
				if o := (op{c.Service, c.Op}); !slices.Contains(ops, o) {
					ops = append(ops, o)
				}
			}
			if len(ops) == 0 {
				t.Logf("%s makes no call on the demo bench", w.ShortName)
			}
			for _, o := range ops {
				pair := w.ShortName + "/" + o.service + "." + o.name
				if _, ok := t576FailureAllowed[pair]; ok {
					continue
				}
				_, fieldOnly := t576FieldOnlyReads[pair]
				got := t7bRun(t, w.Enricher, rows, reads, func(service, name string, _ any) error {
					if service == o.service && name == o.name {
						return t576Denied(service, name)
					}
					return nil
				})
				namedBy := func(calls []t576Call) map[string]bool {
					named := map[string]bool{}
					for _, c := range calls {
						if !c.Failed {
							continue
						}
						leaves := t576Leaves(c.In)
						for _, r := range rows {
							if t576Names(leaves, r) {
								named[r.ID] = true
							}
						}
					}
					return named
				}
				named := namedBy(got.calls)
				columnNamed := map[string]bool{}
				if columns, ok := t7bColumnSignals(t, w); ok {
					columnNamed = namedBy(t7bRun(t, columns, rows, reads, func(service, name string, _ any) error {
						if service == o.service && name == o.name {
							return t576Denied(service, name)
						}
						return nil
					}).calls)
				}
				for _, r := range rows {
					marks := got.res.Marks[r.ID]
					var refused []string
					for _, s := range signals {
						cause, marked := marks[s.name]
						if _, before := base.res.Marks[r.ID][s.name]; marked && !before {
							refused = append(refused, s.name)
							if fieldOnly {
								t.Errorf("%s: row %s: signal %q marked %q by a refused read that decides no finding", pair, r.ID, s.name, cause)
							}
						}
					}
					if named[r.ID] && !fieldOnly && !columnNamed[r.ID] && !slices.ContainsFunc(signals, func(s t7aSignalDecl) bool {
						return strings.Contains(strings.Join(marks[s.name], ", "), o.name)
					}) {
						t.Errorf("%s: row %s: its %s was refused, no signal is marked with the call (marks %v)", pair, r.ID, o.name, marks)
					}
					for _, s := range signals {
						if _, before := base.res.Marks[r.ID][s.name]; before {
							continue
						}
						want := t7bVerdicts(base.res.Findings[r.ID], s.codes)
						have := t7bVerdicts(got.res.Findings[r.ID], s.codes)
						if slices.Contains(refused, s.name) {
							for _, v := range have {
								if !slices.Contains(want, v) {
									t.Errorf("%s: row %s: refused signal %q raised %s, which the all-answered run did not", pair, r.ID, s.name, v)
								}
							}
							for _, c := range s.codes {
								if slices.Contains(got.res.Answered[r.ID], domain.FindingCode(c)) {
									t.Errorf("%s: row %s: refused signal %q is reported answered for %s", pair, r.ID, s.name, c)
								}
							}
							continue
						}
						if !slices.Equal(have, want) {
							t.Errorf("%s: row %s: signal %q answered %v, the all-answered run %v", pair, r.ID, s.name, have, want)
						}
						if len(marks) == 0 {
							continue
						}
						for _, c := range s.codes {
							if !slices.Contains(got.res.Answered[r.ID], domain.FindingCode(c)) {
								t.Errorf("%s: row %s: signal %q answered, but the result does not name its code %s answered", pair, r.ID, s.name, c)
							}
						}
					}
				}
			}
		})
	}
}

// t7bColumnSignals is w's enricher reduced to the signals that decide no
// finding: a refused call such a signal makes marks no row, since none of the
// row's checks went unrun.
func t7bColumnSignals(t *testing.T, w awsclient.Wave2Entry) (awsclient.IssueEnricher, bool) {
	t.Helper()
	var columns awsclient.IssueEnricher
	for i, s := range t7aSignalsOf(t, w.ShortName) {
		if len(s.codes) == 0 {
			columns.Signals = append(columns.Signals, w.Enricher.Signals[i])
		}
	}
	return columns, len(columns.Signals) > 0
}
