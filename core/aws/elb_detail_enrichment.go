// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// LoadBalancerEnriched wraps elbv2types.LoadBalancer with its attributes.
type LoadBalancerEnriched struct {
	elbv2types.LoadBalancer
	Attributes []elbv2types.LoadBalancerAttribute `json:"Attributes,omitempty" yaml:"Attributes,omitempty"`
}

func enrichELB(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[LoadBalancerEnriched]{
		id: func(l LoadBalancerEnriched, _ resource.Resource) (string, error) {
			return firstID("load balancer has no ARN", l.LoadBalancerArn)
		},
		reads: []detailRead[LoadBalancerEnriched]{{
			op: "DescribeLoadBalancerAttributes", members: []string{"Attributes"},
			read: readWith(func(c *ServiceClients) any { return c.ELBv2 }, func(ctx context.Context, api ELBv2DescribeLoadBalancerAttributesAPI, id string, l *LoadBalancerEnriched) error {
				out, err := api.DescribeLoadBalancerAttributes(ctx, &elbv2.DescribeLoadBalancerAttributesInput{LoadBalancerArn: &id})
				if err == nil {
					l.Attributes = out.Attributes
				}
				return err
			}),
		}},
	})
}
