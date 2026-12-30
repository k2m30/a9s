// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// probes.go — platform-agnostic availability and Wave-2 enrichment probes.
//
// These are (c *Core) methods reading session state via c.session. The
// Bubble Tea adapter in internal/tui/probe_adapter.go wraps them in tea.Cmd
// closures for the TUI runtime.
//
// No Bubble Tea, Lipgloss, or Bubbles imports are permitted in this file.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/cache"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/config"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/semantics/projection"
	"github.com/k2m30/a9s/v3/core/session"
)

// ProbeAvailabilityResult carries the outcome of a single Wave-1 resource
// availability probe. Adapters convert this into a platform-specific message
// (e.g. messages.AvailabilityChecked for the Bubble Tea adapter).
type ProbeAvailabilityResult struct {
	ResourceType string
	HasResources bool
	Count        int
	// Truncated is "a next page exists"; RowsMissing is
	// PaginationMeta.RowsMissing, a walk that could not list some rows.
	// Either makes Count a lower bound.
	Truncated   bool
	RowsMissing bool
	Resources   []resource.Resource
	Err         error
}

// ProbeEnrichmentResult carries the outcome of a single Wave-2 issue
// enrichment probe. Adapters convert this into a platform-specific message
// (e.g. messages.EnrichmentChecked for the Bubble Tea adapter).
//
// Findings is keyed by Resource.ID and carries every independently-evaluated
// Wave-2 Finding per resource (IssueEnricherResult.Findings, unfiltered).
// AttentionDetails is keyed by Resource.ID then by the owning Finding's Code
// (IssueEnricherResult.AttentionDetails, unfiltered) — the fold layer
// (runtime.Core.applyEnrichment) reads it directly against the matching
// r.Findings entry when writing onto cached rows.
type ProbeEnrichmentResult struct {
	ResourceType     string
	Findings         map[string][]domain.Finding
	AttentionDetails map[string]map[domain.FindingCode]domain.AttentionDetail
	FieldUpdates     map[string]map[string]string
	TruncatedIDs     map[string]string
	// Marks and Answered are IssueEnricherResult's per-signal record, set
	// only for a type that declares signals.
	Marks    map[string]map[string][]string
	Answered map[string][]domain.FindingCode
	// Handed is the IDs of the rows the sweep was given, and Judged each
	// one as it was judged (messages.EnrichmentChecked.Handed, .Judged).
	Handed []string
	Judged map[string]string
	Err    error
}

// DemoPrefetchResult carries the combined outcome of a synchronous demo
// prefetch of all registered resource types. Adapters convert this into
// a platform-specific message (e.g. messages.AvailabilityPrefetched for
// the Bubble Tea adapter).
type DemoPrefetchResult struct {
	Entries    map[string]int
	Truncated  map[string]bool
	Resources  map[string][]resource.Resource
	Pagination map[string]*resource.PaginationMeta
	// Errs is the error each type's rows arrived with, which decides whether
	// the stored page is whole.
	Errs map[string]error
	// PrefetchErr aggregates HARD per-type failures (the type yielded no
	// rows) — surfaced as a blocking flash banner.
	PrefetchErr error
	// PrefetchSoftErr aggregates PARTIAL failures (the type still yielded
	// rows alongside a composite per-item error, e.g. a
	// details-denied environment). Recorded in the `!` error log only; the
	// rows already carry their degraded-state findings on screen.
	PrefetchSoftErr error
}

// LoadAvailabilityCache loads (or reuses the already-loaded) per-type disk
// cache for the CURRENT session pair via EnsureCacheStore and returns it
// converted to the counts-only *cache.File-equivalent shape callers expect:
// a map of per-type TypeFile snapshots. Returns the Store directly —
// callers read it via (*cache.Store).Type/Types.
//
// When session.Region is still unresolved ("", e.g. cold boot with no -r
// flag before the AWS connect settles it), the profile's default region is
// resolved synchronously from the local AWS config file so the disk seed
// does not have to wait on a live connection (cached data renders
// before any AWS activity). This mirrors the resolution
// handleClientsReadySuccess performs post-connect. The resolved region is
// stamped onto the session (Session.ResolvePair) rather
// than kept local to this call: it is the pair every answer this lane
// produces will be stamped with, so the pair guard that compares the two needs
// the session to already carry it. Connect still resolves the same region
// from the same config and finds the pair already filled. The stamp precedes
// the NoCache short circuit so a no-cache session carries the same resolved
// pair a cached one does; nothing else is read or written there.
//
// This method is itself dispatched as a tea.Cmd (background goroutine), so
// its own Profile/Region read goes through the pairMu-guarded CurrentPair/
// ResolvePair rather than reading c.session.Region/Profile
// directly — the same cross-goroutine hazard EnsureCacheStore/
// WithCacheStoreSave/ReadCacheStore close (see Session.pairMu's doc comment).
func (c *Core) LoadAvailabilityCache() *cache.Store {
	profile, region := c.session.CurrentPair()
	if region == "" {
		region = awsclient.GetDefaultRegion(awsclient.DefaultConfigPath(), profile)
	}
	c.session.ResolvePair(profile, region)
	if c.session.NoCache {
		return nil
	}
	return c.session.EnsureCacheStore()
}

