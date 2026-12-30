// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package aws — lt_issue_enrichment.go: IMDSv1, user-data secret and
// deprecated-AMI signals for Launch Templates.
//
// The deprecated-AMI signal (docs/resources/lt.md) judges the "$Default"
// version's ami-prefixed ImageId on the image AWS describes: from the loaded
// "ami" list, which holds the images the account owns, or, for an image the
// complete list does not hold (shared or Marketplace), from one DescribeImages
// by ID for the pass, the walk the IMDSv1 signal reads too. An
// image whose DeprecationTime is past raises the finding. An image absent from
// an unloaded or truncated list, one DescribeImages does not return, or a
// refused describe leaves the template not inspected. A resolve:ssm:
// reference never matches the ami- prefix and is not judged.
package aws

import (
	"cmp"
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
// block device finding, the user-data scan, and the deprecated-AMI verdict on
// each Launch Template's "$Default" ImageId.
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
			launches := make([]imdsLaunch, 0, len(p.Rows))
			for _, r := range p.Rows {
				launches = append(launches, ltLaunch(r))
			}
			return imdsVerdicts(ctx, p.Clients, launches, func(ids []string) imageFacts { return ltImages(ctx, p, ids) }), nil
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
	// The ami list holds the images the account owns. An image absent from
	// the complete list (shared, or from the Marketplace) is judged as EC2
	// describes it by ID; one absent from an unloaded or truncated list may
	// be a deprecated one on a page nobody read, so the template reads not
	// inspected.
	&Signal[ltAMIVerdict]{
		Name:  "ami list",
		Codes: []domain.FindingCode{ltCodeDeprecatedAMI},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			data := ltData(r)
			return data != nil && strings.HasPrefix(aws.ToString(data.ImageId), "ami-")
		},
		Account: func(ctx context.Context, p SignalPass) (map[string]ltAMIVerdict, error) {
			owned, amiCheck := ltOwnedImages(p.Cache)
			answers := make(map[string]ltAMIVerdict, len(p.Rows))
			var absent []string
			for _, r := range p.Rows {
				id := aws.ToString(ltData(r).ImageId)
				if _, ok := owned[id]; !ok && amiCheck == "" {
					absent = append(absent, id)
				}
			}
			facts := ltImages(ctx, p, absent)
			for _, r := range p.Rows {
				imageID := aws.ToString(ltData(r).ImageId)
				img, ok := owned[imageID]
				switch {
				case ok:
				case amiCheck != "":
					answers[r.ID] = ltAMIVerdict{unread: notInspected(amiCheck)}
					continue
				default:
					if img, ok = facts.images[imageID]; !ok {
						answers[r.ID] = ltAMIVerdict{unread: cmp.Or(facts.unread[imageID], notInspected(imdsCheckAMINotFound))}
						continue
					}
				}
				if imageDeprecated(img) {
					answers[r.ID] = ltAMIVerdict{imageID: imageID, deprecated: true}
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

// ltLaunch is the IMDS settings a template's default version states.
func ltLaunch(r resource.Resource) imdsLaunch {
	data := ltData(r)
	l := imdsLaunch{ID: r.ID, ImageID: aws.ToString(data.ImageId)}
	if md := data.MetadataOptions; md != nil {
		l.Endpoint = string(md.HttpEndpoint)
		l.Tokens = string(md.HttpTokens)
	}
	return l
}

// ltOwnedImages is the session's ami list by image ID, and the check that
// leaves an image absent from it undecided ("" when the list is whole).
func ltOwnedImages(cache resource.ResourceCache) (map[string]ec2types.Image, string) {
	rows, check := completeList(cache, "ami")
	owned := make(map[string]ec2types.Image, len(rows))
	for _, r := range rows {
		img, _ := assertStruct[ec2types.Image](r.RawStruct)
		owned[r.ID] = img
	}
	return owned, check
}

// ltImages is the pass's one DescribeImages, for the images a check needs of
// it; none needed is no call. What it asks for comes from the pass alone, so
// the answer is the same whichever check comes first: each image a template
// names that the complete ami list does not hold, for the deprecated-AMI
// verdict, and each one whose own default may decide the IMDS verdict
// (imdsImagesNeeded), whatever the account's defaults say.
func ltImages(ctx context.Context, p SignalPass, asked []string) imageFacts {
	if len(asked) == 0 {
		return imageFacts{}
	}
	facts, err := passOnce(ctx, p, "lt/images", func(ctx context.Context) (imageFacts, error) {
		if p.Clients.EC2 == nil {
			return imageFacts{}, nil
		}
		owned, amiCheck := ltOwnedImages(p.Cache)
		var ids []string
		for _, r := range p.all {
			if ltData(r) == nil {
				continue
			}
			l := ltLaunch(r)
			_, held := owned[l.ImageID]
			undecided := l.Tokens == "" && len(imdsOpen([]imdsLaunch{l})) > 0
			if strings.HasPrefix(l.ImageID, "ami-") && (undecided || !held && amiCheck == "") {
				ids = append(ids, l.ImageID)
			}
		}
		slices.Sort(ids)
		return imagesByID(ctx, p.Clients.EC2, slices.Compact(ids)), nil
	})
	if err != nil {
		facts.unread = make(map[string]error, len(asked))
		for _, id := range asked {
			facts.unread[id] = err
		}
	}
	return facts
}

// imageDeprecated reports whether AWS's deprecation time for img has passed.
func imageDeprecated(img ec2types.Image) bool {
	if img.DeprecationTime == nil {
		return false
	}
	t, err := time.Parse(time.RFC3339, *img.DeprecationTime)
	return err == nil && time.Now().After(t)
}

// ltAMIVerdict is one template's answer from the loaded ami list.
type ltAMIVerdict struct {
	imageID    string
	deprecated bool
	unread     error
}
