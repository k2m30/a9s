// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package runtime

import (
	"context"
	"maps"
	"slices"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
	"github.com/k2m30/a9s/v3/core/trace"
)

// DetailOperation is the single identity for one detail-view lifecycle: the
// user opening a resource's detail (or YAML/JSON) view, or explicitly
// refreshing an already-open one. Every question a detail-scoped background
// task or its result needs answered has exactly one answer — this
// operation:
//
//   - Which AWS transport to call: op.Clients, captured once at
//     construction, never re-read from the session afterward.
//   - Which AWS calls are joined: those made under op.ID, on every call's
//     context through awsclient.WithDetailOp — the enricher, the row check and
//     every related checker send an equal read once; a later operation (fresh
//     open or refresh) never gets an earlier one's answer, because its ID is
//     different.
//   - Whether a given result is still wanted: a result is accepted only when
//     its OperationID equals the session's current DetailOpGen (see
//     messages.AspectDetailOp) — the operation that produced it is still the
//     active one.
//
// Constructed exactly once per open/refresh via Core.BeginDetailOperation,
// copied by value into every task payload it spawns (EnrichDetailPayload,
// RelatedCheckPayload), and never mutated afterward.
type DetailOperation struct {
	ID           domain.Gen
	ResourceType string
	Resource     resource.Resource
	Clients      *awsclient.ServiceClients
	// Region is the Region the row was listed in when that is not the
	// session's: Clients read it, the session's cached lists are not its
	// lists, and nothing the operation reads enters them.
	Region  string
	Refresh bool
	// Pass numbers the related re-checks run under this ID after its first
	// pass (Core.RecheckDetail): its calls are joined under (ID, Pass)
	// (awsclient.WithDetailPass), so a re-check reads AWS again instead of
	// getting an earlier pass's answers.
	Pass uint64
	// Places is the one limit of the operation's calls: its enrichment, its
	// row check, and its related checkers in every pass each run as an item of
	// it, so EnrichmentParallelism calls are out however many of them run.
	Places awsclient.CallPlaces
	// pair is the session's PairCtx when the operation began.
	pair context.Context
}

// under is ctx that also ends with op's profile and Region, for a read op
// makes: after a switch its answer is refused, and it would only take from the
// old account's quota. The returned func releases it.
func (op DetailOperation) under(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	if op.pair == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(op.pair, cancel)
	// AfterFunc runs cancel later, on its own goroutine: a read queued past the
	// switch must find its context ended.
	if op.pair.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel() }
}

// BeginDetailOperation starts a new DetailOperation for resourceType/res,
// bumping session.DetailOpGen so the returned ID becomes both this
// operation's identity and the session's new active one — no earlier
// operation's in-flight enrich/related-check results can be accepted after
// this call, and no earlier operation's in-flight AWS calls can be joined by
// calls this operation makes (see DetailOperation's doc comment).
//
// Also returns the operation's COMPLETE workload as one slice — an
// EnrichDetailPayload task only when resource.GetDetailEnricher(resourceType)
// is registered, a RelatedCheckPayload task only when
// resource.GetRelated(resourceType) is non-empty — in the SAME call that
// mints the op ID. One opaque slice gives a caller no way to keep one task
// and drop the other. The sole caller is core/app's beginDetailWorkloadLocked builder,
// which may itself trim the related entry out (cache-replay suppression) but
// never receives it as a separately addressable value.
//
// region is the Region res was listed in ("" for the session's): the
// operation's clients read it, whatever Region the session reads.
//
// Must be called while the caller's own serialization is already held:
// core/app's beginDetailWorkloadLocked calls this under Controller.mu.
func (c *Core) BeginDetailOperation(resourceType string, res resource.Resource, region string, refresh bool) (op DetailOperation, tasks []TaskRequest) {
	op = c.detailOperation(resourceType, res, region, refresh)
	c.beginOperation(&op)

	if trace.Enabled() {
		trace.Emit(trace.Event{
			Kind:         trace.KindDetailOpBegin,
			OperationID:  uint64(op.ID),
			ResourceType: op.ResourceType,
			ResourceID:   op.Resource.ID,
			Refresh:      op.Refresh,
		})
	}

	if task, ok := c.enrichDetailTask(op); ok {
		tasks = append(tasks, task)
	}
	if task, ok := c.rowCheckTask(op); ok {
		tasks = append(tasks, task)
	}
	if len(resource.GetRelated(op.ResourceType)) > 0 {
		tasks = append(tasks, op.relatedCheckTask())
	}
	return op, tasks
}