// reconcileTypeFile is the SINGLE chokepoint every type-file write goes
// through.
// SaveAvailabilityCache (counts-only) and SaveResourceListCache/
// saveProbeResourcesToTypeFiles (rows-carrying) both stage their observation
// through this function before store.Put — no other code path may construct
// a cache.TypeFile to persist, so the no-shrink, exact-stick and
// mismatch-drop guards exist once and cannot disagree about which write
// lane's Rows should survive.
//
// Persisted-pair invariant, per rule:
//   - Rule 0 (contradiction self-heal): a stored Exact that the current raw
//     observation demonstrably contradicts is dropped; the deeper truncated
//     observation's own count/rows become the new lower-bound truth.
//   - Rule 1 (non-exact subset): a rows-carrying write that is itself NOT
//     exact (a truncated page) never loses rows it already had, even when
//     its own row set is a shallower subset of the stored rows — Count/Exact
//     may still advance, but Rows is untouched.
//   - Rule 2 (counts-only): Rows is never inspected or touched — Count may
//     exceed len(Rows) indefinitely; this is the only rule allowed to leave
//     that pair mismatched.
//   - Rules 3/4, and rule 1's EXACT-subset case: an incoming rows-carrying
//     observation that is itself exact is authoritative proof of the live
//     population and replaces stored Rows wholesale, including shrinking
//     them when the exact incoming row set is a strict subset — a
//     genuinely deleted resource's row does not outlive its deletion.
//     Wave-2 carry (carryWave2ForRows) still backfills the SURVIVING rows'
//     Wave-2 Findings/Fields, and FirstSeen stamping
//     (stampFindingFirstSeen) applies to survivors exactly as on any other
//     replace.
//
// incoming.Rows == nil (rowsProvided=false) marks a counts-only observation
// (SaveAvailabilityCache). incoming.Rows != nil, including an empty
// non-nil slice, marks a rows-carrying observation (SaveResourceListCache /
// saveProbeResourcesToTypeFiles) — such a caller always passes a real
// (possibly zero-length) slice, never nil, so the nil check alone
// distinguishes the two lanes.
//
// rawTruncated/rawCount carry the CURRENT fetch's own observation exactly as
// it came off the wire, BEFORE any caller-side "exactness sticks" adjustment
// — reconcileTypeFile needs the untouched values to detect rule 0 below; a
// caller that pre-collapses a truncated observation into a sticky-exact one
// destroys the very information this chokepoint needs to
// tell a genuine still-exact re-observation apart from a poisoned one.
//
// Rules, applied in order:
//
//  0. Contradiction (false-exact self-heal): the write carries an
//     observation of its own (NOT Derived — a write that only reads the row
//     store back has nothing to contradict the file with), existing.Exact is
//     stored true, but the CURRENT observation is itself truncated (rawTruncated)
//     AND its own accumulated depth already reaches or exceeds the stored
//     exact count (rawCount >= existing.Count), AND that depth is itself
//     proof of a live population — existing.Count > 0 (the general case), or,
//     for a stored exact-ZERO pair, rawCount > 0 (the type's population came
//     back). A truncated observation reporting rawCount == 0 over a stored
//     exact-zero is NOT a contradiction — a genuinely empty type legitimately
//     stays exact-zero — so rule 0 does not fire for that shape. A truncated
//     fetch cannot, by construction, have exhausted a list that is genuinely
//     done at existing.Count — either a continuation token still exists past
//     that depth, or the verify-depth walk reached the stored-exact
//     depth and AWS still reports more. The stored Exact was therefore never
//     true for the CURRENT population (a shrink/growth since it was set, or
//     a false-exact write) — live contradiction
//     beats a stored claim, so Exact is dropped and the deeper truncated
//     observation's own count/rows become the new (lower-bound) truth. This
//     is the one case where a truncated observation is allowed to REGRESS a
//     stored Exact — every other rule below assumes exactness, once true,
//     only advances, which is the assumption rule 0 exists to correct
//     when it demonstrably does not hold.
//  1. Rows-carrying, incoming NOT itself exact (a truncated page), shallower
//     than existing AND incoming's IDs are a subset of existing's (a
//     shallower page of the same list): existing Rows are kept in full — a
//     truncated observation never regresses a deeper one. Count/Exact still
//     advance (a new EXACT count wins even off a thinner row set).
//     When incoming IS itself exact despite being a shallower subset, it is
//     authoritative proof of the live population instead (falls to the
//     default branch below, rules 3/4's shape) — a genuine deletion between
//     sweeps, not a truncated page.
//  2. Counts-only (incoming.Rows == nil): Rows are NEVER touched — existing
//     Rows (if any) are carried forward untouched regardless of whether
//     Count now disagrees with len(Rows). The pair is reconstructable: the
//     row set is the last-known page(s), Count is the authoritative total,
//     and the renderer already treats Rows as stale-until-verified.
//     Only Count/Exact/HasResources/Issues* are written.
//  3. Rows-carrying, incoming has MORE rows than existing: incoming's rows
//     always win (deeper knowledge) — but see the Wave-2 carry note below.
//  4. Rows-carrying, same depth but different content (non-subset — a
//     genuine refresh): incoming wins by recency — but see the Wave-2 carry
//     note below.
//
// Wave-2 carry: rules 3 and 4 let incoming's rows replace existing's
// wholesale, which — for a bare Wave-1 rows-carrying observation (e.g. the
// sweep-completion save) — would silently drop any Wave-2-sourced Findings
// and registered enricher Fields a prior enrichment pass wrote onto
// existing's rows. Unless wave2Authoritative is true (this write IS
// the Wave-2-completion save for shortName, which must supersede carried
// data so healed/resolved issues clear), every row incoming replaces under
// rules 3/4 carries forward its existing counterpart's Wave-2 Findings and
// shortName's IssueEnricherFieldKeys when the incoming row itself has no
// Wave-2 Finding of its own. Wave-1 findings never carry (see
// carryWave2ForRows).
//
// reconcileInput groups the rule-context parameters reconcileTypeFile needs
// beyond the two TypeFile snapshots (existing stays a separate positional
// argument since it is the thing being reconciled AGAINST, not a rule
// input).
type reconcileInput struct {
	Incoming     cache.TypeFile
	RowsProvided bool
	RawTruncated bool
	RawCount     int
	// Derived marks a write whose numbers were read back out of the row
	// store rather than observed from AWS. It carries no rows and no
	// observation of its own, so it can neither prove nor disprove the
	// file's exactness: rule 0's self-heal is not available to it, and its
	// Exact is whatever the file already said.
	Derived            bool
	ShortName          string
	Wave2Authoritative bool
}

// saveObservation is what a save knows about the population it is recording,
// before any file is consulted: how many rows it counted, whether that count
// was cut short, whether the numbers were read back out of the row store
// rather than observed from AWS, and whether the file it is about to write
// already exists.
type saveObservation struct {
	Count     int
	Truncated bool
	Derived   bool
	HadStored bool
}

// incomingTypeFile derives the Count and Exact a save hands reconcileTypeFile.
// Both lanes that write a type file call it, so the two cannot answer
// the same question differently, and a third lane cannot copy the reasoning a
// third time. Rows are the caller's to attach: they are the one thing the two
// lanes genuinely differ about.
//
// Exactness sticks: a truncated observation never downgrades a stored
// exact total — Exact advances only on an observation that is itself
// untruncated. reconcileTypeFile's rule 0 overrides that stickiness when the
// raw (truncated, count) observation CONTRADICTS the stored exactness, which
// is why the raw values travel to it untouched.
//
// A derived observation adopts the file's exactness instead of arguing with
// it: it read the row store back, so its truncation flag describes the
// screen's last observation and not the persisted population, and it has
// nothing with which to change what the file already decided. A file that
// does not exist yet has no answer to adopt, and the row store's own view is
// then the only one there is.
//
// Neither kind lowers a count the file calls exact: a shallower lower bound
// knows less than the exact total already stored, it does not contradict it
// (when it does, rule 0 is what says so).
func incomingTypeFile(existing cache.TypeFile, obs saveObservation) cache.TypeFile {
	adopt := obs.Derived && obs.HadStored
	incoming := cache.TypeFile{
		Count: obs.Count,
		Exact: existing.Exact || !obs.Truncated,
	}
	if adopt {
		incoming.Exact = existing.Exact
	}
	if existing.Exact && (obs.Truncated || adopt) && existing.Count > obs.Count {
		incoming.Count = existing.Count
	}
	return incoming
}

