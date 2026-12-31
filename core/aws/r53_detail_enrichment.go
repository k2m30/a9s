// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/route53"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// HostedZoneEnriched wraps r53types.HostedZone with the name servers that
// answer for it and the VPCs that see it.
type HostedZoneEnriched struct {
	r53types.HostedZone
	DelegationSet *r53types.DelegationSet `json:"DelegationSet,omitempty" yaml:"DelegationSet,omitempty"`
	VPCs          []r53types.VPC          `json:"VPCs,omitempty" yaml:"VPCs,omitempty"`
}

func enrichR53(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[HostedZoneEnriched]{
		id: func(z HostedZoneEnriched, _ resource.Resource) (string, error) {
			return firstID("hosted zone has no ID", z.Id)
		},
		reads: []detailRead[HostedZoneEnriched]{{
			op: "GetHostedZone", members: []string{"DelegationSet", "VPCs"},
			read: readWith(func(c *ServiceClients) any { return c.Route53 }, func(ctx context.Context, api Route53GetHostedZoneAPI, id string, z *HostedZoneEnriched) error {
				out, err := api.GetHostedZone(ctx, &route53.GetHostedZoneInput{Id: &id})
				if err == nil {
					z.DelegationSet, z.VPCs = out.DelegationSet, out.VPCs
				}
				return err
			}),
		}},
	})
}
