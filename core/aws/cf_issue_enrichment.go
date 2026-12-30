// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// cf_issue_enrichment.go — Wave 2 issue enrichment for the cf resource type.
package aws

import (
	"context"
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	cwlogstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// cf canonical FindingCodes.
const (
	cfCodeInsecureProtocol domain.FindingCode = "cf.insecure-protocol"

	// cfCodeInProgress — Status==InProgress. Distribution config change is
	// still propagating to edge locations.
	cfCodeInProgress domain.FindingCode = "cf.status.in-progress"
	// cfCodeDisabled — Enabled==false. Distribution is administratively
	// disabled and not serving traffic.
	cfCodeDisabled domain.FindingCode = "cf.disabled"

	cfCodeUnrecognisedStatus domain.FindingCode = "cf.status.unrecognised"

	// CodeCFOriginBucketMissing — an S3 origin naming a bucket absent from
	// the account.
	CodeCFOriginBucketMissing domain.FindingCode = "cf.origin-bucket-missing"
	// CodeCFDeprecatedTLS — ViewerCertificate.MinimumProtocolVersion below
	// TLS 1.2.
	CodeCFDeprecatedTLS domain.FindingCode = "cf.deprecated-tls"
	// CodeCFLoggingOff — Logging.Enabled false or absent, and no standard
	// logging (v2) delivery for the distribution.
	CodeCFLoggingOff domain.FindingCode = "cf.logging-off"
	// CodeCFNoDefaultRootObject — DefaultRootObject empty.
	CodeCFNoDefaultRootObject domain.FindingCode = "cf.no-default-root-object"
	// CodeCFS3OriginNoOAC — an S3 origin with neither an origin access
	// control nor a legacy origin access identity.
	CodeCFS3OriginNoOAC domain.FindingCode = "cf.s3-origin-no-oac"
	// CodeCFDefaultCertificate — the default CloudFront certificate on a
	// distribution that also carries custom aliases.
	CodeCFDefaultCertificate domain.FindingCode = "cf.default-certificate"
	// CodeCFNoGeoRestriction — GeoRestriction.RestrictionType is none.
	CodeCFNoGeoRestriction domain.FindingCode = "cf.no-geo-restriction"
)

// cfTLSBelow12Word maps a minimum protocol version AWS still accepts but that
// sits below TLS 1.2 to the word the row renders, and returns "" for the
// versions that are fine. The two enums that both mean TLS 1.0 carry their
// policy year so the row stays distinct.
func cfTLSBelow12Word(v cftypes.MinimumProtocolVersion) string {
	switch v {
	case cftypes.MinimumProtocolVersionSSLv3:
		return "SSL 3.0"
	case cftypes.MinimumProtocolVersionTLSv1:
		return "TLS 1.0"
	case cftypes.MinimumProtocolVersionTLSv12016:
		return "TLS 1.0 (2016)"
	case cftypes.MinimumProtocolVersionTLSv112016:
		return "TLS 1.1 (2016)"
	default:
		return ""
	}
}

// errS3ListIncomplete is cfOriginBucketsGone's answer when the s3 list is not
// loaded in full: a bucket missing from it may sit on an unread page.
var errS3ListIncomplete = errors.New(checkListIncomplete("s3"))

// cfOriginBucketsGone answers which of the distribution's S3 origin buckets
// are gone. It runs outside the enricher's lock, since each answer may take a
// HeadBucket round trip.
//
// The cache lists this account's buckets, so it can confirm a bucket exists
// but never that one does not: an origin in another account is absent from it
// while working perfectly. Only HeadBucket can say gone, and only when it says
// not-found. A denial, or a redirect to the bucket's own region, is AWS
// answering about a bucket it found (s3HeadBucketSaysExists). Any other error
// — a 400 such as an expired token, a server fault past its retries, a
// timeout — answers nothing: they are returned beside the buckets the
// other origins proved gone, as is errS3ListIncomplete when the cache cannot
// confirm anything.
// api is nil when the session has no S3 client, and the question is not asked.
func cfOriginBucketsGone(ctx context.Context, api S3HeadBucketAPI, origins []cftypes.Origin, knownBuckets map[string]bool) (map[string]bool, error) {
	if api == nil {
		return nil, nil
	}
	var gone map[string]bool
	var unread []error
	var unlisted []string
	for _, origin := range origins {
		bucket, isS3 := S3OriginBucket(aws.ToString(origin.DomainName))
		if !isS3 {
			continue
		}
		if knownBuckets == nil {
			return nil, errS3ListIncomplete
		}
		if !knownBuckets[bucket] {
			unlisted = append(unlisted, bucket)
		}
	}
	for _, got := range readEach(ctx, distinct(unlisted), func(ctx context.Context, bucket string) (*s3.HeadBucketOutput, error) {
		return api.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)})
	}) {
		switch {
		case S3HeadBucketSaysMissing(got.err):
			if gone == nil {
				gone = make(map[string]bool)
			}
			gone[got.item] = true
		case got.err != nil && !s3HeadBucketSaysExists(got.err):
			unread = append(unread, got.err)
		}
	}
	return gone, errors.Join(unread...)
}

