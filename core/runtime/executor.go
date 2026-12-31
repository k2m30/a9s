// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// executor.go — renderer-neutral task executor for runtime.Core.
//
// Core.ExecuteTask is the single entry point for a
// non-Bubble-Tea host (web, CLI, test harness) to run a TaskRequest
// synchronously and receive the result as a messages.Event.
//
// Adapter-only tasks — kinds that are inherently renderer concerns —
// return (nil, ErrAdapterOnlyTask):
//
//   - flash-tick        : delay is a renderer concern (tea.Tick / sleep).
//   - emit-navigate     : messages.Navigate is a renderer-routing directive.
//   - emit-api-error    : re-dispatches into the render loop.
//   - read-theme-file   : produces messages.ThemeFileRead for the renderer.
//   - save-theme-config : persists a theme choice with no data event result.
//   - fetch-profiles    : result is a TUI-private profilesLoadedMsg type.
//
// All other TaskKinds call Core methods and wrap their output
// in the appropriate messages.Event.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"time"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/cache"
	"github.com/k2m30/a9s/v3/core/costs"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// ErrAdapterOnlyTask is returned by ExecuteTask for TaskKind values that are
// inherently renderer concerns and cannot be executed in a renderer-neutral
// context. See the executor.go package-doc for the complete list.
var ErrAdapterOnlyTask = errors.New("task kind is adapter-only and cannot be executed by Core.ExecuteTask")

// costsFetchTimeout bounds KindFetchCosts — see the case's own comment for
// why this fetch lane needs its own deadline instead of inheriting one from
// a Core.Fetch* wrapper.
const costsFetchTimeout = 90 * time.Second

// detailReadTimeout bounds the on-demand read of one open detail
// (KindEnrichDetail) for every host.
const detailReadTimeout = 10 * time.Second

// DispatchSnapshot captures the session state ExecuteTask reads, taken at
// DISPATCH time (synchronously, before the async command goroutine runs).
type DispatchSnapshot struct {
	Clients           *awsclient.ServiceClients
	AvailabilityGen   domain.Gen
	EnrichmentGen     domain.Gen
	ConnectGen        domain.Gen
	EnrichmentTypeGen map[string]domain.Gen
	Profile           string
	Region            string
	// PairGen is the pair's generation at dispatch time. Carried alongside the
	// two names so a save frozen here can be rejected after the operator
	// leaves the pair AND comes back to it, which the names alone cannot tell
	// apart (session.Pair.Gen).
	PairGen domain.Gen
	NoCache bool
}

// CaptureDispatch snapshots the session generations and clients. Call it
// synchronously at task-dispatch time (NOT inside a goroutine).
func (c *Core) CaptureDispatch() DispatchSnapshot {
	pair := c.session.CurrentPairValue()
	return DispatchSnapshot{
		Clients:           c.session.Clients,
		AvailabilityGen:   c.session.AvailabilityGen,
		EnrichmentGen:     c.session.EnrichmentGen,
		ConnectGen:        c.session.ConnectGen,
		EnrichmentTypeGen: c.session.EnrichmentTypeGenSnapshot(),
		Profile:           pair.Profile,
		Region:            pair.Region,
		PairGen:           pair.Gen,
		NoCache:           c.session.NoCache,
	}
}

// StampListFetchSeq gives task the next list fetch sequence for the screen
// that issued it, when it produces a list result and does not already carry
// one. Call it synchronously at dispatch time — the values must be handed out
// in the order the fetches were requested, which the goroutines that later run
// them do not preserve.
//
// Every lane is stamped: the counter is keyed by the issuing screen, so a
// drill's sequence orders the drill's own requests and reaches no other
// screen, and every list screen guards itself.
//
// A task no list screen owns (ScreenID zero) keeps ListSeq zero: there is no
// screen whose requests it could be ordered against, and a zero sequence
// carries no ordering claim.
func (c *Core) StampListFetchSeq(task *TaskRequest) {
	if task.ListSeq != 0 || task.ScreenID == 0 || !TaskProducesListResult(task.Key.Kind) {
		return
	}
	task.ListSeq = c.NextListFetchSeq(task.ScreenID)
}

// NextListFetchSeq hands out screen's next list fetch sequence.
func (c *Core) NextListFetchSeq(screen domain.Gen) domain.Gen {
	return c.session.ListFetchSeqNext(screen)
}

// ForgetListFetchSeq drops screen's list fetch counter, for a list screen
// leaving the stack.
func (c *Core) ForgetListFetchSeq(screen domain.Gen) {
	c.session.ListFetchSeqForget(screen)
}

// LatestListFetchSeq returns the newest list fetch sequence handed out to
// screen — the only value the apply point accepts from it.
func (c *Core) LatestListFetchSeq(screen domain.Gen) domain.Gen {
	return c.session.ListFetchSeqLatest(screen)
}

// ListResultSuperseded reports whether a list result dispatched by screen at
// sequence seq has been overtaken by a later request from that same screen —
// seq is not the newest value StampListFetchSeq handed it. The single
// ordering rule for list results, and it is asked once per
// message: Core.HandleResourcesLoaded is the seam every lane routes a
// messages.ResourcesLoaded through, and its answer travels on the message
// (StampListResult) to the screen state that would otherwise ask again. The
// enrichment-rerun token is a different question — which rerun a result
// answers, never which of two results for the list is newer.
//
// A zero seq carries no ordering claim — a cache-seed replay, a
// filtered/child/by-ID result, a synthetic construction — and is never
// superseded. A screen whose counter is gone (popped before its page
// arrived) has dispatched nothing later, so its page is not superseded
// either: it reaches no screen and still feeds the shared row state.
func (c *Core) ListResultSuperseded(screen, seq domain.Gen) bool {
	latest := c.LatestListFetchSeq(screen)
	return seq != 0 && latest != 0 && seq != latest
}

