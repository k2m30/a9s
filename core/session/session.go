// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package session owns the in-memory orchestration state for the active
// profile/region session: fetch-availability queue, Wave 2 enrichment queue,
// per-type caches, and the generation counters that invalidate stale async
// results on profile/region switch or refresh.
//
// Session is held as Session *session.Session on tui.Model. Access sites use
// m.Session.DetailOpGen etc. directly for scalar fields; every cached
// resource-list row (top-level fetch, Wave-1 probe, disk seed, or sparse
// FetchByIDs drill) goes through RowStore (see rowstore.go).
//
// Rules of ownership:
//
//   - Only session-scoped orchestration state belongs here. UI shell concerns
//     (view stack, header, input mode, theme) stay on the surrounding Model.
//   - Maps that handler paths write into directly (EnrichmentRan,
//     EnrichmentTypeGen, EnrichmentTruncatedIDs) MUST be constructed by
//     New(). The availability/enrich queues stay nil until a probe retains
//     its first batch — they are built in place.
//   - Wave 2 findings are written directly onto each cached
//     `resource.Resource.Findings` slice
//     (Source = "wave2:<short>") and r.AttentionDetails, via applyEnrichment
//     in internal/tui/app_enrich_fold.go. The cached rows are the authority;
//     runtime.RuntimeState.EnrichmentFindings and PatchDetail.EnrichmentFindings
//     are derived adapter-payload surfaces, not a second source of truth.
//   - Session rotation (profile/region switch) MUST bump every generation and
//     replace/clear the caches, so in-flight messages tagged with old gens are
//     discarded by the handlers' gen guards.
package session

import (
	"context"
	"maps"
	"sync"
	"time"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/cache"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
)

// ProbeStatusRecord is the session-scoped record of one resource type's
// most recent scan outcome (per-probe status + duration). Plain
// fields only: session must not import core/runtime (runtime already
// imports session, the reverse would cycle), so runtime.Core.ScanStatus
// converts these into the runtime-owned ProbeStatus/ProbeOutcome types.
type ProbeStatusRecord struct {
	Outcome  string
	Duration time.Duration
	Err      string
	At       time.Time

	// AvailOutcome/AvailDuration/AvailErr are the Wave-1 availability probe's
	// OWN outcome/duration/error classification for this type, distinct from
	// Outcome/Duration/Err above (which fold in a Wave-2 enrichment rerun,
	// see runtime.handleEnrichmentChecked). Set equal to the aggregate
	// fields by handleAvailabilityChecked (a fresh availability probe IS the
	// new baseline); left untouched by handleEnrichmentChecked, which reads
	// them to recompute Outcome/Duration/Err from the baseline instead of
	// from whatever aggregate a PRIOR enrichment rerun already folded in —
	// without this, re-running enrichment (list-open / Ctrl+R ProbeEnrich
	// without a fresh availability probe) would re-accumulate Duration and
	// keep a stale partial/Err from an earlier failed enrichment.
	AvailOutcome  string
	AvailDuration time.Duration
	AvailErr      string

	// EnrichErrored is whether the Wave-2 answer folded into Outcome came
	// back with an error, so a status re-derived from the marks alone keeps
	// the partial that error caused.
	EnrichErrored bool
}

