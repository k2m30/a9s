// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/k2m30/a9s/v3/core/runtime"
)

// maxDrainIterations caps the total number of task executions in a single
// DrainSync call. A chain of N resources dispatching M follow-up tasks each
// would grow exponentially without this guard. 10 000 iterations is large
// enough to drain any realistic fixture graph in tests while preventing
// accidental infinite loops if a handler emits the same task kind repeatedly.
const maxDrainIterations = 10_000

// DrainSync runs the pending task slice to completion synchronously.
// It loops while pending is non-empty, executing each TaskRequest via
// Core.ExecuteTaskAt against a per-task dispatch snapshot — req.Snap when
// the Controller boundary that produced this task already stamped one
// (stampDispatchSnapshotLocked), else a fresh captureDispatch() capture, so
// a task drained here always executes against the session state as of its
// own dispatch, not whatever the session has become by the time this loop
// reaches it — and feeding the result event through Handle to collect any
// follow-up tasks (which Handle itself stamps before returning, so this loop
// never re-captures for them). Adapter-only kinds (those for which
// ExecuteTaskAt returns ErrAdapterOnlyTask) are skipped — they are renderer
// concerns and have no meaning in a headless sync context — with one
// exception: TaskKindEmitNavigate is routed through Controller.ApplyEmitNavigate
// so the one-shot -c/ActionCommand navigation still lands on the headless stack.
//
// This is the testing keystone: tests call Apply (or Handle) to get an initial
// pending slice, then pass it to DrainSync to run tasks inline without a
// terminal, goroutines, or sleeps. In demo/fake mode the underlying fetchers
// are synchronous, so DrainSync is fully deterministic.
//
// DrainSync lives in a non-test file so it can be imported by the web
// integration test package without triggering Go's test-package import
// restrictions.
func DrainSync(c *Controller, pending []runtime.TaskRequest) {
	DrainSyncContext(context.Background(), c, pending)
}

// DrainSyncContext is the context-aware variant of DrainSync. ctx is
// forwarded to every Core.ExecuteTaskAt call; callers should supply a context
// with an appropriate deadline when execution time must be bounded.
func DrainSyncContext(ctx context.Context, c *Controller, pending []runtime.TaskRequest) {
	DrainSyncContextProgress(ctx, c, pending, nil)
}

// DrainSyncContextProgress is the context-aware progress variant. The loop is
// identical to the plain drain but calls onEvent (when non-nil) after each
// event is handled, so the controller state is observable as it fills in.
func DrainSyncContextProgress(ctx context.Context, c *Controller, pending []runtime.TaskRequest, onEvent func()) {
	iterations := 0
	for len(pending) > 0 {
		if iterations >= maxDrainIterations {
			break
		}
		iterations++

		req := pending[0]
		pending = pending[1:]

		followUp, handled, err := c.ExecuteOne(ctx, req)
		if err != nil {
			// Adapter-only kind or a genuine execution error: no event to
			// dispatch, no follow-up tasks either way.
			continue
		}
		if !handled {
			// Task completed with no result to dispatch (e.g. save-cache
			// no-op, or an EmitNavigate payload of the wrong concrete type).
			continue
		}
		pending = append(pending, followUp...)
		if onEvent != nil {
			onEvent()
		}
	}
}

