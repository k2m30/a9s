// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// snapshot_cross_ref.go — generic Wave-1 cross-ref enricher pattern shared
// across snapshot resource types (dbi-snap, dbc-snap, future ebs-snap).
//
// Two signals fire from sibling-cache scans (zero AWS API calls):
//
//  1. orphan: snapshot's parent identifier NOT found in the loaded parent
//     cache, AND the cache is not truncated.
//     Phrase: the code's own, from the catalog.
//
//  2. past-retention: automated snapshot older than the parent's
//     `BackupRetentionPeriod` (1.0× — no multiplier; the operator's
//     declared retention IS the policy). Only fires when the parent IS in
//     the cache, the snapshot is "automated", and the parent retention > 0.
//     Phrase: the code's own, from the catalog.
//
// Both signals are read from the in-memory ResourceCache, so the helper makes
// no SDK call of its own unless PublicAttr is set. They are emitted as
// findings on IssueEnricherResult, which runtime.ApplyWave2ToRow folds onto
// the row: the detail view's Attention section lists them, and the list's
// status cell renders the worst one's phrase. Re-running the helper on the
// same rows emits the same findings, and setWave2Finding keeps one entry per
// code, so a second pass adds nothing.
//
// Retention-rule-disabled mode: when a future consumer's parent type has no
// retention concept (e.g. ebs-snap on ec2.Volume), set
// `RetentionEnabled: false` and only the orphan rule fires.
package aws

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// SnapshotCrossRefConfig parameterizes the cross-ref enricher pattern shared
// across snapshot resource types.
type SnapshotCrossRefConfig struct {
	ShortName string

	// ParentShortName is the resource type whose ResourceCache entry the
	// helper scans for parents (e.g. "dbi", "dbc", "ec2").
	ParentShortName string

	// GetParentID extracts the parent identifier from a snapshot's RawStruct.
	// Returns ("", false) when the snapshot has no parent reference — the
	// helper skips the row in that case (no orphan, no retention).
	GetParentID func(snapRaw any) (string, bool)

	// ParentIsLocal reports whether the snapshot's parent belongs in this
	// account and region's parent list. A copy from another region or account
	// names a parent that list never holds, so its absence proves nothing.
	// Nil means every parent is local.
	ParentIsLocal func(snapRaw any) bool

	// IsParent reports whether parent is the snapshot's parent. Nil matches
	// parent.ID against GetParentID.
	IsParent func(snapRaw any, parent resource.Resource) bool

	// GetCreatedAt extracts the snapshot creation time from RawStruct.
	// Returns (zero, false) if absent — past-retention rule skips this row.
	// Required when RetentionEnabled is true; may be nil otherwise.
	GetCreatedAt func(snapRaw any) (time.Time, bool)

	// GetParentRetention extracts the BackupRetentionPeriod (in days) from
	// the parent's RawStruct. Returns (0, false) when absent or zero — the
	// past-retention rule will not fire on this row.
	// Required when RetentionEnabled is true; may be nil otherwise.
	GetParentRetention func(parentRaw any) (int32, bool)

	// ParentRowLabel is the FindingRow label used to cite the parent in the
	// detail-view Attention section (e.g. "Source DB" for dbi, "Source
	// Cluster" for dbc). It is reused for both the orphan citation row AND
	// the past-retention parent-cite row.
	ParentRowLabel string

	// ParentNoun names the parent kind in the orphan row when IsParent
	// rejects a loaded row that carries the snapshot's parent name: that row
	// is a later instance or cluster created under the name.
	ParentNoun string

	// RetentionEnabled gates the past-retention rule. Set false for snapshot
	// types whose parent has no retention concept (e.g. future ebs-snap, where
	// ec2.Volume has no BackupRetentionPeriod). When false, only the orphan
	// rule fires; GetParentRetention/GetCreatedAt may be nil.
	RetentionEnabled bool

	// OrphanCode is the canonical FindingCode emitted when the orphan rule
	// fires (e.g. "dbi-snap.orphan"). Required.
	OrphanCode domain.FindingCode
	// PastRetentionCode is the canonical FindingCode emitted when the past-
	// retention rule fires (e.g. "dbi-snap.past-retention"). Required when
	// RetentionEnabled is true.
	PastRetentionCode domain.FindingCode

	// Held, when non-nil, reads from cache the snapshots something registered
	// is created from: such a snapshot is no orphan whatever became of its
	// parent. A non-empty check says the holders were read from an incomplete
	// list, so a snapshot whose parent is gone and that no read holder names
	// is not inspected under check.
	Held func(cache resource.ResourceCache) (held map[string]bool, check string)

	// PublicAttr, when non-nil, reads one snapshot's share attributes from
	// AWS so the helper can report a snapshot shared with every account.
	// This is the one part of the helper that makes an API call; consumers
	// that leave it nil stay a zero-call cross-ref scan. The returned
	// attributes are normalized so a single parser answers for the rds and
	// docdb SDKs alike.
	PublicAttr func(ctx context.Context, clients *ServiceClients, snap resource.Resource) ([]snapshotAttribute, error)
	// PublicCode is the finding emitted when PublicAttr reports a restore
	// grant to the "all" group. Required when PublicAttr is non-nil.
	PublicCode domain.FindingCode
}

