// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// iam_group_issue_enrichment.go — Wave 2 issue enrichment for the iam-group resource type.
package aws

import (
	"context"
	"errors"
	"time"

	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// iam-group canonical FindingCodes.
const (
	iamGroupCodeOrphanOrNoop  domain.FindingCode = "iam-group.orphan-or-noop"
	iamGroupCodeAdminAttached domain.FindingCode = "iam-group.admin-attached"
	iamGroupCodePrivEsc       domain.FindingCode = "iam-group.privilege-escalation"
)

// EnrichIAMGroup runs groupSignals: GetGroup + ListAttachedGroupPolicies per
// group to surface orphan groups and no-op groups.
//
// Findings:
//   - GetGroup.Users empty on a group older than 30 days → "~" finding "group has no members (orphan)"
//   - ListAttachedGroupPolicies empty AND ListGroupPolicies empty → "~" finding "group has no policies (no-op group)"
func EnrichIAMGroup(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, groupSignals...)
}

func iamGroupNameOf(r resource.Resource) string {
	if name := r.Fields["group_name"]; name != "" {
		return name
	}
	return r.ID
}

// iamGroupAnswer is what one group's reads returned. The orphan-or-noop
// finding joins the member list with the policy lists, which the admin and
// privilege-escalation verdicts also judge, so they are one signal.
type iamGroupAnswer struct {
	read            bool
	users           []iamtypes.User
	membersComplete bool
	memberErr       error
	lists           groupPolicyLists
	verdict         principalVerdict
}

var groupSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[iamGroupAnswer]{
		Name:   "GetGroup and attached policies",
		Codes:  []domain.FindingCode{iamGroupCodeOrphanOrNoop, iamGroupCodeAdminAttached, iamGroupCodePrivEsc},
		Fields: []string{"member_count"},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (iamGroupAnswer, error) {
			if p.Clients.IAM == nil {
				return iamGroupAnswer{}, nil
			}
			groupName := iamGroupNameOf(r)
			a := iamGroupAnswer{read: true}
			a.users, a.membersComplete, a.memberErr = iamGroupUsers(ctx, p.Clients.IAM, groupName)
			a.lists = groupPolicies(ctx, p.Clients, groupName)
			a.verdict = principalPolicyVerdict(ctx, p.Clients, []policySet{{kind: holderGroup, holder: groupName, attached: a.lists.attached, inline: a.lists.inline}}, "",
				a.lists.attachedErr != nil || a.lists.inlineErr != nil || !a.lists.attachedComplete || !a.lists.inlineComplete)
			return a, nil
		},
		Judge: judgeIAMGroup,
	},
}

func judgeIAMGroup(result *IssueEnricherResult, r resource.Resource, a iamGroupAnswer) error {
	if !a.read {
		return nil
	}
	allUsers, allAttached, allInline := a.users, a.lists.attached, a.lists.inline
	memberTruncated, attachedTruncated, inlineTruncated := !a.membersComplete, !a.lists.attachedComplete, !a.lists.inlineComplete

	// Each walk answers its own question: a failed one leaves only the
	// signals that read it unevaluated, through its truncated flag, since
	// PageAll reports an errored walk incomplete.
	var errs []error
	for _, err := range append([]error{a.memberErr, a.lists.attachedErr, a.lists.inlineErr}, a.verdict.errs...) {
		if err != nil {
			errs = append(errs, err)
		}
	}
	// A walk stopped at the page cap leaves a check open only when the
	// pages read did not already decide it: one member rules out an
	// orphan, one policy rules out a no-op group, and an administrator
	// policy seen is the admin finding.
	membersOpen := memberTruncated && len(allUsers) == 0
	policiesOpen := (attachedTruncated || inlineTruncated) && len(allAttached) == 0 && len(allInline) == 0
	adminOpen := (attachedTruncated || inlineTruncated) && a.verdict.admin == nil
	if (membersOpen || policiesOpen || adminOpen) && len(errs) == 0 {
		errs = append(errs, errPageCap)
	}

	memberCount := len(allUsers)
	if a.memberErr == nil || memberCount > 0 {
		memberCountStr := resource.FormatExact(memberCount)
		if memberTruncated {
			memberCountStr = resource.FormatTruncated(memberCount)
		}
		result.FieldUpdates[r.ID] = map[string]string{
			"member_count": memberCountStr,
		}
	}

	var rows []domain.DetailRow

	// A group created minutes ago has no members yet by construction;
	// only one left empty for a month is evidence of an orphan.
	grp, _ := assertStruct[iamtypes.Group](r.RawStruct)
	aged := grp.CreateDate != nil && time.Since(*grp.CreateDate) > days(emptyGroupAfterDays)

	if memberCount == 0 && !memberTruncated && aged {
		rows = append(rows, domain.DetailRow{
			Label: "Members",
			Value: "group has no members (orphan)",
			Tier:  "~",
		})
	}

	if len(allAttached) == 0 && len(allInline) == 0 && !attachedTruncated && !inlineTruncated {
		rows = append(rows, domain.DetailRow{
			Label: "Policies",
			Value: "group has no policies (no-op group)",
			Tier:  "~",
		})
	}

	if a.verdict.admin != nil {
		setWave2Finding(result, r.ID, iamGroupCodeAdminAttached, a.verdict.adminRows())
	}
	if len(a.verdict.privEsc) > 0 {
		setWave2Finding(result, r.ID, iamGroupCodePrivEsc, a.verdict.privEscRows())
	}
	if len(rows) > 0 {
		setWave2Finding(result, r.ID, iamGroupCodeOrphanOrNoop, rows)
	}
	return errors.Join(errs...)
}
