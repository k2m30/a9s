// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// TargetGroupEnriched wraps elbv2types.TargetGroup with the attributes that
// decide how its targets drain, warm up and keep a client.
type TargetGroupEnriched struct {
	elbv2types.TargetGroup
	Attributes []elbv2types.TargetGroupAttribute `json:"Attributes,omitempty" yaml:"Attributes,omitempty"`
}

func enrichTargetGroup(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[TargetGroupEnriched]{
		id: func(g TargetGroupEnriched, _ resource.Resource) (string, error) {
			return firstID("target group has no ARN", g.TargetGroupArn)
		},
		reads: []detailRead[TargetGroupEnriched]{{
			op: "DescribeTargetGroupAttributes", members: []string{"Attributes"},
			read: readWith(func(c *ServiceClients) any { return c.ELBv2 }, func(ctx context.Context, api ELBv2DescribeTargetGroupAttributesAPI, id string, g *TargetGroupEnriched) error {
				out, err := api.DescribeTargetGroupAttributes(ctx, &elbv2.DescribeTargetGroupAttributesInput{TargetGroupArn: &id})
				if err == nil {
					g.Attributes = slices.DeleteFunc(slices.Clone(out.Attributes), func(a elbv2types.TargetGroupAttribute) bool {
						key := aws.ToString(a.Key)
						return !slices.ContainsFunc([]string{"deregistration_delay.", "slow_start.", "stickiness."}, func(p string) bool { return strings.HasPrefix(key, p) })
					})
				}
				return err
			}),
		}},
	})
}
