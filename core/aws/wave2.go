// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// wave2.go — Wave 2 enricher accessors over the catalog struct literals.
//
// Wave 2 enricher registrations live as the catalog.ResourceTypeDef.Wave2
// field. This file provides the read-side API (Wave2EnricherFor, AllWave2)
// plus a test override map so test packages can inject enrichers without
// mutating the immutable catalog.
package aws

import (
	"context"
	"maps"
	"sort"
	"sync"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// Wave2Entry pairs a resource type ShortName with its registered Wave 2
// enricher. Returned by AllWave2 in priority/alpha order for dispatch.
type Wave2Entry struct {
	ShortName string
	Enricher  IssueEnricher
}

// testWave2Mu guards testWave2Overrides. Only touched by tests via
// SetWave2EnricherForTest; production reads are short critical sections.
var testWave2Mu sync.RWMutex //nolint:gochecknoglobals // test injection mutex

// testWave2Overrides is the test-only injection map. Populated by
// SetWave2EnricherForTest; consulted before the catalog by Wave2EnricherFor
// and AllWave2. Empty in production.
var testWave2Overrides = map[string]IssueEnricher{} //nolint:gochecknoglobals // test injection map

// Wave2EnricherFor returns the Wave 2 IssueEnricher for shortName.
//
// Lookup order:
//  1. testWave2Overrides (only populated by SetWave2EnricherForTest)
//  2. resource.TypeDef(shortName).Wave2 cast to IssueEnricher — the union of
//     the child registry and the catalog, so a child type's enricher is
//     dispatched rather than silently absent
//
// ok is false when neither source has an enricher with signals for the name.
func Wave2EnricherFor(shortName string) (IssueEnricher, bool) {
	testWave2Mu.RLock()
	override, hasOverride := testWave2Overrides[shortName]
	testWave2Mu.RUnlock()
	if hasOverride {
		if len(override.Signals) == 0 {
			return IssueEnricher{}, false
		}
		return override, true
	}
	ct := resource.TypeDef(shortName)
	if ct == nil || ct.Wave2 == nil {
		return IssueEnricher{}, false
	}
	e, ok := ct.Wave2.(IssueEnricher)
	if !ok || len(e.Signals) == 0 {
		return IssueEnricher{}, false
	}
	return e, true
}

// AllWave2 returns every Wave 2 enricher (from the catalog's parents and
// children, plus test overrides) in dispatch order: ascending Priority, then
// alphabetical ShortName within a priority tier. Parents and children alike,
// because the queue, the declared-reads gate and the detail bench all read
// this one enumeration.
//
// Test overrides win on name collision; a test override with no Signals
// deletes the catalog entry from the returned slice for the duration
// of the test.
func AllWave2() []Wave2Entry {
	seen := make(map[string]Wave2Entry)
	for _, ct := range append(catalog.All(), resource.AllChildTypes()...) {
		if ct.Wave2 == nil {
			continue
		}
		e, ok := ct.Wave2.(IssueEnricher)
		if !ok || len(e.Signals) == 0 {
			continue
		}
		seen[ct.ShortName] = Wave2Entry{ShortName: ct.ShortName, Enricher: e}
	}
	testWave2Mu.RLock()
	for name, e := range testWave2Overrides {
		if len(e.Signals) == 0 {
			delete(seen, name)
			continue
		}
		seen[name] = Wave2Entry{ShortName: name, Enricher: e}
	}
	testWave2Mu.RUnlock()

	out := make([]Wave2Entry, 0, len(seen))
	for _, w := range seen {
		out = append(out, w)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Enricher.Priority != out[j].Enricher.Priority {
			return out[i].Enricher.Priority < out[j].Enricher.Priority
		}
		return out[i].ShortName < out[j].ShortName
	})
	return out
}

// wave2TestHelper is the minimum testing.TB subset required by
// SetWave2EnricherForTest. Defined as an interface so test packages need
// only pass *testing.T directly without importing the testing package here.
type wave2TestHelper interface {
	Helper()
	Cleanup(func())
}

// SetWave2EnricherForTest registers a Wave 2 enricher under shortName for the
// duration of the test. The previous entry (if any) is restored via t.Cleanup
// so callers do not need to manage save/restore manually.
//
// Test-only. Callers may pass shortName
// values that are NOT in the catalog (sentinel names) to exercise dispatch
// without polluting real resource type wiring.
func SetWave2EnricherForTest(t wave2TestHelper, shortName string, e IssueEnricher) {
	t.Helper()
	testWave2Mu.Lock()
	prev, hadPrev := testWave2Overrides[shortName]
	testWave2Overrides[shortName] = e
	testWave2Mu.Unlock()
	t.Cleanup(func() {
		testWave2Mu.Lock()
		if hadPrev {
			testWave2Overrides[shortName] = prev
		} else {
			delete(testWave2Overrides, shortName)
		}
		testWave2Mu.Unlock()
	})
}

// DeleteWave2EnricherForTest removes any test override and shadows the
// catalog entry by injecting an empty override. Used by tests that
// want to assert "no enricher registered" semantics for a name that does
// have a real catalog Wave 2 entry. Restores on t.Cleanup.
func DeleteWave2EnricherForTest(t wave2TestHelper, shortName string) {
	t.Helper()
	SetWave2EnricherForTest(t, shortName, IssueEnricher{})
}

// CannedSignalsForTest is a test override's signals: one signal that raises
// codes, whose read is fn over the pass's rows and whose answer is fn's
// result, each row fn marks in TruncatedIDs marked under the signal.
func CannedSignalsForTest(fn IssueEnricherFunc, codes ...domain.FindingCode) []signal {
	return []signal{cannedSignal{fn, codes}}
}

type cannedSignal struct {
	fn    IssueEnricherFunc
	codes []domain.FindingCode
}

func (s cannedSignal) declared() (string, []domain.FindingCode, []string) {
	return "canned", s.codes, nil
}
func (cannedSignal) needs() []string       { return nil }
func (cannedSignal) declarationErr() error { return nil }

func (s cannedSignal) start(p *signalPass) *startedSignal {
	st := &startedSignal{name: "canned", finish: func() {}}
	st.reads = []*signalRead{{of: st, rows: p.Rows, done: make(chan struct{}), settle: func(resource.Resource) {}, read: func(ctx context.Context, _ []resource.Resource) {
		res, err := s.fn(ctx, p.Clients, p.Rows, p.Cache)
		p.mu.Lock()
		defer p.mu.Unlock()
		maps.Copy(p.result.Findings, res.Findings)
		maps.Copy(p.result.AttentionDetails, res.AttentionDetails)
		maps.Copy(p.result.FieldUpdates, res.FieldUpdates)
		for id := range res.Unreached {
			markUnreached(&p.result, id)
		}
		for id, cause := range res.TruncatedIDs {
			p.markLocked("canned", id, cause)
		}
		p.errs = append(p.errs, err)
	}}}
	return st
}
