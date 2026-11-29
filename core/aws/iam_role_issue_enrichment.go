// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// iam_role_issue_enrichment.go — Wave 2 issue enrichment for the role resource type.
package aws

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// iam-role canonical FindingCodes.
const (
	iamRoleCodeDormant       domain.FindingCode = "iam-role.dormant"
	iamRoleCodeAdminAttached domain.FindingCode = "role.admin-attached"
	iamRoleCodePrivEsc       domain.FindingCode = "role.privilege-escalation"
)

// EnrichIAMRoleLastUsed runs roleSignals: GetRole per role to detect dormant
// roles, and the role's last use, which only GetRole returns, under "last_used".
//
// Findings:
//   - RoleLastUsed.LastUsedDate is nil OR time.Since(LastUsedDate) > 90 days → "~" finding "dormant role (>90d)"
//   - the policies the role holds, judged within its permissions boundary
//
// A role no finding can stand on (a service-linked role) is read for its last
// use only: the column is the role's, whatever its kind.
func EnrichIAMRoleLastUsed(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, roleSignals...)
}

func roleHasFindings(r resource.Resource) bool {
	return rowAppliesAny("role", r, iamRoleCodeDormant, iamRoleCodeAdminAttached, iamRoleCodePrivEsc, roleCodeInlinePrivEsc)
}

// roleGet is the role's GetRole answer, read once for every signal of the
// role; nil without a client that serves it.
func roleGet(ctx context.Context, p SignalPass, r resource.Resource) (*iamtypes.Role, error) {
	return passOnce(p, "role/get/"+r.ID, func() (*iamtypes.Role, error) {
		api, ok := p.Clients.IAM.(IAMGetRoleAPI)
		if !ok {
			return nil, nil
		}
		out, err := api.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(roleNameOf(r))})
		if err != nil {
			return nil, err
		}
		if out.Role == nil {
			return nil, UnusableAnswerErr{Call: "GetRole", Field: "role"}
		}
		return out.Role, nil
	})
}

func roleLastUsed(result *IssueEnricherResult, r resource.Resource, role *iamtypes.Role) error {
	setRoleLastUsed(result, r.ID, role)
	return nil
}

var roleSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	// A role no finding can stand on (a service-linked role) is read for its
	// last use only, so it spends no part of the cap the verdicts need.
	&Signal[*iamtypes.Role]{
		Name:      "GetRole",
		Fields:    []string{"last_used"},
		FieldOnly: true,
		Applies:   func(_ SignalPass, r resource.Resource) bool { return !roleHasFindings(r) },
		Read:      roleGet,
		Judge:     roleLastUsed,
	},
	// The policy verdict is judged within the permissions boundary GetRole
	// returns; without it the role's effective permissions are unknown.
	&Signal[principalVerdict]{
		Name:    "attached and inline policies",
		Codes:   []domain.FindingCode{iamRoleCodeAdminAttached, iamRoleCodePrivEsc, roleCodeInlinePrivEsc},
		Applies: func(_ SignalPass, r resource.Resource) bool { return roleHasFindings(r) },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (principalVerdict, error) {
			if _, ok := p.Clients.IAM.(IAMGetRoleAPI); !ok {
				return principalVerdict{}, nil
			}
			role, roleErr := roleGet(ctx, p, r)
			boundaryARN := ""
			if role != nil && role.PermissionsBoundary != nil {
				boundaryARN = aws.ToString(role.PermissionsBoundary.PermissionsBoundaryArn)
			}
			set, listErrs := rolePolicySet(ctx, p.Clients.IAM, roleNameOf(r))
			v := principalPolicyVerdict(ctx, p.Clients, []policySet{set}, boundaryARN, len(listErrs) > 0 || roleErr != nil)
			v.errs = append(append(listErrs, v.errs...), roleErr)
			return v, nil
		},
		Judge: func(result *IssueEnricherResult, r resource.Resource, v principalVerdict) error {
			switch {
			case v.admin != nil:
				setWave2Finding(result, r.ID, iamRoleCodeAdminAttached, v.adminRows())
			case len(v.privEsc) > 0 && v.inlineNeeded:
				setWave2Finding(result, r.ID, roleCodeInlinePrivEsc, v.privEscRows())
			case len(v.privEsc) > 0:
				setWave2Finding(result, r.ID, iamRoleCodePrivEsc, v.privEscRows())
			}
			return errors.Join(v.errs...)
		},
	},
	&Signal[*iamtypes.Role]{
		Name:    "GetRole last use",
		Codes:   []domain.FindingCode{iamRoleCodeDormant},
		Fields:  []string{"last_used"},
		Applies: func(_ SignalPass, r resource.Resource) bool { return roleHasFindings(r) },
		Read:    roleGet,
		Judge: func(result *IssueEnricherResult, r resource.Resource, role *iamtypes.Role) error {
			if role == nil {
				return nil
			}
			setRoleLastUsed(result, r.ID, role)
			if roleDormant(role) {
				setWave2Finding(result, r.ID, iamRoleCodeDormant, nil, strconv.Itoa(roleDormantAfterDays))
			}
			return nil
		},
	},
}

func roleDormant(role *iamtypes.Role) bool {
	if role.RoleLastUsed == nil || role.RoleLastUsed.LastUsedDate == nil {
		// IAM never records a last-used date for a role nobody has
		// assumed yet, so age since creation is the only evidence that
		// the role has had time to be used at all.
		return role.CreateDate != nil && time.Since(*role.CreateDate) > days(roleDormantAfterDays)
	}
	return time.Since(*role.RoleLastUsed.LastUsedDate) > days(roleDormantAfterDays)
}

func roleNameOf(r resource.Resource) string {
	if name := r.Fields["role_name"]; name != "" {
		return name
	}
	return r.ID
}

// setRoleLastUsed writes the role's last use, which only GetRole returns,
// under "last_used".
func setRoleLastUsed(result *IssueEnricherResult, id string, role *iamtypes.Role) {
	if role != nil && role.RoleLastUsed != nil && role.RoleLastUsed.LastUsedDate != nil {
		result.FieldUpdates[id] = map[string]string{"last_used": role.RoleLastUsed.LastUsedDate.Format("2006-01-02 15:04")}
	}
}
