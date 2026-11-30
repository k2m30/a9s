// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"

	"github.com/k2m30/a9s/v3/core/resource"
)

// enrichRolePolicy fetches the policy document for a role_policies resource
// and returns an enriched copy with Document set on RawStruct. Both kinds are
// read through the session's policy document cache the context delivers, the
// reads every role verdict makes: an inline policy under its InlineKey, a
// managed policy through managedDocument, so the document is the version
// GetPolicy last named, the one the policy detail shows.
func enrichRolePolicy(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[RolePolicyRow, any]{
		unwrap: unwrapEnriched(func(w RolePolicyRow) RolePolicyRow { return w }),
		// id is a pure validation gate here — inline and managed policies
		// are drawn from different identifier spaces (res.Fields["role_name"]/
		// PolicyName vs. PolicyArn), so fetch re-branches on row.PolicyType
		// instead of consuming id.
		id: func(row RolePolicyRow, res resource.Resource) (string, error) {
			if row.PolicyType == "Inline" {
				if res.Fields["role_name"] == "" {
					return "", fmt.Errorf("missing role_name for inline policy")
				}
				return "", nil
			}
			if row.PolicyArn == "" {
				return "", fmt.Errorf("missing policy ARN for managed policy")
			}
			return "", nil
		},
		fetch: func(ctx context.Context, c *ServiceClients, _ string, row RolePolicyRow, res resource.Resource) (any, error) {
			docs, err := detailPolicyDocs(ctx)
			if err != nil {
				return nil, err
			}
			if row.PolicyType == "Inline" {
				api, ok := c.IAM.(IAMGetRolePolicyAPI)
				if !ok {
					return nil, fmt.Errorf("IAM client does not support GetRolePolicy")
				}
				roleName := res.Fields["role_name"]
				return docs.load(ctx, InlineKey(roleName, row.PolicyName), func(ctx context.Context) (any, error) {
					return FetchInlinePolicyDocument(ctx, api, roleName, row.PolicyName)
				})
			}
			if c.IAM == nil {
				return nil, fmt.Errorf("IAM client does not support GetPolicy/GetPolicyVersion")
			}
			return managedDocument(ctx, docs, c.IAM, c.IAM, row.PolicyArn)
		},
		wrap: func(row RolePolicyRow, doc any) any {
			row.Document = doc
			return row
		},
	})
}
