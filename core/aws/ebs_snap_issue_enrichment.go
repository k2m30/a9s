// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// ebs_snap_issue_enrichment.go — Wave 2 enricher for ebs-snap.
//
// The orphan and aged-automated signals scan the cached ebs and ami lists:
//
//   - orphan: source VolumeId NOT found in the loaded ebs cache, and no
//     registered AMI is created from the snapshot.
//   - aged-automated: a lifecycle policy took the snapshot over a year ago,
//     and no registered AMI is created from it.
//
// ec2.Volume carries no retention-period concept, so RetentionEnabled is
// false — only the orphan rule of snapshotCrossRefSignals fires.
package aws

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2svc "github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// ebsSnapCodePublic — the snapshot's createVolumePermission includes the
// "all" group, so every AWS account can restore a volume from it.
const ebsSnapCodePublic domain.FindingCode = "ebs-snap.public"

// ebsSnapSignals are the cache-only orphan and aged-automated scans and the
// one account-wide DescribeSnapshots call that names the snapshots restorable
// by every AWS account.
var ebsSnapSignals = append(snapshotCrossRefSignals(ebsSnapCrossRef), //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[ebsSnapAged]{
		Name:    "aged automated snapshots",
		Codes:   []domain.FindingCode{CodeEBSSnapAgedAutomated},
		Account: ebsSnapAgedAutomated,
		Judge: func(out *IssueEnricherResult, r resource.Resource, a ebsSnapAged) error {
			if a.rows != nil {
				setWave2Finding(out, r.ID, CodeEBSSnapAgedAutomated, a.rows, a.days)
			}
			return a.unread
		},
	},
	&Signal[ebsSnapShare]{
		Name:    "DescribeSnapshots(RestorableByUserIds=all)",
		Codes:   []domain.FindingCode{ebsSnapCodePublic},
		Account: ebsSnapPublicShares,
		Judge: func(out *IssueEnricherResult, r resource.Resource, s ebsSnapShare) error {
			if s.public {
				setWave2Finding(out, r.ID, ebsSnapCodePublic, []domain.DetailRow{{Label: "Public", Value: domain.FormatValue(domain.KindBool, "true", time.Time{}), Tier: tierOf(ebsSnapCodePublic)}})
			}
			return s.unread
		},
	},
)

// ebsSnapShare is one snapshot's answer from the account-wide walk: public
// says every AWS account can restore from it, unread what left that open.
type ebsSnapShare struct {
	public bool
	unread error
}