// enrichDetailTask is op's detail enrichment, when its type registers an
// enricher. Building it means the resource's enrichment is in flight again,
// so it has not reported.
func (c *Core) enrichDetailTask(op DetailOperation) (TaskRequest, bool) {
	if resource.GetDetailEnricher(op.ResourceType) == nil {
		return TaskRequest{}, false
	}
	delete(c.session.DetailEnrichDone, op.key())
	var dctx *awsclient.DetailEnrichmentCtx
	if op.Clients != nil || c.session.PolicyDocCache != nil || c.session.DetailDocCache != nil {
		dctx = &awsclient.DetailEnrichmentCtx{
			Clients:    op.Clients,
			PolicyDocs: c.session.PolicyDocCache,
			DetailDocs: c.session.DetailDocCache,
			SkipCache:  op.Refresh,
			OpID:       op.ID,
		}
	}
	return TaskRequest{
		Key:     TaskKey{Kind: KindEnrichDetail, Scope: op.scope()},
		Cache:   CacheNone,
		Payload: EnrichDetailPayload{Op: op, DetailCtx: dctx},
	}, true
}

// rowCheckTask is op's on-demand row check, for a row the sweep left at its
// cap — from the live row set only: a disk-seeded row carries no RawStruct,
// and a rule that needs one skips silently, which would read as a clean
// answer. The sweep and its rows are the session Region's, so a resource read
// elsewhere is never one of them, whatever its ID. A row whose signals carry
// their own marks is checked when any of them stopped at the cap, whatever
// the others say. The check's answer takes the row off the cap
// (handleRowEnriched), so a row still capped is one whose check has not
// reported.
func (c *Core) rowCheckTask(op DetailOperation) (TaskRequest, bool) {
	canon := resource.CanonicalShortName(op.ResourceType)
	marks := c.session.EnrichmentMarks[canon][op.Resource.ID]
	capped := slices.Contains(awsclient.CausesOf(c.session.EnrichmentTruncatedIDs[canon][op.Resource.ID]), awsclient.CheckCap)
	if op.Region != "" || !capped || !c.HasIssueEnricher(op.ResourceType) || c.session.RowStore.Snapshot(canon).Origin == session.OriginDisk {
		return TaskRequest{}, false
	}
	return TaskRequest{
		Key:     TaskKey{Kind: KindEnrichRow, Scope: op.scope()},
		Cache:   CacheNone,
		Payload: EnrichRowPayload{Op: op, Gen: c.session.EnrichmentGen, TypeGen: c.session.EnrichmentTypeGenGet(canon), Marks: maps.Clone(marks)},
	}, true
}

// detailOperation normalizes region to "" when the session's clients read it,
// so the operation keys the resource the way every session-Region open does.
func (c *Core) detailOperation(resourceType string, res resource.Resource, region string, refresh bool) DetailOperation {
	// A row built outside the catalog's bound functions carries no type; the
	// operation is the identity downstream code trusts, so it takes the type
	// the detail was opened under.
	if res.Type == "" {
		res.Type = resourceType
	}
	clients := c.session.Clients.InRegion(region)
	if clients == c.session.Clients {
		region = ""
	}
	return DetailOperation{
		ResourceType: resourceType,
		Resource:     res,
		Region:       region,
		Clients:      clients,
		Refresh:      refresh,
		pair:         c.session.PairCtx,
	}
}