func reconcileTypeFile(existing cache.TypeFile, in reconcileInput) cache.TypeFile {
	incoming := in.Incoming
	if existing.Exact && !in.Derived && in.RawTruncated && in.RawCount >= existing.Count && (existing.Count > 0 || in.RawCount > 0) {
		// Rule 0: the stored Exact is provably false — accept the poisoned
		// pair's self-healing observation instead of letting it re-stick.
		// The (existing.Count > 0 || in.RawCount > 0) clause covers a stored
		// exact-ZERO pair too: rawCount > 0 is proof the population came
		// back, while rawCount == 0 over an exact-zero stays exact-zero (no
		// contradiction to heal).
		incoming.Exact = false
		if in.RawCount > incoming.Count {
			incoming.Count = in.RawCount
		}
	}

	tf := incoming
	tf.HasResources = incoming.Count > 0

	if !in.RowsProvided {
		// Rule 2: counts-only write. Rows are never inspected or dropped.
		tf.Rows = existing.Rows
		if existing.Count > 0 || len(existing.Rows) > 0 {
			tf.HasResources = tf.HasResources || existing.HasResources
		}
		return tf
	}

	switch {
	case in.RawTruncated && len(incoming.Rows) < len(existing.Rows) && rowIDsAreSubset(incoming.Rows, existing.Rows):
		// Rule 1: a non-exact (truncated) shallower page of the same list —
		// keep the deeper rows. Gated on in.RawTruncated (the untouched raw
		// signal, not incoming.Exact, which a caller's exactness stickiness may
		// already have forced true) so a genuinely EXACT observation that
		// happens to be a strict subset falls through to the default branch
		// instead — an exact subset is authoritative proof of a deletion,
		// not a shallow page.
		tf.Rows = existing.Rows
		if !incoming.Exact && existing.Count > tf.Count {
			tf.Count = existing.Count
		}
		tf.HasResources = tf.Count > 0 || len(tf.Rows) > 0
	default:
		// Rules 3 & 4, plus the exact-subset shrink: incoming has more rows,
		// is itself exact (authoritative proof of the live population, even
		// when shallower than existing), or is a same/differing-depth
		// non-subset refresh — incoming's rows win wholesale, carrying
		// forward any Wave-2 data the replaced rows have that incoming
		// itself lacks, unless this write is itself the Wave-2-completion
		// save (which must supersede carried data wholesale so
		// healed/resolved issues clear).
		if !in.Wave2Authoritative {
			tf.Rows = carryWave2ForRows(existing.Rows, tf.Rows, issueEnricherFieldKeysFor(in.ShortName))
		}
	}
	return tf
}

// rowIDsAreSubset reports whether every ID in candidate also appears in
// superset — used by reconcileTypeFile's rule 1 to detect "a shallower page
// of the same list" (e.g. a truncated first-page refetch over an
// already-exact, fuller stored list) as opposed to a genuine content change
// that merely happens not to be longer.
func rowIDsAreSubset(candidate, superset []cache.Row) bool {
	if len(candidate) == 0 {
		return true
	}
	known := make(map[string]struct{}, len(superset))
	for _, r := range superset {
		known[r.ID] = struct{}{}
	}
	for _, r := range candidate {
		if _, ok := known[r.ID]; !ok {
			return false
		}
	}
	return true
}

// SaveAvailabilityFromRows is the one producer of a pair's availability
// counts on disk: it derives them from RowStore — the session's single source
// of truth for every row it has observed — and hands them to
// SaveAvailabilityCache. Both lanes that persist the badge use it, so the
// file never records two answers to the same question: the sweep-completion
// save (TaskKindSaveCache) and the menu-badge writer
// (app.Controller.runAvailabilitySaveLoop, which owns the exact-total
// sync-back and the in-list Wave-2 badge).
//
// pair is carried through to the save chokepoint, which refuses it when the
// operator has since switched. Best-effort like every other cache write.
func (c *Core) SaveAvailabilityFromRows(pair session.Pair) error {
	entries, truncated, issueCounts, issueTruncated, issueKnown := c.availabilityFromResourceCache()
	return c.saveAvailabilityCache(pair, entries, truncated, issueCounts, issueTruncated, issueKnown, true)
}

// SaveAvailabilityCache persists the supplied availability state to disk, one
// type file per resource type (per-type files, no merge logic). Returns
// nil immediately when entries is nil or caching is disabled (NoCache). The
// per-type read-modify-marshal sequence runs inside WithCacheStoreSave so
// the in-memory half can never interleave
// with a concurrent SaveResourceListCache/SaveAvailabilityCache call for the
// same type file dispatched from another tea.Cmd goroutine (e.g. a
// background availability sweep's save racing a list screen's own
// fetch-completion save) — without it one call's Count and another's Rows
// can land in the same on-disk TypeFile as a mismatched pair, even though
// each call's own write is individually consistent. The actual
// disk write happens after WithCacheStoreSave releases pairMu — see its doc
// comment for the trade-off that split accepts.
// WithCacheStoreSave also covers the initial load (hard invariant: a save
// can never precede that pair's own load).
//
// This method writes the counts-only availability-probe shape. Full-row
// persistence for a type's canonical top-level list happens via
// Core.SaveResourceListCache, called from the list-fetch-completion seam
// (applyResourcesLoaded). Every write
// this method stages goes through reconcileTypeFile (rule 2: a counts-only
// write never touches existing Rows).
func (c *Core) SaveAvailabilityCache(
	pair session.Pair,
	entries map[string]int,
	truncated map[string]bool,
	issueCounts map[string]int,
	issueTruncated map[string]bool,
	issueKnown map[string]bool,
) error {
	return c.saveAvailabilityCache(pair, entries, truncated, issueCounts, issueTruncated, issueKnown, false)
}

// saveAvailabilityCache is SaveAvailabilityCache's body plus the one thing
// that separates its two callers. A probe's write observed AWS itself:
// its truncation flag is evidence, and a truncated walk that reaches the
// stored exact depth disproves that stored exactness (rule 0). A derived
// write only reads the row store back — the same numbers another lane
// already recorded, under a truncation flag that describes the screen's last
// observation, not the persisted population. It therefore adopts the file's
// exactness verbatim and never lowers a count the file calls exact, so the
// two lanes writing one file cannot answer the same question two ways.
func (c *Core) saveAvailabilityCache(
	pair session.Pair,
	entries map[string]int,
	truncated map[string]bool,
	issueCounts map[string]int,
	issueTruncated map[string]bool,
	issueKnown map[string]bool,
	derived bool,
) error {
	if entries == nil {
		return nil
	}
	return c.WithCacheStoreSave(pair, func(store *cache.Store) ([]cache.WritePlan, error) {
		if store == nil {
			return nil, nil
		}
		var firstErr error
		var plans []cache.WritePlan
		for rawName, count := range entries {
			name := resource.CanonicalShortName(rawName)
			trunc := false
			if truncated != nil {
				trunc = truncated[rawName]
			}
			existing, hadExisting := store.Type(name)
			incoming := incomingTypeFile(existing, saveObservation{
				Count:     count,
				Truncated: trunc,
				Derived:   derived,
				HadStored: hadExisting,
			})
			tf := reconcileTypeFile(existing, reconcileInput{
				Incoming:     incoming,
				RawTruncated: trunc,
				RawCount:     count,
				Derived:      derived,
				ShortName:    name,
			})
			if issueKnown[rawName] {
				tf.Issues = issueCounts[rawName]
				tf.IssuesKnown = true
				tf.IssuesTruncated = badgeLowerBound(name, tf, issueTruncated[rawName])
			} else {
				tf.Issues = existing.Issues
				tf.IssuesKnown = existing.IssuesKnown
				tf.IssuesTruncated = existing.IssuesTruncated
			}
			// Rule 2 (counts-only write) never touches Rows, so scalar
			// equality against the prior on-disk entry means the file
			// content is logically identical — skip the write rather than
			// allocating a fresh inode for no observable change.
			if hadExisting &&
				tf.Count == existing.Count &&
				tf.Exact == existing.Exact &&
				tf.HasResources == existing.HasResources &&
				tf.Issues == existing.Issues &&
				tf.IssuesKnown == existing.IssuesKnown &&
				tf.IssuesTruncated == existing.IssuesTruncated {
				continue
			}
			store.Put(name, tf)
			wp, err := store.PrepareSave(name)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			plans = append(plans, wp)
		}
		return plans, firstErr
	})
}

