package aws

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// The detail check of a row the sweep left at the cap reruns, beside the
// signals marked at the cap, every signal that declares no codes: the cap
// that stopped the row's checks stopped its column reads too, and such a
// signal never marks the row. A row whose marks name no cap runs nothing.
func TestCXDev2_OnDemandRerunsTheCodelessSignals(t *testing.T) {
	var coded, codeless, refusedRead atomic.Int32
	count := func(n *atomic.Int32) func(context.Context, SignalPass, resource.Resource) (int, error) {
		return func(context.Context, SignalPass, resource.Resource) (int, error) { n.Add(1); return 1, nil }
	}
	signals := []signal{
		&Signal[int]{Name: "coded", Codes: []domain.FindingCode{"x.coded"}, Read: count(&coded), Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil }},
		&Signal[int]{Name: "refused", Codes: []domain.FindingCode{"x.refused"}, Read: count(&refusedRead), Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil }},
		&Signal[int]{Name: "column", Fields: []string{"col"}, Read: count(&codeless), Judge: func(out *IssueEnricherResult, r resource.Resource, _ int) error {
			out.FieldUpdates[r.ID] = map[string]string{"col": "v"}
			return nil
		}},
	}
	e := IssueEnricher{Signals: signals}
	row := t7bDevRows(1)

	res, _ := e.Run(context.Background(), &ServiceClients{}, row, nil, true, map[string][]string{"coded": {CheckCap}, "refused": {"GetRefused"}})
	if coded.Load() != 1 || codeless.Load() != 1 || refusedRead.Load() != 0 {
		t.Errorf("reads coded/column/refused = %d/%d/%d, want 1/1/0", coded.Load(), codeless.Load(), refusedRead.Load())
	}
	if got := res.FieldUpdates[row[0].ID]["col"]; got != "v" {
		t.Errorf("col = %q after the detail check, want the column read again", got)
	}

	coded.Store(0)
	codeless.Store(0)
	_, _ = e.Run(context.Background(), &ServiceClients{}, row, nil, true, map[string][]string{"refused": {"GetRefused"}})
	if coded.Load()+codeless.Load()+refusedRead.Load() != 0 {
		t.Errorf("reads coded/column/refused = %d/%d/%d for a row with no cap mark, want none", coded.Load(), codeless.Load(), refusedRead.Load())
	}
}
