// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/time/rate"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// tqDevShape is the shape of a catalog signal's reads, by its declaration.
type tqDevShape struct {
	name                  string
	needs                 []string
	proves, perRow, keyed bool
	batch                 int
}

func tqDevShapeOf(s signal) tqDevShape {
	v := reflect.ValueOf(s).Elem()
	name, _, _ := s.declared()
	return tqDevShape{name, s.needs(), v.FieldByName("Proves").Bool(), !v.FieldByName("Read").IsNil(), !v.FieldByName("Key").IsNil(), int(v.FieldByName("Batch").Int())}
}

// waitsFor reports whether a read of this shape may wait for one of signal b,
// by the declarations of the type alone.
func (s tqDevShape) waitsFor(b tqDevShape, all []tqDevShape) bool {
	if slices.Contains(s.needs, b.name) || b.proves && s.perRow {
		return true
	}
	return slices.ContainsFunc(all, func(m tqDevShape) bool { return slices.Contains(s.needs, m.name) && m.waitsFor(b, all) })
}

// tqDevSignal is a signal of that shape whose reads are the test's own.
func tqDevSignal(s tqDevShape, read func(ctx context.Context, rows []resource.Resource)) signal {
	sig := &Signal[int]{Name: s.name, Needs: s.needs, Proves: s.proves, Batch: s.batch, Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil }}
	if s.keyed {
		sig.Key = func(r resource.Resource) string { return r.ID }
	}
	if s.perRow {
		sig.Read = func(ctx context.Context, _ SignalPass, r resource.Resource) (int, error) {
			read(ctx, []resource.Resource{r})
			return 0, nil
		}
		return sig
	}
	sig.Account = func(ctx context.Context, p SignalPass) (map[string]int, error) {
		read(ctx, p.Rows)
		return nil, nil
	}
	return sig
}

// Whichever check of a type waits for its quota until the pass ends, for every
// row, each other check of every row is made, but for those that declare they
// take its answer or its proof.
func TestTquotaDev_ACheckWaitingForItsQuotaHoldsNoOtherUp(t *testing.T) {
	types, account := 0, 0
	for _, e := range AllWave2() {
		var shapes []tqDevShape
		for i, s := range e.Enricher.Signals {
			if err := s.declarationErr(); err != nil {
				t.Fatalf("%s: %v", e.ShortName, err)
			}
			for _, n := range s.needs() {
				if !slices.ContainsFunc(shapes, func(d tqDevShape) bool { return d.name == n }) {
					t.Fatalf("%s: signal %d needs %q, which is not declared before it", e.ShortName, i, n)
				}
			}
			shapes = append(shapes, tqDevShapeOf(s))
		}
		if len(shapes) < 2 {
			continue
		}
		types++
		for _, blocked := range shapes {
			if !blocked.perRow {
				account++
			}
			t.Run(e.ShortName+"/"+blocked.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var mu sync.Mutex
					made := map[string]int{}
					var signals []signal
					for _, s := range shapes {
						signals = append(signals, tqDevSignal(s, func(ctx context.Context, rows []resource.Resource) {
							if s.name == blocked.name {
								placeOf(ctx).give()
								<-ctx.Done()
								return
							}
							mu.Lock()
							defer mu.Unlock()
							made[s.name] += len(rows)
						}))
					}
					ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
					defer cancel()
					rows := t7bDevRows(EnrichmentCap)
					_, _ = runSignals(ctx, &ServiceClients{}, rows, nil, signals...) //nolint:errcheck // the deadline is the scenario
					for _, s := range shapes {
						if s.name != blocked.name && !s.waitsFor(blocked, shapes) && made[s.name] != len(rows) {
							t.Errorf("%q was read for %d rows, want %d", s.name, made[s.name], len(rows))
						}
					}
				})
			})
		}
	}
	if types < 10 || account < 10 {
		t.Errorf("%d types with two or more checks, %d account or batch reads: the test does not see the catalog", types, account)
	}
}

// tqDevRaise raises most to n, whatever other goroutines do meanwhile.
func tqDevRaise(most *atomic.Int32, n int32) {
	for old := most.Load(); n > old && !most.CompareAndSwap(old, n); old = most.Load() {
	}
}

