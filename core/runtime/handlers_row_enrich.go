// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package runtime

import (
	"maps"
	"slices"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// handleRowEnriched folds one row's on-demand Wave-2 answer (KindEnrichRow)
// onto that row alone. The sweep's answer for every other row stands: the
// session's uninspected set loses this id (or renames its check to the call
// that refused on demand), the row store folds this id, and the list and any
// open detail are patched for this id only.
func (c *Core) handleRowEnriched(msg messages.RowEnriched) ([]UIIntent, []TaskRequest) {
	canon := resource.CanonicalShortName(msg.ResourceType)
	td := resource.FindResourceType(canon)
	if td == nil {
		return nil, nil
	}
	// A refresh since the dispatch (the list's, or the menu's) asked for
	// every row again; an answer from before it is not the one asked for.
	if msg.Gen != c.session.EnrichmentGen || msg.TypeGen != c.session.EnrichmentTypeGenGet(canon) {
		return nil, nil
	}
	// The row keeps its mark and what it renders, and the operator hears why
	// (a marked, stale answer beats a confidently wrong clean one).
	answer := awsclient.IssueEnricherResult{Findings: msg.Findings, FieldUpdates: msg.FieldUpdates}
	if msg.Uninspected {
		answer.TruncatedIDs = map[string]string{msg.ResourceID: msg.Check}
	}
	failure := c.enrichFailure(canon, msg.Err)
	if answeredNobody(answer, msg.Err) {
		return failure, nil
	}

	set := c.session.EnrichmentTruncatedIDs[canon]
	perSignal := msg.Answered != nil
	if perSignal {
		c.recordSignalAnswer(canon, msg)
	}
	if msg.Uninspected {
		// Both surfaces read the mark from the session at their next build.
		if set == nil {
			set = make(map[string]string)
			c.session.EnrichmentTruncatedIDs[canon] = set
		}
		set[msg.ResourceID] = msg.Check
	} else {
		delete(set, msg.ResourceID)
	}
	warn := c.session.EnrichmentWarnOnlyMarks[canon]
	if msg.Uninspected && warnOnlyMark(canon, c.session.EnrichmentMarks[canon][msg.ResourceID]) {
		if warn == nil {
			warn = make(map[string]bool)
			c.session.EnrichmentWarnOnlyMarks[canon] = warn
		}
		warn[msg.ResourceID] = true
	} else {
		delete(warn, msg.ResourceID)
	}
	if !msg.Uninspected && !perSignal {
		answered := c.session.EnrichmentRowAnswered[canon]
		if answered == nil {
			answered = make(map[string]struct{})
			c.session.EnrichmentRowAnswered[canon] = answered
		}
		answered[msg.ResourceID] = struct{}{}
	}
	// A refused check can still have read a field (a count up to the page
	// that was refused); the field lands, the findings do not.
	c.AmendRows(canon, func(rows []resource.Resource) []resource.Resource {
		out := make([]resource.Resource, len(rows))
		copy(out, rows)
		for i := range out {
			if out[i].ID != msg.ResourceID {
				continue
			}
			switch {
			case perSignal:
				FoldWave2Answer(out[i:i+1], *td, msg.Findings, msg.AttentionDetails, nil, map[string][]domain.FindingCode{msg.ResourceID: msg.Answered})
			case !msg.Uninspected:
				ApplyWave2ToRow(&out[i], *td, msg.Findings, msg.AttentionDetails)
			}
			if updates := msg.FieldUpdates[msg.ResourceID]; len(updates) > 0 {
				fields := make(map[string]string, len(out[i].Fields)+len(updates))
				maps.Copy(fields, out[i].Fields)
				maps.Copy(fields, updates)
				out[i].Fields = fields
			}
		}
		return out
	})

	unified, truncated := c.issueBadge(canon)
	c.rescoreScanStatus(canon)
	// Saved the way the sweep's answer is, with the set as it now stands.
	var tasks []TaskRequest
	if save := c.snapshotRowStoreForSave(map[string]bool{canon: true}); save != nil {
		tasks = append(tasks, TaskRequest{Key: TaskKey{Kind: TaskKindSaveCache}, Payload: save})
	}
	rowIDs := []string{}
	findings, details := msg.Findings, msg.AttentionDetails
	switch {
	case perSignal:
		// The check answered some of the row's signals; the screens take the
		// row as the fold left it, every signal's codes included.
		rowIDs = append(rowIDs, msg.ResourceID)
		stored, storedDetails := c.storedWave2(canon)
		findings = map[string][]domain.Finding{msg.ResourceID: stored[msg.ResourceID]}
		details = map[string]map[domain.FindingCode]domain.AttentionDetail{msg.ResourceID: storedDetails[msg.ResourceID]}
	case !msg.Uninspected:
		rowIDs = append(rowIDs, msg.ResourceID)
	}
	intents := []UIIntent{
		PatchMenu{ResourceType: canon, Issues: unified, Truncated: truncated},
		PatchResourceList{
			ResourceType: canon,
			Issues:       &IssueBadgePatch{Count: unified, Truncated: truncated},
			Enrichment: &ListEnrichmentPatch{
				Findings:         findings,
				AttentionDetails: details,
				FieldUpdates:     msg.FieldUpdates,
				RowIDs:           rowIDs,
			},
		},
	}
	detail := PatchDetail{ResourceType: canon, ResourceID: msg.ResourceID, Region: msg.Region, FieldUpdates: msg.FieldUpdates}
	if len(rowIDs) > 0 {
		detail.EnrichmentFindings = map[string][]domain.Finding{msg.ResourceID: findings[msg.ResourceID]}
		detail.EnrichmentAttentionDetails = details
	}
	return append(append(intents, detail), failure...), tasks
}

// storedWave2 is the Wave 2 state the row store holds for every row of the
// type, in the shape a result carries it; a row with none is present with no
// findings, so a detail of it is cleared. A row the store no longer holds is
// absent: keepRowAnswers and keepSignalAnswers both read that absence as the
// row being gone, and give it nothing back.
func (c *Core) storedWave2(canon string) (map[string][]domain.Finding, map[string]map[domain.FindingCode]domain.AttentionDetail) {
	rows, _ := c.ProbeResources(canon)
	findings := make(map[string][]domain.Finding, len(rows))
	details := make(map[string]map[domain.FindingCode]domain.AttentionDetail, len(rows))
	for _, r := range rows {
		var wave2 []domain.Finding
		for _, f := range r.Findings {
			if f.IsWave2Sourced() {
				wave2 = append(wave2, f)
			}
		}
		findings[r.ID] = wave2
		details[r.ID] = maps.Clone(r.AttentionDetails)
	}
	return findings, details
}

// recordSignalAnswer stores a per-signal row check's outcome in the session:
// the row's merged marks, and the signals it took off the cap with the codes
// they own, which keepRowAnswers keeps against a sweep already in flight.
func (c *Core) recordSignalAnswer(canon string, msg messages.RowEnriched) {
	marks := c.session.EnrichmentMarks[canon]
	var cleared []string
	for name, causes := range marks[msg.ResourceID] {
		if _, still := msg.Marks[name]; slices.Contains(causes, awsclient.CheckCap) && !still {
			cleared = append(cleared, name)
		}
	}
	switch {
	case len(msg.Marks) == 0:
		delete(marks, msg.ResourceID)
	case marks == nil:
		c.session.EnrichmentMarks[canon] = map[string]map[string][]string{msg.ResourceID: msg.Marks}
	default:
		marks[msg.ResourceID] = msg.Marks
	}
	if len(cleared) == 0 {
		return
	}
	byRow := c.session.EnrichmentSignalAnswered[canon]
	if byRow == nil {
		byRow = make(map[string]session.SignalAnswer)
		c.session.EnrichmentSignalAnswered[canon] = byRow
	}
	prev := byRow[msg.ResourceID]
	for _, name := range cleared {
		if !slices.Contains(prev.Signals, name) {
			prev.Signals = append(prev.Signals, name)
		}
	}
	for _, code := range msg.Answered {
		if !slices.Contains(prev.Codes, code) {
			prev.Codes = append(prev.Codes, code)
		}
	}
	byRow[msg.ResourceID] = prev
}

// keepSignalAnswers is keepRowAnswers for a result with per-signal marks: a
// signal the sweep reports at its cap that a row check answered since keeps
// that answer — its mark goes, its codes join Answered and its findings are
// the row store's — and every other signal takes the sweep's answer.
func (c *Core) keepSignalAnswers(msg messages.EnrichmentChecked) messages.EnrichmentChecked {
	byRow := c.session.EnrichmentSignalAnswered[msg.ResourceType]
	e, ok := awsclient.Wave2EnricherFor(msg.ResourceType)
	if len(byRow) == 0 || !ok {
		return msg
	}
	stored, storedDetails := c.storedWave2(msg.ResourceType)
	truncated := maps.Clone(msg.TruncatedIDs)
	marks, answered := maps.Clone(msg.Marks), maps.Clone(msg.Answered)
	findings, details := maps.Clone(msg.Findings), maps.Clone(msg.AttentionDetails)
	if findings == nil {
		findings = make(map[string][]domain.Finding)
	}
	if details == nil {
		details = make(map[string]map[domain.FindingCode]domain.AttentionDetail)
	}
	if answered == nil {
		answered = make(map[string][]domain.FindingCode)
	}
	if truncated == nil {
		truncated = make(map[string]string)
	}
	for id, ans := range byRow {
		rowMarks := maps.Clone(marks[id])
		for _, name := range ans.Signals {
			if slices.Contains(rowMarks[name], awsclient.CheckCap) {
				delete(rowMarks, name)
			}
		}
		if len(rowMarks) == len(marks[id]) {
			continue
		}
		if _, held := stored[id]; !held {
			delete(truncated, id)
			delete(marks, id)
			delete(answered, id)
			continue
		}
		var kept []domain.FindingCode
		for _, code := range ans.Codes {
			if !slices.Contains(answered[id], code) {
				kept = append(kept, code)
			}
		}
		owned := func(f domain.Finding) bool { return slices.Contains(kept, f.Code) }
		var fs []domain.Finding
		for _, f := range findings[id] {
			if !owned(f) {
				fs = append(fs, f)
			}
		}
		ad := maps.Clone(details[id])
		for _, f := range stored[id] {
			if owned(f) {
				fs = append(fs, f)
				if d, ok := storedDetails[id][f.Code]; ok {
					if ad == nil {
						ad = make(map[domain.FindingCode]domain.AttentionDetail)
					}
					ad[f.Code] = d
				}
			}
		}
		findings[id], details[id] = fs, ad
		answered[id] = append(slices.Clone(answered[id]), kept...)
		if len(rowMarks) == 0 {
			delete(marks, id)
			delete(truncated, id)
			continue
		}
		marks[id] = rowMarks
		truncated[id] = e.ProjectMarks(rowMarks)
	}
	msg.TruncatedIDs, msg.Marks, msg.Answered = truncated, marks, answered
	msg.Findings, msg.AttentionDetails = findings, details
	return msg
}

// keepRowAnswers folds the rows a KindEnrichRow answered for into a sweep
// result that reports them at its cap: the sweep was dispatched before the
// answer landed and never looked at those rows, so they keep the answer —
// out of the uninspected set, and carrying the findings the row store holds
// for them, so the fold and the list store see them as answered. A sweep
// that did look at such a row (it is absent from TruncatedIDs, or refused
// by a named call) supersedes the answer.
func (c *Core) keepRowAnswers(msg messages.EnrichmentChecked) messages.EnrichmentChecked {
	if msg.Marks != nil {
		return c.keepSignalAnswers(msg)
	}
	rowAnswered := c.session.EnrichmentRowAnswered[msg.ResourceType]
	if len(rowAnswered) == 0 {
		return msg
	}
	stored, storedDetails := c.storedWave2(msg.ResourceType)
	truncated := maps.Clone(msg.TruncatedIDs)
	marks, answered := maps.Clone(msg.Marks), maps.Clone(msg.Answered)
	findings := maps.Clone(msg.Findings)
	details := maps.Clone(msg.AttentionDetails)
	for id := range rowAnswered {
		if !slices.Contains(awsclient.CausesOf(truncated[id]), awsclient.CheckCap) {
			continue
		}
		delete(truncated, id)
		delete(marks, id)
		delete(answered, id)
		wave2, held := stored[id]
		if !held || len(wave2) == 0 {
			continue
		}
		if findings == nil {
			findings = make(map[string][]domain.Finding)
		}
		findings[id] = wave2
		if len(storedDetails[id]) > 0 {
			if details == nil {
				details = make(map[string]map[domain.FindingCode]domain.AttentionDetail)
			}
			details[id] = storedDetails[id]
		}
	}
	msg.TruncatedIDs, msg.Findings, msg.AttentionDetails = truncated, findings, details
	msg.Marks, msg.Answered = marks, answered
	return msg
}
