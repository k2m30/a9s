// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// waf_related.go defines the related-resource checkers for WAF Web ACLs.
// The Related slice for "waf" is registered via the catalog struct literal in
// catalog_security.go; this file contains only the per-target checker
// functions referenced from that catalog entry.
package aws

import (
	"context"
	"errors"

	wafv2types "github.com/aws/aws-sdk-go-v2/service/wafv2/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// checkWAFELB calls wafv2:ListResourcesForWebACL with ALB resource type and
// returns the load balancers it names (Pattern A — direct API call). A load
// balancer takes a REGIONAL-scope ACL; a CLOUDFRONT-scope one attaches to
// distributions alone.
func checkWAFELB(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	webACLArn := res.Fields["arn"]
	if webACLArn == "" {
		return NotRead("elb")
	}
	if res.Fields["scope"] == wafScopeCloudFront {
		return foundNone("elb", "scope")
	}
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.WAFv2 == nil {
		return NotRead("elb")
	}
	arns, err := wafResourcesOfType(ctx, c.WAFv2, webACLArn, wafv2types.ResourceTypeApplicationLoadBalancer)
	if err != nil {
		return ReadFailed("elb", err)
	}
	return relatedAnswer("elb", associatedTargets(clients, cache, "elb", arns))
}

// checkWAFAlarm reports CloudWatch alarms on this Web ACL's metrics. WAF
// publishes them under the Web ACL's name, while the row is keyed by its id.
func checkWAFAlarm(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	return alarmIDsByDimension(ctx, clients, cache, "waf", res)
}

// checkWAFLogs reports the CloudWatch log groups among the log destinations
// configured for this Web ACL (a Firehose stream or S3 bucket destination is
// no log group), in every LogScope: a configuration is owned by the customer,
// by Security Lake or by a CloudWatch telemetry rule, and GetLoggingConfiguration
// answers for one scope at a time
// (https://docs.aws.amazon.com/waf/latest/APIReference/API_GetLoggingConfiguration.html).
func checkWAFLogs(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	webACLArn := res.Fields["arn"]
	if webACLArn == "" {
		return keyMissing("logs", "webACLArn")
	}
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.WAFv2 == nil {
		return NotRead("logs")
	}
	configs, scopeErrs := wafLoggingConfigurations(ctx, c.wafIn(res.Fields["scope"]), webACLArn)
	var groups []string
	for _, cfg := range configs {
		for _, d := range cfg.LogDestinationConfigs {
			if _, ok := ARNForService(d, "logs"); ok {
				groups = append(groups, d)
			}
		}
	}
	var failures []Failure
	for _, se := range scopeErrs {
		failures = append(failures, FailedCall(string(se.scope), se.err))
	}
	scopes := len(wafv2types.LogScope("").Values())
	reads := namedReads(ctx, clients, cache, "logs", refsByRegion(groups))
	reads[""] = joinReads(reads[""], relatedRead{
		partial: len(failures) > 0,
		unread:  len(failures) == scopes,
		failure: AggregateFailures("waf-related: GetLoggingConfiguration", failures, scopes),
	})
	return regionalAnswer(clients, "logs", reads)
}

// checkWAFCF reports CloudFront distributions associated with this Web ACL.
// CloudFront can only bind Web ACLs with Scope=CLOUDFRONT. For REGIONAL
// WAFs the answer is definitively 0. For CLOUDFRONT-scope WAFs: Pattern C
// via every read of wafCloudFrontReads.
func checkWAFCF(ctx context.Context, clients any, res resource.Resource, _ resource.ResourceCache) resource.RelatedCheckResult {
	scope := res.Fields["scope"]
	if scope != wafScopeCloudFront {
		return foundNone("cf", "scope")
	}
	webACLArn := res.Fields["arn"]
	if webACLArn == "" {
		webACLArn = res.Fields["id"]
	}
	if webACLArn == "" {
		webACLArn = res.ID
	}
	if webACLArn == "" {
		return keyMissing("cf", "webACLArn")
	}
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil {
		return NotRead("cf")
	}
	var read relatedRead
	for _, got := range readPlaces(ctx, wafCloudFrontReads, func(ctx context.Context, distributions func(context.Context, *ServiceClients, string) ([]string, bool, error)) relatedRead {
		ids, complete, err := distributions(ctx, c, webACLArn)
		if _, noList := errors.AsType[UnusableAnswerErr](err); noList {
			return relatedRead{unread: true}
		}
		found := pagedRead(complete, err)
		found.ids = ids
		return found
	}) {
		read = joinReads(read, got.answer)
	}
	read.ids = distinct(read.ids)
	return relatedAnswer("cf", read)
}

// checkWAFAPIGW calls wafv2:ListResourcesForWebACL with API Gateway resource type
// and returns matching API IDs (Pattern A — direct API call). A gateway stage
// takes a REGIONAL-scope ACL; a CLOUDFRONT-scope one attaches to distributions
// alone.
func checkWAFAPIGW(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	webACLArn := res.Fields["arn"]
	if webACLArn == "" {
		return NotRead("apigw")
	}
	if res.Fields["scope"] == wafScopeCloudFront {
		return foundNone("apigw", "scope")
	}
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.WAFv2 == nil {
		return NotRead("apigw")
	}
	arns, err := wafResourcesOfType(ctx, c.WAFv2, webACLArn, wafv2types.ResourceTypeApiGateway)
	if err != nil {
		return ReadFailed("apigw", err)
	}
	return relatedAnswer("apigw", associatedTargets(clients, cache, "apigw", arns))
}