// ExecuteOne runs exactly one TaskRequest to completion: resolving its
// dispatch snapshot (req.Snap when already stamped, else a fresh
// captureDispatch()), executing it via Core.ExecuteTaskAt, and folding any
// resulting event through Handle. handled reports whether a result actually
// arrived (an Event was produced and folded, or an EmitNavigate payload of
// the expected concrete type was applied) — the same condition every Drain*
// variant uses to decide whether to call its own onEvent hook.
//
// This is the single per-task step every Drain* variant repeats in FIFO
// queue order (DrainSyncContextProgress calls it with pending[0] every
// iteration). core/app/apptest's interleaving scheduler calls the identical
// step with a test-chosen index instead — completing an older task after a
// newer one is otherwise unreachable, since every Drain* variant always
// executes the front of the queue. Exporting this one step (rather than
// duplicating DrainSyncContextProgress's body in a different package) keeps
// "what happens when a task completes" in exactly one place regardless of
// what decides which task and when.
func (c *Controller) ExecuteOne(ctx context.Context, req runtime.TaskRequest) (followUp []runtime.TaskRequest, handled bool, err error) {
	if req.Key.Kind == runtime.TaskKindEmitNavigate {
		// Adapter-only from Core.ExecuteTaskAt's perspective — the TUI
		// intercepts this kind before ExecuteTask and translates it into
		// a view-stack push (runtime_adapter.go's emitNavigateCmd); the
		// headless/web lane does the same via Controller.ApplyEmitNavigate
		// so the one-shot -c navigation is not silently dropped.
		p, ok := req.Payload.(runtime.EmitNavigatePayload)
		if !ok {
			return nil, false, nil
		}
		return c.ApplyEmitNavigate(p), true, nil
	}

	snap := req.Snap
	if snap == nil {
		s := c.captureDispatch()
		snap = &s
	}
	ev, execErr := c.core.ExecuteTaskAt(ctx, req, *snap)
	if execErr != nil {
		// Includes ErrAdapterOnlyTask (renderer-only kind — irrelevant in a
		// headless sync context) and any genuine execution error; the
		// caller decides whether either is worth surfacing.
		return nil, false, execErr
	}
	if ev == nil {
		// Task completed with no result to dispatch (e.g. save-cache no-op).
		return nil, false, nil
	}

	_, followUp = c.Handle(ev)
	return followUp, true, nil
}

// DrainSyncPerTaskTimeout is the per-task-budget variant of
// DrainSyncContextProgress: instead of one deadline shared across the whole
// batch, each Core.ExecuteTaskAt call gets its own context.WithTimeout(parent,
// perTaskTimeout), released as soon as that task completes. parent carries
// cancellation only (e.g. server/session shutdown) — it must NOT itself carry
// a deadline shorter than perTaskTimeout, or every task would inherit that
// tighter bound instead of the intended per-task one.
//
// A live web availability sweep (identity + cache load + Wave-1 probes +
// Wave-2 enrichments, on the order of 100+ tasks) gets one budget per task,
// never one deadline across the whole DrainSyncContextProgress call: once a
// shared deadline expires, every remaining queued task fails with
// context.DeadlineExceeded and is dropped silently, because a task error is
// just `continue`d. Under the per-task model the queue always drains to
// completion (bounded by maxDrainIterations, the runaway backstop) unless the
// PARENT itself is cancelled.
//
// Per-task timeouts are counted: every task whose OWN
// per-task budget (taskCtx, not some inner AWS-call deadline the task set up
// on its own) is exhausted by the time ExecuteTaskAt returns is counted — this
// is checked via taskCtx.Err() == context.DeadlineExceeded, not
// errors.Is(err, context.DeadlineExceeded) against the returned error, since
// the latter also matches an unrelated inner deadline the task itself created
// (e.g. AWS SDK per-call context) and would inflate the count during ordinary
// throttling that has nothing to do with the per-task budget. Once the queue
// is fully drained (or the parent is cancelled) a single aggregated
// FlashIntent is applied via Controller.ApplyIntents when the count is
// non-zero ("N background tasks timed out"). One aggregated flash — not one
// per timeout — because Controller.flash is a single last-write-wins slot
// (see ApplyIntents' FlashIntent case): applying N sequential flashes here
// would just leave the LAST timeout's text visible and silently drop the
// count of the other N-1. This mirrors the fetch-error flash shape
// (see runtime.HandleResourcesLoaded's "fetch <type>: <err>" FlashIntent)
// while staying accurate about a multi-task drain.
//
// onEvent fires after every task that produces a dispatchable event,
// including EmitNavigate follow-ups — identical semantics to
// DrainSyncContextProgress. It is never invoked for a per-task timeout (no
// event was produced). onEvent may be nil.
func DrainSyncPerTaskTimeout(
	parent context.Context,
	c *Controller,
	pending []runtime.TaskRequest,
	perTaskTimeout time.Duration,
	onEvent func(),
) {
	DrainSyncPerTask(parent, c, pending, perTaskTimeout, nil, onEvent)
}

