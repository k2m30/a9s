// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package runtime

// handlers_availability.go — app-core availability + Wave-2 enrichment handlers.
//
// These are (c *Core) handlers reading session state via c.session; view
// updates are returned as []UIIntent and async probe dispatch as
// []TaskRequest.

import (
	"maps"
	"slices"
	"time"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/cache"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/logging"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// handleAvailabilityCacheLoaded applies cached entries to the main menu and
// starts background availability checks.
func (c *Core) handleAvailabilityCacheLoaded(msg messages.AvailabilityCacheLoaded) ([]UIIntent, []TaskRequest) {
	// A load carries the pair it read. A result for a pair the operator
	// has since left is discarded whole — counts, issue badges and seeded
	// rows alike — rather than describing one account with another's answer.
	// The comparison is unconditional because the session pair is always
	// resolved by the time a stamped load exists: LoadAvailabilityCache
	// stamps the region it resolved (Session.ResolvePair) before it reads a
	// directory, so the pre-connect load answers for a pair the session
	// already carries and any other pair is a stale answer.
	if msg.Profile != "" && msg.Region != "" {
		if profile, region := c.session.CurrentPair(); profile != msg.Profile || region != msg.Region {
			logging.L().Warn("cache load discarded", "loaded_pair", msg.Profile+"--"+msg.Region, "current_pair", profile+"--"+region)
			return nil, nil
		}
	}

	canonKey := func(k string) string {
		if td := resource.FindResourceType(k); td != nil {
			return td.ShortName
		}
		return k
	}
	canonIntMap := func(src map[string]int) map[string]int {
		dst := make(map[string]int, len(src))
		for k, v := range src {
			dst[canonKey(k)] = v
		}
		return dst
	}
	canonBoolMap := func(src map[string]bool) map[string]bool {
		dst := make(map[string]bool, len(src))
		for k, v := range src {
			dst[canonKey(k)] = v
		}
		return dst
	}
	entries := canonIntMap(msg.Entries)
	truncated := canonBoolMap(msg.Truncated)
	issueCounts := canonIntMap(msg.IssueCounts)
	issueTruncated := canonBoolMap(msg.IssueTruncated)
	issueKnown := canonBoolMap(msg.IssueKnown)

	var intents []UIIntent

	// Origin="cache" — seeded from disk, not yet re-verified this
	// session (handleAvailabilityChecked flips it to "verified" once the
	// matching live probe result lands).
	for shortName, count := range entries {
		intents = append(intents, PatchMenuAvailability{
			ResourceType: shortName,
			Count:        count,
			Truncated:    truncated[shortName],
			Origin:       OriginCache,
		})
	}

	// Seed RowStore with the disk-cached rows for every
	// known type so a cold list-open renders real cells instantly
	// (Loading=false, Refreshing=true) instead of the empty Loading shell —
	// mirrors Count/Truncated already being applied to the menu above.
	//
	// Prefers real per-row data from the current pair's disk Store (all pages
	// persisted, not just the first) when available. Falls back to
	// Count-many placeholder rows (ID-only, no Fields) when the Store has no
	// row data for a type that nonetheless carries a known count — this keeps
	// the seeded-list contract (Loading=false) intact even for callers that
	// deliver a counts-only AvailabilityCacheLoaded event without a populated
	// on-disk per-type file (e.g. a synthetic counts projection).
	//
	// A seed never outranks an observation already in hand: any type this
	// session has fully observed — from disk, from a probe, or from a live
	// fetch, with rows or verified empty — is left alone, so a load that
	// loses the race to a live answer cannot regress it. A
	// Partial-only entry (a by-ID drill) is not a full observation and is
	// still seeded over.
	if len(entries) > 0 {
		rowsByType := make(map[string][]cache.Row, len(entries))
		_ = c.ReadCacheStore(func(store *cache.Store) error {
			if store == nil {
				return nil
			}
			for shortName := range entries {
				if tf, ok := store.Type(shortName); ok && len(tf.Rows) > 0 {
					rowsByType[shortName] = tf.Rows
				}
			}
			return nil
		})
		for shortName, count := range entries {
			if gen, partial := c.session.RowStore.SnapshotMeta(shortName); gen != 0 && !partial {
				continue
			}
			var realRows []resource.Resource
			if cr, ok := rowsByType[shortName]; ok {
				realRows = rowsFromCacheRows(shortName, cr)
				// The rows come back with the mark the last sweep left on
				// them: a row that sweep could not inspect is still not
				// inspected, and its detail says so until a sweep this
				// session answers for the type.
				if uninspected, warnOnly := uninspectedFromCacheRows(cr); len(uninspected) > 0 {
					c.session.EnrichmentTruncatedIDs[shortName] = uninspected
					c.session.EnrichmentWarnOnlyMarks[shortName] = warnOnly
				}
			}
			// Only real per-type disk row data
			// feeds RowStore's rows-carrying Observe (OriginDisk — a later live
			// probe/fetch result is never regressed by a race-losing disk seed).
			// A type with no real disk rows (placeholder-only fallback) is a
			// counts-only observation: it must never fabricate Rows, so it
			// feeds ObserveCount instead of Observe.
			switch {
			case len(realRows) > 0:
				c.ObserveRows(shortName, realRows, &resource.PaginationMeta{IsTruncated: truncated[shortName]}, session.OriginDisk, false)
				// ObserveRows/Observe sets TotalCount=len(rows) unconditionally, which
				// silently drops a count exceeding the seeded row page (e.g. a
				// 55-row disk count with only 50 real rows on disk) — the first list
				// frame would then show 50+ instead of 55+. ObserveCountRows'
				// counts-only write (rowstore.go's ObserveCount doc comment)
				// restores the wider count without touching Rows.
				if count > len(realRows) {
					c.ObserveCountRows(shortName, count)
				}
			case count == 0 && !truncated[shortName]:
				// An exact zero is an observation, not an absence of one: the
				// type's population WAS learned, and it was none. Seeding it
				// as an observed-empty row set is what lets the list render an
				// empty, stale-marked screen instead of an unknown placeholder
				// that never resolves until the sweep arrives.
				c.ObserveRows(shortName, []resource.Resource{}, &resource.PaginationMeta{IsTruncated: false}, session.OriginDisk, false)
			default:
				c.ObserveCountRows(shortName, count)
			}
		}
	}

	if len(issueKnown) > 0 {
		intents = append(intents, PatchMenuIssueBatch{
			Counts:    issueCounts,
			Truncated: issueTruncated,
			Known:     issueKnown,
			Origin:    OriginCache,
		})
	}

	// Everything cached is re-verified on sight, including on a re-entry
	// into a pair this session already swept — the account moved on while the
	// operator was looking at the other one. The swept memo is therefore not
	// a reason to skip; it exists only so a duplicate delivery cannot re-run
	// one sweep's completion (see handleAvailabilityChecked), and the fresh
	// start below clears it for the sweep it is about to begin.
	allNames := resource.AllShortNames()

	var tasks []TaskRequest
	switch {
	case c.session.AvailTotal > 0:
		// A sweep for this pair is already under way: an earlier
		// AvailabilityCacheLoaded already built AvailQueue (messages.
		// AvailabilityCacheLoaded carries no Gen, so both the pre-connect
		// disk-cache seed and handleClientsReadySuccess's own unconditional
		// TaskKindLoadAvailCache dispatch land here for the same pair before
		// PairSwept goes true). Rebuilding AvailQueue/AvailChecked/AvailTotal
		// here would restart the sweep on top of probes already in flight,
		// double-dispatching every type and re-running this handler's
		// completion bookkeeping once per rebuild — report the current, real
		// progress instead. ClearPairSwept (manual full-menu refresh) resets
		// AvailTotal to 0 alongside the swept memo specifically so that
		// restart still reaches the fresh-start case below.
		intents = append(intents, PatchMenuCheckProgress{Checked: c.session.AvailChecked, Total: c.session.AvailTotal})
	default:
		c.session.ClearPairSwept()
		c.session.AvailQueue = allNames
		c.session.AvailChecked = 0
		c.session.AvailTotal = len(allNames)
		c.session.ScanHealthLogged = make(map[string]bool)

		intents = append(intents, PatchMenuCheckProgress{Checked: 0, Total: c.session.AvailTotal})

		// The disk-cache load races ahead of the AWS connect on startup by
		// design (Init fires both concurrently via tea.Batch for
		// instant-paint) — it routinely wins, since local disk I/O
		// finishes long before a network connect settles. Dispatching probe
		// tasks while Clients is still nil would run every one of them
		// against a nil transport and fail hard ("AWS clients not
		// initialized"), permanently losing that probe for the session
		// instead of actually checking availability. Latch AvailSweepPending
		// instead; the next successful
		// HandleClientsReady drains the first batch once a real transport
		// exists.
		if c.session.Clients != nil {
			tasks = append(tasks, c.fireNextAvailabilityProbes(4)...)
		} else {
			c.session.AvailSweepPending = true
		}
	}

	// Deferred -c navigation: consume the one-shot -c navigation armed by
	// handleClientsReadySuccess on the live path, now that the
	// RowStore seed above has landed — dispatching it any
	// earlier (e.g. alongside TaskKindLoadAvailCache) would race the seed,
	// since the adapter runs task cmds concurrently via tea.Batch.
	if c.session.CommandArmed {
		tasks = append(tasks, emitNavigateForCommand(c.session.PendingCommand))
		c.session.CommandArmed = false
		c.session.PendingCommand = ""
	}

	return intents, tasks
}

// fireNextAvailabilityProbes pops up to n resource types off AvailQueue and
// returns one TaskKindProbeAvailability TaskRequest per type. Callers MUST
// hold c.session.Clients != nil before calling — this only shrinks the
// queue and builds tasks, it does not itself check readiness (see
// handleAvailabilityCacheLoaded's AvailSweepPending gate and
// handleClientsReadySuccess's drain for the two call sites and their
// respective readiness checks).
func (c *Core) fireNextAvailabilityProbes(n int) []TaskRequest {
	var tasks []TaskRequest
	for i := 0; i < n && len(c.session.AvailQueue) > 0; i++ {
		shortName := c.session.AvailQueue[0]
		c.session.AvailQueue = c.session.AvailQueue[1:]
		tasks = append(tasks, TaskRequest{Key: TaskKey{Kind: TaskKindProbeAvailability, Scope: shortName}})
	}
	return tasks
}

// handleAvailabilityPrefetched applies synchronously-prefetched counts to the
// main menu.  Used in no-cache + pre-supplied-clients mode so counts appear
// immediately without background probes.
func (c *Core) handleAvailabilityPrefetched(msg messages.AvailabilityPrefetched) ([]UIIntent, []TaskRequest) {
	var intents []UIIntent

	for shortName, count := range msg.Entries {
		intents = append(intents, PatchMenuAvailability{
			ResourceType: shortName,
			Count:        count,
			Truncated:    msg.Truncated[shortName],
			// A prefetch is a synchronous LIVE count (demo /
			// no-cache mode), not a disk-cache seed — origin is "verified"
			// from the moment it lands, no separate probe confirms it.
			Origin: OriginVerified,
		})
	}
	intents = append(intents, PatchMenuCheckProgress{Checked: 0, Total: 0}) // signal "done"

	// Retain prefetch resources for Wave-2 enrichment. Fetcher-emitted rows
	// already carry Findings, and ObserveRows below is this write's only
	// destination. A synchronous prefetch is a live, full result —
	// OriginFetch, wholesale replace.
	for rt, resources := range msg.Resources {
		pageMeta := msg.Pagination[rt]
		if pageMeta == nil {
			pageMeta = &resource.PaginationMeta{IsTruncated: msg.Truncated[rt]}
		}
		c.ObserveFetchResult(rt, resource.FetchResult{Resources: resources, Pagination: pageMeta}, msg.Errs[rt], session.OriginFetch, false)
		issues, lowerBound := c.issueBadge(resource.CanonicalShortName(rt))
		intents = append(intents, PatchMenu{ResourceType: rt, Issues: issues, Truncated: lowerBound})
	}

	enrichIntents, enrichTasks := c.startEnrichment()
	intents = append(intents, enrichIntents...)

	_, region := c.session.CurrentPair()
	if msg.PrefetchErr != nil {
		intents = append(intents, FlashIntent{
			Text:    failureLine(failureSubject{work: subjectAvailability}, msg.PrefetchErr, region),
			IsError: true,
		})
	}
	// Partial failures (rows present) go to the `!` error log only — the
	// rows already render with their degraded-state findings; a blocking
	// banner would double-shout what the list is honestly showing.
	if msg.PrefetchSoftErr != nil {
		intents = append(intents, FlashIntent{
			Text:    failureLine(failureSubject{work: subjectAvailability}, msg.PrefetchSoftErr, region),
			IsError: true,
			LogOnly: true,
		})
	}

	return intents, enrichTasks
}

// handleAvailabilityChecked processes a single resource type's probe result.
func (c *Core) handleAvailabilityChecked(msg messages.AvailabilityChecked) ([]UIIntent, []TaskRequest) {
	c.session.AvailChecked++

	// One name for this result everywhere below. A probe may be delivered
	// under a registry alias ("rds") or under the canonical short name
	// ("dbi"); keying the per-sweep scan-health guard, the probe-status
	// record and the emitted intents on the raw string would make the same
	// type two entries and let a redundant delivery re-flash its banner.
	canon := resource.CanonicalShortName(msg.ResourceType)

	// Record this probe's scan status regardless of outcome — a
	// hard-failed probe still needs to be visible via Core.ScanStatus.
	outcome, errClass := availabilityOutcome(c, canon, len(msg.Resources) > 0, msg.Truncated || msg.RowsMissing, msg.Err)
	// This probe IS the new Wave-1 baseline: aggregate == baseline.
	c.setProbeStatus(canon, outcome, msg.Duration, errClass, time.Now(), outcome, msg.Duration, errClass, false)

	var intents []UIIntent
	var tasks []TaskRequest
	raisedBanner := false

	// The row says why it has no fresh answer. A partial result is not a
	// refusal — its rows are on screen — so only a hard failure marks the row,
	// and any other outcome clears a mark an earlier sweep left.
	cause := ""
	if outcome == ProbeFailed {
		cause = errClass
	}
	intents = append(intents, PatchMenuProbeCause{ResourceType: canon, Cause: cause})

	if msg.Err == nil || len(msg.Resources) > 0 {
		intents = append(intents, PatchMenuAvailability{
			ResourceType: canon,
			Count:        msg.Count,
			Truncated:    msg.Truncated || msg.RowsMissing,
			// A live AvailabilityChecked result confirms this type
			// this session — origin flips from "cache" (or unset) to
			// "verified" regardless of whether the exactness guard in
			// applyIntents' PatchMenuAvailability case ends up keeping the
			// prior Count/Truncated.
			Origin: OriginVerified,
		})

		// Retain probe resources for Wave-2 enrichment. Fetcher-emitted rows
		// already carry Findings.
		// This bare Wave-1 probe result carries no Wave-2 data of its
		// own — if a prior Wave-2 enrichment pass this session already wrote
		// Findings/Fields onto the type's previous in-memory rows, a plain
		// overwrite here would blank them until the next enrichment sweep
		// completes (a visible mid-session blink). Carry
		// forward the previous rows' Wave-2-sourced Findings and this type's
		// registered enricher Fields keys per matching resource ID first.
		// The "previous rows" read is RowStore's own current snapshot for
		// canonType — the Wave-2-carried result
		// IS this probe's final row state, and ObserveRows below is its only
		// write destination.
		previous, _ := c.ProbeResources(canon)
		freshResources := carryWave2ForResources(previous, msg.Resources, issueEnricherFieldKeysFor(canon))
		c.ObserveFetchResult(canon, resource.FetchResult{Resources: freshResources, Pagination: &resource.PaginationMeta{IsTruncated: msg.Truncated, RowsMissing: msg.RowsMissing}}, msg.Err, session.OriginProbe, false)
		issues, lowerBound := c.issueBadge(canon)
		intents = append(intents, PatchMenu{ResourceType: canon, Issues: issues, Truncated: lowerBound})
	}

	// Surface probe failures. A soft failure records into the `!` error log
	// without a blocking banner; any other row-less failure banners.
	//
	// Exactly one scan-health entry per type per sweep.
	// c.session.ScanHealthLogged (cleared at sweep start and by Rotate())
	// guards against a type's AvailabilityChecked message being delivered
	// more than once within the same sweep — a double-delivery path
	// elsewhere in dispatch — re-adding the entry or re-flashing the
	// banner on the redundant delivery. Both branches below emit one
	// FlashIntent and the entry is made where that intent is applied, so
	// gating the emission on the guard gates the entry too.
	if msg.Err != nil && !c.session.ScanHealthLogged[canon] {
		if c.session.ScanHealthLogged == nil {
			c.session.ScanHealthLogged = make(map[string]bool)
		}
		c.session.ScanHealthLogged[canon] = true
		logging.L().Warn("scan probe failed", "type", canon, "outcome", string(outcome), "detail", errClass)

		_, region := c.session.CurrentPair()
		line := failureLine(failureSubject{work: subjectAvailability, typ: canon}, msg.Err, region)
		if softFailure(msg.Err, len(msg.Resources) > 0) {
			intents = append(intents, FlashIntent{Text: line, IsError: true, LogOnly: true})
		} else {
			intents = append(intents, FlashIntent{Text: line, IsError: true})
			raisedBanner = true
		}
	}

	intents = append(intents, PatchMenuCheckProgress{
		Checked: c.session.AvailChecked,
		Total:   c.session.AvailTotal,
	})

	if len(c.session.AvailQueue) > 0 {
		next := c.session.AvailQueue[0]
		c.session.AvailQueue = c.session.AvailQueue[1:]
		tasks = append(tasks, TaskRequest{Key: TaskKey{Kind: TaskKindProbeAvailability, Scope: next}})
		return intents, tasks
	}

	// Queue is drained but other probes may still be in flight.
	if c.session.AvailChecked < c.session.AvailTotal {
		return intents, tasks
	}

	// Completion latch: once this pair's sweep has already been marked
	// swept, a further AvailabilityChecked delivery reaching this point (a
	// redelivered/duplicate probe result pushing AvailChecked to or past
	// AvailTotal again) must not re-run completion. MarkPairSwept itself is
	// idempotent, but startEnrichment below rebuilds EnrichQueue and bumps
	// EnrichmentGen unconditionally, discarding whatever Wave-2 probes the
	// first completion already dispatched.
	if c.session.PairSwept() {
		return intents, tasks
	}

	// All checks done — clear progress indicator and save cache. The clear is
	// for the sweep's own progress message; when this last probe is the one
	// that failed, its banner is three intents old and would never reach the
	// screen.
	intents = append(intents, PatchMenuCheckProgress{Checked: 0, Total: 0}) // 0,0 = done
	if !raisedBanner {
		intents = append(intents, ClearFlash{})
	}

	// The current profile/region pair's Wave-1 sweep has now genuinely
	// completed (not just interrupted by a mid-sweep pair switch) — latch it
	// so a duplicate delivery cannot re-run this completion (see
	// Session.PairSwept's doc comment). Guarded on a non-empty sweep so a
	// stray zero-total call can never trivially mark a pair swept.
	if c.session.AvailTotal > 0 {
		c.session.MarkPairSwept()
	}

	// Dispatch-time payload freeze: snapshot RowStore NOW, before a later
	// mutation (e.g. a subsequent handleEnrichmentChecked's
	// applyEnrichment/FieldUpdates AmendRows fold for a type already in this
	// snapshot) could change it out from under an already-dispatched save —
	// snapshotRowStoreForSave's SnapshotAll call captures a defensive,
	// by-construction-isolated copy at THIS instant (see SaveCachePayload's
	// doc comment for why dispatch-time capture is required here). This is
	// the Wave-1 sweep-completion save, so no type is Wave-2-answered:
	// the executor carries forward on-disk Wave-2 data these bare rows
	// themselves lack instead of letting them clobber it.
	tasks = append(tasks, TaskRequest{
		Key:     TaskKey{Kind: TaskKindSaveCache},
		Payload: c.snapshotRowStoreForSave(nil),
	})

	enrichIntents, enrichTasks := c.startEnrichment()
	intents = append(intents, enrichIntents...)
	tasks = append(tasks, enrichTasks...)

	return intents, tasks
}

// enrichDispatchWindow caps the number of TaskKindProbeEnrich tasks
// startEnrichment dispatches in its initial batch; the remainder stays queued
// in session.EnrichQueue and is drained one type per EnrichmentChecked
// completion (see the refill branch in handleEnrichmentChecked). This is
// deliberately its own constant rather than a reference to
// runtime.MaxConcurrentProbes (core/runtime/related.go) — that constant caps
// the unrelated related-checker fan-out and the two are allowed to diverge.
const enrichDispatchWindow = 4

// startEnrichment builds the enrichment queue and returns the initial batch of
// probe tasks.  Called from handleAvailabilityPrefetched and
// handleAvailabilityChecked once wave-1 resources are retained.
func (c *Core) startEnrichment() ([]UIIntent, []TaskRequest) {
	c.session.EnrichQueue = c.BuildEnrichQueue()
	if len(c.session.EnrichQueue) == 0 {
		return nil, nil
	}
	c.session.EnrichmentGen++
	c.session.EnrichChecked = 0
	c.session.EnrichTotal = len(c.session.EnrichQueue)
	// Rebuilt fresh (not appended) every sweep start: a new sweep must not
	// inherit a prior, still-in-flight sweep's membership/pending state (the
	// per-type EnrichmentGen bump below already makes an old sweep's own
	// completions stale via the TypeGen guard in handleEnrichmentChecked, but
	// this set must independently start clean too — see startEnrichment's
	// package doc for the dispatch table this participates in).
	c.session.EnrichSweepMembers = make(map[string]bool, enrichDispatchWindow)
	c.session.EnrichListOpenPending = make(map[string]bool)

	var intents []UIIntent
	intents = append(intents, PatchMenuEnrichProgress{Checked: 0, Total: c.session.EnrichTotal})

	var tasks []TaskRequest
	for len(c.session.EnrichQueue) > 0 && len(tasks) < enrichDispatchWindow {
		name := c.session.EnrichQueue[0]
		c.session.EnrichQueue = c.session.EnrichQueue[1:]

		// Rerun-start bookkeeping: bump type gen and wipe the stale ran flag
		// so the eventual EnrichmentChecked result's staleness guard and
		// EnrichmentRan bookkeeping are correct for THIS run. Deliberately
		// does NOT strip the type's existing Wave-2 findings here
		// (stale-until-replaced, not blank-until-replaced, like internal/tui's
		// Ctrl+R handleRefresh path). Merely queuing a
		// fresh enrichment probe must not blank a row's visible glyph before
		// the fresh result actually lands; applyEnrichment (called from
		// handleEnrichmentChecked once the result arrives) already
		// strips-then-reapplies Wave-2 findings from the fresh map, which
		// naturally clears a genuinely-healed row and replaces a still-broken
		// one — no separate eager clear is needed to reach that end state.
		c.session.EnrichmentTypeGenBump(name)
		c.session.EnrichmentRanDelete(name)
		c.session.EnrichSweepMembers[name] = true

		tasks = append(tasks, c.sweepTask(name, nil))
	}
	return intents, tasks
}

// refillEnrichSweep dispatches the next queued type to keep the sweep's
// dispatch window full, returning at most one TaskRequest.
//
// A popped queue entry that already has an outstanding list-open probe
// (session.EnrichListOpenPending, set by HandleResourcesLoaded's list-open
// branch) is silently absorbed into session.EnrichSweepMembers instead of
// being redispatched — that list-open probe's own eventual completion will
// drive this sweep's refill/EnrichChecked bookkeeping in its place, rather
// than this call physically dispatching the SAME resource type a second
// time (a list-open probe racing a queued sweep entry must never be
// dispatched twice). The loop keeps popping past any number
// of such already-covered entries until it finds one to actually dispatch,
// or the queue drains empty.
func (c *Core) refillEnrichSweep() []TaskRequest {
	for len(c.session.EnrichQueue) > 0 {
		next := c.session.EnrichQueue[0]
		c.session.EnrichQueue = c.session.EnrichQueue[1:]

		if c.session.EnrichListOpenPending[next] {
			delete(c.session.EnrichListOpenPending, next)
			c.session.EnrichSweepMembers[next] = true
			continue
		}

		c.session.EnrichmentTypeGenBump(next)
		c.session.EnrichmentRanDelete(next)
		c.session.EnrichSweepMembers[next] = true

		return []TaskRequest{c.sweepTask(next, nil)}
	}
	return nil
}

// removeEnrichQueuedType removes name from the pending sweep queue, preserving
// the remaining order. It is used when an independently dispatched list-open
// enrichment completion has already covered a type that the active sweep had
// not reached yet.
func (c *Core) removeEnrichQueuedType(name string) bool {
	for i, queued := range c.session.EnrichQueue {
		if queued != name {
			continue
		}
		copy(c.session.EnrichQueue[i:], c.session.EnrichQueue[i+1:])
		c.session.EnrichQueue = c.session.EnrichQueue[:len(c.session.EnrichQueue)-1]
		return true
	}
	return false
}

func (c *Core) finishEnrichmentSweepIfDone(intents []UIIntent, tasks []TaskRequest, refillTasks []TaskRequest) ([]UIIntent, []TaskRequest) {
	// All enrichment done — clear progress, save cache. RowStore retains its
	// rows for the session (see RowStore.Amend's doc comment), so there is
	// nothing to free here.
	//
	// Gated on len(refillTasks)==0 rather than re-reading EnrichQueue: the
	// slot-freeing step above (refillEnrichSweep) already drained the queue as
	// far as this completion's refill can take it, computed up front so a
	// stale-payload completion can still return its refill task (see the TypeGen guard in handleEnrichmentChecked).
	if len(refillTasks) == 0 && c.session.EnrichChecked >= c.session.EnrichTotal {
		intents = append(intents, PatchMenuEnrichProgress{Checked: 0, Total: 0})
		// Dispatch-time payload freeze: SnapshotAll captures a defensive,
		// by-construction-isolated copy (see RowStore.SnapshotAll's doc
		// comment) at THIS dispatch instant, immune to any later Amend the live
		// store still accepts for this type. On the normal completion path this
		// carries the final Wave-2-enriched findings applyEnrichment folded onto
		// retained rows. On a stale progress-only completion, it persists the
		// latest currently retained rows; any newer rerun completion will save
		// again when it lands.
		// Wave2Answered: the types this sweep's enrichment actually
		// answered for supersede their carried Wave-2 data wholesale, so a
		// healed or resolved issue clears; a type whose probe failed is
		// absent from the set and keeps what the file already knows.
		saveSnapshot := c.snapshotRowStoreForSave(c.session.EnrichmentRanSnapshot())
		tasks = append(tasks, TaskRequest{
			Key:     TaskKey{Kind: TaskKindSaveCache},
			Payload: saveSnapshot,
		})
	}
	return intents, tasks
}

// withoutReplacedRows is the one guard on a sweep's answer: a handed row the
// store now holds with other fields was replaced by a later load after the
// enricher judged it, so the answer is none for that row. It leaves the
// handed set and every per-row map, and the row keeps its state until a sweep
// of the row the store holds answers. allReplaced reports a result every
// handed row of which was replaced: it answers nothing, so the type is not
// answered by it and the sweep of the new rows is the one that answers.
func (c *Core) withoutReplacedRows(msg messages.EnrichmentChecked) (_ messages.EnrichmentChecked, allReplaced bool) {
	if msg.Judged == nil {
		return msg, false
	}
	rows, _ := c.ProbeResources(msg.ResourceType)
	var replaced []string
	for _, r := range rows {
		if judged, handed := msg.Judged[r.ID]; handed && judged != judgedAs(r) {
			replaced = append(replaced, r.ID)
		}
	}
	if len(replaced) == 0 {
		return msg, false
	}
	findings, details, updates := maps.Clone(msg.Findings), maps.Clone(msg.AttentionDetails), maps.Clone(msg.FieldUpdates)
	truncated, marks, answered := maps.Clone(msg.TruncatedIDs), maps.Clone(msg.Marks), maps.Clone(msg.Answered)
	for _, id := range replaced {
		delete(findings, id)
		delete(details, id)
		delete(updates, id)
		delete(truncated, id)
		delete(marks, id)
		delete(answered, id)
	}
	msg.Findings, msg.AttentionDetails, msg.FieldUpdates = findings, details, updates
	msg.TruncatedIDs, msg.Marks, msg.Answered = truncated, marks, answered
	msg.Handed = slices.DeleteFunc(slices.Clone(msg.Handed), func(id string) bool { return slices.Contains(replaced, id) })
	return msg, len(msg.Handed) == 0
}

// foldSessionMarks folds a sweep result's marks over the session's three
// per-row mark maps. The rows the result was handed take its entries,
// present or absent. Every other stored entry survives only while its row is
// still a row of the type, held by the row store: a row gone from AWS is
// handed to no later sweep, so nothing else would ever take its mark away. A
// nil Handed replaces the maps.
func (c *Core) foldSessionMarks(msg messages.EnrichmentChecked) {
	rt := msg.ResourceType
	var keep map[string]bool
	if msg.Handed != nil {
		rows, _ := c.ProbeResources(rt)
		keep = make(map[string]bool, len(rows))
		for _, r := range rows {
			keep[r.ID] = true
		}
		for _, id := range msg.Handed {
			delete(keep, id)
		}
	}
	if c.session.EnrichmentTruncatedIDs == nil {
		c.session.EnrichmentTruncatedIDs = make(map[string]map[string]string)
	}
	if c.session.EnrichmentMarks == nil {
		c.session.EnrichmentMarks = make(map[string]map[string]map[string]string)
	}
	if c.session.EnrichmentWarnOnlyMarks == nil {
		c.session.EnrichmentWarnOnlyMarks = make(map[string]map[string]bool)
	}
	c.session.EnrichmentTruncatedIDs[rt] = foldKept(c.session.EnrichmentTruncatedIDs[rt], msg.TruncatedIDs, keep)
	c.session.EnrichmentMarks[rt] = foldKept(c.session.EnrichmentMarks[rt], msg.Marks, keep)
	c.session.EnrichmentWarnOnlyMarks[rt] = foldKept(c.session.EnrichmentWarnOnlyMarks[rt], warnOnlyMarks(rt, msg.TruncatedIDs, msg.Marks), keep)
}

// foldKept is result over the stored entries of the rows in keep; a nil keep
// keeps none.
func foldKept[V any](stored, result map[string]V, keep map[string]bool) map[string]V {
	if keep == nil {
		return result
	}
	out := make(map[string]V, len(result))
	for id, v := range stored {
		if keep[id] {
			out[id] = v
		}
	}
	maps.Copy(out, result)
	return out
}

// enrichFailure is the operator's line for an enrichment call that failed,
// nil when it did not. Both the sweep and the on-demand row check show it,
// whatever else the call answered: a mark names the refused check, only the
// error says why.
func (c *Core) enrichFailure(typeName string, err error) []UIIntent {
	if err == nil {
		return nil
	}
	_, region := c.session.CurrentPair()
	return []UIIntent{FlashIntent{Text: failureLine(failureSubject{work: subjectBackgroundCheck, typ: typeName}, err, region), IsError: true}}
}

// handleEnrichmentChecked processes a single Wave-2 enrichment result.
func (c *Core) handleEnrichmentChecked(msg messages.EnrichmentChecked) ([]UIIntent, []TaskRequest) {
	originalType := msg.ResourceType
	if td := resource.FindResourceType(msg.ResourceType); td != nil {
		msg.ResourceType = td.ShortName
	}
	payloadStale := msg.TypeGen != 0 && msg.TypeGen != c.session.EnrichmentTypeGenGet(msg.ResourceType)

	// Sweep-slot freeing is split from payload staleness: a sweep member's
	// slot frees up — and the queue refills — the
	// moment ITS completion arrives, even when the TypeGen guard below goes
	// on to discard the payload itself (a rerun bumped the type's gen while
	// its sweep probe was still in flight). Skipping this refill on a stale
	// completion would strand the rest of EnrichQueue on every such rerun.
	// A non-member completion (e.g. a list-open probe) never steals a
	// refill slot; when its own current
	// payload covers a type still sitting in EnrichQueue, it removes exactly
	// that queued entry and advances progress so the later refill cannot
	// dispatch the same type a second time.
	isSweepMember := c.session.EnrichSweepMembers[msg.ResourceType]
	var refillTasks []TaskRequest
	sweepProgressAdvanced := false
	if isSweepMember {
		delete(c.session.EnrichSweepMembers, msg.ResourceType)
		c.session.EnrichChecked++
		sweepProgressAdvanced = true
		refillTasks = c.refillEnrichSweep()
	} else {
		delete(c.session.EnrichListOpenPending, msg.ResourceType)
		if !payloadStale && c.removeEnrichQueuedType(msg.ResourceType) {
			c.session.EnrichChecked++
			sweepProgressAdvanced = true
		}
	}

	// Per-type generation guard — discards a stale PAYLOAD only; the sweep
	// slot/progress above has already been freed (and refilled) regardless of
	// this check. When a stale sweep-member completion is the last outstanding
	// item, still emit progress/all-done bookkeeping so the sweep cannot strand
	// the menu in "Enriching N/N-1".
	if payloadStale {
		var intents []UIIntent
		tasks := refillTasks
		if sweepProgressAdvanced {
			intents = append(intents, PatchMenuEnrichProgress{
				Checked: c.session.EnrichChecked,
				Total:   c.session.EnrichTotal,
			})
			return c.finishEnrichmentSweepIfDone(intents, tasks, refillTasks)
		}
		return nil, tasks
	}

	// Fold this Wave-2 result onto the type's Wave-1
	// BASELINE (AvailOutcome/AvailDuration/AvailErr), never onto the
	// previous record's aggregate — folding onto the aggregate would
	// re-accumulate Duration and keep a stale partial/Err across repeated
	// enrichment reruns (list-open / Ctrl+R ProbeEnrich without a fresh
	// AvailabilityChecked). Duration is baseline + THIS enrichment probe's
	// wall time only; Err is re-classified only when this probe itself
	// errored, otherwise the baseline's own classification is kept. The
	// baseline fields themselves pass through unchanged, so a later rerun
	// folds from the same Wave-1 observation, not from this rerun's result.
	// An answer for nobody is not a verdict that this type is clean, so
	// nothing it touches may be treated as a Wave-2 answer — the rows keep the
	// findings they are rendering, the type stays out of this sweep's
	// authoritative save, and the menu badge stands until a probe actually
	// answers (a marked, stale answer beats a confidently wrong clean one).
	msg, allReplaced := c.withoutReplacedRows(msg)
	nobody := allReplaced || answeredNobody(awsclient.IssueEnricherResult{Findings: msg.Findings, FieldUpdates: msg.FieldUpdates, TruncatedIDs: msg.TruncatedIDs}, msg.Err)
	if !nobody {
		msg = c.keepRowAnswers(msg)
		c.foldSessionMarks(msg)
	}

	prevStatus, _ := c.session.GetProbeStatus(msg.ResourceType)
	enrichErrClass := classifyProbeErr(msg.Err)
	aggErr := enrichErrClass
	if aggErr == "" {
		aggErr = prevStatus.AvailErr
	}
	c.setProbeStatus(
		msg.ResourceType,
		degradeForEnrichment(ProbeOutcome(prevStatus.AvailOutcome), msg.Err != nil, len(c.session.EnrichmentTruncatedIDs[msg.ResourceType]) > 0),
		prevStatus.AvailDuration+msg.Duration,
		aggErr,
		time.Now(),
		ProbeOutcome(prevStatus.AvailOutcome), prevStatus.AvailDuration, prevStatus.AvailErr,
		msg.Err != nil,
	)

	intents := c.enrichFailure(originalType, msg.Err)
	tasks := refillTasks

	if nobody {
		intents = append(intents, PatchMenuEnrichProgress{
			Checked: c.session.EnrichChecked,
			Total:   c.session.EnrichTotal,
		})
		return c.finishEnrichmentSweepIfDone(intents, tasks, refillTasks)
	}

	{
		c.session.EnrichmentRanSet(msg.ResourceType)

		// allFindings is the full per-resource slice this call folds onto rows
		// and counts from — every independently-evaluated Wave-2 condition per
		// resource, keyed by Resource.ID. Nil when the enricher found nothing.
		allFindings := msg.Findings

		// applyEnrichment directly mutates r.Findings and r.AttentionDetails on
		// every cached row of this type, using allFindings — every
		// independently-evaluated Wave-2 condition per resource — so a
		// multi-condition resource keeps every Finding on its cached row.
		// TruncatedIDs are the rows this probe could not fully inspect — what
		// it proved for them lands and their other Wave-2 findings stand. The same
		// set rides out on the ListEnrichmentPatch below, so the rows on
		// screen keep exactly what the stored rows keep.
		c.applyEnrichment(msg.ResourceType, allFindings, msg.AttentionDetails, msg.TruncatedIDs, msg.Answered, msg.Handed)

		// Merge FieldUpdates into RowStore: a type's rows live in exactly one
		// RowStore entry, so AmendRows' copy-on-write fold below is this
		// merge's only per-type-row destination.
		if len(msg.FieldUpdates) > 0 {
			c.AmendRows(msg.ResourceType, func(rows []resource.Resource) []resource.Resource {
				out := make([]resource.Resource, len(rows))
				for i, r := range rows {
					updates, ok := msg.FieldUpdates[r.ID]
					if !ok {
						out[i] = r
						continue
					}
					fields := make(map[string]string, len(r.Fields)+len(updates))
					maps.Copy(fields, r.Fields)
					maps.Copy(fields, updates)
					r.Fields = fields
					out[i] = r
				}
				return out
			})
		}

		unified, issueTruncated := c.issueBadge(msg.ResourceType)

		intents = append(intents, PatchMenu{
			ResourceType: msg.ResourceType,
			Issues:       unified,
			Truncated:    issueTruncated,
		})
		intents = append(intents, PatchMenuEnrichProgress{
			Checked: c.session.EnrichChecked,
			Total:   c.session.EnrichTotal,
		})

		// Findings/AttentionDetails carry every independently-evaluated
		// condition per resource (feeds applyRowFindings/ApplyWave2ToRow so a
		// multi-condition resource's row fold keeps every finding's own
		// AttentionDetail).
		enrichPatch := &ListEnrichmentPatch{
			Findings:         allFindings,
			AttentionDetails: msg.AttentionDetails,
			TruncatedIDs:     msg.TruncatedIDs,
			Answered:         msg.Answered,
			RowIDs:           msg.Handed,
		}
		if len(msg.FieldUpdates) > 0 {
			enrichPatch.FieldUpdates = msg.FieldUpdates
		}
		intents = append(intents, PatchResourceList{
			ResourceType: msg.ResourceType,
			Issues:       &IssueBadgePatch{Count: unified, Truncated: issueTruncated},
			Enrichment:   enrichPatch,
		})

		// ResourceID empty = all detail views of this type; the adapter looks up
		// the findings for each view's specific resource ID from
		// EnrichmentFindings. They are the folded rows' Wave-2 findings, so an
		// open detail of a row the result answered in part keeps the codes the
		// fold kept. The result's own findings go through whole: the fold keeps
		// one finding per code, the detail lists each one the enricher reported.
		detailFindings, detailDetails := c.storedWave2(msg.ResourceType)
		for id, fs := range allFindings {
			var kept []domain.Finding
			for _, f := range detailFindings[id] {
				if !slices.ContainsFunc(fs, func(g domain.Finding) bool { return g.Code == f.Code }) {
					kept = append(kept, f)
				}
			}
			detailFindings[id] = append(kept, fs...)
			ad := detailDetails[id]
			if ad == nil {
				ad = map[domain.FindingCode]domain.AttentionDetail{}
			}
			maps.Copy(ad, msg.AttentionDetails[id])
			detailDetails[id] = ad
		}
		if len(detailFindings) == 0 {
			detailFindings, detailDetails = nil, nil
		}
		intents = append(intents, PatchDetail{
			ResourceType:               msg.ResourceType,
			FieldUpdates:               msg.FieldUpdates,
			EnrichmentFindings:         detailFindings,
			EnrichmentAttentionDetails: detailDetails,
		})
	}

	return c.finishEnrichmentSweepIfDone(intents, tasks, refillTasks)
}

// snapshotRowStoreForSave builds a TaskKindSaveCache payload from RowStore's
// current retained rows. SnapshotAll(false) excludes Partial-only entries (a
// sparse by-ID read must never poison a type's canonical persisted list).
//
// SnapshotAll's own defensive-copy guarantee (fresh slice + fresh Fields map
// per row, see RowStore.Snapshot's doc comment) is what gives this payload
// its dispatch-time freeze.
//
// wave2Answered is stamped onto the returned payload as-is — see
// SaveCachePayload's doc comment for what it drives at execute time.
// rowStoreGens is the row-store observation generation of every type it
// holds — the stamp a frozen save carries so a later observation of the same
// type cannot be overwritten by it.
func (c *Core) rowStoreGens() map[string]domain.Gen {
	all := c.session.RowStore.SnapshotAll(true)
	out := make(map[string]domain.Gen, len(all))
	for canon, tr := range all {
		out[canon] = tr.Gen
	}
	return out
}

func (c *Core) snapshotRowStoreForSave(wave2Answered map[string]bool) *SaveCachePayload {
	resources, truncated := c.rowStoreResourcesAndTruncated()
	if len(resources) == 0 {
		return nil
	}
	uninspected := make(map[string]map[string]string, len(c.session.EnrichmentTruncatedIDs))
	for rt, ids := range c.session.EnrichmentTruncatedIDs {
		uninspected[rt] = maps.Clone(ids)
	}
	warnOnly := make(map[string]map[string]bool, len(c.session.EnrichmentWarnOnlyMarks))
	for rt, ids := range c.session.EnrichmentWarnOnlyMarks {
		warnOnly[rt] = maps.Clone(ids)
	}
	return &SaveCachePayload{Resources: resources, Truncated: truncated, Gens: c.rowStoreGens(), Wave2Answered: wave2Answered, Uninspected: uninspected, WarnOnly: warnOnly}
}

// rowStoreResourcesAndTruncated converts RowStore.SnapshotAll(false) into
// the (resources, truncated) map pair
// snapshotRowStoreForSave and the TaskKindSaveCache nil-Payload executor
// fallback both need (SaveCachePayload.Resources/Truncated). Excludes
// Partial-only entries (SnapshotAll(false) already
// drops those) and every Rows-empty entry EXCEPT a live, exact rows-carrying
// observation of a genuine zero population (Origin Probe or Fetch, exact
// pagination) — that IS the type's population going to zero this session,
// not the absence of an observation, and must still reach the save. A
// counts-only ObserveCount write (count known, rows never observed)
// stays excluded even though it may leave Origin at its OriginDisk zero
// value or carry forward a prior rows-carrying Origin untouched —
// discriminated on Pagination (ObserveCount never sets it) together with
// Origin, not Origin alone, since TypeRows' zero-value Origin IS OriginDisk.
// A disk-seeded entry (Origin OriginDisk) is excluded too.
//
// A nil tr.Pagination reports truncated=true (nil pagination is never
// exact — mirrors availabilityFromResourceCache's identical guard), never
// truncated=false: a nil-Pagination entry is the shape HandleResourcesLoaded's
// PatchResourceCache/SetResourceCache carries before any real page-boundary
// observation, and reading it as exact would let a downstream Exact-count
// derivation downgrade an already-deeper stored-exact total.
func (c *Core) rowStoreResourcesAndTruncated() (map[string][]resource.Resource, map[string]bool) {
	all := c.session.RowStore.SnapshotAll(false)
	resources := make(map[string][]resource.Resource, len(all))
	truncated := make(map[string]bool, len(all))
	for shortName, tr := range all {
		if len(tr.Rows) == 0 {
			liveExactZeroPopulation := (tr.Origin == session.OriginProbe || tr.Origin == session.OriginFetch) &&
				tr.Pagination != nil && !tr.Pagination.LowerBound()
			if !liveExactZeroPopulation {
				continue
			}
		}
		resources[shortName] = tr.Rows
		// Nil Pagination means this entry's truncation state was never
		// observed — treat as unknown/conservatively truncated, mirroring
		// availabilityFromResourceCache's identical guard. A bare `!= nil &&
		// .IsTruncated` here would let an unobserved (nil-Pagination) entry
		// read as exact, letting a downstream Exact-count derivation silently
		// downgrade a genuinely deeper stored-exact total.
		truncated[shortName] = tr.Pagination == nil || tr.Pagination.LowerBound()
	}
	return resources, truncated
}

// rowsFromCacheRows converts a per-type file's persisted Rows (ID/Name/Fields
// + Findings, no RawStruct, no color/glyph/status) into the
// resource.Resource shape session.ProbeResources carries. Colors/glyphs/
// status are intentionally NOT reconstructed here — buildListBody derives
// them at render time from Fields + Findings via the same classification
// rules live data uses.
//
// row.Fields/row.Findings are copied rather than assigned by reference:
// (*cache.Store).Type returns a TypeFile by value, but its Rows slice and
// each Row's Fields map / Findings slice still alias the Store's own backing
// data. Downstream mutators (ApplyWave2ToRow, the FieldUpdates maps.Copy in
// handleEnrichmentChecked) write into the seeded ProbeResources rows this
// function produces — an aliased Fields/Findings would let those writes
// corrupt the in-memory Store the next save reads from.
// uninspectedFromCacheRows is the persisted "not inspected" set of one type
// file in the shapes Session.EnrichmentTruncatedIDs and
// Session.EnrichmentWarnOnlyMarks hold it: row id to the check that refused,
// and the marked rows whose mark cannot make the badge short.
func uninspectedFromCacheRows(rows []cache.Row) (marks map[string]string, warnOnly map[string]bool) {
	for _, row := range rows {
		if row.Uninspected == nil {
			continue
		}
		if marks == nil {
			marks = make(map[string]string)
		}
		marks[row.ID] = *row.Uninspected
		if row.UninspectedWarnOnly {
			if warnOnly == nil {
				warnOnly = make(map[string]bool)
			}
			warnOnly[row.ID] = true
		}
	}
	return marks, warnOnly
}

func rowsFromCacheRows(shortName string, rows []cache.Row) []resource.Resource {
	out := make([]resource.Resource, len(rows))
	for i, row := range rows {
		var fields map[string]string
		if row.Fields != nil {
			fields = make(map[string]string, len(row.Fields))
			maps.Copy(fields, row.Fields)
		}
		out[i] = resource.Resource{
			ID:       row.ID,
			Name:     row.Name,
			Type:     shortName,
			Fields:   fields,
			Findings: append([]domain.Finding(nil), row.Findings...),
		}
	}
	return out
}

// uncountedMarks counts the rows marked not inspected that the badge does not
// already count: a check left unrun on a row the badge counts cannot make the
// count short, and neither can a mark in warnOnly. A mark naming no row in
// rows is counted.
func uncountedMarks(shortName string, rows []resource.Resource, marks map[string]string, warnOnly map[string]bool) int {
	td := resource.FindResourceType(shortName)
	if td == nil {
		return len(marks)
	}
	counted := make(map[string]bool, len(rows))
	for _, r := range rows {
		if IsIssueRow(*td, r) {
			counted[r.ID] = true
		}
	}
	n := 0
	for id := range marks {
		if !counted[id] && !warnOnly[id] {
			n++
		}
	}
	return n
}

// warnOnlyMarks is the rows of truncated whose mark cannot make the badge
// short (warnOnlyMark), read from their per-signal marks.
func warnOnlyMarks(shortName string, truncated map[string]string, marks map[string]map[string]string) map[string]bool {
	var out map[string]bool
	for id := range truncated {
		if !warnOnlyMark(shortName, marks[id]) {
			continue
		}
		if out == nil {
			out = make(map[string]bool)
		}
		out[id] = true
	}
	return out
}

// warnOnlyMark reports whether a row with these per-signal marks can hide no
// code the badge counts: every marked signal owns warnings at most. A row
// with no per-signal marks (a cap, a recorder with no signal) may hide
// anything. The sweep and the on-demand row check both decide it here, from
// the row's marks as they stand.
func warnOnlyMark(shortName string, rowMarks map[string]string) bool {
	e, ok := awsclient.Wave2EnricherFor(shortName)
	td := resource.FindResourceType(shortName)
	if !ok || td == nil || len(rowMarks) == 0 {
		return false
	}
	hidden := e.MarkedCodes(rowMarks)
	return !slices.ContainsFunc(td.Findings, func(f catalog.FindingDef) bool { return wave2Issue(f) && slices.Contains(hidden, f.Code) })
}

// issueLowerBound is the one rule for whether a type's issue badge may be
// short, used by every live badge (issueBadge) and the type file alike.
// A truncated page always leaves the count open. Otherwise the count can be
// short only when a row went unchecked (uninspected is uncountedMarks: the
// marked rows the badge does not already count) and the type has a Wave-2
// check that raises an issue. The marks are the whole of what went unchecked:
// an enricher stops early only through the cap, deadline and refusal helpers,
// and each marks the rows it leaves.
func issueLowerBound(shortName string, pageTruncated bool, uninspected int) bool {
	if pageTruncated {
		return true
	}
	if uninspected == 0 {
		return false
	}
	td := resource.FindResourceType(shortName)
	return td == nil || raisesWave2Issue(*td)
}

// issueBadge is the type's issue badge as the row store holds it: the count
// over the rows it holds after any carry or fold, and the lower bound over
// those rows' marks. Every handler that changes a type's rows or marks emits
// the menu badge from here, so no badge is counted from rows the store does
// not hold.
func (c *Core) issueBadge(canon string) (issues int, lowerBound bool) {
	rows, _ := c.ProbeResources(canon)
	if td := resource.FindResourceType(canon); td != nil {
		issues = IssueCount(*td, rows)
	}
	return issues, issueLowerBound(canon, c.pageTruncated(canon), uncountedMarks(canon, rows, c.session.EnrichmentTruncatedIDs[canon], c.session.EnrichmentWarnOnlyMarks[canon]))
}

// pageTruncated reports whether the row store holds only part of the type's
// list, per the Pagination its last observation recorded.
func (c *Core) pageTruncated(shortName string) bool {
	tr := c.session.RowStore.Snapshot(shortName)
	return tr.Pagination.LowerBound()
}
