// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package runtime

// helpers.go — session-state helpers on Core.
//
// These methods operate only on c.session fields and platform-agnostic packages
// (resource, aws/wave2.AllWave2).

import (
	"maps"
	"slices"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// applyEnrichment merges Wave-2 enrichment findings into every cached row of
// the given resource type. For each cached row it:
//
//  1. Strips any existing Wave-2 entries from r.Findings (fetchers write
//     Wave-1 Findings directly; nothing else needs re-derivation).
//  2. Appends every Wave-2 Finding from findings[r.ID] (when present) —
//     an enricher may emit more than one independently-evaluated condition
//     per resource.
//  3. Writes attentionDetails[r.ID] into r.AttentionDetails under the
//     matching FindingCode (the fold-layer re-keying from Resource.ID to
//     FindingCode).
//
// Folds Wave-2 findings into RowStore's retained rows for canon via
// AmendRows' copy-on-write mutation (a type's rows live in exactly one
// RowStore entry, so this is the only per-type-row destination). Amend's
// copy-on-write keeps a dispatch-time payload freeze intact — see
// RowStore.Amend's doc comment.
// uninspected names the rows this result could not speak for — the
// enricher's own TruncatedIDs. Threaded to FoldWave2Rows, which lands what the
// result proved for those rows and keeps the rest of their Wave-2 state.
func (c *Core) applyEnrichment(
	resourceType string,
	findings map[string][]domain.Finding,
	attentionDetails map[string]map[domain.FindingCode]domain.AttentionDetail,
	uninspected map[string]string,
	answered map[string][]domain.FindingCode,
	handed []string,
) {
	canon := resourceType
	var td resource.ResourceTypeDef
	if t := resource.FindResourceType(resourceType); t != nil {
		canon = t.ShortName
		td = *t
	} else {
		td = resource.ResourceTypeDef{ShortName: canon}
	}

	c.AmendRows(canon, func(rows []resource.Resource) []resource.Resource {
		if len(rows) == 0 {
			return rows
		}
		out := make([]resource.Resource, len(rows))
		copy(out, rows)
		FoldWave2Answer(out, td, findings, attentionDetails, SkipUnhanded(out, uninspected, handed), answered)
		return out
	})
}

// SkipUnhanded is uninspected widened by every row of rows a result was not
// handed: for those the result is no answer, so the fold keeps their state.
// A nil handed is a result for every row. The runtime's fold and the
// controller's both scope a result through it.
func SkipUnhanded(rows []resource.Resource, uninspected map[string]string, handed []string) map[string]string {
	if handed == nil {
		return uninspected
	}
	given := make(map[string]bool, len(handed))
	for _, id := range handed {
		given[id] = true
	}
	skip := maps.Clone(uninspected)
	if skip == nil {
		skip = make(map[string]string)
	}
	for _, r := range rows {
		if !given[r.ID] {
			skip[r.ID] = ""
		}
	}
	return skip
}

// FoldWave2Rows folds one Wave-2 result onto rows, in place. A row the result
// answered for takes the result's Wave-2 state whole. A row it marked not
// inspected (an id in uninspected, the enricher's TruncatedIDs) was answered
// only in part: every finding the result did prove for it lands, and every
// earlier Wave-2 finding the result says nothing about stays, because a check
// that did not answer is not a clean check. A nil uninspected folds every row — the plain
// full-result case, and the deliberate clear paths.
//
// The single decision of WHICH rows a result replaces, for both surfaces:
// the runtime's own fold above and the controller's (core/app/list_body.go's
// applyRowFindings, which writes the same result onto the rows on screen).
// Two loops deciding it independently is how a finding could vanish from the
// list while the file it was saved to kept it.
//
// In place: ApplyWave2ToRow replaces a row's Findings slice and
// AttentionDetails map with fresh allocations rather than writing into
// either, so a caller that must not disturb a shared backing array needs
// only a shallow copy of the slice itself first.
func FoldWave2Rows(
	rows []resource.Resource,
	td resource.ResourceTypeDef,
	findings map[string][]domain.Finding,
	attentionDetails map[string]map[domain.FindingCode]domain.AttentionDetail,
	uninspected map[string]string,
) {
	FoldWave2Answer(rows, td, findings, attentionDetails, uninspected, nil)
}

// FoldWave2Answer is FoldWave2Rows for a result that names, per row it
// answered in part, the codes its answering signals own (answered,
// IssueEnricherResult.Answered). Such a row is folded per signal: every one
// of those codes is replaced by the answer, so a finding a read that answered
// no longer raises clears even while another read of the row failed, and
// every other code is kept as it was.
func FoldWave2Answer(
	rows []resource.Resource,
	td resource.ResourceTypeDef,
	findings map[string][]domain.Finding,
	attentionDetails map[string]map[domain.FindingCode]domain.AttentionDetail,
	uninspected map[string]string,
	answered map[string][]domain.FindingCode,
) {
	for i := range rows {
		codes, perSignal := answered[rows[i].ID]
		_, marked := uninspected[rows[i].ID]
		partial := marked || perSignal
		if partial && len(findings[rows[i].ID]) == 0 && len(codes) == 0 {
			continue
		}
		foldWave2(&rows[i], td, findings, attentionDetails, partial, codes)
	}
}

// ApplyWave2ToRow strips any existing Wave-2 entries from r.Findings, then
// appends every per-row Wave-2 Finding for r.ID (an enricher may emit more
// than one independently-evaluated condition per resource; dedupe by Code
// guards against an enricher accidentally emitting the same Code twice) and
// writes each Finding's OWN AttentionDetail, looked up by (r.ID, Finding.Code)
// in attentionDetails. Nil findings/attentionDetails behaves as the clear
// path (strip only, no Wave-2 appended).
func ApplyWave2ToRow(
	r *domain.Resource,
	td resource.ResourceTypeDef,
	findings map[string][]domain.Finding,
	attentionDetails map[string]map[domain.FindingCode]domain.AttentionDetail,
) {
	foldWave2(r, td, findings, attentionDetails, false, nil)
}

// foldWave2 is ApplyWave2ToRow with one switch: partial strips only the
// Wave-2 codes the result carries for the row and the answered codes,
// keeping the rest.
func foldWave2(
	r *domain.Resource,
	td resource.ResourceTypeDef,
	findings map[string][]domain.Finding,
	attentionDetails map[string]map[domain.FindingCode]domain.AttentionDetail,
	partial bool,
	answered []domain.FindingCode,
) {
	if r == nil {
		return
	}
	fs := findings[r.ID]
	// Strip any existing wave2 entries; fetchers write wave1 Findings directly.
	// Builds a NEW backing array rather than compacting r.Findings in
	// place (r.Findings[n] = f) — applyEnrichment's row copy is shallow, so an
	// in-place compaction here would mutate the backing array still shared
	// with prior snapshots/retained rows.
	out := make([]domain.Finding, 0, len(r.Findings))
	stale := make(map[domain.FindingCode]bool, len(r.Findings))
	for _, f := range r.Findings {
		if f.IsWave2Sourced() && (!partial || slices.Contains(answered, f.Code) || slices.ContainsFunc(fs, func(g domain.Finding) bool { return g.Code == f.Code })) {
			stale[f.Code] = true
			continue
		}
		out = append(out, f)
	}
	r.Findings = out
	// The fold owns exactly the wave-2 slice: the outgoing findings' codes and
	// nothing else. Wave-1 supporting rows come from data only the fetcher
	// holds and nothing re-derives them, so dropping the whole map would lose
	// them for the rest of the row's life. Rebuilt into a NEW map for the same
	// reason the findings slice is: applyEnrichment's row copy is shallow.
	r.AttentionDetails = keepingCodes(r.AttentionDetails, stale)

	if len(fs) == 0 {
		return
	}

	adByCode := attentionDetails[r.ID]
	seen := make(map[domain.FindingCode]bool, len(fs))
	for _, f := range fs {
		if f.Phrase == "" || seen[f.Code] {
			continue
		}
		seen[f.Code] = true
		// The provenance is stamped here and nowhere else: this is the only
		// point that knows which registered type's enricher produced fs, so
		// an enricher can neither spell its own short name wrong nor spell it
		// two ways at two call sites. "wave2:<short>" is the form the readers
		// test for (Finding.IsWave2Sourced, and app_enrich_fold's
		// primaryWave2Finding / wave2FindingsByID / stripWave2).
		f.Source = "wave2:" + td.ShortName
		r.Findings = append(r.Findings, f)
		// Each Finding gets its OWN AttentionDetail by its Code — a resource
		// with more than one independently-evaluated condition keeps every
		// condition's own supporting rows, none crowded out by another.
		if ad, ok := adByCode[f.Code]; ok && len(ad.Rows) > 0 {
			if r.AttentionDetails == nil {
				r.AttentionDetails = make(map[domain.FindingCode]domain.AttentionDetail, 1)
			}
			r.AttentionDetails[f.Code] = ad
		}
	}
	// The findings the fold kept and the ones it appended interleave by the
	// signal that raises each, as a whole answer would have stated them.
	if e, ok := awsclient.Wave2EnricherFor(td.ShortName); ok {
		e.OrderFindings(r.Findings)
	}
}

// keepingCodes copies ad without the entries named in drop, returning nil when
// nothing survives so a row with no supporting rows keeps its zero value.
func keepingCodes(
	ad map[domain.FindingCode]domain.AttentionDetail,
	drop map[domain.FindingCode]bool,
) map[domain.FindingCode]domain.AttentionDetail {
	var kept map[domain.FindingCode]domain.AttentionDetail
	for code, detail := range ad {
		if drop[code] {
			continue
		}
		if kept == nil {
			kept = make(map[domain.FindingCode]domain.AttentionDetail, len(ad))
		}
		kept[code] = detail
	}
	return kept
}