// Session owns the in-memory orchestration state for the active
// profile/region session.
type Session struct {
	// Session identity — set by the caller (tui.New / handler) before/after
	// Rotate. Writers on the Bubble Tea update goroutine (profile/region
	// switch handlers, connect success/failure handlers in
	// core/runtime/handlers.go) MUST write both fields together via
	// SetProfileRegion rather than direct field assignment — see pairMu's
	// doc comment for the cross-goroutine race this guards against.
	// Same-goroutine reads on the update path (e.g. Core.Profile()/Region())
	// may still read the fields directly; only the cross-goroutine
	// cache-store accessors and the writers need the lock.
	Profile string
	Region  string

	// cacheRoot is the cache.Root() value captured once, at New() time. Every
	// ensureCacheStoreLocked call uses this pinned value instead of a live
	// cache.Root() re-read, so a late async writer (e.g. a leaked
	// availability-save goroutine from a never-Closed Controller) can never
	// follow a since-changed A9S_CONFIG_FOLDER into a directory that has
	// nothing to do with the session it belongs to. Not recaptured by
	// Rotate() — the root is process-stable in production.
	cacheRoot string

	// Session-scoped AWS transport. Set by handleClientsReady; cleared
	// explicitly by handlers. They answer for the pair the session names, and
	// for no other: Rotate moves them to PrevClients, so between a switch and
	// its connect the session has none.
	Clients *awsclient.ServiceClients

	// PrevClients is the rollback slot: the clients of the last pair that
	// connected, held while a switch away from it is unanswered. A failed
	// connect moves them back to Clients, a successful one drops them. A
	// second switch before the first is answered finds Clients empty and
	// leaves the slot as it is. No read uses them.
	PrevClients *awsclient.ServiceClients

	// PreSuppliedClients is the bootstrap-channel transport supplied by tests
	// or demo mode via WithClients. Lives across Rotate because it represents
	// a static input, not a live session.
	PreSuppliedClients *awsclient.ServiceClients

	// Identity is the resolved caller identity (account ID, ARN, role). Set
	// by handleIdentityLoaded; cleared by Rotate so a stale identity from the
	// pre-rotate session cannot leak into the next.
	Identity *awsclient.CallerIdentity

	// IdentityFetching latches that an identity fetch is in flight, so the
	// header can show a spinner. Cleared by Rotate.
	IdentityFetching bool

	// ConnectGen is the staleness counter for AWS connect attempts. Bumped on
	// every profile/region switch so a slow pre-switch ClientsReadyMsg arriving
	// after the user has switched again is rejected by the gen guard.
	// Rotate() bumps this; handlers MUST NOT bump it manually.
	ConnectGen domain.Gen

	// PendingRefresh marks that a successful ClientsReady should re-fetch the
	// active resource list (set by profile/region switch handlers, and true
	// by default from New() so a navigation issued before the first connect
	// replays once connected). Cleared by Rotate; re-set to true after
	// Rotate in the switch handlers.
	PendingRefresh bool

	// Rollback target for an in-flight profile/region switch. Captured BEFORE
	// Rotate (via local vars) so the rapid A→B→C case keeps A as the rollback
	// target. Cleared by Rotate; restored explicitly by the switch handler.
	HasPrevState bool
	PrevProfile  string
	PrevRegion   string

	// Command is the one-shot resource short name to navigate to on the first
	// ClientsReadyMsg (from the -c CLI flag). Cleared by the handler after use;
	// not cleared by Rotate (a profile switch should not lose the flag if the
	// initial connect failed and rolled back).
	Command string

	// CommandArmed latches that the live (cached) connect path has decided
	// the one-shot -c navigation for PendingCommand is eligible to fire
	// (Command was set and StackDepth==1 at ClientsReady time), but must wait
	// for handleAvailabilityCacheLoaded to seed RowStore's disk-cached rows
	// first so the navigation never races the availability-cache seed.
	// Consumed (cleared) by handleAvailabilityCacheLoaded; not
	// cleared by Rotate for the same reason Command survives it.
	CommandArmed bool

	// PendingCommand carries the resource short name captured from Command at
	// ClientsReady time, for handleAvailabilityCacheLoaded to consume once
	// CommandArmed is set (Command itself is cleared immediately on every
	// ClientsReadyMsg, armed or not — see the Command field doc).
	PendingCommand string

	// NoCache disables on-disk availability caching and background probes
	// (set by the --no-cache / --demo CLI flags). Survives Rotate — it is a
	// static policy, not session state.
	NoCache bool

	// SweptPairs records, per profile+"--"+region pair visited this process
	// lifetime, whether the Wave-1 availability sweep has run to completion
	// at least once. Session-lifetime BY DESIGN: unlike every other
	// Rotate-cleared queue/counter, Rotate() must NOT clear this map — the
	// whole point is that a profile/region switch back to an
	// already-fully-swept pair skips the redundant full-menu sweep instead
	// of re-running it from scratch. Read/written under pairMu, same as
	// Profile/Region, via PairSwept/MarkPairSwept/ClearPairSwept.
	SweptPairs map[string]bool

	// pairMu guards two related things that must be observed together
	// atomically across goroutines: the live Profile/Region pair, and
	// CacheStore + its cacheStore{Profile,Region} load-stamp below.
	//
	// Profile/Region are written on the Bubble Tea update goroutine by the
	// profile/region-switch handlers (HandleProfileSelected/
	// HandleRegionSelected/handleClientsReadyFailure/
	// handleClientsReadySuccess in core/runtime/handlers.go) — all via
	// SetProfileRegion, never by direct field assignment. They are read
	// cross-goroutine by EnsureCacheStore/WithCacheStoreSave/ReadCacheStore's
	// own callers. A caller that reads c.session.Profile/Region at the Core
	// accessor call site BEFORE entering this lock races a profile switch's
	// field write — the detached availability-cache-save writer goroutine
	// against HandleProfileSelected is the reachable pairing.
	// EnsureCacheStore/WithCacheStoreSave/ReadCacheStore therefore read the
	// pair via CurrentPair while already holding pairMu.
	//
	// TUI tea.Cmd goroutines and concurrent web drains both reach
	// EnsureCacheStore/CacheStore, and Rotate clears CacheStore from the
	// event-handling goroutine on a profile/region switch — all must
	// serialize on this lock.
	pairMu sync.Mutex

	// typeSaveGenMu guards typeSaveGen.
	typeSaveGenMu sync.Mutex
	// typeSaveGen is the newest row-store observation generation already
	// written to each type's file for the CURRENT pair. Two lanes write those
	// files from snapshots frozen at different moments — a list screen's own
	// save and the sweep's completion save, which freezes the whole row store
	// at dispatch and lands whenever its goroutine gets there — and nothing
	// orders the two. The generation makes the order stop mattering: a
	// snapshot older than what is already on disk is not written, so a sweep
	// that froze 100 rows cannot overwrite the 90 a later foreground
	// observation recorded. Cleared by Rotate with the rest of the pair's
	// state.
	typeSaveGen map[string]domain.Gen

	// pairGen counts pair changes. It is what distinguishes one visit to a
	// profile/region from the next visit to the same one, so a save frozen
	// during the first cannot land during the second (see Pair.Gen). Zero
	// until the session enters its first visit, which is generation 1.
	// Guarded by pairMu, like the pair itself.
	pairGen domain.Gen

	// CacheStore is the loaded per-type disk cache for the pair recorded
	// in cacheStoreProfile/cacheStoreRegion. nil until LoadDirIn has run for a
	// pair (either at startup via TaskKindLoadAvailCache, or after a pair
	// switch). The invariant "load before save" is structural:
	// Put/SaveType are methods on *cache.Store, and the only way to obtain
	// one is cache.LoadDirIn — so no save can happen for a pair before its own
	// load. Cleared (set to nil) by Rotate so a pair switch never lets writes
	// for the OLD pair's Store race a save for the NEW pair. Access only
	// through EnsureCacheStore — never read/write this field directly
	// outside pairMu.
	CacheStore *cache.Store

	// cacheStoreProfile/cacheStoreRegion are the pair CacheStore was loaded
	// for. EnsureCacheStore compares these against the caller's current pair
	// and reloads via cache.LoadDirIn when they disagree, so a task dispatched
	// for pair A that executes after a switch to pair B never writes into
	// A's directory using a memoized Store (see EnsureCacheStore).
	cacheStoreProfile string
	cacheStoreRegion  string

	// Wave 1 availability scan.
	AvailabilityGen domain.Gen // bumped on profile/region switch to cancel stale probes
	AvailQueue      []string   // resource short names remaining to probe
	AvailChecked    int        // number probed so far in current gen
	AvailTotal      int        // total types to probe in current gen

	// AvailSweepPending latches that handleAvailabilityCacheLoaded built
	// AvailQueue (menu/RowStore already seeded from disk) but held back the
	// first probe-dispatch batch because Clients was still nil at that
	// instant — the disk-cache load races ahead of the AWS connect on
	// startup (Init fires both concurrently via tea.Batch for instant-paint),
	// so dispatching probes here would run them against a nil
	// transport and fail every one with domain.ErrClientMissing
	// instead of actually probing. Consumed by the next successful
	// HandleClientsReady, which drains AvailQueue's first batch now that a
	// real transport exists. Not cleared by Rotate for the same reason
	// AvailQueue itself is reset there instead of surviving — a pair switch
	// always restarts the sweep from HandleClientsReady's own dispatch, so a
	// stale pending flag from the old pair is moot once AvailQueue is nil.
	AvailSweepPending bool

	// Wave 2 issue-enrichment dispatch.
	//
	// Every read/write site in core/session, core/runtime and internal/tui
	// goes through RowStore (Origin=OriginProbe/OriginDisk/OriginFetch as
	// appropriate); see RowStore's doc comment.
	EnrichQueue   []string   // resource types pending Wave 2 enrichment
	EnrichmentGen domain.Gen // session-wide gen counter for Wave 2
	EnrichChecked int        // number of enrichment probes completed in current gen
	EnrichTotal   int        // total enrichment probes to run in current gen

	// EnrichSweepMembers is the set of resource types with a currently
	// outstanding TaskKindProbeEnrich dispatch created by the sweep itself
	// (startEnrichment's initial window or handleEnrichmentChecked's queue
	// refill, core/runtime/handlers_availability.go). A completion for a
	// member type frees its slot and drives the sweep's refill + EnrichChecked
	// bookkeeping; a completion for a non-member (e.g. a list-open probe,
	// core/runtime/handlers_resources.go) applies its payload but never
	// touches EnrichQueue or this counter. Rebuilt
	// (not appended) every time a fresh sweep starts. Only touched from
	// Core.HandleEvent's serial dispatch loop — no mutex, same convention
	// as EnrichQueue.
	EnrichSweepMembers map[string]bool

	// EnrichListOpenPending marks a resource type with an outstanding
	// list-open Wave-2 probe (HandleResourcesLoaded) not yet completed. When
	// the sweep's own refill would otherwise pop the same type off
	// EnrichQueue, it finds this flag, skips issuing a second physical
	// dispatch, and folds the type into EnrichSweepMembers instead — so the
	// list-open probe's own completion later drives the sweep's refill/
	// counter bookkeeping in its place (a list-open probe racing a queued
	// sweep entry must not be physically dispatched twice). Only touched from
	// Core.HandleEvent's serial dispatch loop — no
	// mutex, same convention as EnrichQueue.
	EnrichListOpenPending map[string]bool

	// Per-type Wave 2 progress/control state, cleared on Session.Rotate().
	// Wave 2 findings live on each cached resource.Resource.Findings slice
	// (see core/runtime/helpers.go applyEnrichment).
	// EnrichmentRan is the per-type "the Wave-2 enricher has answered"
	// latch, guarded by enrichmentRanMu. The availability-cache producer
	// (Core.availabilityFromResourceCache) reads it from the menu-badge
	// writer goroutine and from the executor's save task, while the handler
	// loop writes it — different goroutines under every host, so a bare
	// index races the concurrent write. Access only through
	// EnrichmentRanGet/EnrichmentRanSet/EnrichmentRanDelete/
	// EnrichmentRanSnapshot/EnrichmentRanReset — never read/write this
	// field directly outside enrichmentRanMu.
	EnrichmentRan          map[string]bool
	enrichmentRanMu        sync.Mutex
	EnrichmentTruncatedIDs map[string]map[string]string
	// EnrichmentMarks is the per-(row, signal) record EnrichmentTruncatedIDs
	// projects, for a type whose enricher declares signals: type to row ID to
	// signal name to causes. The on-demand row check reads it to run the
	// signals the cap stopped.
	EnrichmentMarks map[string]map[string]map[string][]string
	// EnrichmentWarnOnlyMarks is, per type, the marked rows whose marked
	// signals own no code the issue badge counts: what they left unread can
	// raise a warning at most, so their mark cannot make the badge short. A
	// marked row absent from it may hide an issue.
	EnrichmentWarnOnlyMarks map[string]map[string]bool
	// EnrichmentRowAnswered is the per-type set of rows a KindEnrichRow
	// answered for since the type's last refresh. A sweep that was already in
	// flight when the answer landed reports those rows at its cap; the answer
	// stands, because the sweep never looked at them.
	EnrichmentRowAnswered map[string]map[string]struct{}
	// EnrichmentSignalAnswered is EnrichmentRowAnswered for a type whose
	// enricher declares signals: per row, the signals a KindEnrichRow
	// answered since the type's last refresh and their codes. A sweep in
	// flight that reports one of those signals at its cap keeps the answer
	// for that signal alone.
	EnrichmentSignalAnswered map[string]map[string]SignalAnswer

	// EnrichmentTypeGen is the per-type Wave-2 enrichment counter, guarded by
	// enrichmentTypeGenMu — like ProbeStatus above, a dispatch-time snapshot
	// (Core.CaptureDispatch, read by a tea.Cmd/executor goroutine) and the
	// handler-loop writer (BumpEnrichmentTypeGen et al.) run on different
	// goroutines under web/headless hosts, so a bare map clone or index would
	// race the concurrent increment. Access only through
	// EnrichmentTypeGenGet/EnrichmentTypeGenBump/EnrichmentTypeGenSnapshot/
	// EnrichmentTypeGenReset — never read/write this field directly outside
	// enrichmentTypeGenMu.
	EnrichmentTypeGen   map[string]domain.Gen
	enrichmentTypeGenMu sync.Mutex

	// listFetchSeq is the per-SCREEN list fetch dispatch counter, guarded by
	// listFetchSeqMu and keyed by the issuing screen's instance identity.
	// Every list fetch takes the next value for its screen at dispatch time
	// and carries it to the apply point, which accepts only the value that
	// screen was last handed — the ordering the content-shape heuristic in
	// core/app/list_body.go cannot see.
	//
	// Per screen and not per type: a drill sits on top of the list it was
	// opened from and the two are the same type, so one counter for the type
	// hands a screen's refresh a number the other screen has already moved on,
	// and each of them supersedes the other's requests. Ordering is a question
	// about one screen's own requests, and the key is the only identity that
	// makes it one.
	//
	// Monotonic for the process lifetime rather than reset on Rotate: a
	// counter that restarted could hand a post-rotate fetch the same value a
	// pre-rotate straggler is still carrying.
	listFetchSeq   map[domain.Gen]domain.Gen
	listFetchSeqMu sync.Mutex

	// RowStore is the session-scoped, per-type row store: the single source of
	// truth for every cached resource-list row this session has observed. A
	// type's rows live in exactly one TypeRows entry regardless of which lane
	// last wrote
	// them (Wave-1 probe, disk seed, top-level fetch, or a sparse FetchByIDs
	// drill — see Origin/Partial). Never nil after New()/Rotate.
	RowStore *RowStore

	// Session-scoped caches + stale-result guards.
	RelatedCache *RelatedCacheLRU

	// FilteredRows is the session home for server-side-filtered related-drill
	// results. Kept outside RowStore because a filtered subset stored
	// under the type's canonical row-store key would poison that type's
	// global row set for every other consumer.
	FilteredRows *FilteredRowsLRU

	// PairCtx ends when the session leaves its profile and Region: Rotate ends
	// it and starts the next one's. The reads of an open detail run under it
	// in every host (core/runtime.DetailOperation).
	PairCtx context.Context
	endPair context.CancelFunc

	// DetailOpGen is both the dispatch counter and the current value for
	// core/runtime.DetailOperation — the single identity a detail view's
	// open/refresh lifecycle carries. core/runtime.Core.BeginDetailOperation
	// bumps it and stamps the new value as the operation's ID; it is also the
	// one value every detail-scope GenStamped event (EnrichDetailResult,
	// RelatedCheckResult, RelatedCheckBatch — see messages.AspectDetailOp)
	// must match to be accepted. Bumped by Rotate() like every sibling gen so
	// a profile/region switch makes every in-flight detail-op result stale.
	DetailOpGen domain.Gen
	// DetailOpKey is the resource key (runtime.RelatedCacheKey format) of the
	// operation DetailOpGen names, "" when none began since the last Rotate.
	DetailOpKey string
	// DetailOpPass is the latest related re-check pass of that operation
	// (core/runtime.DetailOperation.Pass), 0 before its first re-check.
	DetailOpPass uint64
	// RelatedAnswered is the pass that last answered each related def of that
	// operation, by display name (core/runtime.Core.AcceptRelatedAnswer).
	RelatedAnswered map[string]uint64
	// DetailOpPlaces is the limit every read of that operation shares, its
	// re-check passes included (core/runtime.DetailOperation.Places).
	DetailOpPlaces awsclient.CallPlaces
	// DetailEnrichDone holds the resource keys whose detail enrichment has
	// reported since its last dispatch, as a success or as a failure.
	DetailEnrichDone map[string]bool

	// PendingDetailRefresh records, per resource key (runtime.RelatedCacheKey
	// format), the DetailOperation ID of the most recent explicit refresh
	// (Ctrl+R) requested for that resource whose enrichment has not yet
	// folded successfully. An explicit refresh is a demand on the resource,
	// not on the one operation that happened to carry it: a later
	// non-refresh operation for the same resource (a reopen of the detail)
	// beginning before the refresh's own result lands must inherit its
	// SkipCache semantics too, or the fresh fetch the user asked for is
	// silently replaced by a stale cached document. Cleared only when an
	// EnrichDetailResult for the key folds SUCCESSFULLY with an operation ID
	// >= the recorded one (core/app's foldEnrichDetailResultLocked) — a
	// failed refresh must not downgrade the next open back to cache. Cleared
	// entirely by Rotate().
	PendingDetailRefresh map[string]domain.Gen

	// PolicyDocCache holds the decoded IAM policy documents of the session:
	// passed to detail enrichers via DetailEnrichmentCtx, and wired into
	// *ServiceClients as one of the clientStores, where the role, user and
	// group verdicts read through it.
	PolicyDocCache *awsclient.PolicyDocumentCache

	// DetailDocCache is the session-scoped cache for on-demand detail
	// documents (SFN definitions, CFN templates). Kept out of
	// *ServiceClients; Rotate rebuilds it so a previous account's documents
	// are not returned to the next.
	DetailDocCache *awsclient.DetailDocCache

	// IAMPolicies is the per-session cache for IAM policy resources, keyed by
	// both PolicyName and ARN. Wired into *ServiceClients.IAMPolicies on
	// every ClientsReadyMsg so FetchIAMPoliciesByIDsFull uses the session store.
	IAMPolicies *policyStore

	// IdentityStore is the per-session cache for the AWS caller's account ID
	// used by Pattern-C related checkers. Wired into *ServiceClients.
	// IdentityStore on every ClientsReadyMsg so Pattern-C related checkers
	// (Glue tags, EBS Backup) see a per-profile/region scoped cache rather
	// than a process-global one. Distinct from Session.Identity (the resolved
	// *awsclient.CallerIdentity) which holds the human-readable identity
	// metadata for the header / IdentityModel.
	IdentityStore *identityStore

	// RuleSets is the per-session, single-slot cache for the SES v1
	// DescribeActiveReceiptRuleSet response. Wired into
	// *ServiceClients.RuleSets on every ClientsReadyMsg so checkSESLambda /
	// checkSESS3 see a session-scoped cache rather than a process-global map.
	RuleSets *ruleSetStore

	// RegionLists holds the first pages related reads fetched in Regions
	// other than the session's, read once per session.
	RegionLists *awsclient.RegionListStore

	// ExposureSettings holds the account and Region settings the exposure
	// checks read, each read once per session.
	ExposureSettings *awsclient.ExposureSettingsStore

	// ProbeStatus is the per-type most-recent-scan-outcome record,
	// keyed by resource short name. Guarded by probeStatusMu — unlike
	// AvailChecked/EnrichChecked and the rest of the Wave-1/Wave-2
	// bookkeeping above, which is single-goroutine (written only from the
	// handler loop), a host (desktop/web) may call Core.ScanStatus() to
	// read this map from a different goroutine. Access only through
	// SetProbeStatus/GetProbeStatus/AllProbeStatus — never read/write this
	// field directly outside probeStatusMu.
	ProbeStatus   map[string]ProbeStatusRecord
	probeStatusMu sync.Mutex

	// ScanHealthLogged records, per resource short name, whether a failed/
	// partial Wave-1 probe has already added its scan-health entry to the
	// `!` error log THIS sweep — handleAvailabilityChecked's dedup guard
	// (core/runtime/handlers_availability.go): a type's AvailabilityChecked
	// message can be delivered more than once within one sweep, and each
	// delivery would otherwise re-add the entry. Cleared at
	// sweep start (handleAvailabilityCacheLoaded, mirrors AvailQueue's own
	// reset) and by Rotate() — same per-sweep lifetime as EnrichmentRan.
	// Single-goroutine: written only from the handler loop, no mutex.
	ScanHealthLogged map[string]bool
}

