// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package fixtures provides typed AWS SDK fixture data for demo mode.
package fixtures

import (
	"github.com/aws/aws-sdk-go-v2/aws"
	wafv2types "github.com/aws/aws-sdk-go-v2/service/wafv2/types"
)

// WAFNoRules is the Web ACL raising waf.no-rules: it exists and is
// associated, but contains no rules at all. Every other demo ACL has at
// least one rule.
const WAFNoRules = "acme-empty-waf"

// WAFNoRulesBlocking is the healthy counterpart of waf.no-rules: it has no
// rules either, and its default action Block stops every request. It is the
// one demo ACL whose default action is not Allow.
const WAFNoRulesBlocking = "acme-maintenance-waf"

// WAFOrphan is the Web ACL raising waf.orphan: it has rules and a logging
// configuration, and is attached to nothing. Every other demo ACL appears in
// ResourcesByWebACL with at least one associated resource.
const WAFOrphan = "acme-unattached-waf"

// WAFSecurityLakeLogged is the Web ACL whose logs Security Lake collects: its
// logging configuration lives under the SECURITY_LAKE log scope alone, so the
// CUSTOMER scope answers "not found" for it. It must carry NO waf.no-logging
// finding.
const WAFSecurityLakeLogged = WAFOrphan

// WAFProdAPILogGroup is the CloudWatch log group acme-prod-api-waf logs to;
// every other logging ACL delivers to a Firehose stream.
const WAFProdAPILogGroup = "aws-waf-logs-acme-prod-api"

// WAFCloudFrontACLArn is the ARN of the CLOUDFRONT-scope Web ACL. AWS writes
// "global/webacl/" into the ARN of an ACL of that scope and "regional/webacl/"
// into every other, and the distribution carrying this ACL (cloudfront.go)
// names it verbatim, so the two read one value.
const WAFCloudFrontACLArn = "arn:aws:wafv2:us-east-1:123456789012:global/webacl/acme-cloudfront-waf/a1b2c3d4-5678-90ab-cdef-222222222222"

// WAFFixtures holds typed fixture data for WAFv2.
type WAFFixtures struct {
	// WebACLSummaries holds REGIONAL-scope Web ACLs (served by ListWebACLs
	// when Scope=REGIONAL).
	WebACLSummaries []wafv2types.WebACLSummary
	// CloudFrontWebACLSummaries holds CLOUDFRONT-scope Web ACLs (served by
	// ListWebACLs when Scope=CLOUDFRONT — a us-east-1-only global listing).
	CloudFrontWebACLSummaries []wafv2types.WebACLSummary
	// ResourcesByWebACL maps WebACL ARN to associated resource ARNs, the
	// answer to wafv2:ListResourcesForWebACL. Its resource types are the
	// regional ones; a CLOUDFRONT-scope ACL's distributions are reported by
	// cloudfront:ListDistributionsByWebACLId, off the WebACLId each
	// distribution carries.
	ResourcesByWebACL map[string][]string
	// LogScopes maps a Web ACL ARN to the log scope its logging
	// configuration lives under; an ACL absent from it logs under CUSTOMER.
	LogScopes map[string]wafv2types.LogScope
	// WebACLRules maps a Web ACL name to its rules; an ACL absent from it
	// gets rules that carry a name only.
	WebACLRules map[string][]wafv2types.Rule
	// PreProcessGroups and PostProcessGroups map a Web ACL name to the rule
	// groups a Firewall Manager policy adds before and after its own rules.
	PreProcessGroups, PostProcessGroups map[string][]wafv2types.FirewallManagerRuleGroup
}

