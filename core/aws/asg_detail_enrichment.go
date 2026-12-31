// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// AutoScalingGroupEnriched wraps asgtypes.AutoScalingGroup with the hooks its
// instances wait in and its newest instance refresh.
type AutoScalingGroupEnriched struct {
	asgtypes.AutoScalingGroup
	LifecycleHooks  []asgtypes.LifecycleHook  `json:"LifecycleHooks,omitempty" yaml:"LifecycleHooks,omitempty"`
	InstanceRefresh *asgtypes.InstanceRefresh `json:"InstanceRefresh,omitempty" yaml:"InstanceRefresh,omitempty"`
}

func enrichASG(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[AutoScalingGroupEnriched]{
		id: func(g AutoScalingGroupEnriched, _ resource.Resource) (string, error) {
			return firstID("group has no name", g.AutoScalingGroupName)
		},
		reads: []detailRead[AutoScalingGroupEnriched]{
			{
				op: "DescribeLifecycleHooks", members: []string{"LifecycleHooks"},
				read: readWith(func(c *ServiceClients) any { return c.AutoScaling }, func(ctx context.Context, api ASGDescribeLifecycleHooksAPI, id string, g *AutoScalingGroupEnriched) error {
					out, err := api.DescribeLifecycleHooks(ctx, &autoscaling.DescribeLifecycleHooksInput{AutoScalingGroupName: &id})
					if err == nil {
						g.LifecycleHooks = out.LifecycleHooks
					}
					return err
				}),
			},
			{
				op: "DescribeInstanceRefreshes", members: []string{"InstanceRefresh"},
				read: readWith(func(c *ServiceClients) any { return c.AutoScaling }, func(ctx context.Context, api ASGDescribeInstanceRefreshesAPI, id string, g *AutoScalingGroupEnriched) error {
					// AWS sorts refreshes newest first.
					out, err := firstPage(func() (*autoscaling.DescribeInstanceRefreshesOutput, error) {
						return api.DescribeInstanceRefreshes(ctx, &autoscaling.DescribeInstanceRefreshesInput{AutoScalingGroupName: &id, MaxRecords: aws.Int32(1)})
					})
					if err == nil && len(out.InstanceRefreshes) > 0 {
						g.InstanceRefresh = &out.InstanceRefreshes[0]
					}
					return err
				}),
			},
		},
	})
}