// DrainSyncPerTask is DrainSyncPerTaskTimeout for a host that tracks which
// reads are out: onAnswered (nil allowed) is called with each executed task
// once its call returned and before its result is applied, so a request made
// because of that result is never taken for a duplicate of it.
//
// Tasks run one after another in queue order, except a background Wave 2 pass
// (TaskKindProbeEnrich): it can wait a minute for its place in a request
// quota, so it runs beside the queue, its result is applied when it lands, and
// its follow-ups join the queue. How many passes are out is what the runtime
// dispatched (startEnrichment's window), as in the TUI. The drain ends when
// the queue is empty and every pass has answered. onAnswered and onEvent are
// called from both, so they must be safe for concurrent use.
func DrainSyncPerTask(
	parent context.Context,
	c *Controller,
	pending []runtime.TaskRequest,
	perTaskTimeout time.Duration,
	onAnswered func(runtime.TaskRequest),
	onEvent func(),
) {
	var mu sync.Mutex // guards pending, passes and timedOut
	changed := sync.NewCond(&mu)
	passes, timedOut := 0, 0

	// run executes req, applies its result and queues what follows from it.
	run := func(req runtime.TaskRequest, snap runtime.DispatchSnapshot) {
		followUp, expired := c.runTaskWithin(parent, req, snap, perTaskTimeout, onAnswered, onEvent)
		mu.Lock()
		defer mu.Unlock()
		pending = append(pending, followUp...)
		if expired {
			timedOut++
		}
	}

	for range maxDrainIterations {
		mu.Lock()
		for len(pending) == 0 && passes > 0 {
			changed.Wait()
		}
		if len(pending) == 0 || parent.Err() != nil {
			mu.Unlock()
			break
		}
		req := pending[0]
		pending = pending[1:]
		mu.Unlock()

		if req.Key.Kind == runtime.TaskKindEmitNavigate {
			// See DrainSyncContextProgress — adapter-only from
			// Core.ExecuteTaskAt's perspective; route through
			// Controller.ApplyEmitNavigate instead of dropping it.
			if p, ok := req.Payload.(runtime.EmitNavigatePayload); ok {
				followUp := c.ApplyEmitNavigate(p)
				mu.Lock()
				pending = append(pending, followUp...)
				mu.Unlock()
				if onEvent != nil {
					onEvent()
				}
			}
			continue
		}

		snap := req.Snap
		if snap == nil {
			s := c.captureDispatch()
			snap = &s
		}
		if req.Key.Kind != runtime.TaskKindProbeEnrich {
			run(req, *snap)
			continue
		}
		mu.Lock()
		passes++
		mu.Unlock()
		go func() {
			run(req, *snap)
			mu.Lock()
			defer mu.Unlock()
			passes--
			changed.Signal()
		}()
	}

	mu.Lock()
	for passes > 0 {
		changed.Wait()
	}
	expired := timedOut
	mu.Unlock()
	if expired > 0 {
		c.ApplyIntents([]runtime.UIIntent{runtime.FlashIntent{
			Text:    fmt.Sprintf("%d background tasks timed out", expired),
			IsError: true,
		}})
		if onEvent != nil {
			onEvent()
		}
	}
}

