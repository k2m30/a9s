// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// SecretEnriched wraps smtypes.SecretListEntry with who its policy lets in.
type SecretEnriched struct {
	smtypes.SecretListEntry
	ResourcePolicy any `json:"ResourcePolicy,omitempty" yaml:"ResourcePolicy,omitempty"`
}

func enrichSecret(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[SecretEnriched]{
		id: func(s SecretEnriched, _ resource.Resource) (string, error) {
			return firstID("secret has no ARN or name", s.ARN, s.Name)
		},
		reads: []detailRead[SecretEnriched]{{
			op: "GetResourcePolicy", members: []string{"ResourcePolicy"},
			read: readWith(func(c *ServiceClients) any { return c.SecretsManager }, func(ctx context.Context, api SecretsManagerGetResourcePolicyAPI, id string, s *SecretEnriched) error {
				out, err := api.GetResourcePolicy(ctx, &secretsmanager.GetResourcePolicyInput{SecretId: &id})
				if err == nil && out.ResourcePolicy != nil {
					s.ResourcePolicy = parseJSONOrRaw(*out.ResourcePolicy)
				}
				return err
			}),
		}},
	})
}
