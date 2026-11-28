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
// false — only the orphan rule of EnrichSnapshotCrossRef fires.
package aws

import (
	"context"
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

// enrichEBSSnapCrossRef is the IssueEnricherFunc registered for ebs-snap:
// the cache-only orphan scan, plus the one account-wide DescribeSnapshots
// call that names the snapshots restorable by every AWS account.
func enrichEBSSnapCrossRef(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	result, err := ebsSnapOrphanCrossRef(ctx, clients, resources, cache)
	if result.Findings == nil {
		result.Findings = make(map[string][]domain.Finding)
	}
	if result.TruncatedIDs == nil {
		result.TruncatedIDs = make(map[string]string)
	}
	ebsSnapAgedAutomated(resources, cache, &result)
	publicErr := ebsSnapPublicShares(ctx, clients, resources, &result)
	if err != nil {
		return result, err
	}
	return result, publicErr
}

// ebsSnapPublicShares asks EC2 once, account-wide, which of this account's
// own snapshots are restorable by everyone (RestorableByUserIds=["all"]) —
// one call for the whole page rather than a
// DescribeSnapshotAttribute per snapshot. Only snapshots present in the
// input page get a finding, and only while the Region's block public access
// for snapshots leaves a public share public (snapshotsBlockAllSharing).
func ebsSnapPublicShares(ctx context.Context, clients *ServiceClients, resources []resource.Resource, result *IssueEnricherResult) error {
	if clients.EC2 == nil || len(resources) == 0 {
		return nil
	}
	known := make(map[string]bool, len(resources))
	for _, r := range resources {
		if r.ID != "" {
			known[r.ID] = true
		}
	}

	const op = "DescribeSnapshots(RestorableByUserIds=all)"
	// The one account-wide walker owns the other half of the rule: a snapshot
	// the walked pages never named is uninspected once the walk is cut, not
	// private. Membership of the all-restorable set is decided by a single
	// sighting, so a named snapshot stays answered.
	public, pages, walkErr := walkAccountPages(ctx, result, resources, oneItemPerRow,
		func(snap ec2types.Snapshot) string { return aws.ToString(snap.SnapshotId) },
		func(token *string) ([]ec2types.Snapshot, *string, error) {
			out, err := clients.EC2.DescribeSnapshots(ctx, &ec2svc.DescribeSnapshotsInput{
				OwnerIds:            []string{"self"},
				RestorableByUserIds: []string{"all"},
				MaxResults:          aws.Int32(DefaultPageSize),
				NextToken:           token,
			})
			if err != nil {
				return nil, nil, err
			}
			return out.Snapshots, out.NextToken, nil
		})
	var shared []string
	for _, snap := range public {
		if id := aws.ToString(snap.SnapshotId); known[id] {
			shared = append(shared, id)
		}
	}
	var failures []Failure
	if walkErr != nil {
		failures = append(failures, FailedOnPage(pages, walkErr))
	}
	if len(shared) > 0 {
		blocked, err := snapshotsBlockAllSharing(ctx, clients)
		for _, id := range shared {
			switch {
			case err != nil:
				MarkSkipped(result, id, &failures, err)
			case !blocked:
				setWave2Finding(result, id, ebsSnapCodePublic, []domain.DetailRow{{Label: "Public", Value: "yes", Tier: tierOf(ebsSnapCodePublic)}})
			}
		}
	}
	return AggregateFailures(op, failures, len(resources))
}

// ebsSnapImageBacked is the snapshots a registered AMI of the complete ami
// list is created from (amiSnapshotIDs), and the list's check when it is not
// complete. AWS refuses to delete such a snapshot until the AMI is
// deregistered, so neither finding that advises deleting one is raised on it.
func ebsSnapImageBacked(cache resource.ResourceCache) (map[string]bool, string) {
	images, check := completeList(cache, "ami")
	backed := make(map[string]bool)
	for _, r := range images {
		if img, ok := assertStruct[ec2types.Image](r.RawStruct); ok {
			for _, id := range amiSnapshotIDs(img) {
				backed[id] = true
			}
		}
	}
	return backed, check
}

// ebsSnapLifecyclePolicy is the Data Lifecycle Manager policy that took the
// snapshot, from the aws:dlm:lifecycle-policy-id tag DLM puts on every
// snapshot it creates; "" for a snapshot no lifecycle policy took.
func ebsSnapLifecyclePolicy(snap ec2types.Snapshot) string {
	return tagValue(snap.Tags, "aws:dlm:lifecycle-policy-id")
}

// ebsSnapAgedAutomated raises CodeEBSSnapAgedAutomated on every snapshot a
// lifecycle policy took more than ebsSnapAgedAfterDays ago that no registered
// AMI is created from. Encryption is judged apart, so an unencrypted aged
// snapshot carries both findings.
func ebsSnapAgedAutomated(resources []resource.Resource, cache resource.ResourceCache, result *IssueEnricherResult) {
	backed, check := ebsSnapImageBacked(cache)
	for _, r := range resources {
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
			markUninspected(result, r.ID, check)
			continue
		}
		setWave2Finding(result, r.ID, CodeEBSSnapAgedAutomated, []domain.DetailRow{
			{Label: "Lifecycle policy", Value: policy, Tier: tierOf(CodeEBSSnapAgedAutomated)},
			{Label: "Started", Value: snap.StartTime.Format("2006-01-02"), Tier: tierOf(CodeEBSSnapAgedAutomated)},
		}, strconv.Itoa(int(age.Hours()/24)))
	}
}

// ebsSnapOrphanCrossRef is the SnapshotCrossRef helper instantiated with
// ec2types.Snapshot / ec2types.Volume extractors.
var ebsSnapOrphanCrossRef = EnrichSnapshotCrossRef(SnapshotCrossRefConfig{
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
})

// ebsSnapParentIsLocal reports whether the snapshot names a real volume, not
// the one a copied snapshot carries.
func ebsSnapParentIsLocal(raw any) bool {
	snap, ok := assertStruct[ec2types.Snapshot](raw)
	return !ok || aws.ToString(snap.VolumeId) != copiedSnapshotVolumeID
}