// ExecuteTask runs a task using a snapshot captured now. Synchronous callers
// (DrainSync, non-TUI hosts) have no dispatch/execute gap. Async callers (the
// TUI's executeTaskCmd) MUST capture via CaptureDispatch at dispatch time and
// call ExecuteTaskAt instead.
func (c *Core) ExecuteTask(ctx context.Context, req TaskRequest) (messages.Event, error) {
	return c.ExecuteTaskAt(ctx, req, c.CaptureDispatch())
}

// ExecuteTaskAt executes req synchronously using Core methods and
// returns the result as a messages.Event. snap must be captured at dispatch
// time via CaptureDispatch so that a concurrent session.Rotate cannot corrupt
// the generation/client values read during execution.
//
// ctx is forwarded to every blocking AWS call; callers should supply a
// context with an appropriate timeout.
//
// Adapter-only kinds return (nil, ErrAdapterOnlyTask). A nil Event with a
// nil error means the task completed with no result to dispatch (e.g.
// probe-enrich skipped in demo mode, save-cache with nothing to persist).
func (c *Core) ExecuteTaskAt(ctx context.Context, req TaskRequest, snap DispatchSnapshot) (messages.Event, error) {
	switch req.Key.Kind {

	case TaskKindProbeAvailability:
		shortName := req.Key.Scope
		gen := snap.AvailabilityGen
		start := time.Now()
		r := c.ProbeResourceAvailability(ctx, snap.Clients, shortName)
		return messages.AvailabilityChecked{
			ResourceType: shortName,
			HasResources: r.HasResources,
			Count:        r.Count,
			Truncated:    r.Truncated,
			RowsMissing:  r.RowsMissing,
			Resources:    r.Resources,
			Err:          r.Err,
			Gen:          gen,
			Duration:     time.Since(start),
		}, nil

	// Demo clients are real *awsclient.ServiceClients backed by typed fakes
	// (core/demo.NewServiceClients), so Wave-2 enrichers run against them
	// exactly as they run against live AWS clients — no demo-mode skip here.
	case TaskKindProbeEnrich:
		shortName := req.Key.Scope
		if !c.HasIssueEnricher(shortName) {
			return nil, nil
		}
		gen := snap.EnrichmentGen
		typeGen := snap.EnrichmentTypeGen[shortName]
		start := time.Now()
		var ids []string
		if p, ok := req.Payload.(ProbeEnrichPayload); ok {
			ids = p.Rows
		}
		rows := c.handedRows(shortName, ids)
		work := newSweepWork(snap, shortName, ids == nil, rows)
		sweepCtx, done, admitted := c.sweeps.admit(ctx, work)
		if !admitted {
			return nil, nil
		}
		defer done()
		r := c.probeEnrichmentOver(sweepCtx, snap.Clients, shortName, rows)
		return messages.EnrichmentChecked{
			ResourceType:     shortName,
			Findings:         r.Findings,
			AttentionDetails: r.AttentionDetails,
			FieldUpdates:     r.FieldUpdates,
			TruncatedIDs:     r.TruncatedIDs,
			Marks:            r.Marks,
			Answered:         r.Answered,
			Handed:           r.Handed,
			Judged:           r.Judged,
			Gen:              gen,
			TypeGen:          typeGen,
			Err:              r.Err,
			Duration:         time.Since(start),
		}, nil

	// Single save path for both renderers: TUI and web both route
	// TaskKindSaveCache through this executor case, so availability counts
	// and per-type rows/findings persist identically regardless of host.
	// Entries derive from RowStore rather than any renderer-local model
	// state (e.g. MainMenuModel), keeping this path renderer-neutral.
	case TaskKindSaveCache:
		if snap.NoCache {
			return nil, nil
		}
		// This save answers for the pair that dispatched it. Carried down
		// to the one save chokepoint, which drops it if the operator has
		// switched pairs in the meantime — a queued save must never write one
		// account's rows into another's directory.
		dispatchPair := session.Pair{Profile: snap.Profile, Region: snap.Region, Gen: snap.PairGen}
		var flashErr error
		// An availability-sweep + Wave-2 enrichment completion
		// must persist that type's per-row rows/findings (SaveResourceListCache)
		// WITHOUT requiring any list screen to have been opened — mirrors the
		// list-open persistence path (app.Controller.maybeSaveResourceListCache)
		// but is driven from the dispatch-time snapshot the caller captured via
		// SaveCachePayload (see its doc comment for why dispatch-time capture,
		// not a live session read, is required), falling back to a live
		// RowStore read for any nil-Payload dispatch. RowStore's retained rows ARE this
		// session's canonical top-level population for each type — the same
		// rows a fresh list-open would seed from.
		//
		// Runs BEFORE SaveAvailabilityCache (order matters): both calls write
		// tf.Issues for the same type, and SaveAvailabilityCache's issueKnown
		// branch is the one with access to the fuller ResourceCache-derived
		// aggregate — it must run second so it either overwrites with that
		// exact aggregate (issueKnown) or carries forward the rows/issues this
		// call just persisted via existing.Issues/existing.Rows (not known).
		// In the reverse order the row-derived, potentially-incomplete count
		// computed here would clobber a more accurate aggregate.
		saveResources, saveTruncated := c.rowStoreResourcesAndTruncated()
		saveGens := c.rowStoreGens()
		var wave2Answered map[string]bool
		var uninspected map[string]map[string]string
		var warnOnly map[string]map[string]bool
		if p, ok := req.Payload.(*SaveCachePayload); ok && p != nil {
			saveResources, saveTruncated, saveGens = p.Resources, p.Truncated, p.Gens
			wave2Answered, uninspected, warnOnly = p.Wave2Answered, p.Uninspected, p.WarnOnly
		}
		// A nil-Payload dispatch answers for no type: only
		// handleEnrichmentChecked's "all done" branch names Wave-2-answered
		// types, and it always carries a SaveCachePayload.
		if err := c.saveProbeResourcesToTypeFiles(dispatchPair, saveResources, saveTruncated, wave2Answered, uninspected, warnOnly, saveGens); err != nil {
			flashErr = err
		}
		if err := c.SaveAvailabilityFromRows(dispatchPair); err != nil && flashErr == nil {
			flashErr = err
		}
		if flashErr != nil {
			return messages.Flash{Text: fmt.Sprintf("cache save: %v", flashErr), IsError: true}, nil
		}
		return nil, nil

	case TaskKindConnect:
		p, ok := req.Payload.(ConnectPayload)
		if !ok {
			return nil, fmt.Errorf("ExecuteTask %s: missing ConnectPayload", req.Key.Kind)
		}
		result, err := c.ConnectAWS(ctx, p.Profile, p.Region)
		return messages.ClientsReady{
			Clients: result.Clients,
			Region:  result.Region,
			Gen:     p.Gen,
			Err:     err,
		}, nil

	case TaskKindFetchIdentity:
		gen := snap.ConnectGen
		identity, err := c.FetchIdentity(ctx, snap.Clients)
		if err != nil {
			return messages.IdentityError{Err: err.Error(), Gen: gen}, nil
		}
		return messages.IdentityLoaded{Identity: identity, Gen: gen}, nil

	case TaskKindLoadAvailCache:
		return c.LoadAvailability(), nil

	case TaskKindDemoPrefetchCounts:
		gen := snap.AvailabilityGen
		r := c.DemoPrefetchCounts(ctx, snap.Clients)
		return messages.AvailabilityPrefetched{
			Entries:         r.Entries,
			Truncated:       r.Truncated,
			Resources:       r.Resources,
			Pagination:      r.Pagination,
			Errs:            r.Errs,
			Gen:             gen,
			PrefetchErr:     r.PrefetchErr,
			PrefetchSoftErr: r.PrefetchSoftErr,
		}, nil

	// Bounded concurrent fan-out (MaxConcurrentProbes) over RunRelatedDef —
	// the exact per-def logic the TUI's own fan-out uses
	// (internal/tui/runtime_adapter_related.go), so the two lanes can never
	// diverge on timeout, panic recovery, NeedsTargetCache prefetch, or
	// lazy-add behavior.
	case KindRelatedCheck:
		p, ok := req.Payload.(RelatedCheckPayload)
		if !ok {
			return nil, nil
		}
		op := p.Op
		resourceType := op.ResourceType
		if resourceType == "" {
			resourceType, _ = splitScope(req.Key.Scope)
			op.ResourceType = resourceType
		}
		defs := resource.GetRelated(resourceType)
		if len(defs) == 0 {
			return nil, nil
		}
		cacheSnap := c.BuildResourceCacheSnapshot()
		fetchKeys := c.FetchOriginCacheKeys()
		mainCacheKeys := make(map[string]struct{}, len(fetchKeys))
		for _, k := range fetchKeys {
			mainCacheKeys[k] = struct{}{}
		}
		return c.runRelatedCheckers(ctx, op, cacheSnap, mainCacheKeys, defs), nil

	case KindEnrichDetail:
		p, ok := req.Payload.(EnrichDetailPayload)
		if !ok {
			return nil, awsclient.A9sFault("a detail read was sent without its request")
		}
		enricher := resource.GetDetailEnricher(p.Op.ResourceType)
		if enricher == nil {
			return nil, awsclient.A9sFault("the detail view of " + p.Op.ResourceType + " has no reader")
		}
		if p.DetailCtx == nil {
			return nil, fmt.Errorf("ExecuteTask %s: nil DetailCtx", req.Key.Kind)
		}
		readCtx, cancel := context.WithTimeout(ctx, detailReadTimeout)
		defer cancel()
		readCtx, leave := p.Op.Places.Enter(readCtx)
		defer leave()
		enriched, err := enricher(readCtx, p.DetailCtx, p.Op.Resource)
		return messages.EnrichDetailResult{
			ResourceType: p.Op.ResourceType,
			ResourceID:   p.Op.Resource.ID,
			Region:       p.Op.Region,
			EnrichedRes:  enriched,
			Err:          err,
			OperationID:  p.Op.ID,
		}, nil

	case KindEnrichRow:
		p, ok := req.Payload.(EnrichRowPayload)
		if !ok {
			return nil, awsclient.A9sFault("a row check was sent without its request")
		}
		id := p.Op.Resource.ID
		canon := resource.CanonicalShortName(p.Op.ResourceType)
		msg := messages.RowEnriched{ResourceType: p.Op.ResourceType, ResourceID: id, Region: p.Op.Region, OperationID: p.Op.ID, Gen: p.Gen, TypeGen: p.TypeGen}
		row, live := c.liveRow(canon, id)
		if !live {
			msg.Uninspected, msg.Check = true, awsclient.CheckCap
			return msg, nil
		}
		checkCtx, leave := p.Op.Places.Enter(ctx)
		defer leave()
		r := c.probeEnrichmentRows(checkCtx, p.Op.Clients, p.Op.ResourceType, []resource.Resource{row}, true, p.Marks)
		// An account-wide enricher answers for rows it was not asked about;
		// this task answers for one row and carries nothing else.
		msg.Check, msg.Uninspected = r.TruncatedIDs[id]
		msg.Marks, msg.Answered = r.Marks[id], r.Answered[id]
		msg.Err = r.Err
		if fs := r.Findings[id]; len(fs) > 0 {
			msg.Findings = map[string][]domain.Finding{id: fs}
		}
		if ad := r.AttentionDetails[id]; len(ad) > 0 {
			msg.AttentionDetails = map[string]map[domain.FindingCode]domain.AttentionDetail{id: ad}
		}
		if fu := r.FieldUpdates[id]; len(fu) > 0 {
			msg.FieldUpdates = map[string]map[string]string{id: fu}
		}
		return msg, nil

	case KindFetchResources:
		resourceType := req.Key.Scope
		gen := snap.AvailabilityGen
		var typeGen domain.Gen
		provenance := messages.FetchProvenanceCanonicalList
		region := ""
		if p, ok := req.Payload.(FetchResourcesPayload); ok {
			typeGen = p.TypeGen
			region = p.Region
			if p.Provenance != messages.FetchProvenanceUnknown {
				provenance = p.Provenance
			}
		}
		// A drill into a count found in another Region reads its rows there.
		clients := snap.Clients.InRegion(region)
		out := FetchOutcome{
			ResourceType: resourceType, Gen: gen, TypeGen: typeGen,
			ListSeq: req.ListSeq, ScreenID: req.ScreenID, Lane: provenance,
		}
		res, err := c.FetchResources(ctx, clients, resourceType)
		if err != nil && len(res.Resources) == 0 {
			return out.Msg(res, err), nil
		}
		// A verify-refetch must verify the content actually being shown,
		// not just page 1 — so page up to the cached depth. A
		// truncated first page must never downgrade a stored exact total;
		// without this loop a 55-row cached/exact list would silently swap
		// down to a 50-row truncated one. Bounded by CachedListDepth so this
		// never fetches deeper than what was already shown. A page that
		// answers with per-row failures on rows it holds is a page read, so
		// the walk goes on and carries the failures.
		for awsclient.RowsHeld(err, res.Resources) && res.Pagination != nil && res.Pagination.IsTruncated &&
			res.Pagination.NextToken != "" && len(res.Resources) < c.CachedListDepth(resourceType) {
			more, moreErr := c.FetchMoreResources(ctx, clients, FetchMoreParams{
				ResourceType: resourceType,
				Token:        res.Pagination.NextToken,
			})
			err = errors.Join(err, moreErr)
			if len(more.Resources) == 0 {
				// A zero-progress page (hostile/buggy pagination: a NextToken
				// that keeps returning empty pages) must terminate the loop —
				// len(res.Resources) never grows past this point, so the
				// CachedListDepth bound above would otherwise spin forever.
				// A page that failed outright leaves the cursor where it was.
				if moreErr == nil {
					res.Pagination = more.Pagination
				}
				break
			}
			res.Resources = append(res.Resources, more.Resources...)
			res.Pagination = more.Pagination
		}
		return out.Msg(res, err), nil

	case KindFetchFiltered:
		p, ok := req.Payload.(FetchFilteredPayload)
		if !ok {
			return nil, fmt.Errorf("ExecuteTask %s: missing FetchFilteredPayload", req.Key.Kind)
		}
		resourceType := req.Key.Scope
		gen := snap.AvailabilityGen
		out := FetchOutcome{
			ResourceType: resourceType, Gen: gen,
			ListSeq: req.ListSeq, ScreenID: req.ScreenID,
			Lane: messages.FetchProvenanceFilteredList,
		}
		return out.Msg(c.FetchResourcesFiltered(ctx, snap.Clients.InRegion(p.Region), resourceType, p.Filter)), nil

	case KindFetchMore:
		p, ok := req.Payload.(FetchMorePayload)
		if !ok {
			return nil, fmt.Errorf("ExecuteTask %s: missing FetchMorePayload", req.Key.Kind)
		}
		resourceType := req.Key.Scope
		gen := snap.AvailabilityGen
		out := FetchOutcome{
			ResourceType: resourceType, Gen: gen,
			ListSeq: req.ListSeq, ScreenID: req.ScreenID, Lane: p.Lane(),
			Append: true, LoadingMore: !p.ContinuesInitialLoad,
		}
		return out.Msg(c.FetchMoreResources(ctx, snap.Clients.InRegion(p.Region), FetchMoreParams{
			ResourceType: resourceType,
			Token:        p.ContinuationToken,
			ParentCtx:    p.ParentContext,
			FetchFilter:  p.FetchFilter,
			Region:       p.Region,
		})), nil

	case TaskKindFetchChildResources:
		p, ok := req.Payload.(FetchChildResourcesPayload)
		if !ok {
			return nil, fmt.Errorf("ExecuteTask %s: missing FetchChildResourcesPayload", req.Key.Kind)
		}
		gen := snap.AvailabilityGen
		out := FetchOutcome{
			ResourceType: p.ChildType, Gen: gen,
			ListSeq: req.ListSeq, ScreenID: req.ScreenID,
			Lane: messages.FetchProvenanceChild,
		}
		return out.Msg(c.FetchChildResources(ctx, snap.Clients.InRegion(p.Region), p.ChildType, p.ParentContext)), nil

	case KindFetchReveal:
		p, ok := req.Payload.(FetchRevealPayload)
		if !ok {
			return nil, fmt.Errorf("ExecuteTask %s: missing FetchRevealPayload", req.Key.Kind)
		}
		gen := snap.ConnectGen
		value, err := c.FetchRevealValue(ctx, snap.Clients.InRegion(p.Region), p.ResourceType, p.ResourceID)
		return messages.ValueRevealed{
			ResourceType: p.ResourceType,
			ResourceID:   p.ResourceID,
			Region:       p.Region,
			Value:        value,
			Err:          err,
			Gen:          gen,
		}, nil

	// The TUI adapter navigates directly to the detail view after fetching.
	// The executor returns the resource as ResourcesLoaded so non-TUI callers
	// can observe the fetched data; navigation is a renderer concern.
	case KindFetchByIDDetail:
		p, ok := req.Payload.(FetchByIDDetailPayload)
		if !ok {
			return nil, fmt.Errorf("ExecuteTask %s: missing FetchByIDDetailPayload", req.Key.Kind)
		}
		fn := resource.GetFetchByIDs(p.TargetType)
		if fn == nil {
			return messages.ByIDFetchFailed{Gen: snap.AvailabilityGen, TargetType: p.TargetType, ID: p.ID, Region: p.Region, Reason: fmt.Sprintf("no by-id fetcher for %s", p.TargetType)}, nil
		}
		res, err := fn(ctx, snap.Clients.InRegion(p.Region), []string{p.ID})
		if err != nil {
			return messages.ByIDFetchFailed{Gen: snap.AvailabilityGen, TargetType: p.TargetType, ID: p.ID, Region: p.Region, Reason: err.Error()}, nil
		}
		if len(res) == 0 {
			return messages.ByIDFetchFailed{Gen: snap.AvailabilityGen, TargetType: p.TargetType, ID: p.ID, Region: p.Region, Reason: fmt.Sprintf("%s %s not found", p.TargetType, p.ID)}, nil
		}
		out := FetchOutcome{
			ResourceType: p.TargetType, Gen: snap.AvailabilityGen,
			ListSeq: req.ListSeq, ScreenID: req.ScreenID,
			Lane: messages.FetchProvenanceByID,
		}
		return out.Msg(resource.FetchResult{Resources: res}, nil), nil

	case KindFetchCosts:
		p, ok := req.Payload.(FetchCostsPayload)
		if !ok {
			return nil, fmt.Errorf("ExecuteTask %s: missing FetchCostsPayload", req.Key.Kind)
		}
		if snap.Clients == nil || snap.Clients.CostExplorer == nil {
			return messages.CostsLoaded{
				Query:    p.Query,
				Window:   p.Window,
				Grid:     costs.GridResult{Fetched: !p.SkipGrid},
				Err:      fmt.Errorf("cost explorer: no client configured for this session"),
				Gen:      snap.ConnectGen,
				ScreenID: req.ScreenID,
			}, nil
		}
		// Unlike every other case in this switch, KindFetchCosts is not
		// dispatched through a Core.Fetch* method in fetchers.go, so
		// fetchTimeout's 30s backstop does not cover it, and the caller's ctx
		// (the TUI's m.pairCtx) is cancelled only on profile/region switch or
		// quit. costsFetchTimeout is longer than fetchTimeout
		// because a grid fetch can legitimately issue up to costsGridPageCap
		// sequential, billed GetCostAndUsage requests before the page cap
		// alone would end it.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, costsFetchTimeout)
		defer cancel()
		// The grid query and the anomaly overlay depend only on the
		// payload, never on each other's result — they run concurrently
		// rather than back to back. Joined below: the grid's own error wins
		// (Err), an anomaly-fetch failure degrades to no marks rather than
		// failing the grid data it accompanies. Each half is independently
		// skippable — SkipAnomalies when the store's cached anomaly snapshot
		// is still within its TTL, SkipGrid when the grid shape is already
		// fully covered and only the anomaly slot needs refreshing
		// (screen.FetchPlan's two independent booleans) — so neither a
		// grid-only nor an anomalies-only dispatch ever bills for the half
		// it doesn't need. Each half's own request count folds into
		// Requests: a separate billed CE call, not free.
		var (
			result             awsclient.CostFetchResult
			err                error
			anomalies          []costs.AnomalyMark
			anomalyRequests    int
			anomaliesTruncated bool
			wg                 sync.WaitGroup
		)
		if !p.SkipGrid {
			wg.Go(func() {
				if slices.Contains(p.Query.GroupBy, costs.DimensionResourceID) {
					// GetCostAndUsageWithResources requires the query to isolate
					// exactly one SERVICE — the drill query that reaches
					// RESOURCE_ID always pins it (costs.ResourceDrillAllowed
					// gates the drill before this dispatch exists), so a
					// missing pin here means the gate was bypassed: fail loud
					// rather than silently falling back to the plain,
					// unfiltered call.
					if len(p.Query.Filter.Equals[costs.DimensionService]) != 1 {
						err = awsclient.ErrCostsResourceDrillMissingServiceFilter
					} else {
						result, err = awsclient.FetchCostAndUsageWithResources(ctx, snap.Clients.CostExplorer, p.Query)
					}
				} else {
					result, err = awsclient.FetchCostAndUsage(ctx, snap.Clients.CostExplorer, p.Query)
				}
			})
		}
		if !p.SkipAnomalies {
			wg.Go(func() {
				anomResult, aErr := awsclient.FetchCostAnomalies(ctx, snap.Clients.CostExplorer, p.Query.Range)
				anomalyRequests = anomResult.Requests
				if aErr == nil {
					// A genuinely successful fetch that found zero anomalies
					// still returns a NON-NIL slice — messages.CostsLoaded's
					// Anomalies field carries no separate "was this actually
					// requested" flag, so ApplyCostsLoaded's own discriminator
					// (ev.Anomalies != nil) must never see the same nil value
					// a skipped/errored fetch also leaves it at.
					marks := anomResult.Marks
					if marks == nil {
						marks = []costs.AnomalyMark{}
					}
					anomalies = marks
					anomaliesTruncated = anomResult.Truncated
				}
			})
		}
		wg.Wait()
		return messages.CostsLoaded{
			Query:              p.Query,
			Window:             p.Window,
			Grid:               costs.GridResult{Fetched: !p.SkipGrid, Records: result.Records, Err: err, Truncated: result.Truncated},
			Attrs:              result.Attrs,
			Anomalies:          anomalies,
			AnomaliesTruncated: anomaliesTruncated,
			Requests:           result.RequestCount + anomalyRequests,
			Err:                err,
			Gen:                snap.ConnectGen,
			ScreenID:           req.ScreenID,
		}, nil

	case TaskKindFlashTick,
		TaskKindEmitNavigate,
		TaskKindEmitAPIError,
		TaskKindReadThemeFile,
		TaskKindSaveThemeConfig,
		KindFetchProfiles:
		return nil, ErrAdapterOnlyTask

	default:
		return nil, fmt.Errorf("ExecuteTask: unknown task kind %q", req.Key.Kind)
	}
}