// New constructs a fresh Session with all maps initialized and generation
// counters seeded at 1. The seed=1 convention makes Generation=0 (unset)
// always stale, so synthetic test messages or early-return paths that leave
// Gen at its zero value are rejected by the gen guards.
func New() *Session {
	s := &Session{
		cacheRoot: cache.Root(),
		// A navigation issued before the first connect must trigger the
		// active-list re-fetch once connected, exactly like a post-switch
		// reconnect. On a menu-only startup, maybeRefreshIntents consumes this
		// flag harmlessly via the HasActiveRL gate.
		PendingRefresh:           true,
		EnrichmentRan:            make(map[string]bool),
		EnrichmentTypeGen:        make(map[string]domain.Gen),
		listFetchSeq:             make(map[domain.Gen]domain.Gen),
		EnrichmentTruncatedIDs:   make(map[string]map[string]string),
		EnrichmentMarks:          make(map[string]map[string]map[string][]string),
		EnrichmentWarnOnlyMarks:  make(map[string]map[string]bool),
		EnrichmentRowAnswered:    make(map[string]map[string]struct{}),
		EnrichmentSignalAnswered: make(map[string]map[string]SignalAnswer),
		ScanHealthLogged:         make(map[string]bool),
		RowStore:                 NewRowStore(),
		RelatedCache:             NewRelatedCacheLRU(MaxRelatedCacheEntries),
		FilteredRows:             NewFilteredRowsLRU(MaxFilteredRowsEntries),
		SweptPairs:               make(map[string]bool),
		ConnectGen:               1,
		EnrichmentGen:            1,
		AvailabilityGen:          1,
		DetailOpGen:              1,
		PendingDetailRefresh:     make(map[string]domain.Gen),
		DetailEnrichDone:         make(map[string]bool),
		DetailDocCache:           &awsclient.DetailDocCache{},
	}
	s.beginPair()
	s.resetClientStores()
	return s
}

