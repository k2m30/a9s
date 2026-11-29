// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package aws — lt_issue_enrichment.go: IMDSv1, user-data secret and
// deprecated-AMI signals for Launch Templates.
//
// The deprecated-AMI signal makes no AWS API call: it scans the
// already-loaded "ami" ResourceCache entry, in the same cache-scan layer as
// snapshot_cross_ref.go. The IMDSv1 signal reads the AMIs of templates that
// leave HttpTokens unset in one batched DescribeImages walk.
//
// The deprecated-ami signal (docs/resources/lt.md):
//   - fires only when the "$Default" version's ImageId is ami-prefixed AND
//     present in the loaded "ami" cache AND that AMI's DeprecationTime is
//     past.
//   - NOT-in-cache (a public/marketplace AMI, or a resolve:ssm: reference,
//     which never matches the ami- prefix) is never a signal — absence is
//     non-definitive, not "deregistered".
//   - Idempotent: ApplyWave2ToRow (core/runtime/helpers.go) strips prior
//     wave2: findings before merging fresh ones, so repeated runs never
//     double-append.
package aws

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// EnrichLTDeprecatedAMI runs ltSignals: the IMDSv1 finding, the unencrypted
// block device finding, the user-data scan, and the cross-reference of each
// Launch Template's "$Default" ImageId against the already-loaded "ami" cache:
// an ami-prefixed id whose cached AMI has a past DeprecationTime is a
// "deprecated AMI" Warning. When the "ami" list has not been loaded this
// session, every template on an ami- image is marked not inspected, as
// EnrichSnapshotCrossRef requires its parent list to be loaded.
func EnrichLTDeprecatedAMI(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, ltSignals...)
}

// ltData is the "$Default" version's launch data a template row holds from
// Wave 1, or nil for a row without it.
func ltData(r resource.Resource) *ec2types.ResponseLaunchTemplateData {
	raw, ok := assertStruct[LTRaw](r.RawStruct)
	if !ok {
		return nil
	}
	return raw.DefaultVersion.LaunchTemplateData
}

var ltSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[imdsVerdict]{
		Name:    "GetInstanceMetadataDefaults",
		Codes:   []domain.FindingCode{ltCodeIMDSv1},
		Applies: func(_ SignalPass, r resource.Resource) bool { return ltData(r) != nil },
		Account: func(ctx context.Context, p SignalPass) (map[string]imdsVerdict, error) {
			var imagesAPI EC2DescribeImagesAPI
			if p.Clients.EC2 != nil {
				imagesAPI = p.Clients.EC2
			}
			launches := make([]imdsLaunch, 0, len(p.Rows))
			for _, r := range p.Rows {
				data := ltData(r)
				l := imdsLaunch{ID: r.ID, ImageID: aws.ToString(data.ImageId)}
				if md := data.MetadataOptions; md != nil {
					l.Endpoint = string(md.HttpEndpoint)
					l.Tokens = string(md.HttpTokens)
				}
				launches = append(launches, l)
			}
			return imdsVerdicts(ctx, imagesAPI, launches), nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, v imdsVerdict) error {
			if v.raise {
				setWave2Finding(out, r.ID, ltCodeIMDSv1, nil)
			}
			return v.unread
		},
	},
	// An explicit Encrypted=false loses to the Region's EBS encryption by
	// default, read only when a template sets it; a nil Encrypted is the
	// account default, not off, and is never flagged.
	&Signal[bool]{
		Name:  "GetEbsEncryptionByDefault",
		Codes: []domain.FindingCode{ltCodeUnencrypted},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			data := ltData(r)
			return data != nil && slices.ContainsFunc(data.BlockDeviceMappings, func(bdm ec2types.LaunchTemplateBlockDeviceMapping) bool {
				return bdm.Ebs != nil && bdm.Ebs.Encrypted != nil && !*bdm.Ebs.Encrypted
			})
		},
		Account: func(ctx context.Context, p SignalPass) (map[string]bool, error) {
			if p.Clients.EC2 == nil {
				return nil, notInspected(imdsCheckNoClient)
			}
			forced, err := ebsEncryptionByDefault(ctx, p.Clients)
			if err != nil {
				return nil, err
			}
			answers := make(map[string]bool, len(p.Rows))
			for _, r := range p.Rows {
				answers[r.ID] = forced
			}
			return answers, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, forced bool) error {
			if !forced {
				setWave2Finding(out, r.ID, ltCodeUnencrypted, nil)
			}
			return nil
		},
	},
	// The default version is already in hand from Wave 1, so the user-data
	// scan needs no call and runs whether or not the ami cache is loaded.
	&Signal[[]domain.DetailRow]{
		Name:  "user data",
		Codes: []domain.FindingCode{ltCodeUserDataSecret},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			data := ltData(r)
			return data != nil && aws.ToString(data.UserData) != ""
		},
		Account: func(_ context.Context, p SignalPass) (map[string][]domain.DetailRow, error) {
			answers := make(map[string][]domain.DetailRow, len(p.Rows))
			for _, r := range p.Rows {
				hitRows := secretScanTextRows(decodeUserData(aws.ToString(ltData(r).UserData)))
				if len(hitRows) == 0 {
					continue
				}
				raw, _ := assertStruct[LTRaw](r.RawStruct)
				answers[r.ID] = append([]domain.DetailRow{{
					Label: "Version",
					Value: strconv.FormatInt(aws.ToInt64(raw.DefaultVersion.VersionNumber), 10),
					Tier:  "!",
				}}, hitRows...)
			}
			return answers, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, rows []domain.DetailRow) error {
			if len(rows) > 0 {
				setWave2Finding(out, r.ID, ltCodeUserDataSecret, rows)
			}
			return nil
		},
	},
	// An AMI absent from an unloaded or truncated ami list may be a
	// deprecated one on a page nobody read, so the template reads not
	// inspected.
	&Signal[ltAMIVerdict]{
		Name:  "ami list",
		Codes: []domain.FindingCode{ltCodeDeprecatedAMI},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			data := ltData(r)
			return data != nil && strings.HasPrefix(aws.ToString(data.ImageId), "ami-")
		},
		Account: func(_ context.Context, p SignalPass) (map[string]ltAMIVerdict, error) {
			images, amiCheck := completeList(p.Cache, "ami")
			listed := make(map[string]bool, len(images))
			deprecatedByID := make(map[string]bool, len(images))
			for _, amiRes := range images {
				listed[amiRes.ID] = true
				img, ok := assertStruct[ec2types.Image](amiRes.RawStruct)
				if !ok || img.DeprecationTime == nil || *img.DeprecationTime == "" {
					continue
				}
				if t, err := time.Parse(time.RFC3339, *img.DeprecationTime); err == nil && time.Now().After(t) {
					deprecatedByID[amiRes.ID] = true
				}
			}
			answers := make(map[string]ltAMIVerdict, len(p.Rows))
			for _, r := range p.Rows {
				imageID := aws.ToString(ltData(r).ImageId)
				switch {
				case deprecatedByID[imageID]:
					answers[r.ID] = ltAMIVerdict{imageID: imageID, deprecated: true}
				case !listed[imageID] && amiCheck != "":
					answers[r.ID] = ltAMIVerdict{unread: notInspected(amiCheck)}
				}
			}
			return answers, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, v ltAMIVerdict) error {
			if v.deprecated {
				setWave2Finding(out, r.ID, ltCodeDeprecatedAMI, []domain.DetailRow{{Label: "AMI", Value: v.imageID, Tier: tierOf(ltCodeDeprecatedAMI)}})
			}
			return v.unread
		},
	},
}

// ltAMIVerdict is one template's answer from the loaded ami list.
type ltAMIVerdict struct {
	imageID    string
	deprecated bool
	unread     error
}
