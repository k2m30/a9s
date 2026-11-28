// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// handlers_related.go — RelatedNavigateEvent dispatch (platform-agnostic; no
// Bubble Tea imports).
//
//	HandleRelatedNavigate — resolves the navigation kind from the session
//	                        cache and returns the decision plus any fetch
//	                        TaskRequests the adapter should start.
//
// The view construction and all Bubble Tea specifics live in the TUI adapter
// (internal/tui/runtime_adapter.go). The runtime owns only the pure policy:
// what kind of navigation and whether a server fetch is needed.
package runtime

import (
	"fmt"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// NavigationKind enumerates the possible outcomes of resolving a
// RelatedNavigateEvent. The pure contract is documented on
// ResolveRelatedNavigate below.
type NavigationKind int

const (
	NavigationKindUnknown        NavigationKind = iota
	NavigationKindResourceList                  // push a fresh ResourceList of TargetType
	NavigationKindFilteredList                  // push a ResourceList filtered by RelatedIDs/FetchFilter
	NavigationKindDetail                        // push a DetailView for the specific TargetID (cache hit)
	NavigationKindEnterChildView                // push a child view (e.g. s3_objects under an s3 bucket)
	NavigationKindFlash                         // emit a FlashMsg (typically error path)
)

// NavigationResult is the pure-function output of ResolveRelatedNavigate.
// Fields are conditionally populated depending on Kind.
type NavigationResult struct {
	Kind         NavigationKind
	TargetType   string
	TargetID     string
	RelatedIDs   []string
	FetchFilter  map[string]string
	FilterText   string
	FlashMessage string
	FlashIsError bool
	// Truncated marks a reverse scan in progress ("(0+)"/"(N+)"): RelatedIDs is a
	// lower bound the reapply-checker extends as later pages load, so navigation
	// seeds the list with them and fetches the population. "(0+)" is not special.
	Truncated bool
	// Region is the Region the related count was read in, when that is not
	// the session's. The fetch it produces reads the same one.
	Region string
}

// RelatedNavigateEvent is the runtime-side event for related-resource navigation.
// Adapters translate from their native message type before calling
// HandleRelatedNavigate.
type RelatedNavigateEvent struct {
	TargetType     string
	SourceResource resource.Resource
	SourceType     string
	TargetID       string
	RelatedIDs     []string
	FetchFilter    map[string]string
	Checker        resource.RelatedChecker
	// Truncated is the source row's truncation flag, routing "(0+)"/"(N+)" to the
	// reverse-scan scoped path.
	Truncated bool
	// Region is the Region the related row's count was read in, when that is
	// not the session's.
	Region string
}

// TaskKind constants for fetch operations emitted by HandleRelatedNavigate.
// Adapters type-switch on these in their TaskRequest-to-Cmd translators.
const (
	// KindFetchResources asks the adapter to fetch all resources of the type
	// named by TaskKey.Scope.
	KindFetchResources TaskKind = "fetch-resources"

	// KindFetchFiltered asks the adapter to run a server-side filtered fetch
	// for the type named by TaskKey.Scope.
	KindFetchFiltered TaskKind = "fetch-filtered"

	// KindFetchMore asks the adapter to fetch the next page of resources for
	// the type named by TaskKey.Scope. The continuation token rides on the
	// TaskRequest as a FetchMorePayload so the runtime is the single decision-
	// maker and the adapter is a pure mechanical translator.
	KindFetchMore TaskKind = "fetch-more"

	// KindFetchByIDDetail asks the adapter to fetch a single resource by exact
	// ID via its registered FetchByIDs helper and navigate straight to its
	// detail view. It fires
	// on any cache-miss exact-ID drill for types that have a registered
	// FetchByIDs. When the target type
	// is in the owned cache, navigation resolves to NavigationKindDetail upstream
	// and this task is never emitted.
	KindFetchByIDDetail TaskKind = "fetch-by-id-detail"
)

// FetchResourcesPayload carries the enrichment-rerun token for a
// KindFetchResources dispatch. TypeGen is 0 for a plain list-open fetch (the
// common case); Core.RefreshListEnrichment returns a non-zero token when a
// Ctrl+R list refresh restarts wave-2 enrichment for a type that has a
// registered issue enricher. ExecuteTaskAt stamps this token onto the
// resulting messages.ResourcesLoaded.TypeGen so HandleResourcesLoaded's
// rerun branch (TypeGen != 0 && TypeGen == current per-type gen) applies this
// rerun's own result instead of treating it as an ordinary list-open fetch.
// Provenance overrides the executor's default FetchProvenanceCanonicalList
// stamp — the zero value (FetchProvenanceUnknown) leaves the default in
// place. A related-navigation drill that falls back
// to a full- or next-page fetch (HandleRelatedNavigate's TargetID-cache-miss,
// Truncated-scan, and RelatedIDs-cache-miss branches below) sets it to
// FetchProvenanceFilteredList: that fetch's result lands on a related
// drill's own screen (ScreenChildList, or a ScreenResourceList pushed via
// pushByIDPlaceholderList with EscPops=true), never the type's canonical
// top-level list, even though the underlying fetch mechanically calls the
// same Core.FetchResources/FetchMoreResources the canonical path uses.
type FetchResourcesPayload struct {
	TypeGen    domain.Gen
	Provenance messages.FetchProvenance
	// Region is the Region to read the list in, when that is not the
	// session's: a drill into a count found elsewhere has to look where the
	// count was found.
	Region string
}

func (FetchResourcesPayload) isTaskPayload() {}

// FetchMorePayload carries the continuation token the adapter must use when
// the runtime requests a KindFetchMore fetch. The runtime captures the token
// from the session cache at dispatch time.
//
// ParentContext and FetchFilter are non-nil when the list being paginated is
// a child list (ParentContext) or a filtered list (FetchFilter). The executor
// routes to the appropriate child/filtered fetcher when either is set, and
// (absent a Provenance override below) derives FetchProvenance from them via
// messages.ProvenanceForContinuation.
//
// Provenance overrides that derivation the same way FetchResourcesPayload's
// field does — left unset by every ordinary pagination continuation
// (internal/tui/fetch_adapter.go's messages.LoadMore handler, which supplies
// the list's own ParentContext/FetchFilter instead), and set to
// FetchProvenanceFilteredList by a related-navigation drill's own
// initial-resolution page-2+ fetch (HandleRelatedNavigate's RelatedIDs
// cache-miss branch below), whose ParentContext/FetchFilter are both empty
// yet whose result must still land on the drill's own non-canonical screen.
type FetchMorePayload struct {
	ContinuationToken string
	ParentContext     map[string]string
	FetchFilter       map[string]string
	Provenance        messages.FetchProvenance
	// Region is the Region to continue the list in, carried from the drill
	// that opened it.
	Region string
	// ContinuesInitialLoad records which of the list's activity flags this
	// request raised, so its completion retires that one instead of guessing
	// from Append. True is the drill that opens ON a continuation
	// (relatedFetchTasks below): nothing pressed "m", the screen is still in
	// its initial Loading, and clearing LoadingMore would leave the loading
	// screen sitting over the rows the continuation just fetched.
	ContinuesInitialLoad bool
}

func (FetchMorePayload) isTaskPayload() {}

// Lane resolves the provenance this continuation's result must carry: the
// one its issuing screen recorded, or — for a payload built before any
// screen could record it — the classification of its own context maps.
func (p FetchMorePayload) Lane() messages.FetchProvenance {
	if p.Provenance != messages.FetchProvenanceUnknown {
		return p.Provenance
	}
	return messages.ProvenanceForContinuation(p.ParentContext, p.FetchFilter)
}

// FetchByIDDetailPayload carries the target type and exact ID for a
// KindFetchByIDDetail task. The runtime populates these at dispatch time so the
// adapter is a pure pass-through with no session-cache reads.
type FetchByIDDetailPayload struct {
	TargetType string
	ID         string
	// Region is the Region to look the row up in, when that is not the
	// session's: a reference into another Region names no row of this one.
	Region string
}

func (FetchByIDDetailPayload) isTaskPayload() {}

// HandleRelatedNavigate resolves the navigation kind using the session cache
// and returns the decision plus any fetch tasks the adapter should start.
//
// View construction and Bubble Tea specifics live in the TUI adapter so this
// handler is platform-agnostic and testable without standing up Bubble Tea.
func (c *Core) HandleRelatedNavigate(ev RelatedNavigateEvent) (NavigationResult, []TaskRequest) {
	if ev.Region == c.session.Region {
		ev.Region = ""
	}
	snap := relatedCacheSnapshot(c.session)
	result := ResolveRelatedNavigate(ev, snap)

	switch result.Kind {
	case NavigationKindFlash, NavigationKindEnterChildView, NavigationKindDetail:
		// No server fetch required; the adapter serves these from cached state
		// or its own message dispatch.
		return result, nil

	case NavigationKindFilteredList:
		if len(result.FetchFilter) > 0 {
			return result, []TaskRequest{{
				Key:   TaskKey{Kind: KindFetchFiltered, Scope: ev.TargetType},
				Cache: CacheNone,
			}}
		}
		if result.TargetID != "" {
			if resource.GetFetchByIDs(ev.TargetType) != nil {
				return result, []TaskRequest{{
					Key:     TaskKey{Kind: KindFetchByIDDetail, Scope: ev.TargetType},
					Cache:   CacheNone,
					Payload: FetchByIDDetailPayload{TargetType: ev.TargetType, ID: result.TargetID, Region: result.Region},
				}}
			}
			return result, []TaskRequest{{
				Key:     TaskKey{Kind: KindFetchResources, Scope: ev.TargetType},
				Cache:   CacheNone,
				Payload: FetchResourcesPayload{Provenance: messages.FetchProvenanceFilteredList, Region: result.Region},
			}}
		}
		if result.Truncated {
			// Reverse scan in progress ("(0+)"/"(N+)"): fetch the whole target
			// population so the reapply-checker scopes each page. Distinct from an
			// exact result (below), which found all its targets and fetches by ID.
			return result, []TaskRequest{{
				Key:     TaskKey{Kind: KindFetchResources, Scope: ev.TargetType},
				Cache:   CacheNone,
				Payload: FetchResourcesPayload{Provenance: messages.FetchProvenanceFilteredList, Region: result.Region},
			}}
		}
		if len(result.RelatedIDs) > 0 {
			tasks := relatedFetchTasks(c.session, ev.TargetType, result.RelatedIDs, result.Region)
			return result, tasks
		}
		return result, nil

	case NavigationKindResourceList:
		return result, []TaskRequest{{
			Key:   TaskKey{Kind: KindFetchResources, Scope: ev.TargetType},
			Cache: CacheNone,
		}}
	}

	return result, nil
}

// RelatedCachedResource returns the cached resource of targetType with the given
// id, using the same snapshot ResolveRelatedNavigate consults. The controller
// uses it to seed a detail for a NavigationKindDetail (cache-hit) related-
// navigate without a server fetch — mirroring the TUI adapter, which serves
// Detail from cached state. NavigationKindDetail is only ever returned on a
// cache hit, so this lookup succeeds for that path.
func (c *Core) RelatedCachedResource(targetType, id string) (resource.Resource, bool) {
	snap := relatedCacheSnapshot(c.session)
	for _, r := range snap[targetType] {
		if r.ID == id {
			return r, true
		}
	}
	return resource.Resource{}, false
}

// relatedFetchTasks decides what fetch task (if any) is needed for a
// RelatedIDs-based filtered list. Reads RowStore directly (a type's rows
// live in exactly one RowStore entry, full or Partial alike).
func relatedFetchTasks(s *session.Session, targetType string, relatedIDs []string, region string) []TaskRequest {
	// A count read in another Region names rows the session's own list for
	// the type does not hold — a row of that name in it belongs to another
	// resource — and the list's continuation token resumes the session's
	// Region, so the drill reads its own Region from the first page.
	if region != "" {
		return []TaskRequest{{
			Key:     TaskKey{Kind: KindFetchResources, Scope: targetType},
			Cache:   CacheNone,
			Payload: FetchResourcesPayload{Provenance: messages.FetchProvenanceFilteredList, Region: region},
		}}
	}
	tr := s.RowStore.Snapshot(targetType)

	covered := make(map[string]struct{}, len(relatedIDs))
	for _, r := range tr.Rows {
		covered[r.ID] = struct{}{}
	}
	missing := 0
	for _, id := range relatedIDs {
		if _, ok := covered[id]; !ok {
			missing++
		}
	}

	if missing == 0 {
		return nil
	}

	// Some IDs are missing. If the cache has more pages, ask for more and
	// carry the continuation token as a structured payload
	// so the adapter is a pure pass-through. A Partial (lazy-only) entry
	// never carries a continuation token of its own (ObservePartial leaves
	// Pagination untouched), so this branch only fires for a full entry's
	// own pagination state. A truncated entry with no token (a count read
	// from disk, a walk that could not list some rows) has no next page to
	// ask for, so it is fetched whole.
	if tr.Gen != 0 && !tr.Partial && tr.Pagination != nil && tr.Pagination.IsTruncated && tr.Pagination.NextToken != "" {
		return []TaskRequest{{
			Key:   TaskKey{Kind: KindFetchMore, Scope: targetType},
			Cache: CacheNone,
			Payload: FetchMorePayload{
				ContinuationToken:    tr.Pagination.NextToken,
				Provenance:           messages.FetchProvenanceFilteredList,
				ContinuesInitialLoad: true,
			},
		}}
	}

	// Cache miss (no entry at all or no further pages) — fetch all resources.
	return []TaskRequest{{
		Key:     TaskKey{Kind: KindFetchResources, Scope: targetType},
		Cache:   CacheNone,
		Payload: FetchResourcesPayload{Provenance: messages.FetchProvenanceFilteredList},
	}}
}

// relatedCacheSnapshot returns a flat map[string][]resource.Resource snapshot
// suitable for the navigation resolver, reading directly from RowStore. A type's rows live in exactly one RowStore entry (full or Partial),
// so there is no merge precedence to apply.
func relatedCacheSnapshot(s *session.Session) map[string][]resource.Resource {
	all := s.RowStore.SnapshotAll(true)
	snap := make(map[string][]resource.Resource, len(all))
	for shortName, tr := range all {
		snap[shortName] = tr.Rows
	}
	return snap
}

// ResolveRelatedNavigate computes the navigation kind for a RelatedNavigateEvent
// against a flat resource-cache snapshot. It is the SSOT for
// related-navigation resolution. Exported so tests/unit can drive it without
// reaching into runtime internals.
//
// Related-navigation contract:
//
//  1. Unknown target type          → NavigationKindFlash (error surfaced to the user).
//  2. Child type                   → NavigationKindEnterChildView.
//  3. Exact target already KNOWN   → NavigationKindDetail (cache hit).
//  4. FetchFilter + registered fetcher → NavigationKindFilteredList (FetchFilter preserved).
//  5. TargetID cache miss          → NavigationKindFilteredList (FilterText=TargetID).
//  6. RelatedIDs (one or many)     → NavigationKindFilteredList (RelatedIDs preserved).
//  7. Otherwise                    → NavigationKindResourceList.
func ResolveRelatedNavigate(ev RelatedNavigateEvent, cache map[string][]resource.Resource) NavigationResult {
	_, isChild, found := resource.ResolveNavigationTarget(ev.TargetType)
	if !found {
		return NavigationResult{
			Kind:         NavigationKindFlash,
			FlashMessage: fmt.Sprintf("unknown resource type: %s", ev.TargetType),
			FlashIsError: true,
		}
	}

	if isChild {
		return NavigationResult{
			Kind:       NavigationKindEnterChildView,
			TargetType: ev.TargetType,
			RelatedIDs: ev.RelatedIDs,
			Region:     ev.Region,
		}
	}

	// Truncated reverse scan ("(0+)"/"(N+)") always opens the scan list, never a
	// single detail — even a "(1+)" whose one found id is already cached, and even
	// when the caller also set TargetID. Later pages may hold more matches, so the
	// population fetch + reapply must run. Checked before the TargetID and
	// single-RelatedID cache-hit fast paths, which would otherwise short-circuit a
	// truncated single-match pivot to one detail.
	if ev.Truncated {
		return NavigationResult{
			Kind:       NavigationKindFilteredList,
			TargetType: ev.TargetType,
			RelatedIDs: ev.RelatedIDs,
			Truncated:  true,
			Region:     ev.Region,
		}
	}

	// FetchFilter path — only when a filtered paginated fetcher is registered.
	// The filter names what to look up and, for a lookup in another Region,
	// where; the list is read in the Region the row was read in.
	filtered := func() (NavigationResult, bool) {
		if len(ev.FetchFilter) == 0 || resource.GetFilteredPaginatedFetcher(ev.TargetType) == nil {
			return NavigationResult{}, false
		}
		return NavigationResult{
			Kind:        NavigationKindFilteredList,
			TargetType:  ev.TargetType,
			FetchFilter: ev.FetchFilter,
			Region:      ev.Region,
		}, true
	}

	// A reference into another Region names rows of that Region. The session's
	// cache holds its own Region's, where a row of the same ID is a different
	// resource, so neither cache-hit fast path below may answer for one. The
	// scope the reference carries travels with it, so the list Enter opens is
	// still the one the operator asked for.
	if ev.Region != "" {
		if r, ok := filtered(); ok {
			return r
		}
		return NavigationResult{
			Kind:       NavigationKindFilteredList,
			TargetType: ev.TargetType,
			TargetID:   ev.TargetID,
			RelatedIDs: ev.RelatedIDs,
			FilterText: ev.TargetID,
			Region:     ev.Region,
		}
	}

	// Exact drill-in, TargetID cache hit → NavigationKindDetail.
	if ev.TargetID != "" && relatedCacheHit(cache, ev.TargetType, ev.TargetID) {
		return NavigationResult{
			Kind:       NavigationKindDetail,
			TargetType: ev.TargetType,
			TargetID:   ev.TargetID,
			Region:     ev.Region,
		}
	}

	// Single RelatedID cache hit → NavigationKindDetail.
	if len(ev.RelatedIDs) == 1 && relatedCacheHit(cache, ev.TargetType, ev.RelatedIDs[0]) {
		return NavigationResult{
			Kind:       NavigationKindDetail,
			TargetType: ev.TargetType,
			RelatedIDs: ev.RelatedIDs,
			Region:     ev.Region,
		}
	}

	if r, ok := filtered(); ok {
		return r
	}

	// TargetID cache miss → filtered list by the ID string.
	if ev.TargetID != "" {
		return NavigationResult{
			Kind:       NavigationKindFilteredList,
			TargetType: ev.TargetType,
			TargetID:   ev.TargetID,
			FilterText: ev.TargetID,
			Region:     ev.Region,
		}
	}

	// Exact (non-truncated) scan result with found IDs → a filtered list scoped
	// to them. The truncated lower bound ("(0+)"/"(N+)") returned earlier.
	if len(ev.RelatedIDs) > 0 {
		return NavigationResult{
			Kind:       NavigationKindFilteredList,
			TargetType: ev.TargetType,
			RelatedIDs: ev.RelatedIDs,
			Region:     ev.Region,
		}
	}

	// No scope at all (no IDs, no filter, no target, not truncated) — a defensive
	// fallback that the real Enter flow never produces (a non-truncated 0 row is a
	// dead end, not a navigation). Open the plain target list.
	return NavigationResult{
		Kind:       NavigationKindResourceList,
		TargetType: ev.TargetType,
	}
}

// relatedCacheHit reports whether a resource with the given ID exists in the
// snapshot cache for targetType.
func relatedCacheHit(cache map[string][]resource.Resource, targetType, id string) bool {
	for _, r := range cache[targetType] {
		if r.ID == id {
			return true
		}
	}
	return false
}
