package aws

import (
	"context"
	"math/rand/v2"
	"testing"
	"time"
)

// However calls that wait are cancelled, no n+1 send times the window hands
// out fall inside one window: cancelled waiters give their places back
// without letting a later reservation slip in front of the one that bounds
// it.
func TestCxDev_CancelledWaitersNeverLetASixthCallIntoTheWindow(t *testing.T) {
	const n, per = 5, time.Hour
	w := &callWindow{}
	size := func() int {
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(w.reserved)
	}
	waitFor := func(want int) {
		deadline := time.Now().Add(5 * time.Second)
		for size() != want {
			if time.Now().After(deadline) {
				t.Fatalf("reservations = %d, want %d", size(), want)
			}
			time.Sleep(time.Millisecond)
		}
	}
	type waiter struct {
		cancel context.CancelFunc
		done   chan struct{}
	}
	var waiting []waiter
	reserve := func() {
		before := size()
		ctx, cancel := context.WithCancel(context.Background())
		wt := waiter{cancel: cancel, done: make(chan struct{})}
		go func() {
			defer close(wt.done)
			_ = w.admit(ctx, n, per) //nolint:errcheck // a cancelled wait is the scenario
		}()
		waitFor(before + 1)
		select {
		case <-wt.done:
			cancel()
		default:
			waiting = append(waiting, wt)
		}
	}
	rng := rand.New(rand.NewPCG(7, 11))
	for range 15 {
		reserve()
	}
	for range 200 {
		if len(waiting) > 0 && rng.IntN(2) == 0 {
			i := rng.IntN(len(waiting))
			before := size()
			waiting[i].cancel()
			<-waiting[i].done
			waiting = append(waiting[:i], waiting[i+1:]...)
			waitFor(before - 1)
			continue
		}
		reserve()
		w.mu.Lock()
		times := append([]time.Time(nil), w.reserved...)
		w.mu.Unlock()
		for i := range times {
			inside := 0
			for _, u := range times {
				if !u.Before(times[i]) && u.Before(times[i].Add(per)) {
					inside++
				}
			}
			if inside > n {
				t.Fatalf("%d send times inside one window starting at reservation %d, want at most %d", inside, i, n)
			}
		}
	}
	for _, wt := range waiting {
		wt.cancel()
		<-wt.done
	}
}
