// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// tqDevSignal stands for a catalog signal with the declaration it has, and a
// read of the test's own.
type tqDevSignal struct {
	signal
	reads *tqDevReads
	block bool
}

type tqDevReads struct {
	mu   sync.Mutex
	made map[string]int
}

func (s tqDevSignal) start(_ context.Context, p *signalPass) (signalRead, map[string]bool, func()) {
	rows := map[string]bool{}
	for _, r := range p.Rows {
		rows[r.ID] = true
	}
	return s, rows, nil
}

func (s tqDevSignal) read(ctx context.Context, r resource.Resource) (func(), error) {
	name, _, _ := s.declared()
	if s.block {
		giveWay(ctx)
		<-ctx.Done()
		return func() {}, nil
	}
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	s.reads.made[name+" "+r.ID]++
	return func() {}, nil
}

func (s tqDevSignal) left(resource.Resource, error) func() { return func() {} }
func (s tqDevSignal) finish()                              {}

// Whichever check of a type waits for its quota until the pass ends, for every
// row, each other check of every row is made.
func TestTquotaDev_ACheckWaitingForItsQuotaHoldsNoOtherUp(t *testing.T) {
	types := 0
	for _, e := range AllWave2() {
		var perRow []signal
		for _, s := range e.Enricher.Signals {
			if s.declarationErr() != nil {
				t.Fatalf("%s: %v", e.ShortName, s.declarationErr())
			}
			if v := reflect.ValueOf(s); v.Kind() == reflect.Pointer && !v.Elem().FieldByName("Read").IsNil() {
				perRow = append(perRow, s)
			}
		}
		if len(perRow) < 2 {
			continue
		}
		types++
		for blocked := range perRow {
			name, _, _ := perRow[blocked].declared()
			t.Run(e.ShortName+"/"+name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					reads := &tqDevReads{made: map[string]int{}}
					var signals []signal
					for i, s := range perRow {
						signals = append(signals, tqDevSignal{s, reads, i == blocked})
					}
					ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
					defer cancel()
					rows := t7bDevRows(EnrichmentCap)
					_, _ = runSignals(ctx, &ServiceClients{}, rows, nil, signals...) //nolint:errcheck // the deadline is the scenario
					if want := len(rows) * (len(perRow) - 1); len(reads.made) != want {
						t.Errorf("%d other reads made, want %d", len(reads.made), want)
					}
				})
			})
		}
	}
	if types < 10 {
		t.Errorf("%d types with two or more checks per row: the test does not see the catalog", types)
	}
}

// A place under the limit is held by a call that is out, not by one waiting
// for a quota, however the item waits: its own call, a loop of its own, or a
// read it shares with other items.
func TestTquotaDev_TheParallelLimitCountsCallsThatAreOut(t *testing.T) {
	const limit = 4
	for name, wait := range map[string]func(ctx context.Context, work *sharedWork, i int){
		"its own call": func(ctx context.Context, _ *sharedWork, _ int) { giveWay(ctx); <-ctx.Done() },
		"a nested loop": func(ctx context.Context, _ *sharedWork, _ int) {
			_ = ForEachParallel(ctx, 3, 3, func(ctx context.Context, _ int) { giveWay(ctx); <-ctx.Done() }) //nolint:errcheck // the deadline is the scenario
		},
		"a shared read": func(ctx context.Context, work *sharedWork, i int) {
			if i == 0 {
				defer work.finish()
				giveWay(work.lead(ctx))
				<-ctx.Done()
				return
			}
			work.follow(ctx)
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				work := newSharedWork()
				var out, most, done atomic.Int32
				err := ForEachParallel(ctx, 60, limit, func(ctx context.Context, i int) {
					if i < 20 {
						wait(ctx, work, i)
						return
					}
					most.Store(max(most.Load(), out.Add(1)))
					time.Sleep(time.Second)
					out.Add(-1)
					done.Add(1)
				})
				if err == nil {
					t.Error("no error, want the deadline's")
				}
				if done.Load() != 40 {
					t.Errorf("%d of 40 items that need no quota ran", done.Load())
				}
				if most.Load() != limit {
					t.Errorf("%d calls out at once, want %d", most.Load(), limit)
				}
			})
		})
	}
}

// The reads that prove a row's resource go first, whatever order the signals
// are declared in; a row one of them reports gone has no other read made and
// is marked with that cause on every other signal.
func TestTquotaDev_ProvingReadsGoFirst(t *testing.T) {
	var mu sync.Mutex
	order := map[string][]string{}
	sig := func(name string, proves bool) *Signal[int] {
		return &Signal[int]{
			Name: name, Codes: []domain.FindingCode{domain.FindingCode("x." + name)}, Proves: proves,
			Read: func(_ context.Context, _ SignalPass, r resource.Resource) (int, error) {
				mu.Lock()
				defer mu.Unlock()
				order[r.ID] = append(order[r.ID], name)
				if name == "proof 2" && r.ID == "r-001" {
					return 0, unreachable(notInspected("GetThing"))
				}
				return 0, nil
			},
			Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil },
		}
	}
	res, err := runSignals(context.Background(), &ServiceClients{}, t7bDevRows(30), nil, sig("a", false), sig("proof 1", true), sig("b", false), sig("proof 2", true))
	if err != nil {
		t.Fatal(err)
	}
	for id, got := range order {
		if !slices.Equal(got[:2], []string{"proof 1", "proof 2"}) {
			t.Errorf("%s: read in the order %v, want the proving reads first", id, got)
		}
		want := 4
		if id == "r-001" {
			want = 2
		}
		if len(got) != want {
			t.Errorf("%s: %d reads, want %d", id, len(got), want)
		}
	}
	if got, want := fmt.Sprint(res.Marks), "map[r-001:map[a:GetThing b:GetThing proof 2:GetThing]]"; got != want {
		t.Errorf("marks %s, want %s", got, want)
	}
}

func TestTquotaDev_GoneWithoutTheDeclarationIsAFault(t *testing.T) {
	defer func(prev bool) { faultsPanic = prev }(faultsPanic)
	faultsPanic = false
	s := &Signal[int]{
		Name: "slip", Codes: []domain.FindingCode{"x.slip"},
		Read: func(context.Context, SignalPass, resource.Resource) (int, error) {
			return 0, unreachable(notInspected("GetThing"))
		},
		Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil },
	}
	res, err := runSignals(context.Background(), &ServiceClients{}, t7bDevRows(1), nil, s)
	if err == nil || !isSignalFault(res.Marks["r-000"]["slip"]) {
		t.Errorf("marks %v, error %v, want a declaration fault", res.Marks, err)
	}
}