func (s *Session) beginPair() {
	if s.endPair != nil {
		s.endPair()
	}
	s.PairCtx, s.endPair = context.WithCancel(context.Background())
}

// CurrentPair returns the live Profile/Region pair while holding pairMu, so a
// caller on any goroutine observes a consistent snapshot rather than reading
// the two fields separately (which could race a concurrent SetProfileRegion
// writing one and not yet the other). Callers needing the pair together with
// a CacheStore decision (EnsureCacheStore/WithCacheStoreSave/ReadCacheStore)
// read it from inside their own pairMu-held critical section instead of calling
// this method, to avoid a lock-release-then-reacquire window between the
// pair read and the store decision.
func (s *Session) CurrentPair() (profile, region string) {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	return s.Profile, s.Region
}

// Pair is one profile/region pair as a single value, so a save frozen now
// can be checked against the session's pair when it finally reaches disk.
//
// Gen is what makes it an identity rather than a name. The operator can leave
// a pair and come back: switch from A to B, let B's rows populate, switch back
// to A. A save frozen in A's first epoch names the pair the session is on
// again, so a guard comparing names alone lets it through and B's numbers land
// in A's files. Every pair change takes the next generation, so a save frozen
// before the round trip no longer matches.
//
// Zero is a generation like any other and is compared like one: it is the
// value a pair carries when it was read before the session entered any visit,
// and a save prepared then answers for no visit once one has been entered. The
// first resolved visit is generation 1. There is no "unset" reading — a zero
// that meant "do not check" would be a second answer to the question this
// field exists to settle.
type Pair struct {
	Profile string
	Region  string
	Gen     domain.Gen
}

