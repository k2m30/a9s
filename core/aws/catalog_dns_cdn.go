// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"reflect"
	"strings"

	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/consolelink"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"

	apigwv1types "github.com/aws/aws-sdk-go-v2/service/apigateway/types"
	apigwtypes "github.com/aws/aws-sdk-go-v2/service/apigatewayv2/types"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
)

// colorAPIGW classifies an API Gateway. All signals are Wave-2-only
// (apigwCodeNoDeployedStages, apigwCodeStageConfigIssues) — no raw-field
// structural state exists at Wave 1.
func colorAPIGW(r domain.Resource) domain.Color {
	if c, ok := colorFromAnyFinding(r); ok {
		return c
	}
	return domain.ColorHealthy
}

var dnsCdnTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:             "Route 53 Hosted Zones",
		ShortName:        "r53",
		RowTypes:         []reflect.Type{reflect.TypeFor[r53types.HostedZone]()},
		RefToID:          r53RefToID,
		Aliases:          []string{"r53", "route53", "dns", "hosted-zones"},
		Category:         "DNS & CDN",
		CloudTrailKey:    "ResourceName:ID",
		CloudTrailRegion: ctRegionUSEast1,
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			zone := strings.TrimPrefix(r.ID, "/hostedzone/")
			return consolelink.Global(region, "route53/v2/hostedzones#ListRecordSets/"+zone)
		},
		FieldKinds: map[string]domain.Kind{
			"private_zone": domain.KindBool,
			"record_count": domain.KindCount,
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 36},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "zone_id", Title: "Zone ID", Width: 30},
			{Key: "record_count", Title: "Records", Width: 9},
			{Key: "private_zone", Title: "Private", Width: 9},
			{Key: "comment", Title: "Comment", Width: 30},
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "r53_records",
			Key:            "enter",
			ContextKeys:    map[string]string{"zone_id": "ID", "zone_name": "Name"},
			DisplayNameKey: "zone_name",
		}},
		ComputedDetailPaths: []string{"DelegationSet", "VPCs"},
		DetailEnrich:        enrichR53,
		Color:               colorAnyFindingOrHealthy,
		FetcherClients:      clientsOf(func(c *ServiceClients) []any { return []any{c.Route53} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchHostedZonesPage(ctx, c.Route53, continuationToken)
		}),
		Wave2:     IssueEnricher{Priority: 100, Reads: []string{"ec2", "eip"}, Signals: r53Signals},
		FieldKeys: []string{"zone_id", "name", "record_count", "private_zone", "comment", "alias_targets", "s3website_alias_names", "records_truncated"},
		Related: []domain.RelatedDef{
			{TargetType: "elb", DisplayName: "Load Balancers", Checker: checkR53ELB, NeedsTargetCache: true, Truncated: true},
			{TargetType: "cf", DisplayName: "CloudFront", Checker: checkR53CF, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "acm", DisplayName: "ACM Certificates", Checker: checkR53ACM, Truncated: true, Distinct: "certificates a CNAME in this zone validates against acm-validations.aws"},
			{TargetType: "apigw", DisplayName: "API Gateways", Checker: checkR53APIGW, Truncated: true},
			{TargetType: "logs", DisplayName: "Log Groups", Checker: checkR53Logs, Truncated: true},
			{TargetType: "s3", DisplayName: "S3 Buckets", Checker: checkR53S3, Truncated: true, Mirror: true},
			{TargetType: "vpc", DisplayName: "VPCs", Checker: checkR53VPC},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("r53")},
		},
		Findings: []catalog.FindingDef{
			{Code: r53CodeUnusedZone, Phrase: "only default NS/SOA records remain", Severity: domain.SevWarn, Source: "wave1", Detail: "The zone holds only the records AWS created with it, so it answers for a domain nobody has configured while being billed every month. Delete it, or add the records it was created for."},
			{Code: r53CodeOrphanPrivateZone, Phrase: "private zone with no VPC associations (orphan)", Severity: domain.SevWarn, Source: "wave2", Detail: "A private zone with no VPC associated resolves for nobody, so every name in it is unreachable and looks like a DNS failure to whoever expects it. Associate the VPCs that should use it, or delete the zone."},
			{Code: CodeR53QueryLoggingOff, Phrase: "query logging off", Severity: domain.SevWarn, Source: "wave2", Detail: "Nothing records who resolves names in this public zone, so a subdomain being probed or abused leaves no evidence. Create a query logging configuration for the zone."},
			{Code: CodeR53DanglingRecord, Phrase: "record points at an unassociated elastic IP", Severity: domain.SevBroken, Source: "wave2", Detail: "The record answers with an elastic IP this account holds but has attached to nothing, so every request for this name reaches an address that serves no traffic. Attach the address to the instance or load balancer meant to answer, or repoint the record."},
		},
	},
	{
		Name:             "CloudFront Distributions",
		ShortName:        "cf",
		RowTypes:         []reflect.Type{reflect.TypeFor[cftypes.DistributionSummary]()},
		ReplayKeys:       map[string]string{"Aliases.Items": "aliases"},
		RefToID:          cfRefToID,
		HumanizeFields:   []string{"status"},
		Aliases:          []string{"cf", "cloudfront", "cdn"},
		Category:         "DNS & CDN",
		CloudTrailKey:    "ResourceName:Fields.arn",
		CloudTrailRegion: ctRegionUSEast1,
		LifecycleKey:     "status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Global(region, "cloudfront/v4/home#/distributions/"+r.ID)
		},
		FieldKinds: map[string]domain.Kind{
			"enabled": domain.KindBool,
		},
		Columns: []domain.Column{
			{Key: "domain_name", Title: "Domain Name", Width: 40},
			{Key: "distribution_id", Title: "Distribution ID", Width: 16},
			{Key: "status", Title: "Status", Width: 12},
			{Title: "WAF", Path: "WebACLId", Width: 14},
			{Title: "TLS", Path: "ViewerCertificate.MinimumProtocolVersion", Width: 14},
			{Key: "enabled", Title: "Enabled", Width: 9},
			{Key: "aliases", Title: "Aliases", Width: 30},
			{Key: "price_class", Title: "Price Class", Width: 16},
		},
		ComputedDetailPaths: []string{"DefaultRootObject", "Logging"},
		DetailEnrich:        enrichCloudFront,
		Color:               colorAnyFindingOrHealthy,
		StateEnum:           cfStatuses,
		NormalStates:        []string{"Deployed"},
		UnknownState:        cfCodeUnrecognisedStatus,
		FetcherClients:      clientsOf(func(c *ServiceClients) []any { return []any{c.CloudFront} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchCloudFrontDistributionsPage(ctx, c.CloudFront, continuationToken)
		}),
		Wave2: IssueEnricher{Priority: 100, Signals: cfSignals, Reads: []string{"s3"}},
		// checkLambdaCF (the lambda:cf pivot) matches on lambda_function_arns
		// read off cf rows replayed from the disk cache, which carries Fields
		// but no RawStruct.
		FieldKeys: []string{"distribution_id", "arn", "domain_name", "status", "enabled", "aliases", "price_class", "lambda_function_arns"},
		Related: []domain.RelatedDef{
			{TargetType: "s3", DisplayName: "S3 Buckets", Checker: checkCfS3, Truncated: true, Distinct: "the buckets this distribution's origins address, and its log bucket in DistributionConfig.Logging.Bucket"},
			{TargetType: "elb", DisplayName: "Load Balancers (origin)", Checker: checkCfELB, Truncated: true, Mirror: true},
			{TargetType: "waf", DisplayName: "WAF Web ACLs", Checker: checkCfWAF, Truncated: true, Mirror: true},
			{TargetType: "acm", DisplayName: "ACM Certificates", Checker: checkCfACM, Truncated: true, Mirror: true},
			{TargetType: "r53", DisplayName: "Route 53 Zones", Checker: checkCfR53, Truncated: true, Mirror: true},
			{TargetType: "alarm", DisplayName: "CloudWatch Alarms", Checker: checkCfAlarm, Truncated: true},
			{TargetType: "lambda", DisplayName: "Lambda@Edge", Checker: checkCfLambda, Mirror: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("cf")},
		},
		Findings: []catalog.FindingDef{
			{Code: cfCodeDisabled, Phrase: "disabled (admin-off)", Severity: domain.SevDim, Source: "wave1"},
			{Code: cfCodeInProgress, Phrase: "deploying: config propagating", Severity: domain.SevWarn, Source: "wave1", Detail: "A configuration change is still reaching the edge locations, so viewers may get the old behaviour or the new one depending on where they are. Wait for it to finish before judging anything else about the distribution.", States: []string{"InProgress"}, Class: catalog.LifecycleTransitional},
			unrecognisedStateDef(cfCodeUnrecognisedStatus, "<status>", "wave1", "CloudFront reports a distribution status a9s does not recognise, so a9s cannot tell whether its configuration has reached the edge locations. Check the distribution in the CloudFront console before relying on it."),
			{Code: cfCodeInsecureProtocol, Phrase: "traffic allowed without TLS", Severity: domain.SevWarn, Source: "wave2", Detail: "The distribution accepts plain HTTP from viewers, or reaches an origin that can serve TLS over plain HTTP, so requests and any cookies or tokens in them can be read in transit. Redirect viewers to HTTPS, and set the origin protocol policy to HTTPS only for any origin that supports it."},
			{Code: CodeCFOriginBucketMissing, Phrase: "S3 origin bucket does not exist", Severity: domain.SevBroken, Source: "wave2", Detail: "The distribution forwards requests to a bucket that no longer exists, so those paths fail and anyone who creates a bucket with that name starts serving your traffic. Repoint the origin at a bucket you own, or remove it."},
			{Code: CodeCFDeprecatedTLS, Phrase: "minimum TLS below 1.2", Severity: domain.SevWarn, Source: "wave2", Detail: "Viewers may negotiate a protocol version with known weaknesses, which modern browsers already refuse. Raise the distribution's minimum protocol version to TLS 1.2 or later."},
			{Code: CodeCFLoggingOff, Phrase: "access logging off", Severity: domain.SevWarn, Source: "wave2", Detail: "The distribution records no request logs, so an attack or abuse pattern at the edge leaves nothing to investigate. Turn on standard logging and give it a destination."},
			{Code: CodeCFNoDefaultRootObject, Phrase: "no default root object", Severity: domain.SevWarn, Source: "wave2", Detail: "A request for the distribution root returns whatever the origin serves there, which can expose object names you did not mean to publish. Set a default root object such as index.html."},
			{Code: CodeCFS3OriginNoOAC, Phrase: "S3 origin without origin access control", Severity: domain.SevWarn, Source: "wave2", Detail: "The bucket behind this origin must be open to reach it through CloudFront, so viewers can bypass the distribution and read from the bucket directly. Attach an origin access control and restrict the bucket policy to it."},
			{Code: CodeCFDefaultCertificate, Phrase: "uses the default CloudFront certificate", Severity: domain.SevWarn, Source: "wave2", Detail: "The distribution serves custom domains with the default CloudFront certificate, so viewers reaching those names get a certificate mismatch warning. Attach a certificate that covers the aliases."},
			{Code: CodeCFNoGeoRestriction, Phrase: "no geo restriction", Severity: domain.SevWarn, Source: "wave2", Detail: "Content is served to every country, including any the account is not meant to serve. Add a geographic restriction if the distribution should be limited."},
		},
	},
	{
		Name:           "ACM Certificates",
		ShortName:      "acm",
		RowTypes:       []reflect.Type{reflect.TypeFor[acmtypes.CertificateSummary]()},
		RefToID:        acmRefToID,
		HumanizeFields: []string{"Type", "Status"},
		Aliases:        []string{"acm", "certificates", "certs"},
		Category:       "DNS & CDN",
		CloudTrailKey:  "ResourceName:ID",
		LifecycleKey:   "status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			uuid := r.ID
			if idx := strings.LastIndex(r.ID, "/"); idx >= 0 {
				uuid = r.ID[idx+1:]
			}
			return consolelink.Regional(region, "acm/home?region="+region+"#/certificates/"+uuid)
		},
		FieldKinds: map[string]domain.Kind{
			"not_after": domain.KindTime,
			"in_use":    domain.KindBool,
		},
		Columns: []domain.Column{
			{Key: "domain_name", Title: "Domain Name", Width: 40},
			{Key: "status", Title: "Status", Width: 14},
			{Key: "days_left", Title: "Days Left", Width: 10},
			{Key: "type", Title: "Type", Width: 14},
			{Key: "not_after", Title: "Expires", Width: 22},
			{Key: "in_use", Title: "In Use", Width: 8},
		},
		ComputedDetailPaths: []string{"DomainValidationOptions", "FailureReason", "RenewalSummary"},
		DetailEnrich:        enrichACM,
		Color:               colorAnyFindingOrHealthy,
		StateEnum:           enumValues[acmtypes.CertificateStatus](),
		NormalStates:        []string{string(acmtypes.CertificateStatusIssued)},
		UnknownState:        acmCodeStatusUnrecognised,
		FetcherClients:      clientsOf(func(c *ServiceClients) []any { return []any{c.ACM} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchACMCertificatesPage(ctx, c.ACM, continuationToken)
		}),
		FieldKeys: []string{"domain_name", "status", "type", "not_after", "in_use", "days_left", "certificate_arn", "key_algorithm"},
		Related: []domain.RelatedDef{
			{TargetType: "cf", DisplayName: "CloudFront Distros", Checker: checkACMCF, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "elb", DisplayName: "Load Balancers", Checker: checkACMELB, Mirror: true},
			{TargetType: "apigw", DisplayName: "API Gateways", Checker: checkACMAPIGW, Distinct: "the API Gateway resources in CertificateDetail.InUseBy"},
			{TargetType: "r53", DisplayName: "Route 53 Zones", Checker: checkACMR53, Truncated: true, Distinct: "the public zones that hold this certificate's DomainValidationOptions records"},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("acm")},
		},
		Findings: []catalog.FindingDef{
			{Code: acmCodeExpired, Phrase: "expired", Severity: domain.SevBroken, Source: "wave1", Detail: "The certificate has already expired, so every client reaching a listener that serves it refuses the connection. Replace it and confirm the listeners have picked up the new one.", AppliesIn: []catalog.LifecycleClass{catalog.LifecycleNormal}},
			{Code: acmCodeExpiresCritical, Phrase: "expires in <N day(s)> — renew now", Severity: domain.SevBroken, Source: "wave1", Detail: "The certificate expires within a week and every client reaching a listener that serves it will then refuse the connection. Renew or replace it now and confirm the listeners have picked up the new one.", AppliesIn: []catalog.LifecycleClass{catalog.LifecycleNormal}},
			{Code: acmCodeExpiresSoon, Phrase: "expires in <N day(s)>", Severity: domain.SevWarn, Source: "wave1", Detail: "The certificate expires within a month, which is enough time to renew it calmly and not enough to forget about it. Check that automatic renewal is configured and that its validation records are still published.", AppliesIn: []catalog.LifecycleClass{catalog.LifecycleNormal}},
			{Code: acmCodeOrphan, Phrase: "certificate not in use (orphan)", Severity: domain.SevWarn, Source: "wave1", Detail: "Nothing is serving this certificate, so it is renewed and tracked for no traffic, and it clutters the list an operator scans during an incident. Delete it, or attach it to the listener it was requested for.", AppliesIn: []catalog.LifecycleClass{catalog.LifecycleNormal}},
			{Code: acmCodeStatusPendingValidation, Phrase: "pending validation", Severity: domain.SevWarn, Source: "wave1", Detail: "The certificate has been requested but not issued: the domain is still waiting to be proved yours, so nothing can serve TLS with it yet. Publish the validation record in the domain's zone, or answer the validation email, before the request times out.", States: []string{string(acmtypes.CertificateStatusPendingValidation)}, Class: catalog.LifecycleTransitional},
			{Code: acmCodeStatusFailed, Phrase: "<status, in words>", Severity: domain.SevBroken, Source: "wave1", Detail: "The certificate cannot terminate TLS: it has expired, been revoked, failed issuance, or run out of time to validate, and the status says which. Anything still pointing at it is serving a broken handshake, so request a replacement and move the listeners onto it.", States: []string{string(acmtypes.CertificateStatusExpired), string(acmtypes.CertificateStatusRevoked), string(acmtypes.CertificateStatusFailed), string(acmtypes.CertificateStatusValidationTimedOut)}, Class: catalog.LifecycleFailedLive},
			{Code: acmCodeStatusInactive, Phrase: "inactive", Severity: domain.SevDim, Source: "wave1", States: []string{string(acmtypes.CertificateStatusInactive)}, Class: catalog.LifecycleEnded},
			unrecognisedStateDef(acmCodeStatusUnrecognised, "<status>", "wave1", "ACM reports a certificate status a9s does not recognise, so a9s cannot tell whether the certificate can terminate TLS. Check it in the ACM console before relying on it."),
			{Code: CodeACMWeakKey, Phrase: "weak key algorithm", Severity: domain.SevWarn, Source: "wave1", Detail: "The certificate's key is short enough to be worth attacking, and browsers are withdrawing trust from keys this size. Reissue the certificate with a key of 2048 bits or more, or an elliptic-curve key."},
		},
	},
	{
		Name:      "API Gateways",
		ShortName: "apigw",
		FieldKinds: map[string]domain.Kind{
			"stages_count": domain.KindCount,
		},
		RowTypes:       []reflect.Type{reflect.TypeFor[apigwv1types.RestApi](), reflect.TypeFor[apigwtypes.Api]()},
		RefToID:        apigwRefToID,
		HumanizeFields: []string{"protocol"},
		Aliases:        []string{"apigw", "apigateway", "api-gateway"},
		Category:       "DNS & CDN",
		CloudTrailKey:  "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			if apigwKind(r) == apigwKindREST {
				return consolelink.Regional(region, "apigateway/home?region="+region+"#/apis/"+r.ID)
			}
			return consolelink.Regional(region, "apigateway/main/api-detail?api="+r.ID+"&region="+region)
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 28},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "api_id", Title: "API ID", Width: 14},
			{Key: "protocol", Title: "Protocol", Width: 12},
			{Key: "stages_count", Title: "Stages", Width: 7},
			{Key: "endpoint", Title: "Endpoint", Width: 50},
			{Key: "description", Title: "Description", Width: 30},
		},
		ComputedDetailPaths:    []string{"Stages"},
		DetailEnrich:           enrichAPIGateway,
		Color:                  colorAPIGW,
		Kind:                   apigwKind,
		Kinds:                  apigwKinds,
		FetcherClients:         clientsOf(func(c *ServiceClients) []any { return []any{c.APIGatewayV2} }),
		Fetcher:                fetcherWithClients(FetchAPIGatewaysPageMerged),
		Wave2:                  IssueEnricher{Priority: 100, Signals: apigwSignals},
		FieldKeys:              []string{"api_id", "name", "protocol", "endpoint", "description"},
		IssueEnricherFieldKeys: signalFields(apigwSignals...),
		Related: []domain.RelatedDef{
			{TargetType: "logs", DisplayName: "Log Groups", Checker: checkApigwLogs, NeedsTargetCache: true, Truncated: true, Distinct: "groups named for this API by convention, API-Gateway-Execution-Logs_<id>/ or /aws/apigateway/<name>"},
			{TargetType: "lambda", DisplayName: "Lambda Functions", Checker: checkApigwLambda, Truncated: true, Distinct: "the functions this API's integrations invoke, from each integration's URI"},
			{TargetType: "acm", DisplayName: "ACM Certificates", Checker: checkApigwACM, Truncated: true, Distinct: "the certificates on this API's mapped custom domains, from DomainNameConfigurations"},
			{TargetType: "alarm", DisplayName: "CloudWatch Alarms", Checker: checkApigwAlarm, NeedsTargetCache: true, Truncated: true},
			{TargetType: "cf", DisplayName: "CloudFront", Checker: checkApigwCF, Truncated: true},
			{TargetType: "elb", DisplayName: "Load Balancers", Checker: checkApigwELB, Truncated: true},
			// API Gateway has no direct KMS field; Lambda integrations are followed
			// as a best effort.
			{TargetType: "kms", DisplayName: "KMS Keys", Checker: checkApigwKMS, NeedsTargetCache: false, Truncated: true},
			{TargetType: "role", DisplayName: "IAM Role", Checker: checkApigwRole, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("apigw")},
		},
		Findings: []catalog.FindingDef{
			{Code: apigwCodeNoDeployedStages, Phrase: "no deployed stages", Severity: domain.SevWarn, Source: "wave2", Detail: "This gateway has no deployed stage, so its routes exist in the definition and answer nothing — callers get a not-found from an endpoint that looks configured. Deploy it to a stage, or delete it if it was abandoned."},
			{Code: apigwCodeStageConfigIssues, Phrase: "stage configuration issues", Severity: domain.SevWarn, Source: "wave2", Detail: "A stage on this endpoint has a default throttling rate or burst limit of 0, so the gateway rejects every request to it with HTTP 429, or has access logging switched off, so it leaves no record of who called it. Set the stage limits above 0 and point its access logs at a log group."},
			{Code: CodeAPIGWNoAuthorizerPublic, Phrase: "internet-facing with no authorizer", Severity: domain.SevBroken, Source: "wave2", Detail: "Nothing checks the caller's identity and no resource policy scopes the caller, so anyone on the internet can call the routes this gateway exposes. Attach an authorizer, or scope the resource policy to the callers that should reach it."},
			{Code: CodeAPIGWNoAuthorizer, Phrase: "no authorizer", Severity: domain.SevWarn, Source: "wave2", Detail: "Nothing checks the caller's identity, so any client that can reach the network this gateway sits on can call the routes it exposes. Attach an authorizer."},
			{Code: CodeAPIGWNoAccessLogs, Phrase: "no access logs", Severity: domain.SevWarn, Source: "wave2", Detail: "The stage records no access logs, so a burst of abusive or failing requests leaves nothing to investigate. Point the stage's access logging at a log group."},
			{Code: CodeAPIGWTracingOff, Phrase: "X-Ray tracing off", Severity: domain.SevWarn, Source: "wave2", OnlyKinds: []string{apigwKindREST}, Detail: "Requests through this stage are not traced, so a slow or failing integration cannot be followed to its cause. Turn on X-Ray tracing for the stage."},
			{Code: CodeAPIGWStageVariableSecret, Phrase: "credential in stage variables", Severity: domain.SevBroken, Source: "wave2", Detail: "A stage variable holds what looks like a credential, and stage variables are readable by anyone who can read the gateway's configuration. Move the value into Secrets Manager and reference it from the integration."},
		},
		Policy: &catalog.PolicyDecl{},
	},
}

var dnsCdnChildTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:      "R53 Records",
		ShortName: "r53_records",
		FieldKinds: map[string]domain.Kind{
			"ttl": domain.KindCount,
		},
		RowTypes: []reflect.Type{reflect.TypeFor[r53types.ResourceRecordSet]()},
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			zoneID := r.Fields["zone_id"]
			if zoneID == "" {
				return ""
			}
			zone := strings.TrimPrefix(zoneID, "/hostedzone/")
			return consolelink.Global(region, "route53/v2/hostedzones#ListRecordSets/"+zone)
		},
		Columns:   resource.R53RecordColumns(),
		FieldKeys: []string{"name", "type", "ttl", "values", "zone_id"},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchR53Records(ctx, c.Route53, parentCtx["zone_id"], continuationToken)
		}),
	},
}
