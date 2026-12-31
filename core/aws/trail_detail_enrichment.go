// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	cloudtrailtypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// TrailEnriched wraps cloudtrailtypes.Trail with the selectors that say which
// events it records.
type TrailEnriched struct {
	cloudtrailtypes.Trail
	EventSelectors         []cloudtrailtypes.EventSelector         `json:"EventSelectors,omitempty" yaml:"EventSelectors,omitempty"`
	AdvancedEventSelectors []cloudtrailtypes.AdvancedEventSelector `json:"AdvancedEventSelectors,omitempty" yaml:"AdvancedEventSelectors,omitempty"`
}

func enrichTrailDetail(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[TrailEnriched]{
		id: func(t TrailEnriched, _ resource.Resource) (string, error) {
			return firstID("trail has no ARN", t.TrailARN)
		},
		reads: []detailRead[TrailEnriched]{{
			op: "GetEventSelectors", members: []string{"EventSelectors", "AdvancedEventSelectors"},
			read: func(ctx context.Context, c *ServiceClients, id string, t *TrailEnriched) error {
				// A multi-Region trail is listed in every Region and
				// configured in its home one.
				api, ok := c.CloudTrailIn(aws.ToString(t.HomeRegion)).(CloudTrailGetEventSelectorsAPI)
				if !ok {
					return errClientMissing
				}
				out, err := api.GetEventSelectors(ctx, &cloudtrail.GetEventSelectorsInput{TrailName: &id})
				if err == nil {
					t.EventSelectors, t.AdvancedEventSelectors = out.EventSelectors, out.AdvancedEventSelectors
				}
				return err
			},
		}},
	})
}