// CurrentPairValue is CurrentPair as one value — what a caller stamps onto a
// payload it is about to hand to another goroutine.
func (s *Session) CurrentPairValue() Pair {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	return Pair{Profile: s.Profile, Region: s.Region, Gen: s.pairGen}
}

// SetProfileRegion sets the live Profile/Region pair while holding pairMu.
// Every write to Session.Profile/Session.Region MUST go through this method
// (never a direct field assignment) so a concurrent EnsureCacheStore/
// WithCacheStoreSave/ReadCacheStore call on another goroutine
// can never observe a torn or half-written pair, and never races the write
// itself (see pairMu's doc comment).
func (s *Session) SetProfileRegion(profile, region string) {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	s.enterVisitLocked(profile, region)
}

// enterVisitLocked installs the pair and opens a new visit for it — a new
// generation even when the names are the ones it just had, because what a
// frozen save has to match is the visit and not the name (see Pair). Every
// path that establishes or changes the session's pair goes through it, so
// there is no way to be on a pair without being on a numbered visit to it.
// Callers hold pairMu.
func (s *Session) enterVisitLocked(profile, region string) {
	s.Profile = profile
	s.Region = region
	s.pairGen++
}

// sweptPairKey returns the SweptPairs key for a profile/region pair — always
// profile+"--"+region, never the reverse or any other separator, so every
// reader/writer of SweptPairs agrees on the same key shape.
func sweptPairKey(profile, region string) string {
	return profile + "--" + region
}

// PairSwept reports whether the CURRENT profile/region pair's Wave-1
// availability sweep has already run to completion. It is a
// completion latch, not a permission to skip: every pair entry re-verifies,
// entry, and the entry point that starts a sweep clears the memo first, so
// what this guards is a duplicate/redelivered probe result re-running one
// sweep's completion. Reads Profile/Region under pairMu, same discipline as
// CurrentPair.
func (s *Session) PairSwept() bool {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	return s.SweptPairs[sweptPairKey(s.Profile, s.Region)]
}

// MarkPairSwept records that the CURRENT profile/region pair's Wave-1
// availability sweep has completed. Called by
// handleAvailabilityChecked once AvailChecked reaches AvailTotal for a
// non-empty sweep.
func (s *Session) MarkPairSwept() {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	s.SweptPairs[sweptPairKey(s.Profile, s.Region)] = true
}

// ClearPairSwept removes the CURRENT profile/region pair's swept memo and
// resets the sweep counters, so a sweep about to start owns its own
// completion. Called by the manual full-menu refresh gesture (Ctrl+R on the
// main menu) and by the cache-load handler's fresh-start branch.
//
// Also resets AvailQueue/AvailChecked/AvailTotal to their pre-sweep zero
// values: handleAvailabilityCacheLoaded (core/runtime) treats a nonzero
// AvailTotal as "a sweep for this pair is already under way" and refuses to
// rebuild the queue for a second, redundant cache load — this reset is what
// lets the restarted sweep's own cache load reach that rebuild instead of
// being mistaken for the redundant one it is not.
func (s *Session) ClearPairSwept() {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	delete(s.SweptPairs, sweptPairKey(s.Profile, s.Region))
	s.AvailQueue = nil
	s.AvailChecked = 0
	s.AvailTotal = 0
}

// EnsureCacheStore returns the *cache.Store for the current Profile/Region
// pair, loading (or reloading) it via cache.LoadDirIn when no store is
// memoized yet or the memoized store was loaded for a different pair. An
// unresolved pair ("" profile or region — pre-connect or cold boot before
// the first ClientsReady/Rotate settles Profile/Region) returns nil without
// memoizing, so a later call with the real pair always reloads instead of
// forever returning a store keyed by "<profile>--".
//
// The pair is read AND the CacheStore decision made inside the same pairMu
// critical section, so concurrent TUI tea.Cmd goroutines, concurrent web
// drains, and a same-moment profile/region switch (SetProfileRegion/Rotate)
// can never interleave a check-then-write on the field, observe a store
// loaded for the wrong pair, or race the Profile/Region read itself.
func (s *Session) EnsureCacheStore() *cache.Store {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	return s.ensureCacheStoreLocked(s.Profile, s.Region)
}

