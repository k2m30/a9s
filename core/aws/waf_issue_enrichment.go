// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// waf_issue_enrichment.go — Wave 2 issue enrichment for the waf resource type.
package aws

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	wafv2svc "github.com/aws/aws-sdk-go-v2/service/wafv2"
	wafv2types "github.com/aws/aws-sdk-go-v2/service/wafv2/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// waf canonical FindingCodes.
const (
	wafCodeNoLogging domain.FindingCode = "waf.no-logging"
	wafCodeNoRules   domain.FindingCode = "waf.no-rules"
	wafCodeOrphan    domain.FindingCode = "waf.orphan"
)

// wafScopeErr is a GetLoggingConfiguration read that failed for one log scope
// with anything but "not found".
type wafScopeErr struct {
	scope wafv2types.LogScope
	err   error
}

func (e wafScopeErr) Error() string { return string(e.scope) + " log scope: " + e.err.Error() }
func (e wafScopeErr) Unwrap() error { return e.err }

// causeForSep joins the operation or permission a cause names and the part of
// the read it was asked for, when one check asks it for several.
const causeForSep = " for "

// cause is what the row records for a scope: the read's own cause, naming the
// scope beside the operation or permission. A bound of a9s's own has no scope.
func (e wafScopeErr) cause(of string) string {
	call, denied := strings.CutSuffix(of, deniedSuffix)
	switch {
	case denied:
		return call + causeForSep + string(e.scope) + deniedSuffix
	case isOperationName(of):
		return of + causeForSep + string(e.scope)
	}
	return of
}

// wafLoggingConfigurations is the one reader of a web ACL's logging
// configurations. WAF keeps one per log scope — the customer's own, and the
// ones Security Lake and a CloudWatch telemetry rule manage — and
// GetLoggingConfiguration answers for one scope at a time
// (https://docs.aws.amazon.com/waf/latest/APIReference/API_GetLoggingConfiguration.html),
// so every scope the SDK knows is asked. A scope answering "not found" has
// none; any other failure is returned with its scope.
func wafLoggingConfigurations(ctx context.Context, api WAFv2API, arn string) ([]wafv2types.LoggingConfiguration, []wafScopeErr) {
	var configs []wafv2types.LoggingConfiguration
	var errs []wafScopeErr
	for _, got := range readEach(ctx, wafv2types.LogScope("").Values(), func(ctx context.Context, scope wafv2types.LogScope) (*wafv2svc.GetLoggingConfigurationOutput, error) {
		return api.GetLoggingConfiguration(ctx, &wafv2svc.GetLoggingConfigurationInput{ResourceArn: aws.String(arn), LogScope: scope})
	}) {
		if _, none := errors.AsType[*wafv2types.WAFNonexistentItemException](got.err); none {
			continue
		}
		if got.err != nil {
			errs = append(errs, wafScopeErr{got.item, got.err})
			continue
		}
		if got.answer.LoggingConfiguration != nil {
			configs = append(configs, *got.answer.LoggingConfiguration)
		}
	}
	return configs, errs
}

// EnrichWAFLogging runs wafSignals: GetLoggingConfiguration,
// ListResourcesForWebACL and GetWebACL per WebACL, raising findings for:
//   - GetLoggingConfiguration returns WAFNonexistentItemException under every
//     log scope → "~" finding "no logging configuration"
//   - ListResourcesForWebACL returns empty ResourceArns → "~" finding
//     "not associated with any resource" (waf.orphan — a separate condition
//     from the logging one, and separately worded)
//
// Also writes FieldUpdates["rules_summary"] = "<N> rules BLOCK" or "0 rules ALLOW".
// The three reads answer separate questions: one that fails leaves its own
// finding unread and the others evaluated.
func EnrichWAFLogging(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, wafSignals...)
}

func wafARNOf(r resource.Resource) string { return cmp.Or(r.Fields["arn"], r.ID) }

func wafScopeOf(r resource.Resource) string {
	return cmp.Or(r.Fields["scope"], string(wafv2types.ScopeRegional))
}

// wafRulesAnswer is what one web ACL's GetWebACL returned: the Rules column
// and whether the ACL has no rule and allows by default.
type wafRulesAnswer struct {
	summary     string
	unprotected bool
}

var wafSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	// One configuration under any scope is logging, whatever the other scopes
	// answered. No configuration while a scope failed is unknown, not off.
	&Signal[bool]{
		Name:  "GetLoggingConfiguration",
		Codes: []domain.FindingCode{wafCodeNoLogging},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (bool, error) {
			if p.Clients.WAFv2 == nil {
				return false, nil
			}
			configs, scopeErrs := wafLoggingConfigurations(ctx, p.Clients.wafIn(wafScopeOf(r)), wafARNOf(r))
			switch {
			case len(configs) > 0:
				return false, nil
			case len(scopeErrs) > 0:
				var errs []error
				for _, se := range scopeErrs {
					errs = append(errs, se)
				}
				return false, errors.Join(errs...)
			}
			return true, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, off bool) error {
			if off {
				setWave2Finding(out, r.ID, wafCodeNoLogging, []domain.DetailRow{{Label: "Logging", Value: "off", Tier: "~"}})
			}
			return nil
		},
	},
	&Signal[bool]{
		Name:  "ListResourcesForWebACL",
		Codes: []domain.FindingCode{wafCodeOrphan},
		Read:  wafOrphaned,
		Judge: func(out *IssueEnricherResult, r resource.Resource, orphan bool) error {
			if orphan {
				setWave2Finding(out, r.ID, wafCodeOrphan, []domain.DetailRow{{Label: "Associations", Value: "none", Tier: "~"}})
			}
			return nil
		},
	},
	&Signal[wafRulesAnswer]{
		Name:   "GetWebACL",
		Codes:  []domain.FindingCode{wafCodeNoRules},
		Fields: []string{"rules_summary"},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (wafRulesAnswer, error) {
			if p.Clients.WAFv2 == nil {
				return wafRulesAnswer{}, nil
			}
			scope := wafScopeOf(r)
			a := wafRulesAnswer{summary: "0 rules"}
			getACLAPI, ok := p.Clients.wafIn(scope).(WAFv2GetWebACLAPI)
			if !ok || r.Fields["name"] == "" || r.Fields["id"] == "" {
				return a, nil
			}
			out, err := getACLAPI.GetWebACL(ctx, &wafv2svc.GetWebACLInput{
				Name:  aws.String(r.Fields["name"]),
				Id:    aws.String(r.Fields["id"]),
				Scope: wafv2types.Scope(scope),
			})
			if err != nil {
				return a, err
			}
			// no finding: an answer without the ACL leaves the Rules column at its default and decides nothing about the default action.
			if out.WebACL == nil {
				return a, nil
			}
			blockCount := 0
			for _, rule := range out.WebACL.Rules {
				if rule.Action != nil && rule.Action.Block != nil {
					blockCount++
				}
			}
			ruleCount := len(out.WebACL.Rules)
			if ruleCount == 0 {
				// WAF applies the default action to every request no rule
				// matches: with no rules, Block stops everything and only
				// Allow leaves the resource unprotected.
				// Firewall Manager's rule groups are not among Rules.
				a.unprotected = out.WebACL.DefaultAction != nil && out.WebACL.DefaultAction.Allow != nil &&
					len(out.WebACL.PreProcessFirewallManagerRuleGroups)+len(out.WebACL.PostProcessFirewallManagerRuleGroups) == 0
			} else {
				a.summary = fmt.Sprintf("%d/%d BLOCK", blockCount, ruleCount)
			}
			return a, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a wafRulesAnswer) error {
			if a.summary != "" {
				out.FieldUpdates[r.ID] = map[string]string{"rules_summary": a.summary}
			}
			if a.unprotected {
				setWave2Finding(out, r.ID, wafCodeNoRules, []domain.DetailRow{{Label: "Rules", Value: "0", Tier: tierOf(wafCodeNoRules)}})
			}
			return nil
		},
	},
}

// wafOrphaned reports whether the web ACL protects nothing; a session with no
// WAF client reads nothing. A CLOUDFRONT ACL's distributions are asked for
// first, everywhere CloudFront records them (wafCloudFrontReads).
// ListResourcesForWebACL then answers one resource type per call, so
// the ACL is asked for each type of its scope until one names a resource,
// which decides the verdict, or fails, which leaves it unknown; so does a
// distribution list that stopped at its page cap.
func wafOrphaned(ctx context.Context, p SignalPass, r resource.Resource) (bool, error) {
	arn, scope := wafARNOf(r), wafScopeOf(r)
	api := p.Clients.wafIn(scope)
	if api == nil {
		return false, nil
	}
	if scope == wafScopeCloudFront {
		for _, read := range wafCloudFrontReads {
			ids, complete, err := read(ctx, p.Clients, arn)
			if len(ids) > 0 {
				return false, nil
			}
			if open := walkErr(complete, err); open != nil {
				return false, open
			}
		}
	}
	for _, rt := range wafResourceTypes(scope) {
		arns, err := wafResourcesOfType(ctx, api, arn, rt)
		if err != nil || len(arns) > 0 {
			return false, err
		}
	}
	return true, nil
}

// wafResourceTypes are the resource types ListResourcesForWebACL answers for a
// web ACL of scope. Amplify applications take a CLOUDFRONT ACL
// (GetWebACLInput.Scope), every other type a REGIONAL one.
func wafResourceTypes(scope string) []wafv2types.ResourceType {
	return slices.DeleteFunc(wafv2types.ResourceType("").Values(), func(rt wafv2types.ResourceType) bool {
		global := rt == wafv2types.ResourceTypeAmplify || rt == wafv2types.ResourceTypeAmplifyGen3
		return global != (scope == wafScopeCloudFront)
	})
}

// wafResourcesOfType returns the resources of one type a web ACL
// protects. ResourceType is always named: omitted, it means
// APPLICATION_LOAD_BALANCER.
func wafResourcesOfType(ctx context.Context, api WAFv2ListResourcesForWebACLAPI, arn string, rt wafv2types.ResourceType) ([]string, error) {
	out, err := api.ListResourcesForWebACL(ctx, &wafv2svc.ListResourcesForWebACLInput{
		WebACLArn:    aws.String(arn),
		ResourceType: rt,
	})
	if err != nil {
		return nil, err
	}
	return out.ResourceArns, nil
}