// A place under the limit is held by an item with a call out, not by one that
// waits, however it waits: for a quota, in a loop of its own, or for work
// another item does. One that waited for another item's work is under the
// limit again when it goes on.
func TestTquotaDev_TheParallelLimitCountsCallsThatAreOut(t *testing.T) {
	const limit = 4
	var out, most, done atomic.Int32
	call := func() {
		tqDevRaise(&most, out.Add(1))
		time.Sleep(time.Second)
		out.Add(-1)
		done.Add(1)
	}
	forQuota := func(ctx context.Context) { placeOf(ctx).give(); <-ctx.Done() }
	for name, tc := range map[string]struct {
		wait  func(ctx context.Context, work chan struct{}, i int)
		calls int32
	}{
		"for a quota": {func(ctx context.Context, _ chan struct{}, _ int) { forQuota(ctx) }, 40},
		"in a loop of its own": {func(ctx context.Context, _ chan struct{}, _ int) {
			_ = ForEachParallel(ctx, 3, 3, func(ctx context.Context, _ int) { forQuota(ctx) }) //nolint:errcheck // the deadline is the scenario
		}, 40},
		"calls in a loop of its own": {func(ctx context.Context, _ chan struct{}, _ int) {
			_ = ForEachParallel(ctx, 3, 3, func(context.Context, int) { call() }) //nolint:errcheck // no deadline cuts it
		}, 100},
		"for work that does not end": {func(ctx context.Context, work chan struct{}, _ int) { _ = await(ctx, work) }, 40}, //nolint:errcheck // the deadline is the scenario
		"for work that ends": {func(ctx context.Context, work chan struct{}, i int) {
			if i == 0 {
				time.Sleep(5 * time.Second)
				close(work)
				return
			}
			if await(ctx, work) == nil {
				call()
			}
		}, 59},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				out.Store(0)
				most.Store(0)
				done.Store(0)
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				work := make(chan struct{})
				_ = ForEachParallel(ctx, 60, limit, func(ctx context.Context, i int) { //nolint:errcheck // the deadline ends some of the scenarios
					if i < 20 {
						tc.wait(ctx, work, i)
						return
					}
					call()
				})
				if done.Load() != tc.calls {
					t.Errorf("%d calls made, want %d", done.Load(), tc.calls)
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
	if got, want := fmt.Sprint(res.Marks), "map[r-001:map[a:[GetThing] b:[GetThing] proof 2:[GetThing]]]"; got != want {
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
	if err == nil || !slices.ContainsFunc(res.Marks["r-000"]["slip"], isSignalFault) {
		t.Errorf("marks %v, error %v, want a declaration fault", res.Marks, err)
	}
}

// The calls of a cancelled pass are out of the queue from that moment, though
// none of them has run since: a call that comes next is not refused for them.
func TestTquotaDev_CancelledCallsAreNotCountedAheadOfTheNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bucket := []*rate.Limiter{rate.NewLimiter(1, 1)}
		l := &quotaLimiter{}
		if err := l.admit(t.Context(), bucket); err != nil {
			t.Fatal(err)
		}
		old, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		for range 500 {
			wg.Go(func() {
				if err := l.admit(old, bucket); !errors.Is(err, context.Canceled) {
					t.Errorf("a cancelled call was answered %v", err)
				}
			})
		}
		synctest.Wait()
		next, cancelNext := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancelNext()
		cancel()
		if err := l.admit(next, bucket); err != nil {
			t.Errorf("the next call, due in 1 s: %v", err)
		}
		wg.Wait()
	})
}

// tqDevCancelInAdmit is a context cancelled while its call is on the way to
// the limiter's lock: admit asks it for the call's turn just before.
type tqDevCancelInAdmit struct {
	context.Context
	cancel context.CancelFunc
}

func (c tqDevCancelInAdmit) Value(key any) any {
	if key == (callTurnKey{}) {
		c.cancel()
	}
	return c.Context.Value(key)
}

// A call cancelled before it has a place in the queue takes no token.
func TestTquotaDev_ACallCancelledBeforeItsPlaceTakesNoToken(t *testing.T) {
	bucket := rate.NewLimiter(1, 1)
	ctx, cancel := context.WithCancel(t.Context())
	if err := (&quotaLimiter{}).admit(tqDevCancelInAdmit{ctx, cancel}, []*rate.Limiter{bucket}); !errors.Is(err, context.Canceled) {
		t.Errorf("the call was answered %v, want it cancelled", err)
	}
	if left := bucket.Tokens(); left < 1 {
		t.Errorf("%v of 1 token left", left)
	}
}

// A check whose time ends while the other one reads the images of the pass has
// none of them, and each is unread with that cause.
func TestTquotaDev_AnImageReadCutShortLeavesItsImagesUnread(t *testing.T) {
	p := newSignalPass(&ServiceClients{}, nil, nil, false, nil).SignalPass
	reading, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	go passOnce(t.Context(), p, "lt/images", func(context.Context) (imageFacts, error) { //nolint:errcheck // it reads until the test ends
		close(reading)
		<-release
		return imageFacts{}, nil
	})
	<-reading
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if facts := ltImages(ctx, p, []string{"ami-1"}); !errors.Is(facts.unread["ami-1"], context.Canceled) {
		t.Errorf("unread %v, want ami-1 with the ended context", facts.unread)
	}
}