// ResolvePair fills an unresolved half of the session's profile/region pair
// with the caller's locally-resolved values and leaves an already-resolved
// half untouched. It is the session's single resolution point: the cache-load
// lane calls it before it reads a pair's directory, so every later answer
// stamped with a pair has a resolved session pair to be compared against.
// Between boot and the first ClientsReady the session's own region would
// otherwise be empty, and a load answering for a different pair would have
// nothing to be rejected by.
//
// The caller resolves region from profile without the lock, so a switch can
// land in between: a region resolved for a profile the session has left is not
// taken.
func (s *Session) ResolvePair(profile, region string) {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	if s.Profile != "" && s.Profile != profile {
		return
	}
	resolvedProfile, resolvedRegion := s.Profile, s.Region
	if resolvedProfile == "" {
		if profile == "" {
			profile = "default"
		}
		resolvedProfile = profile
	}
	if resolvedRegion == "" {
		resolvedRegion = region
	}
	if resolvedProfile == s.Profile && resolvedRegion == s.Region {
		return
	}
	// Resolving the pair IS entering the first visit to it. Leaving the
	// generation at zero here would make "no visit yet" and "the visit the
	// session booted into" the same value, which is the second answer
	// Pair.Gen exists to remove.
	s.enterVisitLocked(resolvedProfile, resolvedRegion)
}

// ensureCacheStoreLocked is EnsureCacheStore's shared body, factored out so
// WithCacheStoreSave/ReadCacheStore can also reuse it inside their own already-held pairMu
// critical section without a reentrant Lock call (sync.Mutex is not
// reentrant).
func (s *Session) ensureCacheStoreLocked(profile, region string) *cache.Store {
	if profile == "" || region == "" {
		return nil
	}
	if s.CacheStore != nil && s.cacheStoreProfile == profile && s.cacheStoreRegion == region {
		return s.CacheStore
	}
	s.CacheStore = cache.LoadDirIn(s.cacheRoot, profile, region)
	s.cacheStoreProfile = profile
	s.cacheStoreRegion = region
	return s.CacheStore
}

// WithCacheStoreSave runs fn against the current Profile/Region pair's
// *cache.Store while holding pairMu for the pair read, the store decision,
// and fn itself (mirroring ReadCacheStore's discipline) — but fn does NOT
// write to disk. fn stages its writes as cache.WritePlan values (via
// store.Put + store.PrepareSave, both cheap in-memory work) and returns them;
// WithCacheStoreSave commits each one via store.CommitSave AFTER pairMu is
// released, so a save's disk I/O (MkdirAll/temp-write/rename) never blocks a
// concurrent pairMu-guarded reader (CurrentPair, ReadCacheStore, ...) behind
// file I/O. It holds pairMu across the read/mutate/marshal part of a save,
// not the disk write.
//
// Store-lock serialization holds for the part that matters to
// every OTHER pairMu-guarded caller: SaveResourceListCache and
// SaveAvailabilityCache's own store.Type read and store.Put write for a type
// file are still fully serialized against each other and against any
// concurrent profile/region switch, because both still run inside fn under
// pairMu. Only the disk write runs outside the lock, and
// store.CommitSave's own saveMu (scoped to this *cache.Store, i.e. this pair)
// still serializes against a sibling commit for the SAME pair — see
// cache.Store's saveMu doc comment for what CommitSave's serialization does
// and does not guarantee: two commits for the same pair can never tear each
// other's rename, but the ORDER two racing commits land in is not guaranteed
// to match the order their corresponding fn/Put calls ran in under pairMu
// (an accepted trade-off — see CommitSave's doc comment): a list's own
// fetch-completion save racing a background availability-sweep save for the
// same resource type can interleave, each reading the other's stale pre-write
// TypeFile, and whichever write lands last wins with a Count/Rows pairing
// that never itself violated the persisted-pair invariant
// (runtime/probes.go) but does not reflect either write in full.
// WithCacheStoreSave accepts that a losing commit's
// stale bytes could transiently be what's on disk for that type until its
// next save — which, given no cache entry has a TTL and every save lane
// here runs on a recurring sweep/list-refresh cadence rather than a
// one-shot, self-corrects on the next save rather than persisting
// indefinitely — in exchange for pairMu never blocking on file I/O, which is
// this method's whole reason to exist.
//
// pair is the profile/region the caller prepared this save for — for a
// synchronous caller, the pair it just read; for a save frozen and handed to
// another goroutine, the pair current at the freeze. When it no longer
// matches the session's, fn is not called at all: one account's rows must
// never land in another's directory.
//
// fn must not call back into WithCacheStoreSave/
// EnsureCacheStore/CurrentPair/SetProfileRegion (Session's mutex is not
// reentrant) and must do no blocking I/O at all — that is the point of
// returning WritePlans instead of writing inline. Always calls fn (never
// skips it) — when profile/region has not resolved yet, fn receives a nil
// store, matching EnsureCacheStore's nil-store contract; callers already
// check for a nil store inside fn (see SaveAvailabilityCache). The NoCache
// short-circuit lives one layer up, in Core.WithCacheStoreSave/
// Core.ReadCacheStore, which never call down into this method at all when
// NoCache is set.
func (s *Session) WithCacheStoreSave(pair Pair, fn func(store *cache.Store) ([]cache.WritePlan, error)) error {
	s.pairMu.Lock()
	if pair.Profile != s.Profile || pair.Region != s.Region || pair.Gen != s.pairGen {
		// This save was prepared for a visit the session has since left —
		// including one to the pair it is on again, which the names alone
		// cannot tell apart, and including the pre-visit state a pair read
		// before the first SetProfileRegion carries (see Pair.Gen). Rejected
		// here, inside the same critical section that resolves the store, so
		// no switch can slip between the check and the write.
		s.pairMu.Unlock()
		return nil
	}
	store := s.ensureCacheStoreLocked(s.Profile, s.Region)
	plans, err := fn(store)
	s.pairMu.Unlock()
	if store == nil || len(plans) == 0 {
		return err
	}
	for _, wp := range plans {
		if cerr := store.CommitSave(wp); cerr != nil && err == nil {
			err = cerr
		}
	}
	return err
}

