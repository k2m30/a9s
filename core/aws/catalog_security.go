// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"net/url"
	"reflect"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/consolelink"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"

	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	wafv2types "github.com/aws/aws-sdk-go-v2/service/wafv2/types"
)

func colorRole(r domain.Resource) domain.Color {
	if c, ok := colorFromAnyFinding(r); ok {
		return c
	}
	return domain.ColorHealthy
}

func colorIAMGroup(r domain.Resource) domain.Color {
	if c, ok := colorFromAnyFinding(r); ok {
		return c
	}
	return domain.ColorHealthy
}

func colorWAF(r domain.Resource) domain.Color {
	if c, ok := colorFromAnyFinding(r); ok {
		return c
	}
	return domain.ColorHealthy
}

var securityTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:      "IAM Roles",
		ShortName: "role",
		RowTypes:  []reflect.Type{reflect.TypeFor[iamtypes.Role]()},
		// "This operation does not return the following attributes, even
		// though they are an attribute of the returned object:
		// PermissionsBoundary, RoleLastUsed, Tags" (IAM ListRoles).
		ListOmits:        []string{"PermissionsBoundary", "RoleLastUsed", "Tags"},
		ReplayKeys:       map[string]string{"RoleLastUsed": "last_used"},
		RefToID:          roleRefToID,
		Aliases:          []string{"role", "roles", "iam-roles", "iam_roles"},
		Category:         "SECURITY & IAM",
		CloudTrailKey:    "ResourceName:Fields.arn",
		CloudTrailRegion: ctRegionUSEast1,
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Global(region, "iam/home#/roles/details/"+url.PathEscape(r.ID))
		},
		FieldKinds: map[string]domain.Kind{
			"last_used":   domain.KindTime,
			"create_date": domain.KindTime,
		},
		Columns: []domain.Column{
			{Key: "role_name", Title: "Role Name", Width: 36},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "last_used", Title: "Last Used", Width: 22},
			{Key: "trust_summary", Title: "Trust", Width: 12},
			{Key: "path", Title: "Path", Width: 20},
			{Key: "create_date", Title: "Created", Width: 22},
			{Key: "description", Title: "Description", Width: 30},
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "role_policies",
			Key:            "enter",
			ContextKeys:    map[string]string{"role_name": "ID"},
			DisplayNameKey: "role_name",
		}},
		Color:          colorRole,
		Kind:           roleKind,
		Kinds:          roleKinds,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.IAM} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchIAMRolesPage(ctx, c.IAM, continuationToken)
		}),
		Wave2: IssueEnricher{Priority: 100, Signals: roleSignals},
		FieldKeys: []string{
			"role_name", "role_id", "arn", "path", "create_date", "description",
			"assume_role_policy_document", "trust_summary",
		},
		IssueEnricherFieldKeys: signalFields(roleSignals...),
		DetailEnrich:           enrichRole,
		FetchByIDs: fetchByIDsWithClients(func(ctx context.Context, c *ServiceClients, ids []string) ([]resource.Resource, error) {
			getRoleAPI, ok := c.IAM.(IAMGetRoleAPI)
			if !ok || getRoleAPI == nil {
				return nil, fmt.Errorf("IAM client does not support GetRole")
			}
			return FetchRolesByIDs(ctx, getRoleAPI, ids)
		}),
		Related: []domain.RelatedDef{
			{TargetType: "lambda", DisplayName: "Lambda Functions", Checker: checkRoleLambda, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "glue", DisplayName: "Glue Jobs", Checker: checkRoleGlue, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "ng", DisplayName: "Node Groups", Checker: checkRoleNG, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "policy", DisplayName: "IAM Policies", Checker: checkRolePolicy, NeedsTargetCache: false, Truncated: true, Mirror: true},
			{TargetType: "ec2", DisplayName: "EC2 Instances", Checker: checkRoleEC2, NeedsTargetCache: true, Truncated: true, Distinct: "instances whose instance-profile name equals this role's name"},
			{TargetType: "eks", DisplayName: "EKS Clusters", Checker: checkRoleEKS, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "iam-group", DisplayName: "IAM Groups (trust)", Checker: checkRoleIamGroup, NeedsTargetCache: false},
			{TargetType: "iam-user", DisplayName: "IAM Users (trust)", Checker: checkRoleIamUser, NeedsTargetCache: false},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("role"), NeedsTargetCache: false},
		},
		Findings: []catalog.FindingDef{
			{Code: roleCodeConfusedDeputy, Phrase: "service can assume without source scoping", Severity: domain.SevWarn, Source: "wave1", NotKinds: []string{roleKindServiceLinked}, Detail: "An AWS service principal can assume this role on behalf of any caller, so another customer's resource can trick the service into using your role. Add an aws:SourceAccount or aws:SourceArn condition that requires the key to equal the account or ARN you expect; a condition that only says whether the key is set, or that lists what it must not be, scopes nothing."},
			{Code: roleCodeInlinePrivEsc, Phrase: "inline policy allows privilege escalation", Severity: domain.SevBroken, Source: "wave2", NotKinds: []string{roleKindServiceLinked}, Detail: "The policies of this role, read together within its permissions boundary, grant a combination of actions that lets its holder grant itself full administrator, and an inline policy supplies part of it. Remove the escalation actions from the inline policy, or scope them to resources that cannot be used to escalate."},
			{Code: iamRoleCodeDormant, Phrase: "dormant role (><N>d)", Severity: domain.SevWarn, Source: "wave2", NotKinds: []string{roleKindServiceLinked}, Detail: "Nothing has assumed this role in over 90 days, so its trust policy and permissions are live but unexercised. Confirm the workload that used it is gone, then delete the role."},
			{Code: iamRoleCodeAdminAttached, Phrase: adminAttachedPhrase, Severity: domain.SevWarn, Source: "wave2", NotKinds: []string{roleKindServiceLinked}, Detail: "A policy that applies to this principal allows every action on every resource, so anything it can be used for it can be used for everything. Replace that policy with a scoped policy covering only the actions this principal needs."},
			{Code: iamRoleCodePrivEsc, Phrase: "attached policy allows privilege escalation", Severity: domain.SevBroken, Source: "wave2", NotKinds: []string{roleKindServiceLinked}, Detail: "The managed policies attached to this role, read together within its permissions boundary, grant a combination of actions that lets its holder grant itself full administrator. Replace an AWS-managed policy among them with a narrower one, and remove the escalation actions from the policies the account owns, or scope them to resources that cannot be used to escalate."},
		},
		Policy: &catalog.PolicyDecl{Noun: "trust", Subject: "role", Public: roleCodeWildcardTrust, PublicSeverity: domain.SevBroken, Unread: roleCodeTrustUnread, Source: "wave1"},
	},
	{
		Name:      "IAM Policies",
		ShortName: "policy",
		RowTypes:  []reflect.Type{reflect.TypeFor[iamtypes.Policy](), reflect.TypeFor[GroupPolicyRow]()},
		// Description "is not included in the response to the ListPolicies
		// operation" (IAM Policy), and ListPolicies "does not return tags".
		ListOmits: []string{"Description", "Tags"},
		RefToID:   policyRefToID,
		// Document is the version GetPolicyVersion returns, or an inline
		// policy's GetGroupPolicy answer, and lands on PolicyEnriched or
		// GroupPolicyRow when the detail opens.
		ComputedDetailPaths: []string{"Document"},
		LifecycleKey:        "risk",
		Aliases:             []string{"policy", "policies", "iam-policies", "iam_policies"},
		Category:            "SECURITY & IAM",
		CloudTrailKey:       "ResourceName:Fields.policy_name",
		CloudTrailRegion:    ctRegionUSEast1,
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			arn := r.Fields["arn"]
			if arn == "" {
				return ""
			}
			return consolelink.Global(region, "iam/home#/policies/details/"+url.QueryEscape(arn))
		},
		FieldKinds: map[string]domain.Kind{
			"create_date":      domain.KindTime,
			"is_attachable":    domain.KindBool,
			"attachment_count": domain.KindCount,
		},
		Columns: []domain.Column{
			{Key: "policy_name", Title: "Policy Name", Width: 36},
			{Key: "policy_type", Title: "Type", Width: 10},
			{Key: "risk", Title: "Status", Width: 14},
			{Key: "attachment_count", Title: "Attached", Width: 10},
			{Key: "path", Title: "Path", Width: 20},
			{Key: "create_date", Title: "Created", Width: 22},
		},
		Color:          colorAnyFindingOrHealthy,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.IAM} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			result, err := FetchIAMPoliciesPage(ctx, c.IAM, continuationToken)
			if err != nil {
				return result, err
			}
			// The inline sweep walks every group and inline-policy page itself,
			// so it runs on the first list page only. Appending on every
			// continuation token would duplicate the same inline rows across
			// pages. fetchInlineGroupPolicies
			// itself fans the per-group ListGroupPolicies sweep out with bounded
			// concurrency (core/aws/iam_policies.go) so this stays well inside
			// any real list-open caller's deadline. The availability/count probe
			// never reaches this sweep at all — see AvailabilityFetcher below,
			// registered specifically to keep the probe on the cheap managed-only
			// path (core/runtime/probes.go's ProbeResourceAvailability).
			if continuationToken != "" {
				return result, nil
			}
			inlines, whole, inlineErr := fetchInlineGroupPolicies(ctx, c.IAM)
			// Partial failure: inline group policy enumeration failed for some
			// groups. Preserve the inline results we did get, then propagate the
			// composite error so app.go's ResourcesLoadedMsg handler surfaces it
			// via FlashMsg → `!` log. Managed policies above are
			// still returned in result.Resources regardless.
			result.Resources = append(result.Resources, inlines...)
			if result.Pagination == nil {
				result.Pagination = &resource.PaginationMeta{}
			}
			result.Pagination.PageSize = len(result.Resources)
			if !whole && !result.Pagination.IsTruncated {
				// The sweep stopped at PerParentPageCap with groups or inline
				// policies unread: a lower bound with no cursor to resume.
				result.Pagination.IsTruncated = true
				result.Pagination.LowerBoundOnly = true
				result.Pagination.TotalHint = -1
			}
			return result, inlineErr
		}),
		// AvailabilityFetcher is the cheap, managed-only probe path
		// (core/runtime/probes.go's ProbeResourceAvailability, via
		// resource.GetAvailabilityFetcher): managed policies alone are
		// sufficient for an availability/count signal, so this never reaches
		// fetchInlineGroupPolicies's per-group IAM sweep, which on a wide-group
		// account fails ListGroupPolicies for some of the groups.
		// IsTruncated is forced true regardless of what ListPolicies itself
		// reports: this probe never checks group-inline policies, so it can
		// never confirm a true zero/exact total — an inline-only account (zero
		// managed policies, many inline ones on groups) would otherwise report a
		// confirmed-empty "0" instead of the lower-bound "N+", making it look
		// unnavigable.
		// LowerBoundOnly marks this pairing (IsTruncated=true, no cursor) as
		// deliberate: without it, resource.sanitizeFetchResult cannot tell this
		// apart from a fetcher that hit a local cap and forgot to wire a
		// cursor, and would downgrade it to a confirmed "0".
		AvailabilityFetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			result, err := FetchIAMPoliciesPage(ctx, c.IAM, continuationToken)
			if result.Pagination == nil {
				result.Pagination = &resource.PaginationMeta{}
			}
			result.Pagination.IsTruncated = true
			result.Pagination.LowerBoundOnly = true
			return result, err
		}),
		Wave2: IssueEnricher{Priority: 100, Signals: policySignals},
		FieldKeys: []string{
			"policy_name", "policy_type", "attachment_count", "is_attachable",
			"path", "create_date", "arn",
		},
		IssueEnricherFieldKeys: signalFields(policySignals...),
		FetchByIDs: fetchByIDsWithClients(func(ctx context.Context, c *ServiceClients, ids []string) ([]resource.Resource, error) {
			if c.IAMPolicies() == nil {
				return nil, fmt.Errorf("IAMPolicies store not initialized on ServiceClients")
			}
			return FetchIAMPoliciesByIDsFull(ctx, c.IAM, ids, c.IAMPolicies(), PartitionForRegion(c.Region))
		}),
		Related: []domain.RelatedDef{
			{TargetType: "role", DisplayName: "IAM Roles", Checker: checkPolicyRole, NeedsTargetCache: false, Truncated: true, Mirror: true},
			{TargetType: "iam-user", DisplayName: "IAM Users", Checker: checkPolicyUser, NeedsTargetCache: false, Truncated: true, Mirror: true},
			{TargetType: "iam-group", DisplayName: "IAM Groups", Checker: checkPolicyGroup, NeedsTargetCache: false, Truncated: true, Mirror: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("policy"), NeedsTargetCache: false},
		},
		DetailEnrich: enrichPolicy,
		Findings: []catalog.FindingDef{
			{Code: iamPolicyCodeOrphanUnattached, Phrase: "unattached, no roles/users/groups use it", Severity: domain.SevWarn, Source: "wave1", Detail: "The policy is attached to nothing, so it grants nobody anything today — but it stays available to attach, and a permissive orphan is an easy mistake to make later. Delete it, or record why it is kept."},
			{Code: iamPolicyCodeAdminStar, Phrase: "admin star (allows * on *)", Severity: domain.SevBroken, Source: "wave2", Detail: "This policy allows every action on every resource, so anyone holding it is an account administrator. Replace the \"*\" action and resource with the specific ones its holders need."},
			{Code: iamPolicyCodePrivEsc, Phrase: "allows privilege escalation", Severity: domain.SevBroken, Source: "wave2", Detail: "This policy grants a combination of actions that lets its holder grant itself full administrator, even though no single action looks privileged. Remove the escalation actions, or scope them to resources that cannot be used to escalate."},
		},
	},
	{
		Name:      "IAM Users",
		ShortName: "iam-user",
		RowTypes:  []reflect.Type{reflect.TypeFor[iamtypes.User]()},
		// "This operation does not return the following attributes, even
		// though they are an attribute of the returned object:
		// PermissionsBoundary, Tags" (IAM ListUsers).
		ListOmits:     []string{"PermissionsBoundary", "Tags"},
		RefToID:       iamUserRefToID,
		LifecycleKey:  "risk",
		Aliases:       []string{"iam-user", "iam-users", "users", "iam_users"},
		Category:      "SECURITY & IAM",
		CloudTrailKey: "Username:ID",
		// A Username lookup also returns the calls of a role session named
		// like the user; an IAM user's own call is recorded with
		// userIdentity.type "IAMUser".
		// https://docs.aws.amazon.com/awscloudtrail/latest/userguide/cloudtrail-event-reference-user-identity.html
		CloudTrailWhere: []catalog.CloudTrailMatch{{Path: "userIdentity.type", Value: "=IAMUser"}},
		ConsoleURL:      iamUserConsoleURL,
		FieldKinds: map[string]domain.Kind{
			"create_date":          domain.KindTime,
			"password_last_used":   domain.KindTime,
			"has_console_password": domain.KindBool,
			"mfa":                  domain.KindBool,
		},
		Columns: []domain.Column{
			{Key: "user_name", Title: "User Name", Width: 32},
			{Key: "mfa", Title: "MFA", Width: 5},
			{Key: "risk", Title: "Status", Width: 14},
			{Key: "user_id", Title: "User ID", Width: 22},
			{Key: "path", Title: "Path", Width: 20},
			{Key: "create_date", Title: "Created", Width: 22},
			{Key: "password_last_used", Title: "Password Last Used", Width: 22},
		},
		Color:          colorAnyFindingOrHealthy,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.IAM} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchIAMUsersPage(ctx, c.IAM, continuationToken)
		}),
		Wave2:                  IssueEnricher{Priority: 100, Signals: userSignals},
		FieldKeys:              []string{"user_name", "user_id", "path", "create_date", "password_last_used"},
		IssueEnricherFieldKeys: signalFields(userSignals...),
		DetailEnrich:           enrichIAMUser,
		Related: []domain.RelatedDef{
			{TargetType: "iam-group", DisplayName: "IAM Groups", Checker: checkUserGroup, NeedsTargetCache: false, Truncated: true, Mirror: true},
			{TargetType: "policy", DisplayName: "IAM Policies", Checker: checkUserPolicy, NeedsTargetCache: false, Truncated: true, Mirror: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("iam-user")},
		},
		Findings: []catalog.FindingDef{
			{Code: iamUserCodeNoMFA, Phrase: "console user without MFA", Severity: domain.SevBroken, Source: "wave2", Detail: "This user signs in to the console with a password alone, so a leaked or guessed password is a full takeover. Register an MFA device for the user, or remove the console password if the user only needs programmatic access."},
			{Code: iamUserCodeOldKey, Phrase: "access key past rotation", Severity: domain.SevWarn, Source: "wave2", Detail: "This access key has been valid for more than 90 days, so a copy taken at any point since it was created still works. Create a replacement key, move callers onto it, then deactivate and delete the old one."},
			{Code: iamUserCodeAdminAttached, Phrase: adminAttachedPhrase, Severity: domain.SevWarn, Source: "wave2", Detail: "A policy that applies to this principal allows every action on every resource, so anything it can be used for it can be used for everything. Replace that policy with a scoped policy covering only the actions this principal needs."},
			{Code: iamUserCodePrivEsc, Phrase: "policy allows privilege escalation", Severity: domain.SevBroken, Source: "wave2", Detail: "The policies that apply to this user, its own and its groups', read together within its permissions boundary, grant a combination of actions that lets the user grant itself full administrator. Replace an AWS-managed policy among them with a narrower one, and remove the escalation actions from the policies the account owns, or scope them to resources that cannot be used to escalate."},
			{Code: iamUserCodeConsoleNeverUsed, Phrase: "console password never used", Severity: domain.SevWarn, Source: "wave2", Detail: "This user has a console password that has never been used since the account was created, so it is an unguarded sign-in path nobody is watching. Delete the login profile and leave the user with programmatic access only."},
			{Code: iamUserCodeConsoleDormant, Phrase: "console sign-in unused for <N day(s)>", Severity: domain.SevWarn, Source: "wave2", Detail: "Nobody has signed in to this console login for over 90 days. Confirm the person still needs it and delete the login profile if they do not."},
			{Code: iamUserCodeKeyUnused, Phrase: "access key unused", Severity: domain.SevWarn, Source: "wave2", Detail: "This access key is active but has not signed a request in over 90 days, so it is a live credential with no owner watching it. Deactivate the key, confirm nothing breaks, then delete it."},
			{Code: iamUserCodeTwoActiveKeys, Phrase: "two active access keys", Severity: domain.SevWarn, Source: "wave2", Detail: "This user has both of its access-key slots active at once, which doubles the exposure and means a rotation cannot be completed. Deactivate and delete the key that is no longer in use."},
		},
	},
	{
		Name:             "IAM Groups",
		ShortName:        "iam-group",
		RowTypes:         []reflect.Type{reflect.TypeFor[iamtypes.Group]()},
		RefToID:          iamGroupRefToID,
		Aliases:          []string{"iam-group", "iam-groups", "groups", "iam_groups"},
		Category:         "SECURITY & IAM",
		CloudTrailKey:    "ResourceName:ID",
		CloudTrailRegion: ctRegionUSEast1,
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Global(region, "iam/home#/groups/details/"+url.PathEscape(r.ID))
		},
		FieldKinds: map[string]domain.Kind{
			"create_date":  domain.KindTime,
			"member_count": domain.KindCount,
		},
		Columns: []domain.Column{
			{Key: "group_name", Title: "Group Name", Width: 32},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "member_count", Title: "Members", Width: 9},
			{Key: "group_id", Title: "Group ID", Width: 22},
			{Key: "path", Title: "Path", Width: 20},
			{Key: "create_date", Title: "Created", Width: 22},
			{Key: "arn", Title: "ARN", Width: 60},
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "iam_group_members",
			Key:            "enter",
			ContextKeys:    map[string]string{"group_name": "ID"},
			DisplayNameKey: "group_name",
		}},
		Color:          colorIAMGroup,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.IAM} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchIAMGroupsPage(ctx, c.IAM, continuationToken)
		}),
		Wave2:                  IssueEnricher{Priority: 100, Signals: groupSignals},
		FieldKeys:              []string{"group_name", "group_id", "path", "create_date", "arn"},
		IssueEnricherFieldKeys: signalFields(groupSignals...),
		Related: []domain.RelatedDef{
			{TargetType: "iam-user", DisplayName: "IAM Users", Checker: checkGroupUser, NeedsTargetCache: false, Truncated: true, Mirror: true},
			{TargetType: "policy", DisplayName: "IAM Policies", Checker: checkGroupPolicy, NeedsTargetCache: false, Truncated: true, Mirror: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("iam-group"), NeedsTargetCache: false},
		},
		Findings: []catalog.FindingDef{
			{Code: iamGroupCodeOrphanOrNoop, Phrase: "no members or no policies", Severity: domain.SevWarn, Source: "wave2", Detail: "This group grants nothing to nobody: it either has no members or carries no policies, so it only adds noise to access reviews. Delete it, or attach the policy and members it was created for."},
			{Code: iamGroupCodeAdminAttached, Phrase: adminAttachedPhrase, Severity: domain.SevWarn, Source: "wave2", Detail: "A policy that applies to this principal allows every action on every resource, so anything it can be used for it can be used for everything. Replace that policy with a scoped policy covering only the actions this principal needs."},
			{Code: iamGroupCodePrivEsc, Phrase: "policy allows privilege escalation", Severity: domain.SevBroken, Source: "wave2", Detail: "The policies attached to this group and inline in it, read together, grant a combination of actions that lets a member grant itself full administrator. Replace an AWS-managed policy among them with a narrower one, and remove the escalation actions from the policies the account owns, or scope them to resources that cannot be used to escalate."},
		},
	},
	{
		Name:             "WAF Web ACLs",
		ShortName:        "waf",
		RowTypes:         []reflect.Type{reflect.TypeFor[wafv2types.WebACLSummary]()},
		RefToID:          wafRefToID,
		HumanizeFields:   []string{"scope"},
		Aliases:          []string{"waf", "webacl", "web-acl"},
		Category:         "SECURITY & IAM",
		CloudTrailKey:    "ResourceName:ID",
		CloudTrailRegion: ctRegionOfWebACL,
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			scope := r.Fields["scope"]
			if r.Name == "" || scope == "" {
				return ""
			}
			tail := "wafv2-pro/protections/" + url.PathEscape(r.Name) + "/" + r.ID + "?panel=protectionPackHome"
			if scope == "CLOUDFRONT" {
				return consolelink.Regional("us-east-1", tail+"&region=us-east-1&scope=global")
			}
			return consolelink.Regional(region, tail+"&region="+region+"&scope=regional")
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 28},
			{Key: "id", Title: "ID", Width: 38},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "rules_summary", Title: "Rules", Width: 18},
			{Key: "description", Title: "Description", Width: 36},
		},
		ComputedDetailPaths: []string{"DefaultAction", "PreProcessFirewallManagerRuleGroups", "Rules", "PostProcessFirewallManagerRuleGroups"},
		DetailEnrich:        enrichWAF,
		Color:               colorWAF,
		FetcherClients:      clientsOf(func(c *ServiceClients) []any { return []any{c.WAFv2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchWAFWebACLsPageWithCloudFront(ctx, c.WAFv2, c.wafIn(wafScopeCloudFront), continuationToken)
		}),
		Wave2:                  IssueEnricher{Priority: 100, Signals: wafSignals},
		FieldKeys:              []string{"name", "id", "description", "scope", "arn", "lock_token"},
		IssueEnricherFieldKeys: signalFields(wafSignals...),
		Related: []domain.RelatedDef{
			{TargetType: "elb", DisplayName: "Load Balancers", Checker: checkWAFELB, NeedsTargetCache: false, Mirror: true},
			{TargetType: "apigw", DisplayName: "API Gateways", Checker: checkWAFAPIGW, NeedsTargetCache: false},
			{TargetType: "cf", DisplayName: "CloudFront", Checker: checkWAFCF, NeedsTargetCache: false, Truncated: true, Mirror: true},
			{TargetType: "alarm", DisplayName: "CloudWatch Alarms", Checker: checkWAFAlarm, Truncated: true},
			{TargetType: "logs", DisplayName: "Log Groups", Checker: checkWAFLogs},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("waf")},
		},
		Findings: []catalog.FindingDef{
			{Code: wafCodeOrphan, Phrase: "not associated with any resource", Severity: domain.SevWarn, Source: "wave2", Detail: "This web ACL is not attached to any resource it can protect — a load balancer, gateway stage, GraphQL endpoint, user pool, App Runner service, Verified Access instance or distribution — so none of its rules are inspecting traffic. Associate it with the resource it was written for, or delete it."},
			{Code: wafCodeNoLogging, Phrase: "no logging configuration", Severity: domain.SevWarn, Source: "wave2", Detail: "This web ACL is not writing request logs anywhere, so a blocked or allowed request leaves no trace to investigate an incident with. Attach a logging configuration pointing at a Kinesis Firehose stream, S3 bucket, or CloudWatch log group."},
			{Code: wafCodeNoRules, Phrase: "web ACL has no rules", Severity: domain.SevWarn, Source: "wave2", Detail: "This web ACL contains no rules and its default action is Allow, so every request reaches the protected resource and the ACL provides no protection at all. Add rule groups or custom rules, or remove the ACL so it does not read as coverage it is not providing."},
		},
	},
}