// NewWAFFixtures constructs WAFFixtures from the canonical demo data.
var sharedWAFFixtures = shared(func() *WAFFixtures {
	return &WAFFixtures{
		WebACLSummaries: []wafv2types.WebACLSummary{
			{
				Id:          aws.String("a1b2c3d4-5678-90ab-cdef-111111111111"),
				Name:        aws.String("acme-prod-api-waf"),
				ARN:         aws.String("arn:aws:wafv2:us-east-1:123456789012:regional/webacl/acme-prod-api-waf/a1b2c3d4-5678-90ab-cdef-111111111111"),
				Description: aws.String("WAF for production API Gateway"),
				LockToken:   aws.String("lock-token-111"),
			},
			{
				Id:          aws.String("a1b2c3d4-5678-90ab-cdef-444444444444"),
				Name:        aws.String(WAFNoRules),
				ARN:         aws.String("arn:aws:wafv2:us-east-1:123456789012:regional/webacl/" + WAFNoRules + "/a1b2c3d4-5678-90ab-cdef-444444444444"),
				Description: aws.String("Web ACL attached to the internal ALB with no rules configured"),
				LockToken:   aws.String("lock-token-444"),
			},
			{
				Id:          aws.String("a1b2c3d4-5678-90ab-cdef-666666666666"),
				Name:        aws.String(WAFNoRulesBlocking),
				ARN:         aws.String("arn:aws:wafv2:us-east-1:123456789012:regional/webacl/" + WAFNoRulesBlocking + "/a1b2c3d4-5678-90ab-cdef-666666666666"),
				Description: aws.String("Web ACL that closes an API stage during maintenance"),
				LockToken:   aws.String("lock-token-666"),
			},
			{
				Id:          aws.String("a1b2c3d4-5678-90ab-cdef-555555555555"),
				Name:        aws.String(WAFOrphan),
				ARN:         aws.String("arn:aws:wafv2:us-east-1:123456789012:regional/webacl/" + WAFOrphan + "/a1b2c3d4-5678-90ab-cdef-555555555555"),
				Description: aws.String("Web ACL left behind after the ALB it protected was deleted"),
				LockToken:   aws.String("lock-token-555"),
			},
			{
				Id:          aws.String("a1b2c3d4-5678-90ab-cdef-333333333333"),
				Name:        aws.String("acme-staging-waf"),
				ARN:         aws.String("arn:aws:wafv2:us-east-1:123456789012:regional/webacl/acme-staging-waf/a1b2c3d4-5678-90ab-cdef-333333333333"),
				Description: aws.String("WAF for staging environment ALB"),
				LockToken:   aws.String("lock-token-333"),
			},
		},
		// acme-cloudfront-waf is CLOUDFRONT-scope — CloudFront can only bind
		// Web ACLs created with Scope=CLOUDFRONT (AWS SDK Go v2 —
		// wafv2/types.Scope § CLOUDFRONT), so this ACL is served under
		// ListWebACLs(Scope=CLOUDFRONT), not REGIONAL.
		CloudFrontWebACLSummaries: []wafv2types.WebACLSummary{
			{
				Id:          aws.String("a1b2c3d4-5678-90ab-cdef-222222222222"),
				Name:        aws.String("acme-cloudfront-waf"),
				ARN:         aws.String(WAFCloudFrontACLArn),
				Description: aws.String("WAF for CloudFront distributions"),
				LockToken:   aws.String("lock-token-222"),
			},
		},
		ResourcesByWebACL: map[string][]string{
			"arn:aws:wafv2:us-east-1:123456789012:regional/webacl/acme-prod-api-waf/a1b2c3d4-5678-90ab-cdef-111111111111": {
				"arn:aws:apigateway:us-east-1::/restapis/abc123def4/stages/prod",
			},
			// staging-web-alb — matches the real elb.go fixture ARN exactly
			// so checkELBWAF's GetWebACLForResource reverse lookup resolves.
			"arn:aws:wafv2:us-east-1:123456789012:regional/webacl/acme-staging-waf/a1b2c3d4-5678-90ab-cdef-333333333333": {
				"arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/staging-web-alb/5555555555aaaaaa",
			},
			"arn:aws:wafv2:us-east-1:123456789012:regional/webacl/" + WAFNoRulesBlocking + "/a1b2c3d4-5678-90ab-cdef-666666666666": {
				"arn:aws:apigateway:us-east-1::/restapis/" + APIGWRESTNoAccessLogs + "/stages/" + APIGWRESTStageSecretStage,
			},
			// Associated, so the empty ACL carries the no-rules finding
			// alone rather than also reading as an orphan.
			"arn:aws:wafv2:us-east-1:123456789012:regional/webacl/" + WAFNoRules + "/a1b2c3d4-5678-90ab-cdef-444444444444": {
				"arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/acme-internal-api/0987654321fedcba",
			},
		},
		// WebACLRules maps a Web ACL name to what GetWebACL returns in Rules,
		// listed here out of priority order as AWS may.
		WebACLRules: map[string][]wafv2types.Rule{
			"acme-prod-api-waf": {
				{
					Name: aws.String("rate-limit-per-ip"), Priority: 2,
					Action: &wafv2types.RuleAction{Block: &wafv2types.BlockAction{}},
					Statement: &wafv2types.Statement{RateBasedStatement: &wafv2types.RateBasedStatement{
						Limit: aws.Int64(2000), AggregateKeyType: wafv2types.RateBasedStatementAggregateKeyTypeIp,
					}},
				},
				{
					Name: aws.String("block-admin-paths"), Priority: 0,
					Action: &wafv2types.RuleAction{Block: &wafv2types.BlockAction{}},
					Statement: &wafv2types.Statement{ByteMatchStatement: &wafv2types.ByteMatchStatement{
						SearchString:         []byte("/admin"),
						FieldToMatch:         &wafv2types.FieldToMatch{UriPath: &wafv2types.UriPath{}},
						PositionalConstraint: wafv2types.PositionalConstraintStartsWith,
					}},
				},
				{
					Name: aws.String("aws-common-rules"), Priority: 1,
					OverrideAction: &wafv2types.OverrideAction{None: &wafv2types.NoneAction{}},
					Statement: &wafv2types.Statement{ManagedRuleGroupStatement: &wafv2types.ManagedRuleGroupStatement{
						VendorName: aws.String("AWS"), Name: aws.String("AWSManagedRulesCommonRuleSet"),
					}},
				},
			},
		},
		PreProcessGroups: map[string][]wafv2types.FirewallManagerRuleGroup{
			"acme-prod-api-waf": {wafFirewallManagerGroup("fms-baseline-first", "AWSManagedRulesKnownBadInputsRuleSet")},
		},
		PostProcessGroups: map[string][]wafv2types.FirewallManagerRuleGroup{
			"acme-prod-api-waf": {wafFirewallManagerGroup("fms-baseline-last", "AWSManagedRulesAmazonIpReputationList")},
		},
		LogScopes: map[string]wafv2types.LogScope{
			"arn:aws:wafv2:us-east-1:123456789012:regional/webacl/" + WAFSecurityLakeLogged + "/a1b2c3d4-5678-90ab-cdef-555555555555": wafv2types.LogScopeSecurityLake,
		},
	}
})

func wafFirewallManagerGroup(name, managed string) wafv2types.FirewallManagerRuleGroup {
	return wafv2types.FirewallManagerRuleGroup{
		Name:           aws.String(name),
		OverrideAction: &wafv2types.OverrideAction{None: &wafv2types.NoneAction{}},
		FirewallManagerStatement: &wafv2types.FirewallManagerStatement{ManagedRuleGroupStatement: &wafv2types.ManagedRuleGroupStatement{
			VendorName: aws.String("AWS"), Name: aws.String(managed),
		}},
		VisibilityConfig: &wafv2types.VisibilityConfig{
			MetricName: aws.String(name), CloudWatchMetricsEnabled: true, SampledRequestsEnabled: true,
		},
	}
}

func NewWAFFixtures() *WAFFixtures {
	return sharedWAFFixtures()
}

func init() {
	Register(Pin{ShortName: "waf", Rows: 6, Issues: 0, CoverageGaps: []string{"broken", "dim"}})
}
