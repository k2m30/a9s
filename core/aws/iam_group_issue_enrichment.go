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

// iamGroupMembers is a group's member list beside its policy lists, which
// the orphan-or-noop verdict joins: listErr is the policy lists' failure.
type iamGroupMembers struct {
	users           []iamtypes.User
	membersComplete bool
	memberErr       error
	lists           groupPolicyLists
	listErr         error
}

type iamGroupPolicies struct {
	lists   groupPolicyLists
	listErr error
	verdict principalVerdict
}

var groupSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[iamGroupMembers]{
		Name:    "GetGroup",
		Codes:   []domain.FindingCode{iamGroupCodeOrphanOrNoop},
		Fields:  []string{"member_count"},
		Applies: func(p SignalPass, _ resource.Resource) bool { return p.Clients.IAM != nil },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (iamGroupMembers, error) {
			a := iamGroupMembers{}
			a.users, a.membersComplete, a.memberErr = iamGroupUsers(ctx, p.Clients.IAM, iamGroupNameOf(r))
			a.lists, a.listErr = iamGroupPolicyLists(ctx, p, r)
			return a, nil
		},
		Judge: judgeIAMGroupMembers,
	},
	&Signal[iamGroupPolicies]{
		Name:    "attached and inline policies",
		Codes:   []domain.FindingCode{iamGroupCodeAdminAttached, iamGroupCodePrivEsc},
		Applies: func(p SignalPass, _ resource.Resource) bool { return p.Clients.IAM != nil },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (iamGroupPolicies, error) {
			var a iamGroupPolicies
			a.lists, a.listErr = iamGroupPolicyLists(ctx, p, r)
			a.verdict = principalPolicyVerdict(ctx, p.Clients, []policySet{{kind: holderGroup, holder: iamGroupNameOf(r), attached: a.lists.attached, inline: a.lists.inline}}, "",
				a.listErr != nil || !a.lists.attachedComplete || !a.lists.inlineComplete)
			return a, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a iamGroupPolicies) error {
			errs := append([]error{a.listErr}, a.verdict.errs...)
			// A list walk stopped at the page cap leaves both verdicts open
			// (principalPolicyVerdict): a policy on a page not read may deny
			// what the pages read allow.
			if (!a.lists.attachedComplete || !a.lists.inlineComplete) && errors.Join(errs...) == nil {
				errs = append(errs, errPageCap)
			}
			if a.verdict.admin != nil {
				setWave2Finding(out, r.ID, iamGroupCodeAdminAttached, a.verdict.adminRows())
			}
			if len(a.verdict.privEsc) > 0 {
				setWave2Finding(out, r.ID, iamGroupCodePrivEsc, a.verdict.privEscRows())
			}
			return errors.Join(errs...)
		},
	},
}

// iamGroupPolicyLists is the pass's one read of the group's policy lists,
// with their failure as one error however many signals judge it.
func iamGroupPolicyLists(ctx context.Context, p SignalPass, r resource.Resource) (groupPolicyLists, error) {
	name := iamGroupNameOf(r)
	return passOnce(ctx, p, "iam-group/lists/"+name, func(ctx context.Context) (groupPolicyLists, error) {
		if p.Clients.IAM == nil {
			return groupPolicyLists{}, nil
		}
		g := groupPolicies(ctx, p.Clients, name)
		return g, errors.Join(g.attachedErr, g.inlineErr)
	})
}

func judgeIAMGroupMembers(result *IssueEnricherResult, r resource.Resource, a iamGroupMembers) error {
	allUsers, allAttached, allInline := a.users, a.lists.attached, a.lists.inline
	memberTruncated, attachedTruncated, inlineTruncated := !a.membersComplete, !a.lists.attachedComplete, !a.lists.inlineComplete

	// Each walk answers its own question: a failed one leaves the verdict
	// unevaluated through its truncated flag, since PageAll reports an
	// errored walk incomplete.
	errs := []error{a.memberErr, a.listErr}
	// A walk stopped at the page cap leaves the check open only when the
	// pages read did not already decide it: one member rules out an
	// orphan, one policy rules out a no-op group.
	membersOpen := memberTruncated && len(allUsers) == 0
	policiesOpen := (attachedTruncated || inlineTruncated) && len(allAttached) == 0 && len(allInline) == 0
	if (membersOpen || policiesOpen) && errors.Join(errs...) == nil {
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

	if len(rows) > 0 {
		setWave2Finding(result, r.ID, iamGroupCodeOrphanOrNoop, rows)
	}
	return errors.Join(errs...)
}
