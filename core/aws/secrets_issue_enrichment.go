// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// secrets_issue_enrichment.go — Wave 2 issue enrichment for the secrets resource type.
package aws

import (
	"cmp"
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// secrets resource-policy FindingCodes.
const (
	secretsCodePublicPolicy       domain.FindingCode = "secrets.public-policy"
	secretsCodeCrossAccountPolicy domain.FindingCode = "secrets.cross-account-policy"
)

// EnrichSecretsPolicy runs secretsSignals. It raises nothing for a secret
// with no resource policy attached (ResourcePolicy nil), which is the normal
// case.
func EnrichSecretsPolicy(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, secretsSignals...)
}

// secretsPolicyAnswer is the resource policy one secret's read returned;
// read is false when the session has no client that serves it.
type secretsPolicyAnswer struct {
	read       bool
	ownAccount string
	policy     string
}

var secretsSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[secretsPolicyAnswer]{
		Name:  "GetResourcePolicy",
		Codes: []domain.FindingCode{secretsCodePublicPolicy, secretsCodeCrossAccountPolicy},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (secretsPolicyAnswer, error) {
			api, ok := p.Clients.SecretsManager.(SecretsManagerGetResourcePolicyAPI)
			if !ok {
				return secretsPolicyAnswer{}, nil
			}
			out, err := api.GetResourcePolicy(ctx, &secretsmanager.GetResourcePolicyInput{
				SecretId: aws.String(cmp.Or(r.Fields["arn"], r.ID)),
			})
			if err != nil {
				return secretsPolicyAnswer{}, err
			}
			if out == nil {
				return secretsPolicyAnswer{}, nil
			}
			return secretsPolicyAnswer{read: true, ownAccount: accountIDFromClients(ctx, p.Clients, p.Clients.IdentityStore()), policy: aws.ToString(out.ResourcePolicy)}, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a secretsPolicyAnswer) error {
			if a.read {
				readPolicy("secrets", a.policy, a.ownAccount, r.Fields["arn"]).raise(out, r.ID)
			}
			return nil
		},
	},
}