// cfOrigins is the distribution's origin list: from its config when that was
// read, otherwise from the list row's DistributionSummary, which carries the
// same Origins.
func cfOrigins(r resource.Resource, cfg *cftypes.DistributionConfig) []cftypes.Origin {
	var origins *cftypes.Origins
	if cfg != nil {
		origins = cfg.Origins
	} else {
		summary, _ := assertStruct[cftypes.DistributionSummary](r.RawStruct)
		origins = summary.Origins
	}
	if origins == nil {
		return nil
	}
	return origins.Items
}

// cfMissingOriginFindings stands apart from cfConfigFindings because its
// origins may come from the list row: it runs when the config read failed.
func cfMissingOriginFindings(result *IssueEnricherResult, distID string, origins []cftypes.Origin, goneBuckets map[string]bool) {
	for _, origin := range origins {
		domainName := aws.ToString(origin.DomainName)
		if bucket, isS3 := S3OriginBucket(domainName); isS3 && goneBuckets[bucket] {
			setWave2Finding(result, distID, CodeCFOriginBucketMissing, []domain.DetailRow{{Label: "Origin", Value: domainName, Tier: "!"}})
		}
	}
}

// cfConfigFindings evaluates the config's origin access and viewer
// certificate rows for one distribution. Each condition is independent: a
// distribution failing all of them carries one finding per condition, with
// its own supporting rows.
func cfConfigFindings(result *IssueEnricherResult, distID string, cfg *cftypes.DistributionConfig) {
	emit := func(code domain.FindingCode, rows ...domain.DetailRow) {
		setWave2Finding(result, distID, code, rows)
	}

	var origins []cftypes.Origin
	if cfg.Origins != nil {
		origins = cfg.Origins.Items
	}
	for _, origin := range origins {
		domainName := aws.ToString(origin.DomainName)
		if _, isS3 := S3OriginBucket(domainName); !isS3 {
			continue
		}
		// An origin access identity is deprecated, not absent: a distribution
		// already restricting its bucket through one is not exposed.
		// A website endpoint takes neither: it is public by construction and
		// has no private form for an access control to protect, so its
		// absence there is not a gap the operator can close.
		hasOAC := aws.ToString(origin.OriginAccessControlId) != ""
		hasOAI := origin.S3OriginConfig != nil && aws.ToString(origin.S3OriginConfig.OriginAccessIdentity) != ""
		if !hasOAC && !hasOAI && !isS3WebsiteEndpoint(domainName) {
			emit(CodeCFS3OriginNoOAC,
				domain.DetailRow{Label: "Origin", Value: domainName, Tier: "~"})
		}
	}

	if vc := cfg.ViewerCertificate; vc != nil {
		// CloudFront sets the security policy to TLSv1 on a default
		// certificate whatever the config says, so there is no minimum to
		// change on such a distribution.
		usesDefaultCert := aws.ToBool(vc.CloudFrontDefaultCertificate)
		if word := cfTLSBelow12Word(vc.MinimumProtocolVersion); word != "" && !usesDefaultCert {
			emit(CodeCFDeprecatedTLS,
				domain.DetailRow{Label: "Minimum TLS version", Value: word, Tier: "~"})
		}
		// A distribution with no alias legitimately serves on its
		// cloudfront.net name with the default certificate.
		if usesDefaultCert && cfg.Aliases != nil && len(cfg.Aliases.Items) > 0 {
			emit(CodeCFDefaultCertificate,
				domain.DetailRow{Label: "Alias", Value: cfg.Aliases.Items[0], Tier: "~"})
		}
	}
}

func cfServingFindings(result *IssueEnricherResult, distID string, cfg *cftypes.DistributionConfig) {
	emit := func(code domain.FindingCode, rows ...domain.DetailRow) {
		setWave2Finding(result, distID, code, rows)
	}
	if aws.ToString(cfg.DefaultRootObject) == "" {
		emit(CodeCFNoDefaultRootObject,
			domain.DetailRow{Label: "Default root object", Value: "none", Tier: "~"})
	}

	if cfg.Restrictions != nil && cfg.Restrictions.GeoRestriction != nil &&
		cfg.Restrictions.GeoRestriction.RestrictionType == cftypes.GeoRestrictionTypeNone {
		emit(CodeCFNoGeoRestriction,
			domain.DetailRow{Label: "Countries", Value: "none", Tier: "~"})
	}
	if rows := cfInsecureProtocolRows(cfg); len(rows) > 0 {
		emit(cfCodeInsecureProtocol, rows...)
	}
}

