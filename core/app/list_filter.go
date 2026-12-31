// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package app

import (
	"context"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
)

// relatedIDSubset applies the related-drill prefilter: when RelatedIDSet is
// non-nil (empty for a "(0+)" drill), only rows the drill's own check named
// pass. The one owner of that rule — the rendered rows and the title's count
// both read it, so a drill can never title the type's whole population over
// the ten rows it is showing.
func relatedIDSubset(ls *ListState, base []resource.Resource) []resource.Resource {
	if ls.RelatedIDSet == nil {
		return base
	}
	subset := make([]resource.Resource, 0, len(ls.RelatedIDSet))
	for _, r := range base {
		if _, ok := ls.RelatedIDSet[r.ID]; ok {
			subset = append(subset, r)
		}
	}
	return subset
}

func (c *Controller) applyListFilters(ls *ListState, typeName string, base []resource.Resource) []resource.Resource {
	td, columns := c.listColumnsAndTypeLocked(typeName)
	return applyListFiltersWith(ls, td, columns, base)
}

// applyListFiltersWith is applyListFilters with its controller reads hoisted
// into arguments, so an off-lock build (listBodyBuild.run) and the locked
// callers run the identical filter chain rather than two spellings of it.
func applyListFiltersWith(ls *ListState, td *resource.ResourceTypeDef, columns []ColumnDef, base []resource.Resource) []resource.Resource {
	// RelatedIDSet prefilter: when non-nil (even if empty), only IDs in the set pass.
	base = relatedIDSubset(ls, base)

	// Text filter. The columns are resolved the way the list resolves them, so
	// the filter compares the strings the rows on screen are made of.
	result := listFilterResources(ls.Filter, columns, td, base)

	// The issues-only filter keeps exactly the rows the issue count counts.
	if ls.AttentionOnly && td != nil {
		kept := make([]resource.Resource, 0, len(result))
		for _, r := range result {
			if runtime.IsIssueRow(*td, r) {
				kept = append(kept, r)
			}
		}
		result = kept
	}

	return result
}

// listFilterResources is the pure text-filter, and the only one. It matches
// the row's identity, every cell the row renders, every finding phrase, and
// the lifecycle value of a type with a state table (listRowMatches).
//
// Cells rather than raw Fields values: the operator types what the screen
// showed them. A humanized column renders "task failed to start" and the AWS
// constant behind it appears nowhere, so the constant matches nothing and the
// words do — and a Fields entry no column shows cannot pull in a row for a
// reason the operator can neither see nor guess. columns and td are what the
// list itself resolved, so the two cannot disagree about what a cell says.
func listFilterResources(query string, columns []ColumnDef, td *resource.ResourceTypeDef, resources []resource.Resource) []resource.Resource {
	if query == "" {
		return resources
	}
	q := strings.ToLower(query)
	result := make([]resource.Resource, 0, len(resources))
	for _, r := range resources {
		if listRowMatches(q, columns, td, r) {
			result = append(result, r)
		}
	}
	return result
}

// listRowMatches reports whether one row answers the (already lowercased)
// query on any of the three things an operator can read off it, or on the
// status value the row stores under its type's status key, which a healthy
// row does not draw in its Status cell and an operator still filters by
// ("running", "attached", "healthy").
func listRowMatches(q string, columns []ColumnDef, td *resource.ResourceTypeDef, r resource.Resource) bool {
	if strings.Contains(strings.ToLower(r.ID), q) || strings.Contains(strings.ToLower(r.Name), q) {
		return true
	}
	if td != nil && strings.Contains(strings.ToLower(r.Fields[td.StatusKey()]), q) {
		return true
	}
	for _, col := range columns {
		if strings.Contains(strings.ToLower(ExtractCellValue(col, td, r)), q) {
			return true
		}
	}
	for _, f := range r.Findings {
		if strings.Contains(strings.ToLower(f.Phrase), q) {
			return true
		}
	}
	return false
}

// listSortResources sorts resources by ls.SortCol/SortDir. No-op when SortCol
// is empty.
//
// columns is the resolved set the list is rendering, so the comparator reads
// the same Path, Kind and identity election the cells were
// extracted with. A set resolved separately here would sort by a column the
// list does not show, and would compare every row that only the identity
// column can distinguish — a warm-cache replay, a degraded fetch — as equal.
func listSortResources(columns []ColumnDef, td *resource.ResourceTypeDef, ls *ListState, resources []resource.Resource) []resource.Resource {
	if ls.SortCol == "" || len(resources) == 0 {
		return resources
	}

	col := ColumnDef{Key: ls.SortCol}
	if i := SortColIndex(columns, ls.SortCol); i >= 0 {
		col = columns[i]
	}

	sortAsc := ls.SortDir != "desc"
	out := make([]resource.Resource, len(resources))
	copy(out, resources)

	sort.SliceStable(out, func(i, j int) bool {
		a := out[i]
		b := out[j]

		// The value under the cell, on every frame, ordered by its kind. A live
		// row still carries its SDK struct and a replayed one does not, so the
		// value is the machine form both frames hold: the one the fetcher
		// stored, or the one the cache materialized from the struct.
		va, kind := sortValue(col, td, a)
		vb, _ := sortValue(col, td, b)
		c := domain.CompareValues(kind, va, vb)
		if sortAsc {
			return c < 0
		}
		return c > 0
	})
	return out
}

