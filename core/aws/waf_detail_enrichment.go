// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"cmp"
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/service/wafv2"
	wafv2types "github.com/aws/aws-sdk-go-v2/service/wafv2/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// WebACLEnriched wraps wafv2types.WebACLSummary with what decides a request,
// in the order AWS WAF reads it: the first set of rule groups a Firewall
// Manager policy adds, the ACL's own rules, and the last set.
type WebACLEnriched struct {
	wafv2types.WebACLSummary
	DefaultAction                        *wafv2types.DefaultAction             `json:"DefaultAction,omitempty" yaml:"DefaultAction,omitempty"`
	PreProcessFirewallManagerRuleGroups  []wafv2types.FirewallManagerRuleGroup `json:"PreProcessFirewallManagerRuleGroups,omitempty" yaml:"PreProcessFirewallManagerRuleGroups,omitempty"`
	Rules                                []wafv2types.Rule                     `json:"Rules,omitempty" yaml:"Rules,omitempty"`
	PostProcessFirewallManagerRuleGroups []wafv2types.FirewallManagerRuleGroup `json:"PostProcessFirewallManagerRuleGroups,omitempty" yaml:"PostProcessFirewallManagerRuleGroups,omitempty"`
}

func enrichWAF(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	scope := wafScopeOf(res)
	return enrichDetail(ctx, clients, res, detailEnrichSpec[WebACLEnriched]{
		id: func(a WebACLEnriched, _ resource.Resource) (string, error) {
			return firstID("web ACL has no ID", a.Id)
		},
		reads: []detailRead[WebACLEnriched]{{
			op: "GetWebACL", members: []string{"DefaultAction", "PreProcessFirewallManagerRuleGroups", "Rules", "PostProcessFirewallManagerRuleGroups"},
			read: readWith(func(c *ServiceClients) any { return c.wafIn(scope) }, func(ctx context.Context, api WAFv2GetWebACLAPI, id string, a *WebACLEnriched) error {
				out, err := api.GetWebACL(ctx, &wafv2.GetWebACLInput{Id: &id, Name: a.Name, Scope: wafv2types.Scope(scope)})
				if err == nil && out.WebACL != nil {
					a.DefaultAction = out.WebACL.DefaultAction
					a.PreProcessFirewallManagerRuleGroups = out.WebACL.PreProcessFirewallManagerRuleGroups
					a.PostProcessFirewallManagerRuleGroups = out.WebACL.PostProcessFirewallManagerRuleGroups
					a.Rules = slices.Clone(out.WebACL.Rules)
					slices.SortStableFunc(a.Rules, func(x, y wafv2types.Rule) int { return cmp.Compare(x.Priority, y.Priority) })
				}
				return err
			}),
		}},
	})
}
