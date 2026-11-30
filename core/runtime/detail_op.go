// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package runtime

import (
	"maps"
	"slices"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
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
//   - Which coalescing namespace concurrent AWS calls share: op.ID, wrapped
//     onto every call's context via awsclient.WithDetailOp — the enricher and
//     every related checker begun together share one in-flight call per
//     underlying API key; a later operation (fresh open or refresh) can never
//     join an earlier one's calls, because its ID is different.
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
	op = c.detailOperation(c.session.DetailOpGen.Bump(), resourceType, res, region, refresh)
	key := op.key()
	c.session.DetailOpKey = key

	if trace.Enabled() {
		trace.Emit(trace.Event{
			Kind:         trace.KindDetailOpBegin,
			OperationID:  uint64(op.ID),
			ResourceType: op.ResourceType,
			ResourceID:   op.Resource.ID,
			Refresh:      op.Refresh,
		})
	}

	scope := op.ResourceType + "/" + op.Resource.ID

	if resource.GetDetailEnricher(op.ResourceType) != nil {
		delete(c.session.DetailEnrichDone, key)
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
		tasks = append(tasks, TaskRequest{
			Key:     TaskKey{Kind: KindEnrichDetail, Scope: scope},
			Cache:   CacheNone,
			Payload: EnrichDetailPayload{Op: op, DetailCtx: dctx},
		})
	}

	// A row the sweep left at its cap is checked on demand — from the live
	// row set only: a disk-seeded row carries no RawStruct, and a rule that
	// needs one skips silently, which would read as a clean answer. The sweep
	// and its rows are the session Region's, so a resource read elsewhere is
	// never one of them, whatever its ID.
	// A row whose signals carry their own marks is checked when any of them
	// stopped at the cap, whatever the others say.
	canon := resource.CanonicalShortName(op.ResourceType)
	marks := c.session.EnrichmentMarks[canon][op.Resource.ID]
	capped := slices.Contains(slices.Collect(maps.Values(marks)), awsclient.CheckCap)
	if check, ok := c.session.EnrichmentTruncatedIDs[canon][op.Resource.ID]; ok && op.Region == "" && (check == awsclient.CheckCap || capped) && c.HasIssueEnricher(op.ResourceType) && c.session.RowStore.Snapshot(canon).Origin != session.OriginDisk {
		tasks = append(tasks, TaskRequest{
			Key:     TaskKey{Kind: KindEnrichRow, Scope: scope},
			Cache:   CacheNone,
			Payload: EnrichRowPayload{Op: op, Gen: c.session.EnrichmentGen, TypeGen: c.session.EnrichmentTypeGenGet(canon), Marks: maps.Clone(marks)},
		})
	}

	if len(resource.GetRelated(op.ResourceType)) > 0 {
		tasks = append(tasks, op.relatedCheckTask())
	}

	return op, tasks
}

// detailOperation normalizes region to "" when the session's clients read it,
// so the operation keys the resource the way every session-Region open does.
func (c *Core) detailOperation(id domain.Gen, resourceType string, res resource.Resource, region string, refresh bool) DetailOperation {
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
		ID:           id,
		ResourceType: resourceType,
		Resource:     res,
		Region:       region,
		Clients:      clients,
		Refresh:      refresh,
	}
}

func (op DetailOperation) key() string {
	return RelatedCacheKeyIn(op.ResourceType, op.Region, op.Resource.ID)
}

func (op DetailOperation) relatedCheckTask() TaskRequest {
	return TaskRequest{
		Key:     TaskKey{Kind: KindRelatedCheck, Scope: op.ResourceType + "/" + op.Resource.ID},
		Cache:   CacheNone,
		Payload: RelatedCheckPayload{Op: op},
	}
}

// DetailEnrichOwed reports whether the detail of resourceType/res, read in
// region, is owed its enrichment: it has an enricher, the enrichment has not
// reported since its last dispatch, and no operation of this resource is
// still running to report it. A return to such a detail runs its full
// workload; a return to any other runs its related checks only.
func (c *Core) DetailEnrichOwed(resourceType string, res resource.Resource, region string) bool {
	key := c.detailOperation(0, resourceType, res, region, false).key()
	return resource.GetDetailEnricher(resourceType) != nil && key != c.session.DetailOpKey && !c.session.DetailEnrichDone[key]
}

// RelatedRecheck is the related-check task of a return to the detail of
// resourceType/res, read in region. While this resource's operation is the
// active one the task runs under it, so every result still in flight for
// it, an explicit refresh's enrichment among them, is still accepted.
// Otherwise it begins a new operation that carries no enrichment.
func (c *Core) RelatedRecheck(resourceType string, res resource.Resource, region string) TaskRequest {
	op := c.detailOperation(c.session.DetailOpGen, resourceType, res, region, false)
	if key := op.key(); key != c.session.DetailOpKey {
		op.ID = c.session.DetailOpGen.Bump()
		c.session.DetailOpKey = key
	}
	return op.relatedCheckTask()
}

// ActiveDetailOp returns the session's current detail-operation ID — the
// value a detail-scope GenStamped event (EnrichDetailResult,
// RelatedCheckResult, RelatedCheckBatch) must match to be accepted.
func (c *Core) ActiveDetailOp() domain.Gen {
	return c.session.DetailOpGen
}
