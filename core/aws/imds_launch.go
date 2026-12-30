// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// imdsLaunch is the instance metadata settings one launch spec states — a
// launch template version or a launch configuration — and the row its verdict
// lands on. An empty Endpoint or Tokens is a value the spec leaves unset.
type imdsLaunch struct {
	ID       string
	ImageID  string
	Endpoint string
	Tokens   string
}

// imdsVerdict is one launch spec's answer: raise says the instances it starts
// answer IMDSv1; unread is what left the spec undecided (a notInspected cause
// or the failed read), alongside a raise when the unread part could widen it.
type imdsVerdict struct {
	raise  bool
	unread error
}

// imdsVerdicts is the one place a9s decides whether instances a launch spec
// starts answer IMDSv1, and answers for every launch whose spec lets them, or
// leaves them undecided. A launch the settings close has no entry.
// Each setting follows the order of precedence the EC2 User Guide states
// ("Order of precedence for instance metadata options"): the value the spec
// sets, then the account-level default for the Region
// (GetInstanceMetadataDefaults), then, for HttpTokens alone, the AMI's
// ImdsSupport, where v2.0 means required. A disabled metadata endpoint is no
// exposure whatever the tokens say. An account that enforces IMDSv2
// (HttpTokensEnforced) fails every launch that resolves to optional, so no
// instance it starts answers IMDSv1.
//
// The account defaults are one read for the session (imdsAccountOf), made
// only when a spec leaves a setting they could decide; a failed read leaves
// every such row not inspected. images is asked once, for the AMIs of the
// launches the spec and the defaults leave undecided (imdsImagesNeeded). A row
// whose AMI it does not return, or whose image is chosen at launch (a
// resolve:ssm: reference, or none), is not inspected. With no EC2 client every
// such row is not inspected; a client without GetInstanceMetadataDefaults
// reads the account as stating no preference.
func imdsVerdicts(ctx context.Context, clients *ServiceClients, launches []imdsLaunch, images func(ids []string) imageFacts) map[string]imdsVerdict {
	open := imdsOpen(launches)
	verdicts := make(map[string]imdsVerdict, len(open))
	if len(open) == 0 {
		return verdicts
	}
	if clients == nil || clients.EC2 == nil {
		for _, l := range open {
			verdicts[l.ID] = imdsVerdict{unread: notInspected(imdsCheckNoClient)}
		}
		return verdicts
	}
	account := imdsAccountOf(ctx, clients)
	facts := images(imdsImagesNeeded(account, open))
	for _, l := range open {
		if v, decided := imdsByAccount(account, l); decided {
			if v != (imdsVerdict{}) {
				verdicts[l.ID] = v
			}
			continue
		}
		img, read := facts.images[l.ImageID]
		switch {
		case read && img.ImdsSupport == ec2types.ImdsSupportValuesV20:
		case read:
			verdicts[l.ID] = imdsVerdict{raise: true}
		case !strings.HasPrefix(l.ImageID, "ami-"):
			verdicts[l.ID] = imdsVerdict{unread: notInspected(imdsCheckAMIAtLaunch)}
		case facts.unread[l.ImageID] != nil:
			verdicts[l.ID] = imdsVerdict{unread: facts.unread[l.ImageID]}
		default:
			verdicts[l.ID] = imdsVerdict{unread: notInspected(imdsCheckAMINotFound)}
		}
	}
	return verdicts
}

// imdsOpen is the launches whose own spec leaves IMDSv1 possible.
func imdsOpen(launches []imdsLaunch) []imdsLaunch {
	var open []imdsLaunch
	for _, l := range launches {
		if l.Endpoint != string(ec2types.InstanceMetadataEndpointStateDisabled) && l.Tokens != string(ec2types.HttpTokensStateRequired) {
			open = append(open, l)
		}
	}
	return open
}

// imdsByAccount is an open launch's verdict from its spec and the Region's
// defaults; decided is false when only the AMI's ImdsSupport can decide it.
func imdsByAccount(account imdsAccount, l imdsLaunch) (v imdsVerdict, decided bool) {
	switch {
	case account.err != nil:
		return imdsVerdict{unread: account.err}, true
	case account.defaults.HttpTokensEnforced == ec2types.HttpTokensEnforcedStateEnabled:
	case cmp.Or(l.Endpoint, string(account.defaults.HttpEndpoint)) == string(ec2types.InstanceMetadataEndpointStateDisabled):
	case l.Tokens != "", account.defaults.HttpTokens == ec2types.HttpTokensStateOptional:
		return imdsVerdict{raise: true}, true
	case account.defaults.HttpTokens == ec2types.HttpTokensStateRequired:
	default:
		return imdsVerdict{}, false
	}
	return imdsVerdict{}, true
}