// materializeListFieldsForSave resolves shortName's list column set (via
// Core.saveColumns when the renderer registered one, else the built-in-
// defaults-only cascade in resolveSaveColumns) and writes the RawStruct
// scalar of each column whose cell reads the struct into Fields per
// saveFieldKey: every renderable
// list column is cached, driven by the column CONFIG, no hardcode. Shared by both save lanes via SaveTypeRows
// (one materializer for the list-open lane and the sweep lane).
//
// This is the SAVE seam, so it goes further than the render-time
// app.MaterializeListFields: cache.Row never carries RawStruct, so a column
// whose live cell came from the struct has to leave that exact value behind
// under the key the replayed row reads, or the restart shows something the
// screen never did. ResourceTypeDef.ReadsPath says which columns read the
// struct at all, as it does for the cell; saveFieldKey says under which key
// and whether a value already there outranks the struct.
//
// A resource whose RawStruct is nil (e.g. a cache-replay round-trip) passes
// through unchanged.
func (c *Core) materializeListFieldsForSave(shortName string, resources []resource.Resource) []resource.Resource {
	if len(resources) == 0 {
		return resources
	}
	var columns []config.ListColumn
	if c.saveColumns != nil {
		columns = c.saveColumns(shortName)
	} else {
		columns = resolveSaveColumns(shortName)
	}
	if len(columns) == 0 {
		return resources
	}
	td := resource.FindResourceType(shortName)
	out := make([]resource.Resource, len(resources))
	for i, r := range resources {
		out[i] = materializeResourceFields(r, columns, td)
	}
	return out
}

// resolveSaveColumns delegates to the shared resource.ResolveListColumnCascade
// with vc=nil — this fallback lane never sees the session's SetViewConfig
// override (see SaveTypeRows' SetSaveColumns comment).
// Used as SaveTypeRows' fallback when no renderer has called SetSaveColumns
// (e.g. a bare Core built directly in a runtime-package test).
func resolveSaveColumns(shortName string) []config.ListColumn {
	td := resource.FindResourceType(shortName)
	return resource.ResolveListColumnCascade(nil, shortName, td)
}

// materializeResourceFields is the single-resource core of
// materializeListFieldsForSave: for every column whose cell reads the struct
// (ResourceTypeDef.ReadsPath) it writes the RawStruct scalar into Fields
// under the key saveFieldKey names, when saveFieldKey says the save owes
// that column a value at all.
func materializeResourceFields(r resource.Resource, columns []config.ListColumn, td *resource.ResourceTypeDef) resource.Resource {
	if r.RawStruct == nil {
		return r
	}
	out := r
	copied := false
	for _, col := range columns {
		key, owed := saveFieldKey(td, col, out.Fields)
		if !owed {
			continue
		}
		val, _ := projection.PathValue(out.RawStruct, col.Path)
		if val == "" {
			continue
		}
		if !copied {
			fresh := make(map[string]string, len(out.Fields)+1)
			maps.Copy(fresh, out.Fields)
			out.Fields = fresh
			copied = true
		}
		out.Fields[key] = val
	}
	return out
}

// saveFieldKey answers, for one Path-backed column, the two questions the
// save lane has: under which Fields key does the replayed row read this
// column, and does the SDK struct owe it a value there.
//
// One rule decides both: persist the value the LIVE cascade chose, under the
// key the replay cascade reads. app.ExtractCellValue is that cascade, and it
// reads a column's own key — the status column included, which is why this
// carries no branch for it: the cascade and this save read the same key, so
// one rule exists rather than the same rule written twice.
//
//   - Keyed column, status or not: the live cell is Fields[Key] whenever that
//     is populated, so a value already there is what the screen showed and
//     the struct must not replace it. A Wave-2 enrichment result is the
//     everyday case, and no struct carries it. A finding still outranks the
//     stored value at render, so persisting one cannot outrank a later
//     disagreeing finding.
//   - Key-less column: the live cell is the struct scalar, which outranks
//     anything in Fields. So it overwrites whatever the fetcher left under
//     the title's key — otherwise the restart renders the fetcher's spelling
//     of a value the screen never showed.
//
// The key itself is projection.StorageKey, the one the replayed detail reads.
func saveFieldKey(td *resource.ResourceTypeDef, col config.ListColumn, fields map[string]string) (string, bool) {
	key, ok := projection.StorageKey(td, col.Key, col.Title, col.Path)
	return key, ok && (col.Key == "" || fields[key] == "")
}

// SaveResourceListCache persists rows for one resource type's canonical
// top-level, unfiltered list: every loaded page's rows (ID/Name/Fields/
// Findings — colors/glyphs/status are derived at render time and never
// persisted), the current count, and the exact flag. Callers are responsible
// for the scope gate (only calling this for a top-level unfiltered list,
// never a child/related/filtered view).
//
// The read-modify-marshal sequence runs inside WithCacheStoreSave — see
// SaveAvailabilityCache's doc comment
// for why obtaining the store via EnsureCacheStore and mutating it
// afterward is not sufficient: that shape only serializes the pointer
// lookup, not the store.Type/Put/PrepareSave sequence, letting two
// concurrent saves for the same type file interleave. The disk write itself
// runs after WithCacheStoreSave releases pairMu — see its doc comment. rows
// is always passed as a real (possibly zero-length, never nil) slice so
// reconcileTypeFile's rows-carrying lane (rules 1/3/4) is the one that
// applies here.
//
// This is the list-open save lane (app.Controller.maybeSaveResourceListCache
// and the executor's per-type sweep loop) — never the Wave-2-completion save,
// so it always runs reconcileTypeFile with wave2Authoritative=false (a
// bare rows-carrying write here carries forward any Wave-2 data the replaced
// rows have that rows itself lacks). The Wave-2-completion save
// (handleEnrichmentChecked's "all done" branch, via the TaskKindSaveCache
// executor case) uses saveResourceListCacheWave2Complete instead, which is
// reached only for a type named in the executor's
// SaveCachePayload.Wave2Answered set — never through this exported entry
// point.
func (c *Core) SaveResourceListCache(pair session.Pair, shortName string, rows []cache.Row, count int, exact bool, issues int, issuesKnown, issuesTruncated bool) error {
	return c.saveResourceListCache(
		SaveTarget{Pair: pair, Type: shortName, ExactPopulation: exact},
		rows,
		SaveContent{Count: count, Issues: issues, IssuesKnown: issuesKnown, IssuesTruncated: issuesTruncated},
	)
}

