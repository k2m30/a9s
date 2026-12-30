// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// cf_related.go contains CloudFront distribution related-resource checker functions.
package aws

import (
	"context"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// checkCfS3 reports the S3 buckets this distribution reads from and logs to:
// the buckets its origins address, and its standard-logging bucket
// (DistributionConfig.Logging.Bucket, one cloudfront:GetDistributionConfig
// call). Both are bucket endpoint hosts, read by S3OriginBucket. A config
// that could not be read leaves the count a lower bound.
func checkCfS3(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	dist, ok := assertStruct[cftypes.DistributionSummary](res.RawStruct)
	if !ok {
		return NotRead("s3")
	}
	var hosts []string
	if dist.Origins != nil {
		for _, origin := range dist.Origins.Items {
			hosts = append(hosts, aws.ToString(origin.DomainName))
		}
	}
	cfg, cfgErr := cfDistributionConfig(ctx, clients, res.ID)
	if cfg != nil && cfg.Logging != nil && aws.ToBool(cfg.Logging.Enabled) {
		hosts = append(hosts, aws.ToString(cfg.Logging.Bucket))
	}
	var buckets []string
	for _, host := range hosts {
		if bucket, ok := S3OriginBucket(host); ok {
			buckets = append(buckets, bucket)
		}
	}
	if len(buckets) == 0 {
		return relatedResultTrunc("s3", nil, cfgErr != nil)
	}

	s3List, _, err := relatedResourcesFor(ctx, clients, cache, "s3")
	if err != nil {
		return ReadFailed("s3", err)
	}
	if s3List == nil {
		return NotRead("s3")
	}
	ids, lowerBound := listedRefs("s3", buckets, refContext(clients, cache, "s3"), s3List)
	return relatedResultTrunc("s3", ids, lowerBound || cfgErr != nil)
}

// cfDistributionConfig reads the distribution's full config, which the list
// summary leaves out (Lambda@Edge associations, standard logging).
func cfDistributionConfig(ctx context.Context, clients any, distID string) (*cftypes.DistributionConfig, error) {
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.CloudFront == nil {
		return nil, errClientMissing
	}
	out, err := c.CloudFront.GetDistributionConfig(ctx, &cloudfront.GetDistributionConfigInput{Id: &distID})
	if err != nil {
		return nil, err
	}
	return out.DistributionConfig, nil
}

// checkCfELB searches the ELB cache for load balancers whose DNS name is
// referenced as an origin in this CloudFront distribution.
func checkCfELB(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	dist, ok := assertStruct[cftypes.DistributionSummary](res.RawStruct)
	if !ok {
		return NotRead("elb")
	}
	if dist.Origins == nil {
		return foundNone("elb", "dist.Origins")
	}

	// A load balancer origin is listed in the Region its DNS name names.
	byRegion := map[string][]string{}
	for _, origin := range dist.Origins.Items {
		if name := aws.ToString(origin.DomainName); maybeELBDNS(name) {
			byRegion[elbDNSRegion(name)] = append(byRegion[elbDNSRegion(name)], name)
		}
	}
	if len(byRegion) == 0 {
		return foundNone("elb", "the distribution's origins")
	}
	reads := readRegions(ctx, byRegion, func(ctx context.Context, region string, origins []string) relatedRead {
		return readListIn(ctx, clients, cache, "elb", region, func(elbList []resource.Resource, _ domain.RefContext, truncated bool) relatedRead {
			var ids []string
			for _, elbRes := range elbList {
				if slices.ContainsFunc(origins, func(o string) bool { return dnsAliasNames(o, elbRes.Fields["dns_name"]) }) {
					ids = append(ids, elbRes.ID)
				}
			}
			return relatedRead{ids: ids, partial: truncated}
		})
	})
	return regionalAnswer(clients, "elb", reads)
}

// checkCfWAF searches the WAF cache for the Web ACLs associated with this
// CloudFront distribution: its own, and for a multi-tenant one those its
// tenants set instead (wafCloudFrontReads reads both from the other end). The
// WebACLId field holds a full ARN.
func checkCfWAF(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	dist, ok := assertStruct[cftypes.DistributionSummary](res.RawStruct)
	if !ok {
		return NotRead("waf")
	}
	webACLs := []string{aws.ToString(dist.WebACLId)}
	var tenants relatedRead
	if dist.ConnectionMode == cftypes.ConnectionModeTenantOnly {
		var ofTenants []string
		ofTenants, tenants = cfTenantWebACLs(ctx, clients, aws.ToString(dist.Id))
		webACLs = append(webACLs, ofTenants...)
	}
	if webACLs = distinct(webACLs); len(webACLs) == 0 {
		return alsoRead(foundNone("waf", "dist.WebACLId"), tenants)
	}

	wafList, truncated, err := relatedResourcesFor(ctx, clients, cache, "waf")
	if err != nil {
		return ReadFailed("waf", err)
	}
	if wafList == nil {
		return NotRead("waf")
	}

	var ids []string
	for _, wafRes := range wafList {
		if slices.Contains(webACLs, wafRes.Fields["arn"]) || slices.Contains(webACLs, wafRes.ID) {
			ids = append(ids, wafRes.ID)
		}
	}
	return alsoRead(relatedResultTrunc("waf", ids, truncated), tenants)
}

// cfTenantWebACLs is the web ACLs the tenants of a multi-tenant distribution
// set instead of the distribution's own, and what was read.
func cfTenantWebACLs(ctx context.Context, clients any, distributionID string) ([]string, relatedRead) {
	api, ok := serviceClient(clients, func(c *ServiceClients) CloudFrontListDistributionTenantsAPI {
		api, _ := c.CloudFront.(CloudFrontListDistributionTenantsAPI)
		return api
	})
	if !ok {
		return nil, relatedRead{unread: true}
	}
	tenants, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, marker *string) ([]cftypes.DistributionTenantSummary, *string, error) {
		out, err := api.ListDistributionTenants(ctx, &cloudfront.ListDistributionTenantsInput{
			AssociationFilter: &cftypes.DistributionTenantAssociationFilter{DistributionId: &distributionID},
			Marker:            marker,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.DistributionTenantList, out.NextMarker, nil
	})
	var arns []string
	for _, t := range tenants {
		if t.Customizations != nil && t.Customizations.WebAcl != nil {
			arns = append(arns, aws.ToString(t.Customizations.WebAcl.Arn))
		}
	}
	return arns, pagedRead(complete, err)
}

// checkCfACM searches the ACM cache for the certificate associated with this
// CloudFront distribution via ViewerCertificate.ACMCertificateArn.
func checkCfACM(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	dist, ok := assertStruct[cftypes.DistributionSummary](res.RawStruct)
	if !ok {
		return NotRead("acm")
	}
	if dist.ViewerCertificate == nil || dist.ViewerCertificate.ACMCertificateArn == nil || *dist.ViewerCertificate.ACMCertificateArn == "" {
		return foundNone("acm", "dist.ViewerCertificate.ACMCertificateArn")
	}
	certARN := *dist.ViewerCertificate.ACMCertificateArn

	// CloudFront serves a custom viewer certificate from us-east-1 alone, so
	// the certificate is never on the session region's own list.
	certRegion := arnRegionOf(certARN, "acm")
	return answerIn(clients, "acm", certRegion, readListIn(ctx, clients, cache, "acm", certRegion, func(acmList []resource.Resource, _ domain.RefContext, truncated bool) relatedRead {
		var ids []string
		for _, acmRes := range acmList {
			if acmRes.Fields["certificate_arn"] == certARN || acmRes.ID == certARN {
				ids = append(ids, acmRes.ID)
			}
		}
		return relatedRead{ids: ids, partial: truncated}
	}))
}

// checkCfR53 reports the Route 53 hosted zones with an alias record
// pointing at this distribution. The r53 fetcher already carries every
// zone's AliasTarget.DNSName values in Fields["alias_targets"], so the join
// costs no call of its own.
//
// When the r53 cache is truncated and zero matches found, returns
// a truncated "(0+)" result.
func checkCfR53(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	domainName := res.Fields["domain_name"]
	if dist, ok := assertStruct[cftypes.DistributionSummary](res.RawStruct); ok && dist.DomainName != nil {
		domainName = *dist.DomainName
	}
	if domainName == "" {
		return keyMissing("r53", "domain_name")
	}

	zoneList, truncated, err := relatedResourcesFor(ctx, clients, cache, "r53")
	if err != nil {
		return ReadFailed("r53", err)
	}
	if zoneList == nil {
		return NotRead("r53")
	}

	var ids []string
	for _, zoneRes := range zoneList {
		// The zone fetcher reads one page of record sets. When more remain,
		// this distribution's alias record may be on one of them, so the
		// answer is a lower bound — which is what r53 → cf already renders
		// for the same zone, and the two directions of one relationship have
		// to agree.
		if zoneRes.Fields["records_truncated"] == "true" {
			truncated = true
		}
		targets := strings.Split(zoneRes.Fields["alias_targets"], ",")
		if slices.ContainsFunc(targets, func(t string) bool { return dnsAliasNames(t, domainName) }) {
			ids = append(ids, zoneRes.ID)
		}
	}
	return relatedResultTrunc("r53", ids, truncated)
}

// checkCfAlarm reports CloudWatch alarms on this CloudFront distribution.
// CloudFront alarms use dimension "DistributionId" (global metrics). Scans
// the alarm cache for that dimension matching this distribution's ID.
func checkCfAlarm(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	return alarmIDsByDimension(ctx, clients, cache, "cf", res)
}

// checkCfLambda reports Lambda@Edge associations on this distribution.
// One cloudfront:GetDistributionConfig call; extract
// LambdaFunctionAssociations across default + ordered cache behaviors.
func checkCfLambda(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	if res.ID == "" {
		return NotRead("lambda")
	}
	cfg, err := cfDistributionConfig(ctx, clients, res.ID)
	if err != nil {
		return ReadFailed("lambda", err)
	}
	if cfg == nil {
		return foundNone("lambda", "cfg")
	}
	var arns []string
	collect := func(lfa *cftypes.LambdaFunctionAssociations) {
		if lfa == nil {
			return
		}
		for _, item := range lfa.Items {
			arns = append(arns, aws.ToString(item.LambdaFunctionARN))
		}
	}
	if cfg.DefaultCacheBehavior != nil {
		collect(cfg.DefaultCacheBehavior.LambdaFunctionAssociations)
	}
	if cfg.CacheBehaviors != nil {
		for _, cb := range cfg.CacheBehaviors.Items {
			collect(cb.LambdaFunctionAssociations)
		}
	}
	// A Lambda@Edge function is in US East (N. Virginia) whatever Region the
	// session reads ("The Lambda function must be in the US East (N. Virginia)
	// Region", https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/lambda-at-edge-function-restrictions.html#lambda-at-edge-restrictions-region),
	// and its association names it by an ARN of that Region.
	return relatedRefsByRegion(clients, cache, "lambda", arns)
}