// ReadCacheStore runs fn against the current Profile/Region pair's
// *cache.Store while holding pairMu, for callers that only read
// (store.Type/store.Types) and never Put/PrepareSave/SaveType. Pairs with
// WithCacheStoreSave (the store-lock serialization): a
// reader that bypassed the lock could observe cache.Store's internal map mid-write from a concurrent
// WithCacheStoreSave call's fn (the in-memory store.Put half, which always
// runs under pairMu) — a data race
// on the map itself, independent of the logical Count/Rows consistency
// those callers already guard. Same nil-store-to-fn contract as both.
func (s *Session) ReadCacheStore(fn func(store *cache.Store) error) error {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	return fn(s.ensureCacheStoreLocked(s.Profile, s.Region))
}

// CurrentGenFor implements messages.GenSource. It maps an Aspect to the
// corresponding session generation counter so the central guard in
// Core.HandleEvent can check staleness without importing session.
func (s *Session) CurrentGenFor(a messages.Aspect) domain.Gen {
	switch a {
	case messages.AspectAvailability:
		return s.AvailabilityGen
	case messages.AspectEnrichment:
		return s.EnrichmentGen
	case messages.AspectConnect:
		return s.ConnectGen
	case messages.AspectDetailOp:
		return s.DetailOpGen
	}
	return 0
}

// SetProbeStatus records shortName's most recent scan-status outcome.
func (s *Session) SetProbeStatus(shortName string, rec ProbeStatusRecord) {
	s.probeStatusMu.Lock()
	defer s.probeStatusMu.Unlock()
	if s.ProbeStatus == nil {
		s.ProbeStatus = make(map[string]ProbeStatusRecord)
	}
	s.ProbeStatus[shortName] = rec
}

// GetProbeStatus returns shortName's most recent scan-status record, if any.
func (s *Session) GetProbeStatus(shortName string) (ProbeStatusRecord, bool) {
	s.probeStatusMu.Lock()
	defer s.probeStatusMu.Unlock()
	rec, ok := s.ProbeStatus[shortName]
	return rec, ok
}

// AllProbeStatus returns a defensive copy of every recorded scan-status
// entry, safe for the caller to range over without holding probeStatusMu.
func (s *Session) AllProbeStatus() map[string]ProbeStatusRecord {
	s.probeStatusMu.Lock()
	defer s.probeStatusMu.Unlock()
	out := make(map[string]ProbeStatusRecord, len(s.ProbeStatus))
	maps.Copy(out, s.ProbeStatus)
	return out
}

// EnrichmentTypeGenGet returns shortName's per-type Wave-2 enrichment
// counter. Zero when no enrichment has run yet for the type.
func (s *Session) EnrichmentTypeGenGet(shortName string) domain.Gen {
	s.enrichmentTypeGenMu.Lock()
	defer s.enrichmentTypeGenMu.Unlock()
	return s.EnrichmentTypeGen[shortName]
}

// EnrichmentTypeGenBump increments shortName's per-type Wave-2 counter and
// returns the new value.
func (s *Session) EnrichmentTypeGenBump(shortName string) domain.Gen {
	s.enrichmentTypeGenMu.Lock()
	defer s.enrichmentTypeGenMu.Unlock()
	s.EnrichmentTypeGen[shortName]++
	return s.EnrichmentTypeGen[shortName]
}

// ListFetchSeqNext hands out screen's next list fetch sequence. Called
// synchronously at dispatch time, never from the goroutine that runs the
// fetch: two fetches dispatched in a known order must receive their values in
// that same order for the apply point's comparison to mean anything.
func (s *Session) ListFetchSeqNext(screen domain.Gen) domain.Gen {
	s.listFetchSeqMu.Lock()
	defer s.listFetchSeqMu.Unlock()
	s.listFetchSeq[screen]++
	return s.listFetchSeq[screen]
}

// ListFetchSeqForget drops screen's counter. A screen instance is never
// reused, so once the screen is gone its entry answers nothing: no request of
// its can still land, because the screen the answer would go to is not there.
// Without this the map grows by one entry for every list screen the operator
// ever opens.
func (s *Session) ListFetchSeqForget(screen domain.Gen) {
	s.listFetchSeqMu.Lock()
	defer s.listFetchSeqMu.Unlock()
	delete(s.listFetchSeq, screen)
}

// ListFetchSeqLatest returns the value ListFetchSeqNext last handed out to
// screen, or zero when that screen has dispatched no list fetch.
func (s *Session) ListFetchSeqLatest(screen domain.Gen) domain.Gen {
	s.listFetchSeqMu.Lock()
	defer s.listFetchSeqMu.Unlock()
	return s.listFetchSeq[screen]
}

// EnrichmentTypeGenSnapshot returns a defensive copy of every per-type
// Wave-2 counter, safe for a dispatch-time snapshot (Core.CaptureDispatch)
// to carry into an async goroutine without aliasing the live map.
func (s *Session) EnrichmentTypeGenSnapshot() map[string]domain.Gen {
	s.enrichmentTypeGenMu.Lock()
	defer s.enrichmentTypeGenMu.Unlock()
	return maps.Clone(s.EnrichmentTypeGen)
}

// EnrichmentTypeGenReset replaces the per-type Wave-2 counter map wholesale
// with a fresh, empty one (global refresh / Rotate).
func (s *Session) EnrichmentTypeGenReset() {
	s.enrichmentTypeGenMu.Lock()
	defer s.enrichmentTypeGenMu.Unlock()
	s.EnrichmentTypeGen = make(map[string]domain.Gen)
}

// EnrichmentRanGet reports whether the type's Wave-2 enricher has already
// answered in this session.
func (s *Session) EnrichmentRanGet(shortName string) bool {
	s.enrichmentRanMu.Lock()
	defer s.enrichmentRanMu.Unlock()
	return s.EnrichmentRan[shortName]
}

// EnrichmentRanSet latches the type as answered, building the map when a
// partially-constructed Session left it nil.
func (s *Session) EnrichmentRanSet(shortName string) {
	s.enrichmentRanMu.Lock()
	defer s.enrichmentRanMu.Unlock()
	if s.EnrichmentRan == nil {
		s.EnrichmentRan = make(map[string]bool)
	}
	s.EnrichmentRan[shortName] = true
}

// EnrichmentRanDelete clears the type's latch so the next enrichment
// dispatch for it re-runs from scratch.
func (s *Session) EnrichmentRanDelete(shortName string) {
	s.enrichmentRanMu.Lock()
	defer s.enrichmentRanMu.Unlock()
	delete(s.EnrichmentRan, shortName)
}

