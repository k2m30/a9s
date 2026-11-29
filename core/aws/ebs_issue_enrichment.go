// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// ebs_issue_enrichment.go — Wave 2 issue enrichment for the ebs resource type.
package aws

import (
	"cmp"
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2svc "github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// ebs canonical FindingCodes.
const (
	ebsCodeVolumeIODegraded domain.FindingCode = "ebs.volume-io-degraded"
)

// EnrichEBSVolumeStatus runs ebsSignals: DescribeVolumeStatus (account-wide,
// paginated) for a Finding on every volume with non-ok status, and the two
// cache-only joins, backup plans and snapshots.
// Severity is "!" (broken/degraded). Walks up to EnrichmentCap pages via NextToken.
func EnrichEBSVolumeStatus(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, ebsSignals...)
}

var ebsSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	// Both joins answer from the cache alone, so a session with no EC2 client
	// still knows whether a plan selects the volume and whether a snapshot of
	// it exists.
	&Signal[scratchVerdict]{
		Name:  "backup coverage",
		Codes: []domain.FindingCode{CodeEBSNotInBackupPlan},
		Account: func(ctx context.Context, p SignalPass) (map[string]scratchVerdict, error) {
			account := accountIDFromClients(ctx, p.Clients, p.Clients.IdentityStore())
			region := sessionRegion(p.Clients)
			arnOf := func(kind, id string) string { return ec2ARN(region, account, kind, id) }
			instances, _ := completeList(p.Cache, "ec2")
			return scratchVerdicts(p.Rows, func(result *IssueEnricherResult) error {
				addBackupCoverage(p.Cache, CodeEBSNotInBackupPlan, p.Rows, func(r resource.Resource) []backupTarget {
					return ebsBackupTargets(arnOf, instances, r)
				}, result)
				return nil
			})
		},
		Judge: judgeScratchVerdict,
	},
	&Signal[ebsSnapshotCoverage]{
		Name:    "snapshot coverage",
		Codes:   []domain.FindingCode{CodeEBSNoSnapshot},
		Account: ebsSnapshotCoverages,
		Judge: func(out *IssueEnricherResult, r resource.Resource, c ebsSnapshotCoverage) error {
			if c.missing {
				setWave2Finding(out, r.ID, CodeEBSNoSnapshot, []domain.DetailRow{{Label: "Snapshots", Value: "0"}})
			}
			return c.unread
		},
	},
	&Signal[[]ec2types.VolumeStatusItem]{
		Name:    "DescribeVolumeStatus",
		Codes:   []domain.FindingCode{ebsCodeVolumeIODegraded},
		Account: ebsVolumeStatuses,
		Judge: func(out *IssueEnricherResult, r resource.Resource, statuses []ec2types.VolumeStatusItem) error {
			for _, v := range statuses {
				judgeEBSVolumeStatus(out, r.ID, v)
			}
			return nil
		},
	},
}

// ebsVolumeStatuses walks DescribeVolumeStatus and answers each volume the
// walk names. One account-wide call answers for every row on screen, so a
// walk that stops early leaves the rows it never named uninspected.
func ebsVolumeStatuses(ctx context.Context, p SignalPass) (map[string][]ec2types.VolumeStatusItem, error) {
	if p.Clients.EC2 == nil {
		return nil, nil
	}
	var only []string
	if p.OnDemand {
		for _, r := range p.Rows {
			only = append(only, r.ID)
		}
	}
	statuses, complete, err := PageAll(ctx, EnrichmentCap, func(ctx context.Context, token *string) ([]ec2types.VolumeStatusItem, *string, error) {
		out, err := p.Clients.EC2.DescribeVolumeStatus(ctx, &ec2svc.DescribeVolumeStatusInput{VolumeIds: only, NextToken: token})
		if err != nil {
			return nil, nil, err
		}
		return out.VolumeStatuses, out.NextToken, nil
	})
	if err == nil && !complete {
		err = errWalkCap
	}
	answers := make(map[string][]ec2types.VolumeStatusItem, len(statuses))
	for _, v := range statuses {
		if id := aws.ToString(v.VolumeId); id != "" {
			answers[id] = append(answers[id], v)
		}
	}
	return answers, err
}