// reapplyCheckerAgainst re-runs THIS list screen's own reapply checker against
// newPage and merges returned IDs into ls.RelatedIDSet. The checker lives on the
// ListState (set by patchListReapplyChecker), so a screen with no checker — a
// normal, non-related list — is a no-op and can never be filtered by a stale
// checker left over from a popped related list. typeName only keys the synthetic
// cache the checker scans. The checker reads the page as the live check read its
// own, with the session's account and the list's Region, and makes no call.
func (c *Controller) reapplyCheckerAgainst(ls *ListState, typeName string, newPage []resource.Resource) {
	if ls == nil {
		return
	}
	c.keepCountedRows(ls, typeName)
	// A target named by an ARN its ID cannot be read out of (a secret's random
	// suffix) is the row that carries the ARN.
	for _, r := range newPage {
		if _, named := ls.RelatedIDSet[r.Fields["arn"]]; named && r.ID != "" {
			ls.RelatedIDSet[r.ID] = struct{}{}
			ls.rowsVersion++
		}
	}
	if ls.reapplyChecker == nil || len(newPage) == 0 {
		return
	}
	// One page is a part of the list, and says so to a checker that would read
	// a missing row as absent.
	synth := resource.ResourceCache{
		typeName: resource.ResourceCacheEntry{Resources: newPage, IsTruncated: true},
	}
	result := ls.reapplyChecker(context.Background(), c.core.Clients().IdentityIn(ls.Region), ls.reapplySource, synth)
	if len(result.ResourceIDs()) == 0 {
		return
	}
	if ls.RelatedIDSet == nil {
		ls.RelatedIDSet = make(map[string]struct{}, len(result.ResourceIDs()))
	}
	for _, id := range result.ResourceIDs() {
		if id != "" {
			ls.RelatedIDSet[id] = struct{}{}
		}
	}
	ls.rowsVersion++
}

// keepCountedRows puts the rows the related row counted on the list its drill
// opened: one read by ID may be on no page of the type's list (a key AWS
// manages, another account's image), and a page load replaces the rows. The
// session holds no row of another Region.
func (c *Controller) keepCountedRows(ls *ListState, typeName string) {
	if !ls.openDrill || ls.Region != "" {
		return
	}
	var kept []resource.Resource
	for _, r := range c.core.AnyLaneResources(typeName) {
		if _, counted := ls.RelatedIDSet[r.ID]; counted && !slices.ContainsFunc(ls.Rows, func(row resource.Resource) bool { return row.ID == r.ID }) {
			kept = append(kept, r)
		}
	}
	if len(kept) > 0 {
		ls.Rows = slices.Concat(ls.Rows, kept)
		ls.rowsVersion++
	}
}

// ApplyEnrichmentState stores Wave-2 enrichment results for typeName.
// Mirrors ResourceListModel.SetEnrichmentState. issueCount is always treated
// as an authoritative Wave-2 result — every caller of this exported entry
// point (ResourceListModel, tests) passes a real observed count, never a
// defensive placeholder. findings/details carry every independently-
// evaluated Wave-2 condition per resource (never a single worst-severity
// representative).
func (c *Controller) ApplyEnrichmentState(typeName string, issueCount int, truncated bool, findings map[string][]domain.Finding, details map[string]map[domain.FindingCode]domain.AttentionDetail) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.applyEnrichmentState(typeName, issueCount, truncated, findings, details, true)
}

// applyEnrichmentState is the lock-free implementation of ApplyEnrichmentState.
// authoritative marks whether issueCount is a confirmed Wave-2 result (true)
// or a defensive fallback standing in for "no result carried" (false — used
// by intents.go's PatchResourceList case when v.Issues is nil, so a
// fabricated 0/false does not falsely mark the type's issue badge Known).
// Callers must hold c.mu (write).
func (c *Controller) applyEnrichmentState(typeName string, issueCount int, truncated bool, findings map[string][]domain.Finding, details map[string]map[domain.FindingCode]domain.AttentionDetail, authoritative bool) {
	// The enricher's wording is built from AWS-supplied text too — the same
	// boundary the loaded page crosses, one lane over. The result maps belong
	// to the lane that built them, so the cleaned copies go into maps of this
	// function's own.
	cleanFindings := make(map[string][]domain.Finding, len(findings))
	for id, fs := range findings {
		cleanFindings[id] = domain.SanitizedFindings(fs)
	}
	findings = cleanFindings
	cleanDetails := make(map[string]map[domain.FindingCode]domain.AttentionDetail, len(details))
	for id, m := range details {
		cleanDetails[id] = domain.SanitizedAttentionDetails(m)
	}
	details = cleanDetails
	if c.enrichmentStore == nil {
		c.enrichmentStore = make(map[string]map[string][]domain.Finding)
	}
	if c.enrichmentDetails == nil {
		c.enrichmentDetails = make(map[string]map[string]map[domain.FindingCode]domain.AttentionDetail)
	}
	c.enrichmentStore[typeName] = findings
	c.enrichmentDetails[typeName] = details
	c.enrichmentGen++
	c.syncEnrichmentBadge(typeName, issueCount, truncated, authoritative)
}