// beginOperation makes op the session's active operation.
func (c *Core) beginOperation(op *DetailOperation) {
	op.ID, op.Places = c.session.DetailOpGen.Bump(), awsclient.NewCallPlaces()
	c.session.DetailOpKey, c.session.DetailOpPass, c.session.DetailOpPlaces = op.key(), 0, op.Places
	c.session.RelatedAnswered = map[string]uint64{}
}

func (op DetailOperation) key() string {
	return RelatedCacheKeyIn(op.ResourceType, op.Region, op.Resource.ID)
}

func (op DetailOperation) scope() string {
	return op.ResourceType + "/" + op.Resource.ID
}

func (op DetailOperation) relatedCheckTask() TaskRequest {
	return TaskRequest{
		Key:     TaskKey{Kind: KindRelatedCheck, Scope: op.scope()},
		Cache:   CacheNone,
		Payload: RelatedCheckPayload{Op: op},
	}
}

// RecheckDetail is the workload of a path whose purpose is the open detail of
// resourceType/res, read in region, and not a reopen: a return to it, a
// related-panel action, a YAML or JSON view of it. related says whether the
// related checks are to run.
//
// While this resource's operation is the active one, every part of its
// workload is still running or has reported, so the related checks run under
// that operation's ID — a result still in flight for it, an explicit
// refresh's enrichment among them, is still accepted — in a pass of its own
// (Pass), so none of their calls reads an answer an earlier pass memoized.
//
// Otherwise a newer operation may have discarded part of the workload before
// it reported: a new operation runs the related checks and every part still
// owed — the enrichment when it has not reported since its last dispatch
// (refresh sets its SkipCache), the row check while the row is still capped.
func (c *Core) RecheckDetail(resourceType string, res resource.Resource, region string, refresh, related bool) []TaskRequest {
	op := c.detailOperation(resourceType, res, region, refresh)
	var tasks []TaskRequest
	if op.key() == c.session.DetailOpKey {
		if !related {
			return nil
		}
		c.session.DetailOpPass++
		op.ID, op.Pass, op.Places = c.session.DetailOpGen, c.session.DetailOpPass, c.session.DetailOpPlaces
		return []TaskRequest{op.relatedCheckTask()}
	}
	enrichOwed := resource.GetDetailEnricher(resourceType) != nil && !c.session.DetailEnrichDone[op.key()]
	_, rowOwed := c.rowCheckTask(op)
	if !enrichOwed && !rowOwed && !related {
		return nil
	}
	c.beginOperation(&op)
	if enrichOwed {
		task, _ := c.enrichDetailTask(op)
		tasks = append(tasks, task)
	}
	if task, ok := c.rowCheckTask(op); ok {
		tasks = append(tasks, task)
	}
	if related {
		tasks = append(tasks, op.relatedCheckTask())
	}
	return tasks
}

// AcceptRelatedAnswer is the one admission of a related answer, for both
// lanes: it refuses the answer of an operation that is no longer the active
// one, and the answer of a pass older than the one that last answered the same
// def. An earlier pass's answer to a def no newer one has answered is taken.
func (c *Core) AcceptRelatedAnswer(msg messages.RelatedCheckResult) bool {
	if messages.IsStale(msg, c) || msg.Pass < c.session.RelatedAnswered[msg.DefDisplayName] {
		return false
	}
	if c.session.RelatedAnswered != nil {
		c.session.RelatedAnswered[msg.DefDisplayName] = msg.Pass
	}
	return true
}

// ActiveDetailOp returns the session's current detail-operation ID — the
// value a detail-scope GenStamped event (EnrichDetailResult,
// RelatedCheckResult, RelatedCheckBatch) must match to be accepted.
func (c *Core) ActiveDetailOp() domain.Gen {
	return c.session.DetailOpGen
}
