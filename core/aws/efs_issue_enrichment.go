// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// efs_issue_enrichment.go — Wave 2 issue enrichment for the efs resource type.
package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/efs"
	efstypes "github.com/aws/aws-sdk-go-v2/service/efs/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// efs canonical FindingCodes.
const (
	efsCodeMountTargetDown    domain.FindingCode = "efs.mount-target-down"
	efsCodePublicPolicy       domain.FindingCode = "efs.public-policy"
	efsCodeCrossAccountPolicy domain.FindingCode = "efs.cross-account-policy"
	efsCodeNoBackupPolicy     domain.FindingCode = "efs.no-backup-policy"
)

// EnrichEFSMountTargets runs efsSignals: DescribeMountTargets per file system
// (pagination up to PerParentPageCap pages), which emits one finding per file
// system with any mount target whose LifeCycleState is not "available", and
// the file system's resource policy and AWS Backup policy.
func EnrichEFSMountTargets(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, efsSignals...)
}

// efsPolicyAnswer is a file system's resource policy: read is false when
// there is no client to ask, and policy is empty when none is set.
type efsPolicyAnswer struct {
	policy     string
	ownAccount string
	read       bool
}

var efsSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[efsPolicyAnswer]{
		Name:  "DescribeFileSystemPolicy",
		Codes: []domain.FindingCode{efsCodePublicPolicy, efsCodeCrossAccountPolicy},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (efsPolicyAnswer, error) {
			if p.Clients.EFS == nil {
				return efsPolicyAnswer{}, nil
			}
			out, err := p.Clients.EFS.DescribeFileSystemPolicy(ctx, &efs.DescribeFileSystemPolicyInput{FileSystemId: aws.String(r.ID)})
			switch {
			// No file system policy at all: nothing grants public access.
			case isEFSPolicyNotFound(err):
				return efsPolicyAnswer{}, nil
			case err != nil:
				return efsPolicyAnswer{}, err
			}
			return efsPolicyAnswer{policy: aws.ToString(out.Policy), ownAccount: accountIDFromClients(ctx, p.Clients, p.Clients.IdentityStore()), read: true}, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a efsPolicyAnswer) error {
			if !a.read {
				return nil
			}
			fs, _ := assertStruct[efstypes.FileSystemDescription](r.RawStruct)
			readPolicy("efs", a.policy, a.ownAccount, aws.ToString(fs.FileSystemArn)).raise(out, r.ID)
			return nil
		},
	},
	// A file system with no backup policy at all is as unbacked-up as one
	// whose policy is disabled, so both answer the same way.
	&Signal[*efstypes.BackupPolicy]{
		Name:  "DescribeBackupPolicy",
		Codes: []domain.FindingCode{efsCodeNoBackupPolicy},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (*efstypes.BackupPolicy, error) {
			if p.Clients.EFS == nil {
				return &efstypes.BackupPolicy{Status: efstypes.StatusEnabled}, nil
			}
			out, err := p.Clients.EFS.DescribeBackupPolicy(ctx, &efs.DescribeBackupPolicyInput{FileSystemId: aws.String(r.ID)})
			switch {
			case isEFSPolicyNotFound(err):
				return nil, nil
			case err != nil:
				return nil, err
			}
			return out.BackupPolicy, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, bp *efstypes.BackupPolicy) error {
			if bp == nil || bp.Status != efstypes.StatusEnabled {
				setWave2Finding(out, r.ID, efsCodeNoBackupPolicy, nil)
			}
			return nil
		},
	},
	// The mount-target check needs a complete walk and can raise "!", so a
	// walk stopped at the page cap leaves the row marked.
	&Signal[walked[efstypes.MountTargetDescription]]{
		Name:  "DescribeMountTargets",
		Codes: []domain.FindingCode{efsCodeMountTargetDown},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (walked[efstypes.MountTargetDescription], error) {
			if p.Clients.EFS == nil {
				return walked[efstypes.MountTargetDescription]{}, nil
			}
			return walkOf(PageAll(ctx, PerParentPageCap, func(ctx context.Context, marker *string) ([]efstypes.MountTargetDescription, *string, error) {
				out, err := p.Clients.EFS.DescribeMountTargets(ctx, &efs.DescribeMountTargetsInput{
					FileSystemId: aws.String(r.ID),
					Marker:       marker,
				})
				if err != nil {
					return nil, nil, err
				}
				return out.MountTargets, out.NextMarker, nil
			})), nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, walk walked[efstypes.MountTargetDescription]) error {
			mts, total := walk.items, resource.FormatExact(len(walk.items))
			if walk.open != nil {
				total = resource.FormatTruncated(len(mts))
			}
			var firstBad *efstypes.MountTargetDescription
			unavailable := 0
			for j := range mts {
				if LifecycleClassOf("efs", string(mts[j].LifeCycleState)) != catalog.LifecycleNormal {
					unavailable++
					if firstBad == nil {
						firstBad = &mts[j]
					}
				}
			}
			if firstBad == nil {
				return walk.open
			}
			// The Summary never embeds a Row value.
			setWave2Finding(out, r.ID, efsCodeMountTargetDown, []domain.DetailRow{
				{Label: "Mount Target", Value: aws.ToString(firstBad.MountTargetId), Tier: "!"},
				{Label: "AZ", Value: aws.ToString(firstBad.AvailabilityZoneName)},
				{Label: "State", Value: efsMountTargetState(firstBad.LifeCycleState), Tier: "!"},
				{Label: "Degraded", Value: fmt.Sprintf("%d/%s", unavailable, total)},
			})
			return walk.open
		},
	},
}

// isEFSPolicyNotFound reports whether err is EFS's "no policy is set" answer
// for either the file system policy or the backup policy. Matched on the
// error code as well as the modeled type so a response the SDK could not bind
// to *PolicyNotFound still classifies correctly.
func isEFSPolicyNotFound(err error) bool {
	if err == nil {
		return false
	}
	return ErrCodeIs(err, "PolicyNotFound")
}

// efsMountTargetState words a mount target's lifecycle state for a detail
// row. A mount target shares the file system's LifeCycleState domain, so it
// reads the efs table: AWS reports a failed one as the bare state "error",
// which says nothing the row's colour has not already said; the others
// describe themselves.
func efsMountTargetState(s efstypes.LifeCycleState) string {
	if LifecycleClassOf("efs", string(s)) == catalog.LifecycleFailedLive {
		return "mount failed"
	}
	return string(s)
}