// cfLegacyLoggingOff reports whether the distribution's own logging block is
// off. CloudFront omits the block entirely when logging was never configured,
// so absent is off rather than unknown.
func cfLegacyLoggingOff(cfg *cftypes.DistributionConfig) bool {
	return cfg.Logging == nil || !aws.ToBool(cfg.Logging.Enabled)
}

// cfStandardLoggingARNs returns the resource ARNs a standard logging (v2)
// delivery sends logs for: the sources named by a delivery, and the ARNs those
// sources log. A source with no delivery sends nothing anywhere. CloudFront
// keeps these in CloudWatch Logs in us-east-1 whatever the destination's
// Region. A nil api reads as no v2 delivery. An ARN found is logged; the error
// says what was left unread, where any other may be.
func cfStandardLoggingARNs(ctx context.Context, api CWLogsDeliveriesAPI) (map[string]bool, error) {
	if api == nil {
		return nil, nil
	}
	deliveries, deliveriesComplete, deliveriesErr := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]cwlogstypes.Delivery, *string, error) {
		out, err := api.DescribeDeliveries(ctx, &cloudwatchlogs.DescribeDeliveriesInput{NextToken: token})
		if err != nil {
			return nil, nil, err
		}
		return out.Deliveries, out.NextToken, nil
	})
	sources, sourcesComplete, sourcesErr := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]cwlogstypes.DeliverySource, *string, error) {
		out, err := api.DescribeDeliverySources(ctx, &cloudwatchlogs.DescribeDeliverySourcesInput{NextToken: token})
		if err != nil {
			return nil, nil, err
		}
		return out.DeliverySources, out.NextToken, nil
	})
	delivered := make(map[string]bool, len(deliveries))
	for _, d := range deliveries {
		delivered[aws.ToString(d.DeliverySourceName)] = true
	}
	logged := make(map[string]bool)
	for _, s := range sources {
		if delivered[aws.ToString(s.Name)] {
			for _, arn := range s.ResourceArns {
				logged[arn] = true
			}
		}
	}
	return logged, errors.Join(walkErr(deliveriesComplete, deliveriesErr), walkErr(sourcesComplete, sourcesErr))
}

// cachedBucketNames returns the set of bucket names the s3 cache holds, or nil
// when the cache is absent or truncated and therefore not evidence of absence.
func cachedBucketNames(cache resource.ResourceCache) map[string]bool {
	buckets, check := completeIDList(cache, "s3")
	if check != "" {
		return nil
	}
	names := make(map[string]bool, len(buckets))
	for _, b := range buckets {
		names[b.ID] = true
	}
	return names
}

// EnrichCloudFrontDistribution runs cfSignals over each distribution: its
// config, the S3 origin buckets it names, and the account's standard logging
// deliveries for a distribution whose own logging is off.
//
// The config findings are "~": a cache behaviour with ViewerProtocolPolicy
// "allow-all", an origin with OriginProtocolPolicy "http-only", and the
// posture rows of cfConfigFindings.
func EnrichCloudFrontDistribution(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, cfSignals...)
}

// cfConfig is the distribution's config, read once for the signals that
// judge it; nil without a CloudFront client.
func cfConfig(ctx context.Context, p SignalPass, r resource.Resource) (*cftypes.DistributionConfig, error) {
	return passOnce(ctx, p, "cf/config/"+r.ID, func(ctx context.Context) (*cftypes.DistributionConfig, error) {
		if p.Clients.CloudFront == nil {
			return nil, nil
		}
		out, err := p.Clients.CloudFront.GetDistributionConfig(ctx, &cloudfront.GetDistributionConfigInput{Id: aws.String(r.ID)})
		if err != nil {
			return nil, err
		}
		return out.DistributionConfig, nil
	})
}

// cfGone is a distribution's origin bucket verdict: the buckets proved gone,
// and what left another origin undecided.
type cfGone struct {
	origins []cftypes.Origin
	gone    map[string]bool
	unread  error
}