// mergeEnrichmentRows is applyEnrichmentState for a result that answers for
// ids alone (ListEnrichmentPatch.RowIDs): those ids are replaced in the
// store — present in findings or gone from it — and every other row's entry
// stands.
func (c *Controller) mergeEnrichmentRows(typeName string, issueCount int, truncated bool, findings map[string][]domain.Finding, details map[string]map[domain.FindingCode]domain.AttentionDetail, ids []string, authoritative bool) {
	if c.enrichmentStore == nil {
		c.enrichmentStore = make(map[string]map[string][]domain.Finding)
	}
	if c.enrichmentDetails == nil {
		c.enrichmentDetails = make(map[string]map[string]map[domain.FindingCode]domain.AttentionDetail)
	}
	if c.enrichmentStore[typeName] == nil {
		c.enrichmentStore[typeName] = make(map[string][]domain.Finding)
	}
	if c.enrichmentDetails[typeName] == nil {
		c.enrichmentDetails[typeName] = make(map[string]map[domain.FindingCode]domain.AttentionDetail)
	}
	for _, id := range ids {
		if fs := domain.SanitizedFindings(findings[id]); len(fs) > 0 {
			c.enrichmentStore[typeName][id] = fs
		} else {
			delete(c.enrichmentStore[typeName], id)
		}
		if ad := domain.SanitizedAttentionDetails(details[id]); len(ad) > 0 {
			c.enrichmentDetails[typeName][id] = ad
		} else {
			delete(c.enrichmentDetails[typeName], id)
		}
	}
	c.enrichmentGen++
	c.syncEnrichmentBadge(typeName, issueCount, truncated, authoritative)
}

// syncEnrichmentBadge is the menu issue-badge sync behind both store writes:
// the in-list Wave-2 enrichment lane is the ONLY in-session source of the
// menu issue badge for renderers that run no background availability sweep
// (the web/headless lane), through the shared syncMenuIssueCount chokepoint.
// authoritative propagates the caller's own authority over issueCount: when
// true (issueCount IS the confirmed Wave-2 result for the type), even a
// genuine zero flips IssueKnown.
func (c *Controller) syncEnrichmentBadge(typeName string, issueCount int, truncated, authoritative bool) {
	canon := resource.CanonicalShortName(typeName)
	if ms := c.rootMenuState(); ms != nil {
		// authoritative propagates the caller's own authority over issueCount:
		// when true (issueCount IS the confirmed Wave-2 result for canon), even
		// a genuine zero must flip IssueKnown — otherwise a clean type stays
		// "unknown" forever.
		c.syncMenuIssueCount(ms, canon, issueCount, truncated, authoritative)

		// Persist, mirroring syncExactTotalToMenu's disk-write half (the
		// badge must survive a restart). Best-effort, same as the
		// sweep lane — AmendRows (called by applyRowFindings right after this
		// in the PatchResourceList intent path) only mutates the in-memory
		// RowStore and never reaches store.SaveType, so without this call the
		// badge this function just raised would be lost on the next launch
		// even though it is visible for the rest of the session.
		c.persistMenuAvailabilityCache()
	}
}

// sessionWave2Locked is the session's Wave-2 answer for typeName as a screen
// read in region ("" for the session's) sees it: the per-resource findings
// (every independently-evaluated condition) and the rows the enricher could
// not inspect. A name-keyed type can hold the same ID in two Regions, and the
// sweep and its marks speak for the session Region only, so a screen read
// elsewhere sees neither.
//
// Both maps are copies. A list build reads them off the lock while a row
// check, handled on another goroutine in the web lane, writes the originals
// in place.
func (c *Controller) sessionWave2Locked(typeName, region string) (map[string][]domain.Finding, map[string]string) {
	findings, marks := c.liveWave2Locked(typeName, region)
	return maps.Clone(findings), maps.Clone(marks)
}

// liveWave2Locked is sessionWave2Locked without the copies, for a caller
// that reads the maps under the lock and keeps no reference to them.
//
// The marks live in the session alone (Core.EnrichmentTruncatedIDs, keyed by
// ShortName), so a refresh that clears them there cannot leave a stale "not
// inspected" here.
func (c *Controller) liveWave2Locked(typeName, region string) (map[string][]domain.Finding, map[string]string) {
	if c.localRegion(region) != "" {
		return nil, nil
	}
	return c.enrichmentStore[typeName], c.core.EnrichmentTruncatedIDs(resource.CanonicalShortName(typeName))
}

// listEnrichmentDetails returns the per-resource, per-FindingCode nested
// AttentionDetail map for typeName, or nil.
func (c *Controller) listEnrichmentDetails(typeName string) map[string]map[domain.FindingCode]domain.AttentionDetail {
	if c.enrichmentDetails == nil {
		return nil
	}
	return c.enrichmentDetails[typeName]
}