// EnrichmentRanSnapshot returns a defensive copy of the latch map, safe for
// a dispatch-time snapshot to carry into an async goroutine.
func (s *Session) EnrichmentRanSnapshot() map[string]bool {
	s.enrichmentRanMu.Lock()
	defer s.enrichmentRanMu.Unlock()
	return maps.Clone(s.EnrichmentRan)
}

// EnrichmentRanReset replaces the latch map wholesale with a fresh, empty
// one (global refresh / Rotate).
func (s *Session) EnrichmentRanReset() {
	s.enrichmentRanMu.Lock()
	defer s.enrichmentRanMu.Unlock()
	s.EnrichmentRan = make(map[string]bool)
}

// SignalAnswer is what on-demand row checks answered for one row: the
// signals that are no longer marked and the codes they own.
type SignalAnswer struct {
	Signals []string
	Codes   []domain.FindingCode
}

// EnrichmentRowsReset forgets every type's uninspected rows and on-demand
// answers (global refresh / Rotate); EnrichmentRowsForget forgets one type's
// (its refresh). The two sets are one fact — which rows the last sweep did
// not answer for, and which of those were answered since — so they are only
// ever cleared together.
func (s *Session) EnrichmentRowsReset() {
	s.EnrichmentTruncatedIDs = make(map[string]map[string]string)
	s.EnrichmentMarks = make(map[string]map[string]map[string][]string)
	s.EnrichmentWarnOnlyMarks = make(map[string]map[string]bool)
	s.EnrichmentRowAnswered = make(map[string]map[string]struct{})
	s.EnrichmentSignalAnswered = make(map[string]map[string]SignalAnswer)
}

func (s *Session) EnrichmentRowsForget(rt string) {
	delete(s.EnrichmentTruncatedIDs, rt)
	delete(s.EnrichmentMarks, rt)
	delete(s.EnrichmentWarnOnlyMarks, rt)
	delete(s.EnrichmentRowAnswered, rt)
	delete(s.EnrichmentSignalAnswered, rt)
}

// Rotate rotates the session when the user switches profile or region. Every
// generation counter is bumped so that in-flight async messages tagged with
// the pre-switch gens are rejected by the handlers' gen guards; all cached
// rows, findings, and queues are cleared so the next session wires up on a
// clean slate.
//
// Callers (handleProfileSelected / handleRegionSelected) retain responsibility
// for UI shell state (header flash, view stack pop, menu availability reset)
// — this method touches only Session-owned fields.
func (s *Session) Rotate() {
	s.beginPair()
	s.RelatedCache.Clear()
	s.FilteredRows.Clear()
	s.AvailabilityGen.Bump()
	s.EnrichmentGen.Bump()
	s.ConnectGen.Bump()
	s.DetailOpGen.Bump()
	s.DetailOpKey, s.DetailOpPass, s.DetailOpPlaces, s.RelatedAnswered = "", 0, nil, nil
	s.PendingDetailRefresh = make(map[string]domain.Gen)
	s.DetailEnrichDone = make(map[string]bool)

	if s.Clients != nil {
		s.PrevClients, s.Clients = s.Clients, nil
	}

	// Session-identity / rollback-latch / fetch-latch fields. Profile/Region/
	// PreSuppliedClients/Command/NoCache are deliberately NOT cleared
	// — the caller (handleProfileSelected / handleRegionSelected) is responsible
	// for setting Profile/Region to the new target, and for capturing rollback
	// state via local vars BEFORE Rotate (so the rapid A→B→C case keeps A as
	// the rollback target).
	// Drop the old pair's Store atomically, under the same lock
	// EnsureCacheStore uses, so a concurrent EnsureCacheStore call cannot
	// observe a torn state (old Store with a stale/zeroed pair stamp, or
	// vice versa). The new pair's Store is re-obtained via a fresh
	// cache.LoadDirIn call dispatched by the pair-switch handler
	// (TaskKindLoadAvailCache), never carried over from the old pair.
	s.pairMu.Lock()
	s.CacheStore = nil
	s.cacheStoreProfile = ""
	s.cacheStoreRegion = ""
	s.pairMu.Unlock()

	s.typeSaveGenMu.Lock()
	s.typeSaveGen = nil
	s.typeSaveGenMu.Unlock()

	s.Identity = nil
	s.IdentityFetching = false
	s.PendingRefresh = false
	s.HasPrevState = false
	s.PrevProfile = ""
	s.PrevRegion = ""

	s.EnrichQueue = nil
	s.AvailQueue = nil
	s.AvailChecked = 0
	s.AvailTotal = 0
	s.AvailSweepPending = false
	s.EnrichChecked = 0
	s.EnrichTotal = 0
	s.RowStore.Clear()
	s.EnrichmentRanReset()
	s.ScanHealthLogged = make(map[string]bool)
	s.EnrichmentTypeGenReset()
	s.EnrichmentRowsReset()
	// EnrichSweepMembers/EnrichListOpenPending: a prior profile/region's
	// in-flight sweep-window/list-open bookkeeping must not leak into the
	// next pair's scan — same rationale as EnrichmentRan/EnrichmentTypeGen
	// just above.
	s.EnrichSweepMembers = nil
	s.EnrichListOpenPending = nil

	// ProbeStatus: a prior profile/region's scan-status records must not
	// leak into the next pair's scan — same rationale as the
	// EnrichmentRan/EnrichmentTypeGen resets just above.
	s.probeStatusMu.Lock()
	s.ProbeStatus = nil
	s.probeStatusMu.Unlock()

	// DetailDocCache: same rationale — SFN/CFN detail documents fetched in
	// the previous account cannot leak into the next.
	s.DetailDocCache = &awsclient.DetailDocCache{}

	// Fresh stores, so what the prior account or region cached cannot leak
	// into the next.
	s.resetClientStores()
}

// AcceptTypeSave reports whether a save carrying observation generation gen
// for shortName may be written, and records it when it may. A save frozen at
// an older generation than one already written for the same type describes a
// row set the file has since moved past, so writing it would undo a newer
// observation with an older one — the shape a sweep's frozen snapshot has
// against a foreground save that landed while it was queued.
//
// gen == 0 means the caller has no observation generation to offer (a
// hand-built save); it is accepted without moving the recorded generation.
func (s *Session) AcceptTypeSave(shortName string, gen domain.Gen) bool {
	if gen == 0 {
		return true
	}
	s.typeSaveGenMu.Lock()
	defer s.typeSaveGenMu.Unlock()
	if s.typeSaveGen == nil {
		s.typeSaveGen = make(map[string]domain.Gen)
	}
	if written, ok := s.typeSaveGen[shortName]; ok && gen < written {
		return false
	}
	s.typeSaveGen[shortName] = gen
	return true
}