// imdsImagesNeeded is the AMIs of the open launches only their image can
// decide, sorted.
func imdsImagesNeeded(account imdsAccount, open []imdsLaunch) []string {
	var amis []string
	for _, l := range open {
		if _, decided := imdsByAccount(account, l); !decided && strings.HasPrefix(l.ImageID, "ami-") && !slices.Contains(amis, l.ImageID) {
			amis = append(amis, l.ImageID)
		}
	}
	slices.Sort(amis)
	return amis
}

// imdsAccount is the Region's account-level instance metadata defaults, or
// the error reading them returned. An empty value is no preference.
type imdsAccount struct {
	defaults ec2types.InstanceMetadataDefaultsResponse
	err      error
}

// imdsAccountOf is the Region's account-level instance metadata defaults,
// read once for the session: every launch spec of every type the Region
// serves answers to the same setting. A client without the call reads no
// preference.
func imdsAccountOf(ctx context.Context, c *ServiceClients) imdsAccount {
	defaults, err := readSetting(ctx, c, "imds-defaults/"+c.Region, func(ctx context.Context) (ec2types.InstanceMetadataDefaultsResponse, error) {
		api, ok := c.EC2.(EC2GetInstanceMetadataDefaultsAPI)
		if !ok {
			return ec2types.InstanceMetadataDefaultsResponse{}, nil
		}
		out, err := api.GetInstanceMetadataDefaults(ctx, &ec2.GetInstanceMetadataDefaultsInput{})
		if err != nil {
			return ec2types.InstanceMetadataDefaultsResponse{}, err
		}
		if out.AccountLevel == nil {
			// no finding: an answer without account-level settings states no
			// preference, which is what an empty value says.
			return ec2types.InstanceMetadataDefaultsResponse{}, nil
		}
		return *out.AccountLevel, nil
	})
	return imdsAccount{defaults: defaults, err: err}
}

// imageFacts is what one DescribeImages walk returned by image ID: an image
// that a refused or capped request asked about and no page read returned is in
// unread with that request's error, one value for every such image.
type imageFacts struct {
	images map[string]ec2types.Image
	unread map[string]error
}

// imagesByID reads every image in ids, sorted, in one DescribeImages walk per
// imdsImageFilterValues ids, deprecated and disabled ones included.
func imagesByID(ctx context.Context, api EC2DescribeImagesAPI, ids []string) imageFacts {
	facts := imageFacts{images: make(map[string]ec2types.Image, len(ids)), unread: map[string]error{}}
	for _, got := range readEach(ctx, slices.Collect(slices.Chunk(ids, imdsImageFilterValues)), func(ctx context.Context, chunk []string) (pagedItems[ec2types.Image], error) {
		// The image-id filter answers an id it cannot find with nothing,
		// where ImageIds fails the whole call on it.
		return paged(PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]ec2types.Image, *string, error) {
			out, err := api.DescribeImages(ctx, &ec2.DescribeImagesInput{
				Filters:           []ec2types.Filter{{Name: aws.String("image-id"), Values: chunk}},
				IncludeDeprecated: aws.Bool(true),
				IncludeDisabled:   aws.Bool(true),
				NextToken:         token,
			})
			if err != nil {
				return nil, nil, err
			}
			return out.Images, out.NextToken, nil
		}))
	}) {
		for _, img := range got.answer.items {
			facts.images[aws.ToString(img.ImageId)] = img
		}
		if err := walkErr(got.answer.complete, got.err); err != nil {
			shared := &sharedErr{err}
			for _, id := range got.item {
				if _, read := facts.images[id]; !read {
					facts.unread[id] = shared
				}
			}
		}
	}
	return facts
}

// imdsImageFilterValues is the most values one DescribeImages request is
// sent: EC2 accepts "up to 200 total filter values in a single request"
// (EC2 User Guide, "List and filter using the command line").
const imdsImageFilterValues = 200

// The checks a row records when a launch spec's account- or AMI-level default
// could not be read.
const (
	imdsCheckNoClient    = "no EC2 client"
	imdsCheckAMINotFound = "AMI not returned by DescribeImages"
	imdsCheckAMIAtLaunch = "AMI chosen at launch"
)