func judgeEBSVolumeStatus(out *IssueEnricherResult, id string, v ec2types.VolumeStatusItem) {
	// impaired and warning are the two verdicts AWS reaches about the volume
	// itself; insufficient-data means the checks have not finished yet and
	// says nothing about its health.
	if v.VolumeStatus == nil ||
		(v.VolumeStatus.Status != ec2types.VolumeStatusInfoStatusImpaired &&
			v.VolumeStatus.Status != ec2types.VolumeStatusInfoStatusWarning) {
		return
	}
	rows := []domain.DetailRow{
		{Label: "I/O State", Value: domain.HumanizeStatusPhrase(string(v.VolumeStatus.Status)), Tier: "!"},
	}
	if len(v.Events) > 0 {
		ev := v.Events[0]
		eventVal := aws.ToString(ev.EventType)
		if ev.Description != nil && *ev.Description != "" {
			eventVal = *ev.Description
		}
		if eventVal != "" {
			rows = append(rows, domain.DetailRow{Label: "Event", Value: eventVal, Tier: "~"})
		}
	}
	if len(v.Actions) > 0 {
		if ac := v.Actions[0]; ac.Code != nil && *ac.Code != "" {
			rows = append(rows, domain.DetailRow{Label: "Action Code", Value: *ac.Code})
		}
	}
	setWave2Finding(out, id, ebsCodeVolumeIODegraded, rows)
}

// ec2ARN builds an EC2 resource ARN from the session's region and caller
// account, or "" when any part is unknown. The ebs and ec2 fetchers write
// neither the account nor the region, and an availability zone cannot stand
// in for the region: a Local Zone's name carries a segment the region does
// not.
func ec2ARN(region, account, kind, id string) string {
	if account == "" || id == "" || region == "" {
		return ""
	}
	return "arn:" + PartitionForRegion(region) + ":ec2:" + region + ":" + account + ":" + kind + "/" + id
}

// sessionEC2ARN is ec2ARN for a related checker, which holds the session's
// clients rather than its region and account.
func sessionEC2ARN(ctx context.Context, clients any, kind, id string) string {
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil {
		return ""
	}
	return ec2ARN(sessionRegion(c), accountIDFromClients(ctx, c, c.IdentityStore()), kind, id)
}

// ebsVolumeTags reads the volume's own tags, which a backup selection may
// choose it by.
//
// They live on RawStruct, which the disk cache does not persist, so a row
// replayed from disk has no tags to read. The second return says whether they
// were read at all: nil tags and "unknown" are different answers, and reading
// the second as the first turns a tag-selected volume into a warning the next
// time the app starts.
func ebsVolumeTags(r resource.Resource) (map[string]string, bool) {
	vol, ok := assertStruct[ec2types.Volume](r.RawStruct)
	if !ok {
		return nil, false
	}
	tags := make(map[string]string, len(vol.Tags))
	for _, t := range vol.Tags {
		if t.Key != nil && t.Value != nil {
			tags[*t.Key] = *t.Value
		}
	}
	return tags, true
}

// ebsSnapshotCoverage is one volume's answer from the snapshot list: missing
// says no usable snapshot of it exists, unread the check that left it open.
type ebsSnapshotCoverage struct {
	missing bool
	unread  error
}

// ebsSnapshotCoverages reports every attached volume the snapshot list holds
// no snapshot of. Like the backup join it answers from the cache alone, so with
// an unfetched or cut-short snapshot list a volume none of the read pages
// covers is not inspected: its snapshot may be on a page nobody read. A volume
// that is not attached is left alone — there is nothing running to lose.
func ebsSnapshotCoverages(_ context.Context, p SignalPass) (map[string]ebsSnapshotCoverage, error) {
	snaps, check := completeList(p.Cache, "ebs-snap")
	answers := make(map[string]ebsSnapshotCoverage, len(p.Rows))
	for _, r := range p.Rows {
		volumeID := cmp.Or(r.Fields["volume_id"], r.ID)
		if volumeID == "" || !catalog.AppliesToRow("ebs", CodeEBSNoSnapshot, r) || slices.ContainsFunc(snapshotsOfVolume(snaps, volumeID), func(s resource.Resource) bool {
			return !ebsSnapshotUnusable(s.Fields["state"])
		}) {
			continue
		}
		if check != "" {
			answers[r.ID] = ebsSnapshotCoverage{unread: notInspected(check)}
			continue
		}
		answers[r.ID] = ebsSnapshotCoverage{missing: true}
	}
	return answers, nil
}