// securityChildTypes carries the child-type entries for the security
// category. Replayed onto resource.childTypes + paginatedChildRegistry by
// aws.Install() via the bridge in install.go.
var securityChildTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:       "Group Members",
		ShortName:  "iam_group_members",
		RowTypes:   []reflect.Type{reflect.TypeFor[iamtypes.User]()},
		ConsoleURL: iamUserConsoleURL,
		FieldKinds: map[string]domain.Kind{
			"create_date":        domain.KindTime,
			"password_last_used": domain.KindTime,
		},
		Columns:   resource.IAMGroupMemberColumns(),
		CopyField: "user_name",
		FieldKeys: []string{
			"user_name", "user_id", "arn", "path", "create_date", "password_last_used",
		},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchIAMGroupMembers(ctx, c.IAM, parentCtx, continuationToken)
		}),
		ComputedDetailPaths: []string{"PermissionsBoundary", "Tags"},
		DetailEnrich:        enrichIAMUser,
	},
	{
		Name:      "Role Policies",
		ShortName: "role_policies",
		RowTypes:  []reflect.Type{reflect.TypeFor[RolePolicyRow]()},
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			if arn := r.Fields["policy_arn"]; arn != "" {
				return consolelink.Global(region, "iam/home#/policies/details/"+url.QueryEscape(arn))
			}
			role := r.Fields["role_name"]
			if role == "" {
				return ""
			}
			return consolelink.Global(region, "iam/home#/roles/details/"+url.PathEscape(role))
		},
		Columns:   resource.RolePolicyColumns(),
		Color:     colorAnyFindingOrHealthy,
		FieldKeys: []string{"policy_name", "policy_arn", "policy_type", "role_name"},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			res, err := FetchRolePolicies(ctx, c.IAM, c.IAM, parentCtx, continuationToken)
			if err != nil {
				return res, err
			}
			return JudgeRolePolicies(ctx, c, res)
		}),
		ComputedDetailPaths: []string{"Document"},
		DetailEnrich:        enrichRolePolicy,
		Findings: []catalog.FindingDef{
			{Code: CodeRolePolicyAdministrator, Phrase: "administrator access", Severity: domain.SevBroken, Source: "wave1", Detail: "This policy's document allows every action on every resource, so anything assuming the role is an account administrator and any compromise is the whole account. Replace it with a scoped policy covering only the actions the workload actually calls, starting from the role's access advisor data."},
			{Code: CodeRolePolicyBroadPower, Phrase: "broad power access", Severity: domain.SevBroken, Source: "wave1", Detail: "This policy's document grants a known privilege-escalation combination, such as changing the code of a function that runs with a more privileged role, so anything assuming the role can reach beyond what the policy names. Replace it with a scoped policy covering only the actions the workload actually calls, starting from the role's access advisor data."},
			{Code: CodeRolePolicyInline, Phrase: "inline", Severity: domain.SevDim, Source: "wave1"},
		},
	},
}