// cfSignals are declared in the order a distribution's findings are listed:
// origins, origin access and certificate, logging, then serving.
var cfSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	// The origins come from the config when it was read, otherwise from the
	// list row, so a refused config read leaves this verdict standing.
	&Signal[cfGone]{
		Name:  "HeadBucket",
		Codes: []domain.FindingCode{CodeCFOriginBucketMissing},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (cfGone, error) {
			cfg, _ := cfConfig(ctx, p, r)
			origins := cfOrigins(r, cfg)
			headAPI, _ := p.Clients.S3.(S3HeadBucketAPI)
			buckets := passFact(p, "cf/s3-buckets", func() map[string]bool { return cachedBucketNames(p.Cache) })
			gone, err := cfOriginBucketsGone(ctx, headAPI, origins, buckets)
			v := cfGone{origins: origins, gone: gone}
			switch {
			case errors.Is(err, errS3ListIncomplete):
				v.unread = notInspected(err.Error())
			case err != nil:
				v.unread = err
			}
			return v, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, v cfGone) error {
			cfMissingOriginFindings(out, r.ID, v.origins, v.gone)
			return v.unread
		},
	},
	&Signal[*cftypes.DistributionConfig]{
		Name:  "GetDistributionConfig",
		Codes: []domain.FindingCode{CodeCFS3OriginNoOAC, CodeCFDeprecatedTLS, CodeCFDefaultCertificate},
		Read:  cfConfig,
		Judge: func(out *IssueEnricherResult, r resource.Resource, cfg *cftypes.DistributionConfig) error {
			if cfg != nil {
				cfConfigFindings(out, r.ID, cfg)
			}
			return nil
		},
	},
	// The deliveries are account-wide and matter only to a distribution with
	// legacy logging off, so they are read once, when the first such one is
	// found. CloudFront keeps them in us-east-1.
	&Signal[bool]{
		Name:  "DescribeDeliveries",
		Codes: []domain.FindingCode{CodeCFLoggingOff},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (bool, error) {
			cfg, err := cfConfig(ctx, p, r)
			if err != nil {
				return false, err
			}
			// no finding: the deliveries decide only a distribution whose own
			// logging block is off.
			if cfg == nil || !cfLegacyLoggingOff(cfg) {
				return false, nil
			}
			api, _ := p.Clients.InRegion("us-east-1").CloudWatchLogs.(CWLogsDeliveriesAPI)
			logged, err := passOnce(ctx, p, "cf/standard-logging", func(ctx context.Context) (map[string]bool, error) {
				return cfStandardLoggingARNs(ctx, api)
			})
			if logged[r.Fields["arn"]] {
				return false, nil
			}
			return true, err
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, off bool) error {
			if off {
				setWave2Finding(out, r.ID, CodeCFLoggingOff, []domain.DetailRow{{Label: "Log destination", Value: "no legacy bucket, no v2 delivery", Tier: "~"}})
			}
			return nil
		},
	},
	&Signal[*cftypes.DistributionConfig]{
		Name:  "GetDistributionConfig serving",
		Codes: []domain.FindingCode{CodeCFNoDefaultRootObject, CodeCFNoGeoRestriction, cfCodeInsecureProtocol},
		Read:  cfConfig,
		Judge: func(out *IssueEnricherResult, r resource.Resource, cfg *cftypes.DistributionConfig) error {
			if cfg != nil {
				cfServingFindings(out, r.ID, cfg)
			}
			return nil
		},
	},
}

// cfInsecureProtocolRows is the rows of the insecure-protocol finding: a
// request matching an ordered behaviour's path is served by that behaviour's
// policy alone, whatever the default says, and an origin served over HTTP.
func cfInsecureProtocolRows(cfg *cftypes.DistributionConfig) []domain.DetailRow {
	var rows []domain.DetailRow
	var plainHTTP []string
	if cfg.DefaultCacheBehavior != nil &&
		cfg.DefaultCacheBehavior.ViewerProtocolPolicy == cftypes.ViewerProtocolPolicyAllowAll {
		plainHTTP = append(plainHTTP, "Default (*)")
	}
	if cfg.CacheBehaviors != nil {
		for _, b := range cfg.CacheBehaviors.Items {
			if b.ViewerProtocolPolicy == cftypes.ViewerProtocolPolicyAllowAll {
				plainHTTP = append(plainHTTP, aws.ToString(b.PathPattern))
			}
		}
	}
	if len(plainHTTP) > 0 {
		rows = append(rows, domain.DetailRow{
			Label: "Viewer protocol policy",
			Value: "allow-all on " + strings.Join(plainHTTP, ", "),
			Tier:  "~",
		})
	}
	if cfg.Origins == nil {
		return rows
	}
	for _, origin := range cfg.Origins.Items {
		if origin.CustomOriginConfig != nil &&
			origin.CustomOriginConfig.OriginProtocolPolicy == cftypes.OriginProtocolPolicyHttpOnly &&
			// An S3 static-website endpoint serves HTTP only, so http-only is
			// the sole policy CloudFront accepts for it and there is nothing
			// here for the operator to switch. Reaching that content over TLS
			// means moving to the REST endpoint with origin access control,
			// which is a different change from the one this finding asks for.
			!isS3WebsiteEndpoint(aws.ToString(origin.DomainName)) {
			rows = append(rows,
				domain.DetailRow{Label: "Origin", Value: aws.ToString(origin.Id), Tier: "~"},
				domain.DetailRow{Label: "Connection to origin", Value: "http-only", Tier: "~"})
		}
	}
	return rows
}
