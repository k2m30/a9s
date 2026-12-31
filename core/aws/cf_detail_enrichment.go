// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// DistributionEnriched wraps cftypes.DistributionSummary with what its full
// config adds to explain an answer.
type DistributionEnriched struct {
	cftypes.DistributionSummary
	DefaultRootObject *string                `json:"DefaultRootObject,omitempty" yaml:"DefaultRootObject,omitempty"`
	Logging           *cftypes.LoggingConfig `json:"Logging,omitempty" yaml:"Logging,omitempty"`
}

func enrichCloudFront(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[DistributionEnriched]{
		id: func(d DistributionEnriched, _ resource.Resource) (string, error) {
			return firstID("distribution has no ID", d.Id)
		},
		reads: []detailRead[DistributionEnriched]{{
			op: "GetDistributionConfig", members: []string{"DefaultRootObject", "Logging"},
			read: func(ctx context.Context, c *ServiceClients, id string, d *DistributionEnriched) error {
				cfg, err := cfDistributionConfig(ctx, c, id)
				if err == nil && cfg != nil {
					d.DefaultRootObject, d.Logging = cfg.DefaultRootObject, cfg.Logging
				}
				return err
			},
		}},
	})
}
