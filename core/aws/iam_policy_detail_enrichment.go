// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// PolicyEnriched wraps iamtypes.Policy with an optional Document field
// populated by the enricher. Embedding promotes all SDK fields so
// YAML/JSON views render the full policy metadata alongside the document.
type PolicyEnriched struct {
	iamtypes.Policy
	Document any `json:"Document,omitempty" yaml:"Document,omitempty"`
}

// enrichPolicy reads the policy through GetPolicy on every open, which
// returns the members ListPolicies leaves out (the policy catalog entry's
// ListOmits) and names the default version as it is now, and attaches that
// version's document, labelled with it. All top-level policies are managed
// (Scope=Local), so only the managed document path is needed. The answer and
// the document go through the session's policy document cache the context
// delivers, where every role, user and group verdict reads them.
func enrichPolicy(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[iamtypes.Policy, policyVersionDoc]{
		unwrap: unwrapEnriched(func(w PolicyEnriched) iamtypes.Policy { return w.Policy }),
		id: func(policy iamtypes.Policy, _ resource.Resource) (string, error) {
			if policy.Arn == nil || *policy.Arn == "" {
				return "", fmt.Errorf("policy has no ARN")
			}
			return *policy.Arn, nil
		},
		answer: func(ctx context.Context, c *ServiceClients, id string) (*iamtypes.Policy, error) {
			api, ok := c.IAM.(IAMGetPolicyAPI)
			if !ok {
				return nil, fmt.Errorf("IAM client does not support GetPolicy")
			}
			return getPolicy(ctx, api, id)
		},
		listType: "policy",
		fetch: func(ctx context.Context, c *ServiceClients, id string, policy iamtypes.Policy, _ resource.Resource) (policyVersionDoc, error) {
			docs, err := detailPolicyDocs(ctx)
			if err != nil {
				return policyVersionDoc{}, err
			}
			docs.SetIfNewer(answerKey("policy", id), &policy, DetailOpFromContext(ctx))
			doc, err := policyVersionDocument(ctx, docs, c.IAM, id, policy.DefaultVersionId)
			return policyVersionDoc{version: aws.ToString(policy.DefaultVersionId), document: doc}, err
		},
		wrap: func(policy iamtypes.Policy, v policyVersionDoc) any {
			if v.version != "" {
				policy.DefaultVersionId = aws.String(v.version)
			}
			return PolicyEnriched{Policy: policy, Document: v.document}
		},
	})
}
