// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"cmp"
	"context"
	"sync"
	"time"
)

// ForEachParallel runs fn(ctx, i) for i in [0, n) with at most limit calls out
// at once. It blocks until all scheduled fn calls return. When ctx is
// cancelled, no NEW fn calls are started (in-flight ones finish); it returns
// ctx.Err() in that case, nil otherwise. limit <= 1 or n <= 1 degrade to a
// plain sequential loop (in ascending order). fn is responsible for its own
// result collection and locking.
//
// The context fn gets carries its item's place under the limit. fn passes it
// to its calls: one that has to wait for its turn in the request quota gives
// the place back at once (giveWay), and the next item starts, so waiting items
// hold nobody up. The item takes no place again; the quota bounds its rate. An
// item whose calls never wait keeps its place to the end. In a quota's queue
// the items go in order, so the first ones are finished first.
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

	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	began := time.Now()

	for i := range n {
		select {
		case <-ctx.Done():
			wg.Wait()
			return ctx.Err()
		case sem <- struct{}{}:
		}
		// select picks at random when the context is done and a slot is free.
		if ctx.Err() != nil {
			<-sem
			wg.Wait()
			return ctx.Err()
		}

		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			leave := sync.OnceFunc(func() { <-sem })
			defer leave()
			itemCtx := whenWaiting(ctx, leave)
			if _, nested := ctx.Value(callTurnKey{}).(callTurn); !nested {
				itemCtx = context.WithValue(itemCtx, callTurnKey{}, callTurn{began, i})
			}
			fn(itemCtx, i)
		}(i)
	}

	wg.Wait()

	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}

// forEachLeaving is ForEachParallel that calls leave(i) for every i the
// deadline stopped before its fn started: an item with no answer, which must
// not render as inspected-and-healthy.
func forEachLeaving(ctx context.Context, n, limit int, fn func(ctx context.Context, i int), leave func(i int)) error {
	started := make([]bool, n)
	err := ForEachParallel(ctx, n, limit, func(ctx context.Context, i int) {
		started[i] = true
		fn(ctx, i)
	})
	for i := range n {
		if !started[i] {
			leave(i)
		}
	}
	return err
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

type whenWaitingKey struct{}

// whenWaiting returns a context whose calls run fn when they have to wait for
// their turn in the request quota, after what ctx already runs then. fn can
// run more than once.
func whenWaiting(ctx context.Context, fn func()) context.Context {
	return context.WithValue(ctx, whenWaitingKey{}, func() {
		giveWay(ctx)
		fn()
	})
}

// giveWay tells whoever holds something for the work under ctx that the work
// is only waiting for its turn in the request quota.
func giveWay(ctx context.Context) {
	if fn, ok := ctx.Value(whenWaitingKey{}).(func()); ok {
		fn()
	}
}

// sharedWork is one piece of work others wait for. Its leader runs it under
// lead's context and calls finish; the others follow.
type sharedWork struct {
	done, waiting chan struct{}
	finish, wait  func()
}

func newSharedWork() *sharedWork {
	w := &sharedWork{done: make(chan struct{}), waiting: make(chan struct{})}
	w.finish = sync.OnceFunc(func() { close(w.done) })
	w.wait = sync.OnceFunc(func() { close(w.waiting) })
	return w
}

func (w *sharedWork) lead(ctx context.Context) context.Context { return whenWaiting(ctx, w.wait) }

// reached returns once the work is done, or waits for its turn in the request
// quota.
func (w *sharedWork) reached() {
	select {
	case <-w.done:
	case <-w.waiting:
	}
}

// follow returns once the work is done. While that waits for the quota, so
// does the caller, and gives way as its own call would.
func (w *sharedWork) follow(ctx context.Context) {
	w.reached()
	select {
	case <-w.done:
	default:
		giveWay(ctx)
		<-w.done
	}
}