// runTaskWithin executes one task under its own budget and applies its result,
// returning what follows from it, and whether the budget ran out before the
// task answered.
func (c *Controller) runTaskWithin(
	parent context.Context,
	req runtime.TaskRequest,
	snap runtime.DispatchSnapshot,
	budget time.Duration,
	onAnswered func(runtime.TaskRequest),
	onEvent func(),
) (followUp []runtime.TaskRequest, expired bool) {
	taskCtx, cancel := context.WithTimeout(parent, budget)
	if req.Key.Kind == runtime.TaskKindDemoPrefetchCounts {
		// One task that reads every resource type in turn, each under its
		// own deadline: a budget for one read would end it after a few.
		cancel()
		taskCtx, cancel = context.WithCancel(parent)
	}
	ev, err := c.core.ExecuteTaskAt(taskCtx, req, snap)
	budgetExpired := taskCtx.Err() == context.DeadlineExceeded
	cancel()
	if onAnswered != nil {
		onAnswered(req)
	}
	if err != nil {
		// ErrAdapterOnlyTask is a renderer-only kind, irrelevant in a headless
		// drain. Any other error has no event to dispatch.
		return nil, budgetExpired && !errors.Is(err, runtime.ErrAdapterOnlyTask)
	}
	if ev == nil {
		// Task completed with no result to dispatch (e.g. save-cache no-op).
		return nil, false
	}
	_, followUp = c.Handle(ev)
	if onEvent != nil {
		onEvent()
	}
	return followUp, false
}

// DrainSyncPartition behaves like DrainSyncContextProgress but partitions the
// pending queue by isBackground: tasks classified background (isBackground
// returns true) are collected — never executed — and returned to the caller
// instead of being run inline, INCLUDING follow-up tasks emitted by tasks
// that WERE executed. Tasks classified blocking (isBackground returns false)
// run exactly as DrainSyncContextProgress would: executed via
// Core.ExecuteTaskAt, results fed through Controller.Handle, with any
// follow-ups re-enqueued (subject to the same background/blocking split).
//
// This lets a caller (e.g. a web request handler) drain only the tasks whose
// result the response needs (blocking) and hand background tasks (related-
// check fan-out, detail enrichment, save-cache) to a goroutine that completes
// after the response has already been written.
//
// onEvent fires once per executed (blocking) task result — mirroring
// DrainSyncContextProgress semantics — and is never invoked for tasks that were
// deferred as background without executing. onEvent may be nil.
func DrainSyncPartition(
	ctx context.Context,
	c *Controller,
	pending []runtime.TaskRequest,
	isBackground func(runtime.TaskKind) bool,
	onEvent func(),
) []runtime.TaskRequest {
	var deferred []runtime.TaskRequest

	iterations := 0
	for len(pending) > 0 {
		if iterations >= maxDrainIterations {
			break
		}
		iterations++

		req := pending[0]
		pending = pending[1:]

		if isBackground != nil && isBackground(req.Key.Kind) {
			deferred = append(deferred, req)
			continue
		}

		if req.Key.Kind == runtime.TaskKindEmitNavigate {
			// See DrainSyncContextProgress — adapter-only from
			// Core.ExecuteTaskAt's perspective; route through
			// Controller.ApplyEmitNavigate instead of dropping it.
			if p, ok := req.Payload.(runtime.EmitNavigatePayload); ok {
				followUp := c.ApplyEmitNavigate(p)
				pending = append(pending, followUp...)
				if onEvent != nil {
					onEvent()
				}
			}
			continue
		}

		snap := req.Snap
		if snap == nil {
			s := c.captureDispatch()
			snap = &s
		}
		ev, err := c.core.ExecuteTaskAt(ctx, req, *snap)
		if err != nil {
			if errors.Is(err, runtime.ErrAdapterOnlyTask) {
				// Renderer-only kind — irrelevant in a headless sync context.
				continue
			}
			// Execution error: no event to dispatch, no follow-up tasks.
			continue
		}
		if ev == nil {
			// Task completed with no result to dispatch (e.g. save-cache no-op).
			continue
		}

		_, followUp := c.Handle(ev)
		pending = append(pending, followUp...)
		if onEvent != nil {
			onEvent()
		}
	}

	return deferred
}
