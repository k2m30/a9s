// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// sg_issue_enrichment.go — Wave 2 issue enrichment for the sg resource type.
package aws

import (
	"cmp"
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// sgCodeUnused is the canonical FindingCode for a security group no network
// interface, launch template or other group's rule names.
const sgCodeUnused domain.FindingCode = "sg.unused"

// sgUnusedPhrase is the status phrase for sgCodeUnused.
const sgUnusedPhrase = "not attached to anything"

// EnrichSGUsage cross-references each security group against the already
// loaded lists of the three places a group can be named: a network interface
// it is attached to, a launch template that launches with it
// (ltSecurityGroupIDs), and another group's rule (sgRuleGroupIDs). A group
// none of them names is dead configuration; DeleteSecurityGroup refuses a
// group an interface or another group's rule names, and deletes one a launch
// template names, so the next launch from that template fails.
//
// A launch can use any version of a template: an Auto Scaling group names
// "The version number, $Latest, or $Default" (LaunchTemplateSpecification),
// and the lt list holds the default version only. So for a group no list row
// names, every version of each template that has more than one is read
// (sgLaunchTemplateVersionGroups), one DescribeLaunchTemplateVersions walk
// per template; otherwise zero AWS API calls.
//
// Absence is only provable from complete lists: a group none of the read rows
// names is marked not inspected, under the list or the version read that is
// not complete, rather than reported unused. Default groups are exempt — AWS
// creates one per VPC and it cannot be deleted, so "unattached" is its normal
// state, not a finding (sgCodeDefaultWithRules is the signal that applies to
// those).
func EnrichSGUsage(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, sgSignals...)
}

// sgUsage is what the usage join decided for one group: unused, or the check
// that kept the join from deciding.
type sgUsage struct {
	unused bool
	check  string
}

var sgSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[sgUsage]{
		Name:    "usage",
		Codes:   []domain.FindingCode{sgCodeUnused},
		Applies: func(_ SignalPass, r resource.Resource) bool { return r.Fields["group_name"] != "default" },
		Account: sgUsageVerdicts,
		Judge: func(out *IssueEnricherResult, r resource.Resource, u sgUsage) error {
			if u.check != "" {
				return notInspected(u.check)
			}
			if u.unused {
				setWave2Finding(out, r.ID, sgCodeUnused, []domain.DetailRow{{Label: "Network interfaces referencing", Value: "0", Tier: tierOf(sgCodeUnused)}})
			}
			return nil
		},
	},
}

func sgUsageVerdicts(ctx context.Context, p SignalPass) (map[string]sgUsage, error) {
	referenced := make(map[string]bool)
	enis, eniCheck := completeList(p.Cache, "eni")
	for _, eni := range enis {
		for groupID := range strings.SplitSeq(eni.Fields["security_groups"], ",") {
			referenced[strings.TrimSpace(groupID)] = true
		}
	}
	templates, ltCheck := completeList(p.Cache, "lt")
	for _, lt := range templates {
		if raw, ok := assertStruct[LTRaw](lt.RawStruct); ok {
			for _, id := range ltSecurityGroupIDs(raw.DefaultVersion.LaunchTemplateData) {
				referenced[id] = true
			}
		}
	}
	groups, sgCheck := completeList(p.Cache, "sg")
	for _, g := range groups {
		if sg, ok := assertStruct[ec2types.SecurityGroup](g.RawStruct); ok {
			refs, _ := sgRuleGroupIDs(sg)
			for _, id := range refs {
				referenced[id] = true
			}
		}
	}
	check := cmp.Or(eniCheck, ltCheck, sgCheck)

	verdicts := make(map[string]sgUsage, len(p.Rows))
	var candidates []string
	for _, r := range p.Rows {
		switch {
		case referenced[r.ID]:
			verdicts[r.ID] = sgUsage{}
		case check != "":
			verdicts[r.ID] = sgUsage{check: check}
		default:
			candidates = append(candidates, r.ID)
		}
	}
	if len(candidates) == 0 {
		return verdicts, nil
	}

	versionGroups, versionCheck, err := sgLaunchTemplateVersionGroups(ctx, p.Clients, templates)
	for _, id := range versionGroups {
		referenced[id] = true
	}
	for _, id := range candidates {
		switch {
		case referenced[id]:
			verdicts[id] = sgUsage{}
		case versionCheck != "":
			verdicts[id] = sgUsage{check: versionCheck}
		default:
			verdicts[id] = sgUsage{unused: true}
		}
	}
	return verdicts, err
}

// sgLaunchTemplateVersionGroups is the security groups every version of each
// template with more than one version launches with: DescribeLaunchTemplateVersions
// with a template ID and no version list "describe[s] all versions".
func sgLaunchTemplateVersionGroups(ctx context.Context, clients *ServiceClients, templates []resource.Resource) (groups []string, check string, err error) {
	var multi []string
	for _, lt := range templates {
		if raw, ok := assertStruct[LTRaw](lt.RawStruct); ok && aws.ToInt64(raw.Template.LatestVersionNumber) > 1 {
			multi = append(multi, lt.ID)
		}
	}
	return fanOutRefs(ctx, multi, "DescribeLaunchTemplateVersions", clients != nil && clients.EC2 != nil, func(id string) string { return id }, func(ctx context.Context, id string) ([]string, error) {
		versions, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]ec2types.LaunchTemplateVersion, *string, error) {
			out, err := clients.EC2.DescribeLaunchTemplateVersions(ctx, &ec2.DescribeLaunchTemplateVersionsInput{LaunchTemplateId: aws.String(id), NextToken: token})
			if err != nil {
				return nil, nil, err
			}
			return out.LaunchTemplateVersions, out.NextToken, nil
		})
		if err == nil && !complete {
			err = errPageCap
		}
		var ids []string
		for _, v := range versions {
			ids = append(ids, ltSecurityGroupIDs(v.LaunchTemplateData)...)
		}
		return ids, err
	})
}