// SaveTypeRows is the single per-type save chokepoint: materializes resources' Path-backed columns (via
// materializeListFieldsForSave, honoring a registered SetSaveColumns
// resolver), builds the persisted cache.Row projection (ID/Name/Fields/
// Findings — colors/glyphs/status are derived at render time and never
// persisted), and writes through saveResourceListCache/
// saveResourceListCacheWave2Complete depending on wave2Authoritative.
//
// Callers own the scope gate (only a top-level, unfiltered list may call
// this) and the issue-count computation — the list-open lane
// (app.Controller.maybeSaveResourceListCache) and the sweep lane
// (saveProbeResourcesToTypeFiles) each aggregate issues from different
// inputs (per-screen enrichment-store findings vs. a bare Wave-1 probe
// snapshot) and must keep computing issues/issuesKnown/issuesTruncated
// themselves; unifying that computation here would silently change either
// lane's counted total.
func (c *Core) SaveTypeRows(target SaveTarget, content SaveContent) error {
	materialized := c.materializeListFieldsForSave(target.Type, content.Resources)
	rows := make([]cache.Row, len(materialized))
	for i, r := range materialized {
		rows[i] = cache.Row{
			ID:       r.ID,
			Name:     r.Name,
			Fields:   r.Fields,
			Findings: r.Findings,
		}
	}
	return c.saveResourceListCache(target, rows, content)
}

// SaveTarget names WHICH save this is. Every field is read before a byte is
// written: the visit it was frozen in and the observation its rows came from
// decide whether it may write at all (session.Pair.Gen,
// session.AcceptTypeSave), the type says which file, and exactness says
// whether the count it carries may be recorded as the type's confirmed
// population. None of it is content.
type SaveTarget struct {
	Pair   session.Pair
	ObsGen domain.Gen
	Type   string
	// ExactPopulation says the count this save carries IS the type's whole
	// population, not a lower bound. It is the caller's own observation, not a
	// derivation: what the FILE ends up recording is decided in one place
	// (incomingTypeFile, reconcileTypeFile), from this and what is already
	// stored.
	ExactPopulation bool
}

// SaveContent is what the save records. The two lanes that write a type file
// aggregate the issue tally from different inputs and each keeps computing its
// own — unifying that here would silently change one lane's counted total.
type SaveContent struct {
	Resources          []resource.Resource
	Count              int
	Issues             int
	IssuesKnown        bool
	IssuesTruncated    bool
	Wave2Authoritative bool
	// Uninspected is the rows the Wave-2 sweep could not inspect, keyed by id
	// to the check that refused. Read only when Wave2Authoritative: a save
	// that carries no Wave-2 answer keeps what the file already records.
	Uninspected map[string]string
	// WarnOnly is the rows of Uninspected whose mark cannot make the issue
	// badge short, read with it.
	WarnOnly map[string]bool
}

// obsGen is the row-store observation generation the rows were frozen at.
// A save older than one already written for this type is dropped: two lanes
// write these files from snapshots frozen at different moments and nothing
// orders them, so without this a sweep's frozen 100 rows land on top of the 90
// a later foreground observation already recorded (session.AcceptTypeSave).
func (c *Core) saveResourceListCache(target SaveTarget, rows []cache.Row, content SaveContent) error {
	// Canonicalize so an alias caller (e.g. "rds") and CachedListDepth's own
	// canonShortName lookup always agree on the stored key — an
	// uncanonicalized Put here would silently miss the depth lookup for
	// every alias caller.
	canon := resource.CanonicalShortName(target.Type)
	if !c.session.AcceptTypeSave(canon, target.ObsGen) {
		return nil
	}
	if rows == nil {
		rows = []cache.Row{}
	}
	return c.WithCacheStoreSave(target.Pair, func(store *cache.Store) ([]cache.WritePlan, error) {
		if store == nil {
			return nil, nil
		}
		existing, _ := store.Type(canon)
		incoming := incomingTypeFile(existing, saveObservation{
			Count:     content.Count,
			Truncated: !target.ExactPopulation,
		})
		incoming.Rows = rows
		tf := reconcileTypeFile(existing, reconcileInput{
			Incoming:           incoming,
			RowsProvided:       true,
			RawTruncated:       !target.ExactPopulation,
			RawCount:           content.Count,
			ShortName:          canon,
			Wave2Authoritative: content.Wave2Authoritative,
		})
		// The FirstSeen diff runs unconditionally, after
		// reconcileTypeFile (including any Wave-2 carry it performed), against
		// the pre-save on-disk generation (existing.Rows) — the single
		// chokepoint both save lanes share. A finding the earlier generation
		// already carried keeps the stamp that observation earned rather than
		// reading as newly seen because this save's fetch re-reported it.
		tf.Rows = stampFindingFirstSeen(existing.Rows, tf.Rows, time.Now())
		asked := make(map[string]bool, len(rows))
		for _, r := range rows {
			asked[r.ID] = true
		}
		tf.Rows = stampUninspected(existing.Rows, tf.Rows, asked, content.Uninspected, content.WarnOnly, content.Wave2Authoritative)
		if content.IssuesKnown {
			tf.Issues = content.Issues
			tf.IssuesKnown = true
			tf.IssuesTruncated = badgeLowerBound(canon, tf, content.IssuesTruncated)
		} else {
			tf.Issues = existing.Issues
			tf.IssuesKnown = existing.IssuesKnown
			tf.IssuesTruncated = existing.IssuesTruncated
		}
		store.Put(canon, tf)
		wp, err := store.PrepareSave(canon)
		if err != nil {
			return nil, err
		}
		return []cache.WritePlan{wp}, nil
	})
}