// liveRow returns the row store's current row for id when the type's rows
// came from a fetch or a probe, never from disk.
func (c *Core) liveRow(canon, id string) (resource.Resource, bool) {
	tr := c.session.RowStore.Snapshot(canon)
	if tr.Origin == session.OriginDisk {
		return resource.Resource{}, false
	}
	for _, r := range tr.Rows {
		if r.ID == id {
			return r, true
		}
	}
	return resource.Resource{}, false
}

// availabilityFromResourceCache derives availability entries from RowStore's
// retained full (non-Partial) entries. Used by the save-cache executor path
// as a renderer-neutral alternative to reading counts from MainMenuModel.
func (c *Core) availabilityFromResourceCache() (
	entries map[string]int,
	truncated map[string]bool,
	issueCounts map[string]int,
	issueTruncated map[string]bool,
	issueKnown map[string]bool,
) {
	all := c.session.RowStore.SnapshotAll(false)
	if len(all) == 0 {
		return nil, nil, nil, nil, nil
	}
	entries = make(map[string]int, len(all))
	truncated = make(map[string]bool)
	issueCounts = make(map[string]int)
	issueTruncated = make(map[string]bool)
	issueKnown = make(map[string]bool)
	for rt, tr := range all {
		// The type's population is its authoritative total, which may
		// exceed the rows in hand (a counts-only observation never touches
		// Rows).
		entries[rt] = max(tr.TotalCount, len(tr.Rows))
		// A nil Pagination means this entry's truncation state was never
		// observed (e.g. a partial cache write) — treat as unknown,
		// which must NOT be conflated with a genuine "not truncated"
		// observation. Unknown truncation is conservatively truncated so a
		// downstream Exact-count derivation (SaveAvailabilityCache) never
		// promotes an unobserved page-1-shaped count to Exact (a false
		// Exact=true would downgrade a real exact 55 to a false exact 50 and
		// drop the stored Rows).
		isTrunc := tr.Pagination == nil || tr.Pagination.LowerBound()
		if isTrunc {
			truncated[rt] = true
		}
		issueCounts[rt], issueKnown[rt], issueTruncated[rt] = c.typeIssueBadge(rt, tr.Rows, isTrunc, false)
	}
	return
}