// snapshotAttribute is one snapshot share attribute, normalized away from the
// rds / docdb SDK types that carry the same two fields under different names.
type snapshotAttribute struct {
	Name   string
	Values []string
}

// restoreSharedWithAll reports whether attrs grants restore to the "all"
// group — AWS's spelling of "every AWS account on earth". This is the single
// parser behind both the dbi-snap and dbc-snap public checks.
func restoreSharedWithAll(attrs []snapshotAttribute) bool {
	for _, a := range attrs {
		if !strings.EqualFold(a.Name, "restore") {
			continue
		}
		if slices.ContainsFunc(a.Values, func(v string) bool { return strings.EqualFold(v, "all") }) {
			return true
		}
	}
	return false
}

// EnrichSnapshotCrossRef returns an IssueEnricherFunc that applies the
// orphan + past-retention pattern parameterized by cfg. The returned closure
// is wired into the catalog.ResourceTypeDef.Wave2 field of the snapshot type
// (catalog_databases.go entries for dbi-snap, dbc-snap, etc.).
//
// Contract: zero API calls, idempotent on repeated runs (Findings overwrites
// per resource ID).
func EnrichSnapshotCrossRef(cfg SnapshotCrossRefConfig) IssueEnricherFunc {
	return func(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {

		result := IssueEnricherResult{
			Findings:         make(map[string][]domain.Finding),
			AttentionDetails: make(map[string]map[domain.FindingCode]domain.AttentionDetail),
			TruncatedIDs:     make(map[string]string),
			FieldUpdates:     make(map[string]map[string]string),
		}

		publicErr := enrichSnapshotPublicShare(ctx, cfg, clients, resources, &result)

		localParentID := func(raw any) string {
			parentID, ok := cfg.GetParentID(raw)
			if !ok || (cfg.ParentIsLocal != nil && !cfg.ParentIsLocal(raw)) {
				return ""
			}
			return parentID
		}

		// A parent list not loaded in full judges only the snapshots whose
		// parent it holds; every other snapshot with a parent is marked. The
		// default lookup is by ID, which a degraded parent row still carries;
		// IsParent reads a parent's details.
		parentList := completeIDList
		if cfg.IsParent != nil {
			parentList = completeList
		}
		parents, parentCheck := parentList(cache, cfg.ParentShortName)

		var held map[string]bool
		heldCheck := ""
		if cfg.Held != nil {
			held, heldCheck = cfg.Held(cache)
		}

		parentByID := make(map[string]resource.Resource, len(parents))
		for _, p := range parents {
			parentByID[p.ID] = p
		}
		findParent := func(raw any, parentID string) (resource.Resource, bool) {
			if cfg.IsParent == nil {
				p, ok := parentByID[parentID]
				return p, ok
			}
			i := slices.IndexFunc(parents, func(p resource.Resource) bool { return cfg.IsParent(raw, p) })
			if i < 0 {
				return resource.Resource{}, false
			}
			return parents[i], true
		}

		for _, res := range resources {
			parentID := localParentID(res.RawStruct)
			if parentID == "" {
				continue
			}

			parent, parentFound := findParent(res.RawStruct, parentID)

			var code domain.FindingCode
			var values []string
			var rows []domain.DetailRow

			switch {
			case !parentFound:
				// A snapshot a holder keeps is not an orphan whatever the
				// parent list holds. Otherwise a parent absent from a list
				// not loaded in full is non-definitive — skip rather than
				// emit a false positive, and say so.
				if held[res.ID] {
					continue
				}
				if parentCheck != "" {
					markUninspected(&result, res.ID, parentCheck)
					continue
				}
				if heldCheck != "" {
					markUninspected(&result, res.ID, heldCheck)
					continue
				}
				code = cfg.OrphanCode
				suffix := " (not in loaded list)"
				if _, named := parentByID[parentID]; named {
					suffix = " (a newer " + cfg.ParentNoun + " has this name)"
				}
				rows = append(rows, domain.DetailRow{
					Label: cfg.ParentRowLabel,
					Value: parentID + suffix,
					Tier:  tierOf(code),
				})
			case cfg.RetentionEnabled:
				createdAt, hasCreated := cfg.GetCreatedAt(res.RawStruct)
				retention, hasRetention := cfg.GetParentRetention(parent.RawStruct)
				if !hasCreated || !hasRetention || !catalog.AppliesToRow(cfg.ShortName, cfg.PastRetentionCode, res) {
					continue
				}
				if retention <= 0 {
					continue
				}
				ageD := int(time.Since(createdAt).Hours() / 24)
				retentionD := int(retention)
				if ageD <= retentionD {
					continue
				}
				overD := ageD - retentionD
				code, values = cfg.PastRetentionCode, []string{strconv.Itoa(overD)}
				rows = append(rows, domain.DetailRow{
					Label: cfg.ParentRowLabel,
					Value: parent.ID,
					Tier:  tierOf(code),
				})
				rows = append(rows, domain.DetailRow{
					Label: "Retention",
					Value: fmt.Sprintf("%d days", retention),
					Tier:  tierOf(code),
				})
				rows = append(rows, domain.DetailRow{
					Label: "Created",
					Value: createdAt.Format("2006-01-02"),
					Tier:  tierOf(code),
				})
			default:
				// Parent found but retention rule disabled — nothing to emit.
				continue
			}

			if code == "" {
				continue
			}

			setWave2Finding(&result, res.ID, code, rows, values...)
		}

		return result, publicErr
	}
}

// enrichSnapshotPublicShare runs cfg.PublicAttr over the snapshots (cap
// EnrichmentCap) and emits the "shared with all AWS accounts" finding for
// each one whose restore attribute names the "all" group. A per-snapshot
// failure marks that snapshot skipped and never hides the others.
func enrichSnapshotPublicShare(
	ctx context.Context,
	cfg SnapshotCrossRefConfig,
	clients *ServiceClients,
	resources []resource.Resource,
	result *IssueEnricherResult,
) error {
	if cfg.PublicAttr == nil || clients == nil {
		return nil
	}
	// A snapshot of a kind that cannot be shared has no share attribute to ask
	// about.
	resources = capAtEnrichmentCap(result, resources, func(res resource.Resource) bool {
		return rowAppliesAny(cfg.ShortName, res, cfg.PublicCode)
	}, resourceIDsOf)
	n := len(resources)
	var failures []Failure
	var mu sync.Mutex
	loopErr := ForEachRow(ctx, result, resourceIDs(resources), EnrichmentParallelism, func(i int) {
		res := resources[i]
		if res.ID == "" {
			return
		}
		attrs, err := cfg.PublicAttr(ctx, clients, res)
		mu.Lock()
		defer mu.Unlock()
		var unusable UnusableAnswerErr
		switch {
		case errors.As(err, &unusable):
			MarkUnusable(result, res.ID, &failures, unusable.Error())
			return
		case err != nil:
			MarkSkipped(result, res.ID, &failures, err)
			return
		}
		if !restoreSharedWithAll(attrs) {
			return
		}
		setWave2Finding(result, res.ID, cfg.PublicCode, []domain.DetailRow{{Label: "Restore", Value: "all", Tier: tierOf(cfg.PublicCode)}})

	})
	return errors.Join(loopErr, AggregateFailures("snapshot share attributes", failures, n))
}
