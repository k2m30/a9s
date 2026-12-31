// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// enrichRole fills the members ListRoles leaves out (the role catalog
// entry's ListOmits) from GetRole's answer.
func enrichRole(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[iamtypes.Role]{
		id: func(r iamtypes.Role, _ resource.Resource) (string, error) {
			return firstID("role has no name", r.RoleName)
		},
		reads: []detailRead[iamtypes.Role]{{
			op: "GetRole", omittedBy: "role",
			cacheKey: func(id string, _ iamtypes.Role) string { return answerKey("role", id) },
			read: readWith(func(c *ServiceClients) any { return c.IAM }, func(ctx context.Context, api IAMGetRoleAPI, id string, r *iamtypes.Role) error {
				out, err := api.GetRole(ctx, &iam.GetRoleInput{RoleName: &id})
				if err == nil && out.Role != nil {
					*r = *out.Role
				}
				return err
			}),
		}},
	})
}

// enrichIAMUser fills the members ListUsers leaves out (the iam-user catalog
// entry's ListOmits) from GetUser's answer. A group member is the same struct
// read through GetGroup, and is answered the same way.
func enrichIAMUser(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[iamtypes.User]{
		id: func(u iamtypes.User, _ resource.Resource) (string, error) {
			return firstID("user has no name", u.UserName)
		},
		reads: []detailRead[iamtypes.User]{{
			op: "GetUser", omittedBy: "iam-user",
			cacheKey: func(id string, _ iamtypes.User) string { return answerKey("iam-user", id) },
			read: readWith(func(c *ServiceClients) any { return c.IAM }, func(ctx context.Context, api IAMGetUserAPI, id string, u *iamtypes.User) error {
				out, err := api.GetUser(ctx, &iam.GetUserInput{UserName: &id})
				if err == nil && out.User != nil {
					*u = *out.User
				}
				return err
			}),
		}},
	})
}