// typeIssueBadge is the one derivation of a type's persisted issue badge
// from its rows, for the live badge and the on-disk one alike
// (IssueCount: a Wave-2 warning never counts, so a restart cannot
// load a badge the previous screen never showed).
//
// "Known" is "probed", not "has rows": the sweep answered this session
// (session.EnrichmentRan), the save carries a Wave-2 answer of its own (a
// row answered on demand before this session's sweep ran), or there is no
// enricher to ask. A type whose rows carry only Wave-1 findings has not been
// asked the Wave-2 question yet, and persisting it as "probed, this many
// issues" is the answer nobody gave.
//
// "Lower bound" here is the page's; the rows nobody could inspect widen it
// where the file is written (badgeLowerBound), from the marks on the rows
// themselves. This runs on the cache writer's goroutine, so it reads
// nothing of the session's that the handler loop writes bare.
func (c *Core) typeIssueBadge(rt string, rows []resource.Resource, pageTruncated, wave2Answered bool) (issues int, known, lower bool) {
	td := resource.FindResourceType(rt)
	if td == nil {
		return 0, false, pageTruncated
	}
	known = wave2Answered || c.session.EnrichmentRanGet(rt) || !c.HasIssueEnricher(rt)
	if known {
		issues = IssueCount(*td, rows)
	}
	return issues, known, pageTruncated
}

