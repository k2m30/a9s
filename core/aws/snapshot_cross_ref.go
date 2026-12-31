// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// snapshot_cross_ref.go — the cross-ref signals shared across snapshot
// resource types (dbi-snap, dbc-snap, ebs-snap).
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
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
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

	// Held, when non-nil, reads from the pass's sibling lists the snapshots
	// something registered is created from: such a snapshot is no orphan
	// whatever became of its parent. A non-empty check says the holders were
	// read from an incomplete list, so a snapshot whose parent is gone and
	// that no read holder names is not inspected under check.
	Held func(p SignalPass) (held map[string]bool, check string)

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

// restoreValues is who attrs lets restore the snapshot: account IDs, or "all",
// AWS's spelling of "every AWS account on earth".
func restoreValues(attrs []snapshotAttribute) []string {
	for _, a := range attrs {
		if strings.EqualFold(a.Name, "restore") {
			return a.Values
		}
	}
	return nil
}

// restoreSharedWithAll reports whether attrs grants restore to the "all"
// group. This is the single parser behind both the dbi-snap and dbc-snap
// public checks.
func restoreSharedWithAll(attrs []snapshotAttribute) bool {
	return slices.ContainsFunc(restoreValues(attrs), func(v string) bool { return strings.EqualFold(v, "all") })
}

// EnrichSnapshotCrossRef returns an IssueEnricherFunc that runs the signals
// snapshotCrossRefSignals declares for cfg: the orphan + past-retention
// pattern, and the share attribute read when cfg names one.
func EnrichSnapshotCrossRef(cfg SnapshotCrossRefConfig) IssueEnricherFunc {
	signals := snapshotCrossRefSignals(cfg)
	return func(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
		return runSignals(ctx, clients, resources, cache, signals...)
	}
}

// snapshotVerdict is what the sibling lists say about one snapshot: the
// finding it earns, or the check that could not say.
type snapshotVerdict struct {
	code   domain.FindingCode
	rows   []domain.DetailRow
	values []string
	check  string
}

// snapshotCrossRefSignals are the Wave 2 signals of a snapshot type
// configured by cfg: the cross-reference against the parent list, which makes
// no call (idempotent on repeated runs), and, when cfg.PublicAttr is set, the
// share attribute read per snapshot.
func snapshotCrossRefSignals(cfg SnapshotCrossRefConfig) []signal {
	codes := []domain.FindingCode{cfg.OrphanCode}
	if cfg.RetentionEnabled {
		codes = append(codes, cfg.PastRetentionCode)
	}
	signals := []signal{&Signal[snapshotVerdict]{
		Name:  "parent list",
		Codes: codes,
		Account: func(_ context.Context, p SignalPass) (map[string]snapshotVerdict, error) {
			return snapshotCrossRef(cfg, p), nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, v snapshotVerdict) error {
			if v.check != "" {
				return notInspected(v.check)
			}
			if v.code != "" {
				setWave2Finding(out, r.ID, v.code, v.rows, v.values...)
			}
			return nil
		},
	}}
	if cfg.PublicAttr != nil {
		signals = append(signals, &Signal[[]snapshotAttribute]{
			Name:  "snapshot share attributes",
			Codes: []domain.FindingCode{cfg.PublicCode},
			// A snapshot of a kind that cannot be shared has no share attribute
			// to ask about.
			Applies: func(_ SignalPass, r resource.Resource) bool { return rowAppliesAny(cfg.ShortName, r, cfg.PublicCode) },
			Read: func(ctx context.Context, p SignalPass, r resource.Resource) ([]snapshotAttribute, error) {
				if p.Clients == nil {
					return nil, nil
				}
				return cfg.PublicAttr(ctx, p.Clients, r)
			},
			Judge: func(out *IssueEnricherResult, r resource.Resource, attrs []snapshotAttribute) error {
				if restoreSharedWithAll(attrs) {
					setWave2Finding(out, r.ID, cfg.PublicCode, []domain.DetailRow{{Label: "Restore", Value: "all", Tier: tierOf(cfg.PublicCode)}})
				}
				return nil
			},
		})
	}
	return signals
}

// snapshotCrossRef judges every snapshot of the pass against the parent list
// in the cache.
func snapshotCrossRef(cfg SnapshotCrossRefConfig, p SignalPass) map[string]snapshotVerdict {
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
	parents, parentCheck := parentList(p.Cache, cfg.ParentShortName)

	var held map[string]bool
	heldCheck := ""
	if cfg.Held != nil {
		held, heldCheck = cfg.Held(p)
	}

	parentByID := make(map[string]resource.Resource, len(parents))
	for _, parent := range parents {
		parentByID[parent.ID] = parent
	}
	findParent := func(raw any, parentID string) (resource.Resource, bool) {
		if cfg.IsParent == nil {
			parent, ok := parentByID[parentID]
			return parent, ok
		}
		i := slices.IndexFunc(parents, func(parent resource.Resource) bool { return cfg.IsParent(raw, parent) })
		if i < 0 {
			return resource.Resource{}, false
		}
		return parents[i], true
	}

	verdicts := make(map[string]snapshotVerdict, len(p.Rows))
	for _, res := range p.Rows {
		parentID := localParentID(res.RawStruct)
		if parentID == "" {
			continue
		}

		parent, parentFound := findParent(res.RawStruct, parentID)

		switch {
		case !parentFound:
			// A snapshot a holder keeps is not an orphan whatever the
			// parent list holds. Otherwise a parent absent from a list
			// not loaded in full is non-definitive — skip rather than
			// emit a false positive, and say so.
			if held[res.ID] {
				continue
			}
			if check := cmp.Or(parentCheck, heldCheck); check != "" {
				verdicts[res.ID] = snapshotVerdict{check: check}
				continue
			}
			suffix := " (not in loaded list)"
			if _, named := parentByID[parentID]; named {
				suffix = " (a newer " + cfg.ParentNoun + " has this name)"
			}
			verdicts[res.ID] = snapshotVerdict{code: cfg.OrphanCode, rows: []domain.DetailRow{{
				Label: cfg.ParentRowLabel,
				Value: parentID + suffix,
				Tier:  tierOf(cfg.OrphanCode),
			}}}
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
			code := cfg.PastRetentionCode
			verdicts[res.ID] = snapshotVerdict{code: code, values: []string{strconv.Itoa(ageD - retentionD)}, rows: []domain.DetailRow{
				{Label: cfg.ParentRowLabel, Value: parent.ID, Tier: tierOf(code)},
				{Label: "Retention", Value: fmt.Sprintf("%d days", retention), Tier: tierOf(code)},
				{Label: "Created", Value: domain.FormatTime(createdAt), Tier: tierOf(code)},
			}}
		}
	}
	return verdicts
}
