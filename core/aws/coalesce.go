// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/aws/smithy-go/middleware"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/trace"
)

type (
	detailOpKey   struct{}
	detailPassKey struct{}
)

// WithDetailOp marks the calls made under ctx as made for one open of a
// detail, id being its core/runtime.DetailOperation.ID: they are joined with
// each other (joinedReads). Ctrl+R and a new open have an ID of their own, so
// they ask AWS again.
func WithDetailOp(ctx context.Context, id domain.Gen) context.Context {
	return context.WithValue(ctx, detailOpKey{}, id)
}

// DetailOpFromContext is the ID WithDetailOp gave ctx, 0 without one.
func DetailOpFromContext(ctx context.Context) domain.Gen {
	id, _ := ctx.Value(detailOpKey{}).(domain.Gen)
	return id
}

// WithDetailPass marks the calls made under ctx as made for one pass of their
// operation: a related re-check that keeps the operation's ID
// (core/runtime.DetailOperation.Pass) is not answered with what an earlier
// pass read.
func WithDetailPass(ctx context.Context, pass uint64) context.Context {
	return context.WithValue(ctx, detailPassKey{}, pass)
}

// DetailPassFromContext is the pass WithDetailPass gave ctx, 0 for the first.
func DetailPassFromContext(ctx context.Context) uint64 {
	pass, _ := ctx.Value(detailPassKey{}).(uint64)
	return pass
}

// maxJoinedReads bounds the answers one client set keeps. It is several times
// what the widest detail reads in one open. All go at once when it is reached:
// a waiting caller holds the read it waits for, and a read asked for again
// after that is sent once more.
const maxJoinedReads = 512

// joinedReads sends an equal read of one pass of a detail operation once: the
// same service, operation and input. The callers that ask while it is out wait
// for it, the later ones get its answer. A call outside an operation is sent
// every time.
type joinedReads struct {
	mu    sync.Mutex
	reads map[string]*joinedRead
}

type joinedRead struct {
	done chan struct{} // closed once the rest is written
	out  middleware.InitializeOutput
	md   middleware.Metadata
	err  error
	// unasked says the read ended for a reason of its caller's own, so who
	// waited for it asks for himself.
	unasked bool
}

// install puts the join last in the Initialize step: the input is validated
// and still typed, and nothing of a call has been paced, signed or sent. The
// output is the decoded one there.
func (j *joinedReads) install(stack *middleware.Stack) error {
	return stack.Initialize.Add(middleware.InitializeMiddlewareFunc("JoinedRead", j.handle), middleware.After)
}

func (j *joinedReads) handle(ctx context.Context, in middleware.InitializeInput, next middleware.InitializeHandler) (middleware.InitializeOutput, middleware.Metadata, error) {
	op := DetailOpFromContext(ctx)
	if op == 0 {
		return next.HandleInitialize(ctx, in)
	}
	input, err := json.Marshal(in.Parameters)
	if err != nil { // no other input is known to equal this one
		return next.HandleInitialize(ctx, in)
	}
	api := sdkOperation(ctx)
	key := fmt.Sprintf("%d.%d %s %s", op, DetailPassFromContext(ctx), api, input)
	for {
		r, first := j.enter(key)
		outcome := "served"
		if first {
			outcome = "executed"
			j.send(ctx, key, r, in, next)
		} else if err := await(ctx, r.done); err != nil {
			return middleware.InitializeOutput{}, middleware.Metadata{}, err
		} else if r.unasked {
			continue
		}
		if trace.Enabled() {
			trace.Emit(trace.Event{Kind: trace.KindAWSCall, OperationID: uint64(op), API: api, Args: string(input), Outcome: outcome})
		}
		return middleware.InitializeOutput{Result: ownCopy(r.out.Result)}, r.md.Clone(), r.err
	}
}

// enter returns the read of key, and whether the caller is the one to send it.
func (j *joinedReads) enter(key string) (r *joinedRead, first bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if out, ok := j.reads[key]; ok {
		return out, false
	}
	if len(j.reads) == maxJoinedReads {
		clear(j.reads)
	}
	r = &joinedRead{done: make(chan struct{}), unasked: true}
	j.reads[key] = r
	return r, true
}

// send makes the read under its caller's own context, so the call keeps its
// deadline and its turn in the quota. What AWS answered is kept, a refusal
// included: asked again, the same request gets the same answer. A read that
// failed (a throttle, a server fault, a lapsed deadline) is not.
func (j *joinedReads) send(ctx context.Context, key string, r *joinedRead, in middleware.InitializeInput, next middleware.InitializeHandler) {
	answered := false
	defer func() {
		if !answered {
			j.forget(key, r)
		}
		close(r.done)
	}()
	r.out, r.md, r.err = next.HandleInitialize(ctx, in)
	answered = r.err == nil || isAWSRefusal(r.err)
	r.unasked = !answered && endedForCaller(ctx, r.err)
}

// endedForCaller reports whether a read made under ctx failed with err for a
// reason of its caller's own: the caller gave up, or had no time left for a
// place in the quota or for a retry. Who waited for the read may have time.
func endedForCaller(ctx context.Context, err error) bool {
	return ctx.Err() != nil || isQuotaRefusal(err) || errors.Is(err, errNoTimeForRetry)
}

func (j *joinedReads) forget(key string, r *joinedRead) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.reads[key] == r {
		delete(j.reads, key)
	}
}

// ownCopy is a copy of a decoded output that shares nothing its reader can
// write. The SDK itself writes one: every operation method sets ResultMetadata
// on the output it returns. An output with a stream has no copy, and no read
// a9s makes returns one.
func ownCopy(out any) any {
	return domain.DeepCopy(out)
}
