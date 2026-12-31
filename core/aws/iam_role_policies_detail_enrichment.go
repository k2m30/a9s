// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/k2m30/a9s/v3/core/resource"
)

type rolePolicyDocumentAPI interface {
	IAMGetRolePolicyAPI
	IAMGetPolicyAPI
	IAMGetPolicyVersionAPI
}

// enrichRolePolicy fetches the policy document for a role_policies resource
// and returns an enriched copy with Document set on RawStruct. Both kinds are
// read through the session's policy document cache the context delivers, the
// reads every role verdict makes: an inline policy under its InlineKey, a
// managed policy through managedDocument, so the document is the version
// GetPolicy last named, the one the policy detail shows.
func enrichRolePolicy(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[RolePolicyRow]{
		id: func(row RolePolicyRow, res resource.Resource) (string, error) {
			if row.PolicyType == "Inline" {
				role := res.Fields["role_name"]
				return firstID("missing role_name for inline policy", &role)
			}
			return firstID("missing policy ARN for managed policy", &row.PolicyArn)
		},
		reads: []detailRead[RolePolicyRow]{{
			op: "GetRolePolicy or GetPolicyVersion", members: []string{"Document"},
			read: readWith(func(c *ServiceClients) any { return c.IAM }, func(ctx context.Context, api rolePolicyDocumentAPI, id string, row *RolePolicyRow) error {
				docs, err := detailPolicyDocs(ctx)
				if err != nil {
					return err
				}
				if row.PolicyType == "Inline" {
					row.Document, err = docs.load(ctx, InlineKey(id, row.PolicyName), func(ctx context.Context) (any, error) {
						return FetchInlinePolicyDocument(ctx, api, id, row.PolicyName)
					})
					return err
				}
				row.Document, err = managedDocument(ctx, docs, api, api, id)
				return err
			}),
		}},
	})
}
