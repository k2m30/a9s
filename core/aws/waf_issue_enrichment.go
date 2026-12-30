// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// waf_issue_enrichment.go — Wave 2 issue enrichment for the waf resource type.
package aws

import (
	"cmp"
	"context"
	"errors"
	"fmt"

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
	for _, scope := range wafv2types.LogScope("").Values() {
		out, err := api.GetLoggingConfiguration(ctx, &wafv2svc.GetLoggingConfigurationInput{ResourceArn: aws.String(arn), LogScope: scope})
		if _, none := errors.AsType[*wafv2types.WAFNonexistentItemException](err); none {
			continue
		}
		if err != nil {
			errs = append(errs, wafScopeErr{scope, err})
			continue
		}
		if out.LoggingConfiguration != nil {
			configs = append(configs, *out.LoggingConfiguration)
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
				return false, scopeErrs[0].err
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
				a.unprotected = out.WebACL.DefaultAction != nil && out.WebACL.DefaultAction.Allow != nil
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

// wafOrphaned reports whether the web ACL protects nothing, asking the service
// that reports associations for its scope; a session with no WAF client reads
// nothing. ListResourcesForWebACL answers one resource type per call, so a
// REGIONAL ACL is asked type by type until one names a resource: that decides
// the verdict whatever the other types answered. With no association found, a
// type that failed leaves it unknown, and so does a distribution list that
// stopped at its page cap.
func wafOrphaned(ctx context.Context, p SignalPass, r resource.Resource) (bool, error) {
	clients := p.Clients
	if clients.WAFv2 == nil {
		return false, nil
	}
	arn := wafARNOf(r)
	if wafScopeOf(r) == wafScopeCloudFront {
		ids, complete, err := wafDistributionIDs(ctx, clients, arn)
		if err == nil && len(ids) == 0 && !complete {
			err = errPageCap
		}
		return err == nil && len(ids) == 0, err
	}
	var failed error
	for _, rt := range wafRegionalResourceTypes {
		arns, err := wafPassResourcesOfType(ctx, p, arn, rt)
		if len(arns) > 0 {
			return false, nil
		}
		failed = cmp.Or(failed, err)
		if isQuotaRefusal(err) {
			break
		}
	}
	return failed == nil, failed
}

// wafPassResourcesOfType is wafResourcesOfType for one row of a pass. AWS
// authorizes each resource type through that type's own service, so a role
// refused a type for one ACL is refused it for all: the first ACL to ask
// decides that for the pass, and the others wait for its answer. An answer or
// any other failure is that ACL's alone.
func wafPassResourcesOfType(ctx context.Context, p SignalPass, arn string, rt wafv2types.ResourceType) ([]string, error) {
	type ownAnswer struct {
		arn  string
		arns []string
		err  error
	}
	first, denied := passOnce(ctx, p, "waf/associations/"+string(rt), func(ctx context.Context) (ownAnswer, error) {
		arns, err := wafResourcesOfType(ctx, p.Clients.WAFv2, arn, rt)
		if IsAccessDenied(err) {
			return ownAnswer{}, err
		}
		return ownAnswer{arn, arns, err}, nil
	})
	if denied != nil || first.arn == arn {
		return first.arns, cmp.Or(denied, first.err)
	}
	return wafResourcesOfType(ctx, p.Clients.WAFv2, arn, rt)
}

// wafRegionalResourceTypes are the resource types a REGIONAL web ACL can
// protect: every wafv2 ResourceType but AMPLIFY, whose applications take a
// CLOUDFRONT-scope ACL.
var wafRegionalResourceTypes = []wafv2types.ResourceType{
	wafv2types.ResourceTypeApplicationLoadBalancer,
	wafv2types.ResourceTypeApiGateway,
	wafv2types.ResourceTypeAppsync,
	wafv2types.ResourceTypeCognitioUserPool,
	wafv2types.ResourceTypeAppRunnerService,
	wafv2types.ResourceTypeVerifiedAccessInstance,
	wafv2types.ResourceTypeAgentcoreGateway,
}

// wafResourcesOfType returns the resources of one type a REGIONAL web ACL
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