// ebsSnapPublicShares asks EC2 once, account-wide, which of this account's
// own snapshots are restorable by everyone (RestorableByUserIds=["all"]) —
// one call for the whole page rather than a
// DescribeSnapshotAttribute per snapshot. Only snapshots present in the
// input page get a finding, and only while the Region's block public access
// for snapshots leaves a public share public (snapshotsBlockAllSharing).
//
// A snapshot the walked pages never named is uninspected once the walk is
// cut, not private. Membership of the all-restorable set is decided by a
// single sighting, so a named snapshot stays answered.
func ebsSnapPublicShares(ctx context.Context, p SignalPass) (map[string]ebsSnapShare, error) {
	if p.Clients.EC2 == nil {
		return nil, nil
	}
	// An on-demand check asks about its snapshots alone; EC2 takes no page
	// size beside snapshot IDs.
	var only []string
	pageSize := aws.Int32(DefaultPageSize)
	if p.OnDemand {
		for _, r := range p.Rows {
			only = append(only, r.ID)
		}
		pageSize = nil
	}
	public, complete, walkErr := PageAll(ctx, EnrichmentCap, func(ctx context.Context, token *string) ([]ec2types.Snapshot, *string, error) {
		out, err := p.Clients.EC2.DescribeSnapshots(ctx, &ec2svc.DescribeSnapshotsInput{
			OwnerIds:            []string{"self"},
			RestorableByUserIds: []string{"all"},
			SnapshotIds:         only,
			MaxResults:          pageSize,
			NextToken:           token,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.Snapshots, out.NextToken, nil
	})
	if walkErr == nil && !complete {
		walkErr = errWalkCap
	}
	asked := make(map[string]bool, len(p.Rows))
	for _, r := range p.Rows {
		asked[r.ID] = true
	}
	var shared []string
	for _, snap := range public {
		if id := aws.ToString(snap.SnapshotId); asked[id] {
			shared = append(shared, id)
		}
	}
	answers := make(map[string]ebsSnapShare, len(shared))
	if len(shared) > 0 {
		blocked, blockedErr := snapshotsBlockAllSharing(ctx, p.Clients)
		for _, id := range shared {
			answers[id] = ebsSnapShare{public: !blocked && blockedErr == nil, unread: blockedErr}
		}
	}
	return answers, walkErr
}

// ebsSnapImageBacked is the snapshots a registered AMI of the complete ami
// list is created from (amiSnapshotIDs), and the list's check when it is not
// complete, read once for the pass. AWS refuses to delete such a snapshot
// until the AMI is deregistered, so neither finding that advises deleting
// one is raised on it.
func ebsSnapImageBacked(p SignalPass) (map[string]bool, string) {
	type imageBacked struct {
		backed map[string]bool
		check  string
	}
	got := passFact(p, "ebs-snap/image-backed", func() imageBacked {
		images, check := completeList(p.Cache, "ami")
		backed := make(map[string]bool)
		for _, r := range images {
			if img, ok := assertStruct[ec2types.Image](r.RawStruct); ok {
				for _, id := range amiSnapshotIDs(img) {
					backed[id] = true
				}
			}
		}
		return imageBacked{backed, check}
	})
	return got.backed, got.check
}

// ebsSnapLifecyclePolicy is the Data Lifecycle Manager policy that took the
// snapshot, from the aws:dlm:lifecycle-policy-id tag DLM puts on every
// snapshot it creates; "" for a snapshot no lifecycle policy took.
func ebsSnapLifecyclePolicy(snap ec2types.Snapshot) string {
	return tagValue(snap.Tags, "aws:dlm:lifecycle-policy-id")
}

// ebsSnapAged is one snapshot's answer on the aged-automated rule: rows say
// a lifecycle policy took it over ebsSnapAgedAfterDays ago (nil for no
// finding), days its age, unread the check that left the answer open.
type ebsSnapAged struct {
	rows   []domain.DetailRow
	days   string
	unread error
}

// ebsSnapAgedAutomated answers CodeEBSSnapAgedAutomated for every snapshot a
// lifecycle policy took more than ebsSnapAgedAfterDays ago that no registered
// AMI is created from. Encryption is judged apart, so an unencrypted aged
// snapshot carries both findings.
func ebsSnapAgedAutomated(_ context.Context, p SignalPass) (map[string]ebsSnapAged, error) {
	backed, check := ebsSnapCrossRef.Held(p)
	answers := make(map[string]ebsSnapAged)
	for _, r := range p.Rows {
		snap, ok := assertStruct[ec2types.Snapshot](r.RawStruct)
		policy := ebsSnapLifecyclePolicy(snap)
		if !ok || policy == "" || snap.StartTime == nil || backed[r.ID] || !catalog.AppliesToRow("ebs-snap", CodeEBSSnapAgedAutomated, r) {
			continue
		}
		age := time.Since(*snap.StartTime)
		if age <= days(ebsSnapAgedAfterDays) {
			continue
		}
		if check != "" {
			answers[r.ID] = ebsSnapAged{unread: notInspected(check)}
			continue
		}
		answers[r.ID] = ebsSnapAged{
			rows: []domain.DetailRow{
				{Label: "Lifecycle policy", Value: policy, Tier: tierOf(CodeEBSSnapAgedAutomated)},
				{Label: "Started", Value: domain.FormatTime(*snap.StartTime), Tier: tierOf(CodeEBSSnapAgedAutomated)},
			},
			days: strconv.Itoa(int(age.Hours() / 24)),
		}
	}
	return answers, nil
}

// ebsSnapCrossRef is the snapshot cross-reference configured with
// ec2types.Snapshot / ec2types.Volume extractors; its holders are the image
// membership the aged rule reads too.
var ebsSnapCrossRef = SnapshotCrossRefConfig{ //nolint:gochecknoglobals // static declaration, read by ebsSnapSignals
	ShortName:       "ebs-snap",
	ParentShortName: "ebs",
	GetParentID: func(raw any) (string, bool) {
		snap, ok := assertStruct[ec2types.Snapshot](raw)
		if !ok || snap.VolumeId == nil || *snap.VolumeId == "" {
			return "", false
		}
		return *snap.VolumeId, true
	},
	ParentIsLocal:    ebsSnapParentIsLocal,
	Held:             ebsSnapImageBacked,
	ParentRowLabel:   "Source Volume",
	RetentionEnabled: false,
	OrphanCode:       CodeEBSSnapOrphan,
}

// ebsSnapParentIsLocal reports whether the snapshot names a real volume, not
// the one a copied snapshot carries.
func ebsSnapParentIsLocal(raw any) bool {
	snap, ok := assertStruct[ec2types.Snapshot](raw)
	return !ok || aws.ToString(snap.VolumeId) != copiedSnapshotVolumeID
}

// ebsSnapVolumeRow is the volume row a snapshot's VolumeId opens. A snapshot
// outlives the volume it was taken from, so a volume the loaded list lacks is
// none.
func ebsSnapVolumeRow(_ resource.Resource, volumeID string, volumes []resource.Resource) string {
	if volumes != nil && !slices.ContainsFunc(volumes, func(v resource.Resource) bool { return v.ID == volumeID }) {
		return ""
	}
	return volumeID
}
