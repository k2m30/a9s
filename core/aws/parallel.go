// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"cmp"
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// ForEachParallel runs fn(ctx, i) for i in [0, n) with at most limit items at
// work at once. It blocks until all scheduled fn calls return. When ctx is
// cancelled, no NEW fn calls are started (in-flight ones finish); it returns
// ctx.Err() in that case, nil otherwise. limit <= 1 or n <= 1 degrade to a
// plain sequential loop (in ascending order). fn is responsible for its own
// result collection and locking. A panic in fn is raised again on the caller's
// goroutine once every item has ended, where the caller's recover answers it.
//
// The context fn gets carries its item's place under the limit, and fn passes
// it to its calls. An item holds the place while it has a call out or
// computes; while it waits, for other work (await) or for its turn in a
// request quota (quotaLimiter.admit), another item has it. A loop inside an
// item takes its places from the loop the item is in, which waits for it.
func ForEachParallel(ctx context.Context, n, limit int, fn func(ctx context.Context, i int)) error {
	if n <= 0 {
		return nil
	}
	if limit <= 1 || n <= 1 {
		for i := range n {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			fn(ctx, i)
		}
		return nil
	}

	places := make(chan struct{}, limit)
	outer := placeOf(ctx)
	if outer != nil {
		places = outer.places
		outer.give()
		defer func() { _ = outer.take(ctx) }() //nolint:errcheck // the loop returns ctx's error itself
	}
	began := time.Now()
	var wg sync.WaitGroup
	var fault atomic.Pointer[any]

	for i := range n {
		itemCtx := ctx
		if ctx.Value(callTurnKey{}) == nil {
			itemCtx = context.WithValue(ctx, callTurnKey{}, callTurn{began, i})
		}
		own := &place{places: places}
		if own.take(ctx) != nil {
			break
		}
		wg.Go(func() {
			defer func() {
				if rec := recover(); rec != nil {
					fault.CompareAndSwap(nil, &rec)
				}
				own.give()
			}()
			fn(context.WithValue(itemCtx, placeKey{}, own), i)
		})
	}

	wg.Wait()
	if rec := fault.Load(); rec != nil {
		panic(*rec)
	}
	return ctx.Err()
}

// itemRead is what the read of one item answered.
type itemRead[T, A any] struct {
	item   T
	answer A
	err    error
}

// readEach is the one way to make one read per item: read runs once for each
// of items, EnrichmentParallelism of them out at a time, and the answers come
// back in the items' order. An item ctx stopped before its read has ctx's
// error, so it is a failure of the caller's like any other. read runs beside
// itself: it writes nothing its caller holds, and what it found is its answer.
//
// A loop that sends its calls one after another is right only when an answer
// decides what is asked next; TestTlist_NoCallPerItemInALoop names those.
func readEach[T, A any](ctx context.Context, items []T, read func(ctx context.Context, item T) (A, error)) []itemRead[T, A] {
	reads := make([]itemRead[T, A], len(items))
	made := make([]bool, len(items))
	stopped := ForEachParallel(ctx, len(items), EnrichmentParallelism, func(ctx context.Context, i int) {
		made[i] = true
		reads[i].answer, reads[i].err = read(ctx, items[i])
	})
	for i, item := range items {
		reads[i].item = item
		if !made[i] {
			reads[i].err = stopped
		}
	}
	return reads
}

// place is one item's place under the limit of its loop, which places counts.
type place struct {
	places chan struct{}
	held   atomic.Bool
}

// CallPlaces is the places of one limit, held by whoever starts the work that
// shares it: work begun apart, whose loops would each have a limit of their
// own.
type CallPlaces chan struct{}

// NewCallPlaces is a limit of EnrichmentParallelism.
func NewCallPlaces() CallPlaces { return make(CallPlaces, EnrichmentParallelism) }

// Enter makes the caller an item of p: its calls hold a place, and its loops
// take theirs from p. leave gives the place back. A nil p sets no limit. When
// ctx ends before a place is free there is none to hold, and ctx fails the
// caller's calls.
func (p CallPlaces) Enter(ctx context.Context) (itemCtx context.Context, leave func()) {
	own := &place{places: p}
	if p == nil || own.take(ctx) != nil {
		return ctx, func() {}
	}
	return context.WithValue(ctx, placeKey{}, own), own.give
}

type placeKey struct{}

// placeOf is the place of the item ctx belongs to, nil outside a loop.
func placeOf(ctx context.Context) *place {
	p, _ := ctx.Value(placeKey{}).(*place)
	return p
}

func (p *place) give() {
	if p != nil && p.held.CompareAndSwap(true, false) {
		<-p.places
	}
}

// take returns once p is held, or with ctx's error when ctx ended first.
func (p *place) take(ctx context.Context) error {
	if p == nil {
		return ctx.Err()
	}
	select {
	case p.places <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	if !p.held.CompareAndSwap(false, true) {
		<-p.places
	}
	// select picks at random when the context is done and a place is free.
	if err := ctx.Err(); err != nil {
		p.give()
		return err
	}
	return nil
}

// await is the one wait for work another item or another caller does: it
// returns once done is closed, or with ctx's error when ctx ended first, and
// then the work has no answer to read. The place under the limit is another
// item's meanwhile.
func await(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	default:
	}
	p := placeOf(ctx)
	p.give()
	select {
	case <-done:
	case <-ctx.Done():
		return ctx.Err()
	}
	return p.take(ctx)
}

// callTurn orders the calls waiting for one quota: by when the loop they
// belong to began, then by item. A loop inside an item keeps the item's turn.
type callTurn struct {
	began time.Time
	item  int
}

type callTurnKey struct{}

// callTurnOf is the turn of a call made under ctx; one no loop makes has the
// turn of the moment it asks.
func callTurnOf(ctx context.Context) callTurn {
	if t, ok := ctx.Value(callTurnKey{}).(callTurn); ok {
		return t
	}
	return callTurn{began: time.Now()}
}

func (t callTurn) compare(u callTurn) int {
	return cmp.Or(t.began.Compare(u.began), cmp.Compare(t.item, u.item))
}