// saveProbeResourcesToTypeFiles persists probeResources — a snapshot (or, for
// a nil-Payload dispatch, a live read) of the availability sweep's (and
// Wave-2 enrichment's) retained per-type rows, findings included — to each
// type's on-disk file via SaveResourceListCache. This is the
// sweep-completion counterpart to app.Controller.maybeSaveResourceListCache,
// which only runs when a list screen has been opened; this path lets that
// same per-type persistence happen from a background sweep alone, so a
// corrupt/missing type file self-heals on the next sweep rather than only on
// the next list visit.
//
// No-op when probeResources is empty (nothing retained — e.g. mid-sweep with
// no completions yet, or every probe failed). Best-effort per type: a save
// failure for one type does not prevent the others from being attempted: the
// first error is returned to the caller (mirrors SaveAvailabilityCache's
// firstErr convention), matching every other cache-write call site's
// best-effort posture.
//
// wave2Answered names the types whose rows carry a fresh Wave-2 answer
// For those the write supersedes carried Wave-2 data wholesale, so a
// healed or resolved issue clears. Every other type — the whole map is empty
// for the Wave-1 sweep-completion save, and a type whose enrichment probe
// failed is absent from it — is a bare rows-carrying observation that must
// carry forward the Wave-2 data the on-disk rows already have
// (reconcileTypeFile's carry step).
// uninspected is the per-type set of rows the enricher could not inspect,
// frozen with the rows; a Wave-2-answered type writes it to its file, and
// warnOnly with it.
// gens carries the row-store observation generation each type's rows were
// frozen at, so a snapshot this save was queued behind cannot overwrite a
// newer observation that landed while it waited.
func (c *Core) saveProbeResourcesToTypeFiles(pair session.Pair, probeResources map[string][]resource.Resource, probeTruncated map[string]bool, wave2Answered map[string]bool, uninspected map[string]map[string]string, warnOnly map[string]map[string]bool, gens map[string]domain.Gen) error {
	if len(probeResources) == 0 {
		return nil
	}
	var firstErr error
	for shortName, resources := range probeResources {
		truncated := probeTruncated[shortName]
		issues, issuesKnown, issuesLower := c.typeIssueBadge(shortName, resources, truncated, wave2Answered[shortName])
		err := c.SaveTypeRows(
			SaveTarget{Pair: pair, ObsGen: gens[shortName], Type: shortName, ExactPopulation: !truncated},
			SaveContent{
				Resources:          resources,
				Count:              len(resources),
				Issues:             issues,
				IssuesKnown:        issuesKnown,
				IssuesTruncated:    issuesLower,
				Wave2Authoritative: wave2Answered[shortName],
				Uninspected:        uninspected[shortName],
				WarnOnly:           warnOnly[shortName],
			},
		)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// LoadAvailability loads the disk cache of the session's pair and returns it as
// the event every host applies. The store is read under the session's lock: a
// list or sweep save may be writing the same store from another goroutine.
func (c *Core) LoadAvailability() messages.AvailabilityCacheLoaded {
	c.LoadAvailabilityCache()
	ev := CacheStoreToEvent(nil)
	_ = c.ReadCacheStore(func(store *cache.Store) error {
		ev = CacheStoreToEvent(store)
		return nil
	})
	return ev
}

// CacheStoreToEvent converts a *cache.Store's loaded per-type files into a
// messages.AvailabilityCacheLoaded event carrying the counts-only projection
// (Entries/Truncated/IssueCounts/IssueTruncated/IssueKnown). Row/Findings data
// stays in the Store itself — handleAvailabilityCacheLoaded reads it directly
// via Core.CacheStore()/EnsureCacheStore() to seed session.ProbeResources, so
// it is not duplicated onto this event. The caller owns store: the session's
// own is converted by LoadAvailability, under its lock.
func CacheStoreToEvent(store *cache.Store) messages.AvailabilityCacheLoaded {
	if store == nil {
		// Mirrors the TaskKindLoadAvailCache case above: a nil store (no
		// cache loaded for this pair) is "no knowledge yet", not a panic.
		return messages.AvailabilityCacheLoaded{
			Entries: make(map[string]int),
		}
	}
	return cacheStoreToEvent(store)
}

func cacheStoreToEvent(store *cache.Store) messages.AvailabilityCacheLoaded {
	profile, region := store.Pair()
	types := store.Types()
	entries := make(map[string]int, len(types))
	truncated := make(map[string]bool)
	issueCounts := make(map[string]int)
	issueTruncated := make(map[string]bool)
	issueKnown := make(map[string]bool)
	for name, tf := range types {
		// A completely zero-value TypeFile (never Put with any real
		// probe/fetch data — HasResources false, Count 0, no issues known, no
		// rows) carries no observation to report. Excluding it here follows
		// the "never 0" placeholder rule: a genuinely-observed empty type still reports
		// Count=0 through this same path, but only once something has
		// actually Put it (HasResources/Count/Exact/IssuesKnown/Rows all zero
		// at once is the "nothing was ever recorded" signature). An Exact
		// zero is a real observation of an empty population and reports as
		// one.
		if !tf.HasResources && tf.Count == 0 && !tf.Exact && !tf.IssuesKnown && len(tf.Rows) == 0 {
			continue
		}
		entries[name] = tf.Count
		if !tf.Exact {
			truncated[name] = true
		}
		if tf.IssuesKnown {
			issueCounts[name] = tf.Issues
			issueKnown[name] = true
			if tf.IssuesTruncated {
				issueTruncated[name] = true
			}
		}
	}
	return messages.AvailabilityCacheLoaded{
		Entries:        entries,
		Truncated:      truncated,
		IssueCounts:    issueCounts,
		IssueTruncated: issueTruncated,
		IssueKnown:     issueKnown,
		Profile:        profile,
		Region:         region,
	}
}

// runRelatedCheckers runs every registered RelatedDef checker for op
// concurrently, bounded by MaxConcurrentProbes, via RunRelatedDef — the same
// per-def logic the TUI's own fan-out uses. Returns a RelatedCheckBatch
// carrying one entry per def; results is written by index (never appended),
// so concurrent completion order never reorders the returned slice.
func (c *Core) runRelatedCheckers(
	ctx context.Context,
	op DetailOperation,
	cacheSnap resource.ResourceCache,
	mainCacheKeys map[string]struct{},
	defs []resource.RelatedDef,
) messages.RelatedCheckBatch {
	results := make([]messages.RelatedCheckResult, len(defs))
	sem := make(chan struct{}, MaxConcurrentProbes)
	var wg sync.WaitGroup
	for i, def := range defs {
		wg.Add(1)
		go func(i int, def resource.RelatedDef) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = RunRelatedDef(ctx, op, cacheSnap, mainCacheKeys, def)
		}(i, def)
	}
	wg.Wait()

	return messages.RelatedCheckBatch{
		ResourceType:     op.ResourceType,
		SourceResourceID: op.Resource.ID,
		Region:           op.Region,
		Results:          results,
		OperationID:      op.ID,
	}
}

// RunRelatedDef runs one RelatedDef's checker for op.Resource and returns
// the per-def result stamped with op.ID. Shared by both renderer lanes: the
// TUI's per-def tea.Cmd fan-out (internal/tui/runtime_adapter_related.go,
// progressive rendering — scheduling stays a renderer concern) and this
// file's runRelatedCheckers (bounded concurrent fan-out) call this exact
// function, so a checker's NeedsTargetCache prefetch, timeout, panic
// recovery, and lazy-add behavior can never diverge between them.
//
// ctx is wrapped with awsclient.WithDetailOp(ctx, op.ID) and the pass
// (awsclient.WithDetailPass(ctx, op.Pass)) once here so every
// AWS call this def's checker (and any NeedsTargetCache prefetch or
// lazy-add FetchByIDs call) makes shares one coalescing namespace scoped to
// this operation (core/aws/coalesce.go) — an operation's enricher and every
// one of its related checkers coalesce concurrent identical calls with each
// other; a later operation (fresh open or refresh) can never join them. The
// check is an item of op.Places, the limit the operation's reads share.
func RunRelatedDef(ctx context.Context, op DetailOperation, cacheSnap resource.ResourceCache, mainCacheKeys map[string]struct{}, def resource.RelatedDef) (result messages.RelatedCheckResult) {
	defer func() {
		if r := recover(); r != nil {
			result = messages.RelatedCheckResult{
				ResourceType:     op.ResourceType,
				SourceResourceID: op.Resource.ID,
				Region:           op.Region,
				DefDisplayName:   def.DisplayName,
				Result:           awsclient.ReadFailed(def.TargetType, fmt.Errorf("checker panicked: %v", r)),
				OperationID:      op.ID,
			}
		}
	}()

	if def.Checker == nil {
		// No checker: unknown state so the row shows "?" not 0.
		return messages.RelatedCheckResult{
			ResourceType:     op.ResourceType,
			SourceResourceID: op.Resource.ID,
			Region:           op.Region,
			DefDisplayName:   def.DisplayName,
			Result:           awsclient.NotRead(def.TargetType),
			OperationID:      op.ID,
		}
	}

	checkCtx, cancel := context.WithTimeout(awsclient.WithDetailPass(awsclient.WithDetailOp(ctx, op.ID), op.Pass), RelatedCheckerTimeout)
	defer cancel()
	checkCtx, leave := op.Places.Enter(checkCtx)
	defer leave()

	// An operation in another Region reads that Region's lists: the
	// session's are not its lists, and none of what it reads enters them.
	localCache := cacheSnap
	if op.Region != "" {
		localCache, mainCacheKeys = resource.ResourceCache{}, nil
	}
	var cachedPages map[string]resource.ResourceCacheEntry
	var lazyAddError error
	if def.NeedsTargetCache {
		if _, inMain := mainCacheKeys[def.TargetType]; !inMain {
			if resource.GetPaginatedFetcher(def.TargetType) != nil {
				entry, ok, err := prefetchFirstPage(checkCtx, op.Clients, def.TargetType)
				switch {
				case ok:
					// A partially-visible target cache beats an unknown "?" row,
					// and what the page lacks is reported beside it.
					lazyAddError = err
					enriched := make(resource.ResourceCache, len(localCache)+1)
					maps.Copy(enriched, localCache)
					enriched[def.TargetType] = entry
					localCache = enriched
					if op.Region == "" {
						cachedPages = map[string]resource.ResourceCacheEntry{def.TargetType: entry}
					}
				default:
					// Total prefetch failure (e.g. access denied), zero rows:
					// def declared NeedsTargetCache because its own checker
					// logic depends on this cache to answer accurately.
					// Running the checker anyway risks it reading the
					// missing/stale target-cache entry as "confirmed zero
					// related resources" when the true answer is "could not
					// check" — a denied ListX must not read as "none". Report
					// the failed call directly, as FetchRelatedTarget's
					// callers do, instead of letting the checker guess.
					return messages.RelatedCheckResult{
						ResourceType:     op.ResourceType,
						SourceResourceID: op.Resource.ID,
						Region:           op.Region,
						DefDisplayName:   def.DisplayName,
						Result:           awsclient.ReadFailed(def.TargetType, err),
						OperationID:      op.ID,
					}
				}
			}
		}
	}

	// A checker built from shared, target-agnostic logic may return a result
	// with no TargetType set; this always overwrites it with def.TargetType,
	// which catalog.SetTypes/SetChildTypes (core/catalog/catalog.go) guarantee
	// is never empty for any registered RelatedDef. This is the containment
	// that keeps an empty-TargetType result from ever reaching rendering.
	checkResult := awsclient.DegradedRowAnswer(op.Resource, def.Checker(checkCtx, op.Clients, op.Resource, localCache)).WithTargetType(def.TargetType)
	if op.Region != "" && checkResult.Region() == "" {
		checkResult = checkResult.WithRegion(op.Region)
	}

	// The rows a named target was read by travel with the answer; what is
	// left to read here are targets AWS itself answered with, which the
	// checker looked up no row of.
	extra := checkResult.Rows()
	checkResult = checkResult.WithRows(nil)
	// CloudTrail-event pivots are event-derived: the ids come straight from
	// the event body, so the count needs no fetch. Skip the eager prefetch —
	// the drill fetches on demand (KindFetchByIDDetail) — so a cross-account
	// target (an AssumeRole role in another account) does not surface a
	// "FetchByIDs failed" header error at detail open.
	// Rows of another Region are no rows of the session's lists.
	var lazyAdded map[string][]resource.Resource
	if op.ResourceType != "ct-events" && checkResult.Region() == "" && len(checkResult.ResourceIDs()) > 0 {
		if ff := resource.GetFetchByIDs(def.TargetType); ff != nil {
			missing := slices.DeleteFunc(MissingFromCache(localCache, def.TargetType, checkResult.ResourceIDs()), func(id string) bool {
				return slices.ContainsFunc(extra, func(r resource.Resource) bool { return r.ID == id })
			})
			if len(missing) > 0 {
				rows, fetchErr := ff(checkCtx, op.Clients, missing)
				if fetchErr != nil && !errors.Is(fetchErr, domain.ErrClientMissing) {
					lazyAddError = errors.Join(lazyAddError, fetchErr)
				}
				extra = append(extra, rows...)
			}
		}
		if len(extra) > 0 {
			lazyAdded = map[string][]resource.Resource{def.TargetType: extra}
		}
	}

	return messages.RelatedCheckResult{
		ResourceType:       op.ResourceType,
		SourceResourceID:   op.Resource.ID,
		Region:             op.Region,
		DefDisplayName:     def.DisplayName,
		Result:             checkResult,
		OperationID:        op.ID,
		CachedPages:        cachedPages,
		LazyAddedResources: lazyAdded,
		LazyAddError:       lazyAddError,
	}
}

// splitScope splits a "type/id" TaskKey.Scope into its two components.
func splitScope(scope string) (resourceType, id string) {
	for i := 0; i < len(scope); i++ {
		if scope[i] == '/' {
			return scope[:i], scope[i+1:]
		}
	}
	return scope, ""
}

// FetchFilteredPayload is the typed payload for KindFetchFiltered tasks.
// The TUI adapter derives the filter from its own message fields at dispatch
// time; headless callers (web, DrainSync) attach this payload so ExecuteTask
// can invoke the filtered fetcher without reaching into renderer state.
type FetchFilteredPayload struct {
	Filter map[string]string
	// Region is the Region the filtered list is read in, "" for the session's.
	Region string
}

func (FetchFilteredPayload) isTaskPayload() {}