// CachedListDepth returns the number of rows persisted for
// shortName's canonical top-level list — its known population, not merely
// the rows it stored: a file that knows 55 and stored 50 must be verified to
// 55, or the verify walk stops one page short and the list regresses to
// "50+" — so a background verify-refetch
// (KindFetchResources) can be bounded to at most the depth already shown to
// the user (re-verify must verify the content being shown, not just page
// 1; a truncated first-page fetch must never downgrade a stored exact
// total — paginating up to the prior depth keeps the refetch from silently
// shrinking a wider cached list back to a single page). Returns 0 when
// caching is disabled or no stored rows exist for shortName, in which case
// callers fall back to the un-paginated first-page result.
func (c *Core) CachedListDepth(shortName string) int {
	canon := resource.CanonicalShortName(shortName)
	depth := 0
	_ = c.ReadCacheStore(func(store *cache.Store) error {
		if store == nil {
			return nil
		}
		if tf, ok := store.Type(canon); ok {
			depth = tf.Population()
		}
		return nil
	})
	return depth
}

// ProbeResourceAvailability calls the registered paginated fetcher for
// shortName with a 10-second timeout, applies Wave-1 issue counting, and
// returns the result. Adapters wrap this in platform-specific async
// machinery (e.g. a tea.Cmd for the Bubble Tea adapter).
//
// Paginated fetchers are tried so that truncation can be detected and
// reported as "(N+)" in the main menu.
func (c *Core) ProbeResourceAvailability(ctx context.Context, clients *awsclient.ServiceClients, shortName string) ProbeAvailabilityResult {
	if clients == nil {
		return ProbeAvailabilityResult{
			ResourceType: shortName,
			Err:          domain.ErrClientMissing,
		}
	}
	// A registered AvailabilityFetcher (core/resource.GetAvailabilityFetcher)
	// is a cheaper probe-only alternative for types whose real list content
	// is materially more expensive to resolve than an availability/count
	// signal needs (e.g. "policy" skips IAM's per-group inline-policy
	// sweep) — every other type falls back to its ordinary paginated
	// fetcher.
	pf := resource.GetAvailabilityFetcher(shortName)
	if pf == nil {
		pf = resource.GetPaginatedFetcher(shortName)
	}
	if pf == nil {
		return ProbeAvailabilityResult{
			ResourceType: shortName,
			Err:          fmt.Errorf("no fetcher for %s", shortName),
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	result, err := pf(probeCtx, clients, "")

	truncated := result.Pagination != nil && result.Pagination.IsTruncated
	rowsMissing := result.Pagination != nil && result.Pagination.RowsMissing

	if err != nil {
		if len(result.Resources) == 0 {
			// Full failure: no resources recovered — treat as unknown.
			return ProbeAvailabilityResult{
				ResourceType: shortName,
				Err:          err,
			}
		}
		// Partial success: some resources returned alongside an error.
		// Surface both so the menu shows what was found and the flash log
		// records the failure (never-silent-skip contract).
		return ProbeAvailabilityResult{
			ResourceType: shortName,
			HasResources: true,
			Count:        len(result.Resources),
			Truncated:    truncated,
			RowsMissing:  rowsMissing,
			Resources:    result.Resources,
			Err:          err,
		}
	}
	return ProbeAvailabilityResult{
		ResourceType: shortName,
		HasResources: len(result.Resources) > 0,
		Count:        len(result.Resources),
		Truncated:    truncated,
		RowsMissing:  rowsMissing,
		Resources:    result.Resources,
	}
}

// DemoPrefetchCounts synchronously calls all registered paginated fetchers
// and returns a combined result. Used when pre-supplied clients are present
// and no-cache is active so the main menu shows counts immediately without
// the async probe pipeline.
func (c *Core) DemoPrefetchCounts(ctx context.Context, clients *awsclient.ServiceClients) DemoPrefetchResult {
	allNames := resource.AllShortNames()
	entries := make(map[string]int, len(allNames))
	truncated := make(map[string]bool)
	retainedResources := make(map[string][]resource.Resource, len(allNames))
	pagination := make(map[string]*resource.PaginationMeta, len(allNames))
	errs := make(map[string]error)
	var failures []awsclient.Failure
	var softFailures []awsclient.Failure
	attempted := 0

	for _, shortName := range allNames {
		// Stop early if the app context is done (shutdown or profile/region switch).
		if ctx.Err() != nil {
			break
		}
		pf := resource.GetPaginatedFetcher(shortName)
		if pf == nil {
			continue
		}
		attempted++
		perFetchCtx, perFetchCancel := context.WithTimeout(ctx, 5*time.Second)
		result, err := pf(perFetchCtx, clients, "")
		perFetchCancel()
		// Partial-success: a per-item composite error MAY accompany a non-empty
		// result. Hard failure (no resources) → skip and record for the flash
		// banner. Soft failure (some resources) → record for the error log AND
		// count the resources so the main menu badge isn't blanked by a single
		// per-item failure.
		if err != nil {
			_, region := c.session.CurrentPair()
			hasRows := len(result.Resources) > 0
			failure := awsclient.FailedCallInRegion(shortName, err, region)
			if softFailure(err, hasRows) {
				softFailures = append(softFailures, failure)
			} else {
				failures = append(failures, failure)
			}
			if !hasRows {
				continue
			}
			errs[shortName] = err
		}
		entries[shortName] = len(result.Resources)
		// Preserve full pagination meta so the seeded ResourceCache entry's
		// pagination state is authoritative — a later load-more or navigate
		// must be able to advance past page 1.
		if result.Pagination != nil {
			pagination[shortName] = result.Pagination
		}
		if result.Pagination.LowerBound() {
			truncated[shortName] = true
		}
		// Retain first-page resources for Wave 2 enricher consumption.
		retainedResources[shortName] = result.Resources
	}

	return DemoPrefetchResult{
		Entries:         entries,
		Truncated:       truncated,
		Resources:       retainedResources,
		Pagination:      pagination,
		Errs:            errs,
		PrefetchErr:     awsclient.AggregateFailures("availability-prefetch", failures, attempted),
		PrefetchSoftErr: awsclient.AggregateFailures("availability-prefetch (partial)", softFailures, attempted),
	}
}

// buildEnrichQueue returns resource types that have a registered Wave-2 issue
// enricher AND retained probe resources, in dispatch order. Dispatch order
// (priority ascending, then alphabetical) is owned by awsclient.AllWave2 so
// this function only filters by RowStore membership.
//
// Deliberately uses tr.Gen != 0 (observed-at-all), NOT ProbeOriginTypeNames'
// len(Rows)>0 gate: an explicitly-retained, observed-EMPTY slice counts as
// observed (a live Wave-1 probe
// confirming zero resources still ran that type's Wave-2 enricher).
// ProbeOriginTypeNames would skip Wave-2 enrichment for every
// observed-empty type.
//
// tr.Partial additionally excludes a type that has ONLY ever received a
// lazy related-add (ObservePartial) and no canonical Observe/ObserveCount
// ObservePartial always bumps Gen even for a
// never-canonically-observed type, so the Gen!=0 check alone is not
// sufficient to keep a lazy-add-only type out of the Wave-2 queue.
func (c *Core) BuildEnrichQueue() []string {
	all := awsclient.AllWave2()
	queue := make([]string, 0, len(all))
	for _, e := range all {
		tr := c.session.RowStore.Snapshot(e.ShortName)
		if tr.Gen == 0 || tr.Partial {
			continue
		}
		queue = append(queue, e.ShortName)
	}
	return queue
}

// ProbeEnrichment runs the registered Wave-2 enricher for shortName and
// returns the enrichment result. The typeGen captured from
// c.session.EnrichmentTypeGen at call time is the caller's responsibility;
// the caller embeds it in the adapter message for stale-result rejection.
//
// Builds a ResourceCache snapshot via BuildResourceCacheSnapshot, backed
// entirely by RowStore (a type's rows live in exactly one RowStore entry
// regardless of which lane wrote them: Wave-1
// probe, top-level fetch, or a sparse FetchByIDs drill). On the normal
// startup path no list has been opened yet, so building from full-only
// entries would leave the first enrichment pass blind to siblings the
// probe alone has retained.
func (c *Core) ProbeEnrichment(ctx context.Context, clients *awsclient.ServiceClients, shortName string) ProbeEnrichmentResult {
	return c.probeEnrichmentHanded(ctx, clients, shortName, nil)
}

// probeEnrichmentHanded is ProbeEnrichment over the retained rows named in
// ids, every retained row when ids is nil.
func (c *Core) probeEnrichmentHanded(ctx context.Context, clients *awsclient.ServiceClients, shortName string, ids []string) ProbeEnrichmentResult {
	return c.probeEnrichmentOver(ctx, clients, shortName, c.handedRows(shortName, ids))
}

// handedRows is the retained rows of shortName named in ids, every retained
// row when ids is nil.
func (c *Core) handedRows(shortName string, ids []string) []resource.Resource {
	resources, _ := c.ProbeResources(shortName)
	if ids == nil {
		return resources
	}
	named := make(map[string]bool, len(ids))
	for _, id := range ids {
		named[id] = true
	}
	var kept []resource.Resource
	for _, r := range resources {
		if named[r.ID] {
			kept = append(kept, r)
		}
	}
	return kept
}

// probeEnrichmentOver is a sweep of shortName over resources, which it
// reports as the rows it was handed.
func (c *Core) probeEnrichmentOver(ctx context.Context, clients *awsclient.ServiceClients, shortName string, resources []resource.Resource) ProbeEnrichmentResult {
	r := c.probeEnrichmentRows(ctx, clients, shortName, resources, false, nil)
	r.Handed = make([]string, 0, len(resources))
	r.Judged = make(map[string]string, len(resources))
	for _, row := range resources {
		r.Handed = append(r.Handed, row.ID)
		r.Judged[row.ID] = judgedAs(row)
	}
	return r
}

// badgeLowerBound is issueLowerBound for a type file about to be written: the
// rows' own not-inspected marks, read under the store lock every writer holds.
func badgeLowerBound(shortName string, tf cache.TypeFile, pageTruncated bool) bool {
	marks, warnOnly := uninspectedFromCacheRows(tf.Rows)
	marked := uncountedMarks(shortName, rowsFromCacheRows(shortName, tf.Rows), marks, warnOnly)
	return issueLowerBound(shortName, pageTruncated, marked)
}

// rowCheckTimeout bounds the Wave 2 check of the one row an operator opened.
const rowCheckTimeout = 10 * time.Second

// EnrichmentPassTimeout bounds one type's background Wave 2 pass. It is the
// time EnrichmentCap rows take at 1 request a second, the slowest quota in
// awsclient.RequestQuotas a pass spends once per row, and rowCheckTimeout for
// the answers.
const EnrichmentPassTimeout = awsclient.EnrichmentCap*time.Second + rowCheckTimeout

// probeEnrichmentRows runs shortName's Wave-2 enricher over exactly the rows
// given: the type's retained rows for a sweep, one row for KindEnrichRow,
// which passes onDemand and the row's per-signal marks.
func (c *Core) probeEnrichmentRows(ctx context.Context, clients *awsclient.ServiceClients, shortName string, resources []resource.Resource, onDemand bool, rowMarks map[string][]string) ProbeEnrichmentResult {
	if clients == nil {
		return ProbeEnrichmentResult{
			ResourceType: shortName,
			Err:          domain.ErrClientMissing,
		}
	}
	e, ok := awsclient.Wave2EnricherFor(shortName)
	if !ok {
		return ProbeEnrichmentResult{ResourceType: shortName}
	}
	if kept := enrichableRows(shortName, e, resources); len(kept) < len(resources) {
		if len(kept) == 0 {
			return ProbeEnrichmentResult{ResourceType: shortName}
		}
		resources = kept
	}
	timeout := rowCheckTimeout
	if !onDemand {
		timeout, ctx = EnrichmentPassTimeout, awsclient.WithBackgroundCheck(ctx)
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// The enricher sees only the lists its registration declares, so a read
	// it does not declare comes back empty in every session rather than only
	// in the ones that never loaded that list. A declared list this session
	// has not observed — a list opened before any sweep — or holds only as
	// disk rows or rows added for a detail (awsclient.CachedList) is fetched
	// here, first page only, by the prefetch RunRelatedDef uses for a
	// NeedsTargetCache target; one that returned no row stays absent and its
	// rows are marked, and a failed read joins the result's error.
	loaded := c.BuildResourceCacheSnapshot()
	cacheSnap := make(resource.ResourceCache, len(e.Reads))
	var prefetchErrs []error
	for _, name := range e.Reads {
		if entry, ok := awsclient.CachedList(loaded, name); ok {
			cacheSnap[name] = entry
			continue
		}
		entry, ok, err := prefetchFirstPage(probeCtx, clients, name)
		if ok {
			cacheSnap[name] = entry
		}
		prefetchErrs = append(prefetchErrs, err)
	}

	result, err := e.Run(probeCtx, clients, resources, cacheSnap, onDemand, rowMarks)
	// A failed read explains the rows it left marked. It never turns an
	// answer into no answer: when the enricher marked nothing and failed on
	// nothing, no row's answer depended on the list.
	if prefetchErr := errors.Join(prefetchErrs...); err != nil || !answeredNobody(result, prefetchErr) {
		err = errors.Join(err, prefetchErr)
	}
	keepApplicable(resources, &result)
	if !answeredNobody(result, err) {
		writeDeclaredFields(shortName, resources, &result)
	}
	return ProbeEnrichmentResult{
		ResourceType:     shortName,
		Findings:         result.Findings,
		AttentionDetails: result.AttentionDetails,
		FieldUpdates:     result.FieldUpdates,
		TruncatedIDs:     result.TruncatedIDs,
		Marks:            result.Marks,
		Answered:         result.Answered,
		Err:              err,
	}
}

// answeredNobody is the one rule for an enricher call that came back with an
// error and nothing else — no finding, no field, no marked row. It is not a
// verdict on any row: the runner writes no field for it, and the sweep and
// the on-demand row check both leave the rows and the badge as they stand.
func answeredNobody(result awsclient.IssueEnricherResult, err error) bool {
	return err != nil && len(result.Findings) == 0 && len(result.FieldUpdates) == 0 && len(result.TruncatedIDs) == 0
}

// writeDeclaredFields gives every row the enricher answered — handed to it and
// not in result.Unreached — every field its type declares in
// IssueEnricherFieldKeys, empty where the enricher set no value. The fold
// merges fields into the row, so an answer that leaves a key out would
// otherwise keep the value an earlier answer wrote.
func writeDeclaredFields(shortName string, handed []resource.Resource, result *awsclient.IssueEnricherResult) {
	td := resource.FindResourceType(shortName)
	if td == nil || len(td.IssueEnricherFieldKeys) == 0 {
		return
	}
	if result.FieldUpdates == nil {
		result.FieldUpdates = make(map[string]map[string]string, len(handed))
	}
	for _, r := range handed {
		if _, unreached := result.Unreached[r.ID]; unreached || r.ID == "" {
			continue
		}
		fields := result.FieldUpdates[r.ID]
		if fields == nil {
			fields = make(map[string]string, len(td.IssueEnricherFieldKeys))
			result.FieldUpdates[r.ID] = fields
		}
		for _, k := range td.IssueEnricherFieldKeys {
			if _, ok := fields[k]; !ok {
				fields[k] = ""
			}
		}
	}
}

// keepApplicable is the Wave 2 emit door: of the findings an enricher raised
// on a row it was handed, only those catalog.Judge allows for the
// lifecycle and kind of the row, under the row's own type, reach the session.
// An account-wide answer keyed by an ID outside handed passes unjudged.
func keepApplicable(handed []resource.Resource, result *awsclient.IssueEnricherResult) {
	for _, r := range handed {
		if r.Type == "" {
			panic(fmt.Sprintf("keepApplicable: row %q carries no type", r.ID))
		}
		fs, ok := result.Findings[r.ID]
		if !ok {
			continue
		}
		details := result.AttentionDetails[r.ID]
		kept := make([]domain.Finding, 0, len(fs))
		for _, f := range fs {
			if !catalog.Judge(r.Type, f.Code, r) || !keepApplicableRows(f.Code, r, details) {
				delete(details, f.Code)
				continue
			}
			kept = append(kept, f)
		}
		result.Findings[r.ID] = kept
	}
}

// keepApplicableRows reports false for a finding that came with supporting
// rows when its declaration excludes every one of them for r's kind: the
// finding has nothing left to say there.
func keepApplicableRows(code domain.FindingCode, r resource.Resource, details map[domain.FindingCode]domain.AttentionDetail) bool {
	ad, ok := details[code]
	if !ok || len(ad.Rows) == 0 {
		return true
	}
	rows := make([]domain.DetailRow, 0, len(ad.Rows))
	for _, row := range ad.Rows {
		if catalog.RowApplies(r.Type, code, row.Label, r) {
			rows = append(rows, row)
		}
	}
	ad.Rows = rows
	details[code] = ad
	return len(rows) > 0
}

// enrichableRows drops the rows whose lifecycle class is tearing down, ended
// or pending deletion before the enricher, its cap and its declared reads see
// them: such a resource has no posture left to find, unless the enricher
// declares ReadsNonLive.
func enrichableRows(shortName string, e awsclient.IssueEnricher, rows []resource.Resource) []resource.Resource {
	td, ok := catalog.StateTable(shortName)
	if !ok || e.ReadsNonLive {
		return rows
	}
	kept := make([]resource.Resource, 0, len(rows))
	for _, r := range rows {
		if catalog.RowLifecycle(td, r).Live() {
			kept = append(kept, r)
		}
	}
	return kept
}

// prefetchFirstPage reads the first page of a list a reader needs and the
// session has not observed. A partial answer keeps the rows it read, marked
// truncated, because a row that did come back is evidence; ok is false only
// when no row came back. err is the fetch's own either way, for the caller
// to report.
func prefetchFirstPage(ctx context.Context, clients any, name string) (entry resource.ResourceCacheEntry, ok bool, err error) {
	if resource.GetPaginatedFetcher(name) == nil {
		return resource.ResourceCacheEntry{}, false, nil
	}
	fr, err := awsclient.FirstPage(ctx, clients, name)
	if err != nil && len(fr.Resources) == 0 {
		return resource.ResourceCacheEntry{}, false, err
	}
	return resource.ResourceCacheEntry{
		Resources:   fr.Resources,
		IsTruncated: awsclient.FetchIsPartial(fr, err) || fr.Pagination.LowerBound(),
		Pagination:  fr.Pagination,
	}, true, err
}

// BuildResourceCacheSnapshot returns a read-only snapshot of currently-loaded
// resource lists, keyed by resource short name, so enrichers see the full
// set (including out-of-scope entries pulled via FetchByIDs). Backed
// entirely by RowStore (a type's rows live in exactly one RowStore entry
// regardless of which lane wrote them, so there is no merge precedence to
// apply).
//
// A Partial (lazy-add) entry is marked IsTruncated=true because it is
// sparse (FetchByIDs, not a full first page); a full entry's own
// Pagination.IsTruncated carries through unchanged — first-page-only
// probe/disk rows are marked truncated so the orphan rule in cross-ref
// enrichers treats parent-not-found as "unknown, skip" rather than
// "definitively deleted". A disk-seeded entry is also marked
// FieldsOnly: its rows render and answer Fields lookups, but carry no
// RawStruct, so FetchRelatedTarget fetches the type live
// for a checker that matches on the SDK struct.
//
// A type observed with a zero-length Rows slice (Gen != 0, e.g. a live
// checker's CachedPages write-back reporting a genuinely empty-but-truncated
// or empty-complete first page) still gets a snapshot entry:
// only a never-observed type (Gen == 0) is skipped. Dropping an
// observed-empty entry here would make FetchRelatedTarget's `cache[target]`
// lookup miss and fall through to its own live re-fetch, discarding the
// exact IsTruncated signal this method exists to carry.
//
// Every RunRelatedDef caller — the TUI's per-def fan-out
// (runtime_adapter_related.go) and the executor's KindRelatedCheck case
// (executor.go) alike — builds its cacheSnap argument via this method, so
// both lanes see the identical IsTruncated-aware snapshot.
func (c *Core) BuildResourceCacheSnapshot() resource.ResourceCache {
	rowStoreAll := c.session.RowStore.SnapshotAll(true)
	snap := make(resource.ResourceCache, len(rowStoreAll))
	for shortName, tr := range rowStoreAll {
		if tr.Gen == 0 {
			continue
		}
		isTruncated := tr.Partial || tr.Pagination.LowerBound()
		// A Partial entry on a never-observed type also reports OriginDisk
		// (the zero value), but its rows came from FetchByIDs and are whole.
		snap[shortName] = resource.ResourceCacheEntry{
			Resources:   tr.Rows,
			IsTruncated: isTruncated,
			FieldsOnly:  tr.Origin == session.OriginDisk && !tr.Partial,
			Partial:     tr.Partial,
		}
	}
	return snap
}
