// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// RepositoryEnriched wraps ecrtypes.Repository with the documents that say
// which images expire and who else can pull.
type RepositoryEnriched struct {
	ecrtypes.Repository
	LifecyclePolicy  any `json:"LifecyclePolicy,omitempty" yaml:"LifecyclePolicy,omitempty"`
	RepositoryPolicy any `json:"RepositoryPolicy,omitempty" yaml:"RepositoryPolicy,omitempty"`
}

func enrichECR(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[RepositoryEnriched]{
		id: func(r RepositoryEnriched, _ resource.Resource) (string, error) {
			return firstID("repository has no name", r.RepositoryName)
		},
		reads: []detailRead[RepositoryEnriched]{
			{
				op: "GetLifecyclePolicy", members: []string{"LifecyclePolicy"}, absent: []string{"LifecyclePolicyNotFoundException"},
				read: readWith(func(c *ServiceClients) any { return c.ECR }, func(ctx context.Context, api ECRGetLifecyclePolicyAPI, id string, r *RepositoryEnriched) error {
					out, err := api.GetLifecyclePolicy(ctx, &ecr.GetLifecyclePolicyInput{RepositoryName: aws.String(id)})
					if err == nil && out.LifecyclePolicyText != nil {
						r.LifecyclePolicy = parseJSONOrRaw(*out.LifecyclePolicyText)
					}
					return err
				}),
			},
			{
				op: "GetRepositoryPolicy", members: []string{"RepositoryPolicy"},
				read: readWith(func(c *ServiceClients) any { return c.ECR }, func(ctx context.Context, api ECRGetRepositoryPolicyAPI, id string, r *RepositoryEnriched) error {
					policy, found, err := ecrRepositoryPolicy(ctx, api, id)
					if found {
						r.RepositoryPolicy = parseJSONOrRaw(policy)
					}
					return err
				}),
			},
		},
	})
}
