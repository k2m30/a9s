// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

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

// GroupPolicyRow is the RawStruct of a policy row that is a group's inline
// policy: ListGroupPolicies returns names only, and the detail reads Document.
type GroupPolicyRow struct {
	GroupName  string
	PolicyName string
	Document   any `json:"Document,omitempty" yaml:"Document,omitempty"`
}

// enrichPolicy reads a managed policy through GetPolicy on every open, which
// returns the members ListPolicies leaves out (the policy catalog entry's
// ListOmits) and names the default version as it is now, and then that
// version's document; with GetPolicy refused it is the listed version's. A
// group's inline policy has one document, which GetGroupPolicy returns. The
// answers and the documents go through the session's policy
// document cache the context delivers, where every role, user and group
// verdict reads them.
func enrichPolicy(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	iamClient := func(c *ServiceClients) any { return c.IAM }
	return enrichDetail(ctx, clients, res, detailEnrichSpec[GroupPolicyRow]{
		id: func(p GroupPolicyRow, _ resource.Resource) (string, error) {
			return firstID("inline policy names no group", &p.GroupName)
		},
		reads: []detailRead[GroupPolicyRow]{{
			op: "GetGroupPolicy", members: []string{"Document"},
			read: readWith(iamClient, func(ctx context.Context, api IAMGetGroupPolicyAPI, id string, p *GroupPolicyRow) error {
				docs, err := detailPolicyDocs(ctx)
				if err != nil {
					return err
				}
				p.Document, err = docs.load(ctx, holderInlineKey(holderGroup, id, p.PolicyName), func(ctx context.Context) (any, error) {
					return fetchGroupInlinePolicy(ctx, api, id, p.PolicyName)
				})
				return err
			}),
		}},
	}, detailEnrichSpec[PolicyEnriched]{
		id: func(p PolicyEnriched, _ resource.Resource) (string, error) {
			return firstID("policy has no ARN", p.Arn)
		},
		reads: []detailRead[PolicyEnriched]{
			{
				op: "GetPolicy", members: []string{"DefaultVersionId"}, omittedBy: "policy",
				read: readWith(iamClient, func(ctx context.Context, api IAMGetPolicyAPI, id string, p *PolicyEnriched) error {
					docs, err := detailPolicyDocs(ctx)
					if err != nil {
						return err
					}
					got, err := getPolicy(ctx, api, id)
					if err != nil {
						return err
					}
					docs.SetIfNewer(answerKey("policy", id), got, DetailOpFromContext(ctx))
					p.Policy = *got
					return nil
				}),
			},
			{
				op: "GetPolicyVersion", members: []string{"Document"}, after: true,
				read: readWith(iamClient, func(ctx context.Context, api IAMGetPolicyVersionAPI, id string, p *PolicyEnriched) error {
					docs, err := detailPolicyDocs(ctx)
					if err != nil {
						return err
					}
					p.Document, err = policyVersionDocument(ctx, docs, api, id, p.DefaultVersionId)
					return err
				}),
			},
		},
	})
}
