// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	awsmiddleware "github.com/aws/aws-sdk-go-v2/aws/middleware"
	"github.com/aws/smithy-go/middleware"
	"golang.org/x/time/rate"
)

// RequestQuota is one token bucket AWS documents for an account in a Region:
// PerSecond requests a second and Burst at once, over every operation in
// Operations. An operation in two quotas takes from both.
type RequestQuota struct {
	Name       string
	PerSecond  float64
	Burst      int
	Operations []string // "<sdk package>.<Operation>"
	Source     string   // the AWS page that documents it

	// Regions holds the value of each Region AWS documents one for; PerSecond
	// and Burst are every other Region's.
	Regions map[string]RegionQuota
}

// RegionQuota is a quota's value in one Region.
type RegionQuota struct {
	PerSecond float64
	Burst     int
}

// In is q with region's value, or with the smallest documented one when the
// Region is not known ("").
func (q RequestQuota) In(region string) RequestQuota {
	if own, ok := q.Regions[region]; ok {
		q.PerSecond, q.Burst = own.PerSecond, own.Burst
	}
	if region == "" {
		for _, r := range q.Regions {
			q.PerSecond, q.Burst = min(q.PerSecond, r.PerSecond), min(q.Burst, r.Burst)
		}
	}
	return q
}

// undocumentedBurst is the burst of a quota whose page gives none. A live
// account accepted 10 calls sent at once to an idle bucket on every service
// measured (2026-12-30), SES at 1 a second included; refusals began at 30.
const undocumentedBurst = 10

const docsURL = "https://docs.aws.amazon.com/"

// requestQuotas holds AWS's default quotas.
var requestQuotas = slices.Concat( //nolint:gochecknoglobals // static table of AWS quotas
	bucketEach("ACM", 10, undocumentedBurst, docsURL+"acm/latest/userguide/acm-limits.html", "acm.DescribeCertificate"),
	bucketEach("ACM", 8, undocumentedBurst, docsURL+"acm/latest/userguide/acm-limits.html", "acm.ListCertificates"),
	oneBucket("API Gateway total operations", 10, 40, docsURL+"apigateway/latest/developerguide/limits.html",
		"apigateway.GetAuthorizers", "apigateway.GetBasePathMappings", "apigateway.GetDeployment",
		"apigateway.GetResources", "apigateway.GetRestApis", "apigateway.GetStages", "apigateway.GetVpcLinks",
		"apigatewayv2.ExportApi", "apigatewayv2.GetApiMappings", "apigatewayv2.GetApis", "apigatewayv2.GetAuthorizers",
		"apigatewayv2.GetDomainNames", "apigatewayv2.GetIntegrations", "apigatewayv2.GetRoutes", "apigatewayv2.GetStages",
		"apigatewayv2.ListRoutingRules"),
	// "5 requests every 2 seconds": a count per window, which a burst on top of the rate would exceed.
	bucketEach("API Gateway", 5.0/2, 1, docsURL+"apigateway/latest/developerguide/limits.html", "apigateway.GetResources"),
	bucketEach("CloudFormation", 10, undocumentedBurst, docsURL+"general/latest/gr/cfn.html",
		"cloudformation.DescribeStacks", "cloudformation.DescribeStackEvents", "cloudformation.GetTemplate",
		"cloudformation.ListStackResources"),
	bucketEach("CloudTrail", 10, undocumentedBurst, docsURL+"general/latest/gr/ct.html", "cloudtrail.DescribeTrails", "cloudtrail.GetEventSelectors", "cloudtrail.GetTrailStatus"),
	bucketEach("CloudTrail", 2, undocumentedBurst, docsURL+"general/latest/gr/ct.html", "cloudtrail.LookupEvents"),
	bucketEach("CloudWatch", 9, undocumentedBurst, docsURL+"AmazonCloudWatch/latest/monitoring/cloudwatch_limits.html", "cloudwatch.DescribeAlarms"),
	bucketEach("CloudWatch", 20, undocumentedBurst, docsURL+"AmazonCloudWatch/latest/monitoring/cloudwatch_limits.html", "cloudwatch.DescribeAlarmHistory"),
	bucketEach("CloudWatch Logs", 10, undocumentedBurst, docsURL+"AmazonCloudWatch/latest/logs/cloudwatch_limits_cwl.html",
		"cloudwatchlogs.DescribeLogGroups"),
	byRegion(bucketEach("CloudWatch Logs", 10, undocumentedBurst, docsURL+"AmazonCloudWatch/latest/logs/cloudwatch_limits_cwl.html",
		"cloudwatchlogs.FilterLogEvents"), map[RegionQuota][]string{
		{25, undocumentedBurst}: {"us-east-1"},
		{5, undocumentedBurst}:  {"ap-northeast-3", "ap-southeast-3", "ca-west-1", "eu-central-1", "il-central-1"},
	}),
	byRegion(bucketEach("CloudWatch Logs", 25, undocumentedBurst, docsURL+"AmazonCloudWatch/latest/logs/cloudwatch_limits_cwl.html",
		"cloudwatchlogs.GetLogEvents"), map[RegionQuota][]string{
		{10, undocumentedBurst}: {"us-west-2", "ap-northeast-3", "ap-southeast-3", "ca-west-1", "eu-central-1", "eu-west-1", "il-central-1"},
		{30, undocumentedBurst}: {"eu-west-3"},
	}),
	bucketEach("CloudWatch Logs", 25, undocumentedBurst, docsURL+"AmazonCloudWatch/latest/logs/cloudwatch_limits_cwl.html",
		"cloudwatchlogs.DescribeLogStreams"),
	bucketEach("CloudWatch Logs", 5, undocumentedBurst, docsURL+"AmazonCloudWatch/latest/logs/cloudwatch_limits_cwl.html",
		"cloudwatchlogs.DescribeExportTasks", "cloudwatchlogs.DescribeMetricFilters",
		"cloudwatchlogs.DescribeSubscriptionFilters"),
	oneBucket("CodeArtifact read requests", 800, undocumentedBurst, docsURL+"codeartifact/latest/ug/service-limits.html",
		"codeartifact.DescribeDomain", "codeartifact.DescribeRepository", "codeartifact.GetDomainPermissionsPolicy",
		"codeartifact.GetRepositoryPermissionsPolicy", "codeartifact.ListPackages", "codeartifact.ListRepositories"),
	bucketEach("CodeArtifact", 200, undocumentedBurst, docsURL+"codeartifact/latest/ug/service-limits.html", "codeartifact.ListPackages"),
	bucketEach("DynamoDB", 10, undocumentedBurst, docsURL+"amazondynamodb/latest/APIReference/API_DescribeContinuousBackups.html",
		"dynamodb.DescribeContinuousBackups"),
	bucketEach("DynamoDB", 10, undocumentedBurst, docsURL+"amazondynamodb/latest/APIReference/API_ListTagsOfResource.html", "dynamodb.ListTagsOfResource"),
	bucketEach("EC2", 20, 100, docsURL+"ec2/latest/devguide/ec2-api-throttling.html",
		"ec2.DescribeAddresses", "ec2.DescribeFlowLogs", "ec2.DescribeImages", "ec2.DescribeInstanceAttribute",
		"ec2.DescribeInternetGateways", "ec2.DescribeLaunchTemplateVersions", "ec2.DescribeLaunchTemplates",
		"ec2.DescribeNatGateways", "ec2.DescribeRouteTables", "ec2.DescribeSubnets",
		"ec2.DescribeTransitGatewayAttachments", "ec2.DescribeTransitGatewayRouteTables",
		"ec2.DescribeTransitGatewayVpcAttachments", "ec2.DescribeTransitGateways", "ec2.DescribeVolumeStatus", "ec2.DescribeVpcAttribute",
		"ec2.DescribeVpcBlockPublicAccessExclusions", "ec2.DescribeVpcBlockPublicAccessOptions",
		"ec2.DescribeVpcEndpoints", "ec2.DescribeVpcPeeringConnections", "ec2.DescribeVpcs",
		"ec2.GetEbsEncryptionByDefault", "ec2.GetInstanceMetadataDefaults", "ec2.GetSnapshotBlockPublicAccessState"),
	// The rate of an unfiltered, unpaginated call; one that names IDs or pages has more.
	bucketEach("EC2", 10, 50, docsURL+"ec2/latest/devguide/ec2-api-throttling.html",
		"ec2.DescribeInstanceStatus", "ec2.DescribeInstances", "ec2.DescribeNetworkInterfaces",
		"ec2.DescribeSecurityGroups", "ec2.DescribeSnapshots", "ec2.DescribeVolumes"),
	oneBucket("ECS cluster read actions", 20, 50, docsURL+"AmazonECS/latest/APIReference/request-throttling.html",
		"ecs.DescribeClusters", "ecs.ListClusters"),
	oneBucket("ECS capacity provider read actions", 20, 50, docsURL+"AmazonECS/latest/APIReference/request-throttling.html",
		"ecs.DescribeCapacityProviders"),
	oneBucket("ECS task definition read actions", 20, 50, docsURL+"AmazonECS/latest/APIReference/request-throttling.html", "ecs.DescribeTaskDefinition"),
	oneBucket("ECS cluster resource read actions", 20, 100, docsURL+"AmazonECS/latest/APIReference/request-throttling.html",
		"ecs.DescribeContainerInstances", "ecs.DescribeTasks", "ecs.ListContainerInstances", "ecs.ListTasks"),
	oneBucket("ECS service read actions", 20, 100, docsURL+"AmazonECS/latest/APIReference/request-throttling.html",
		"ecs.DescribeServices", "ecs.ListServices"),
	// The account's bucket. The non-mutating category (50/s, burst 200) is wider, so it never binds.
	oneBucket("ELB account", 10, 40, docsURL+"elasticloadbalancing/latest/userguide/elb-api-throttling.html",
		"elasticloadbalancingv2.DescribeListenerCertificates", "elasticloadbalancingv2.DescribeListeners",
		"elasticloadbalancingv2.DescribeLoadBalancerAttributes", "elasticloadbalancingv2.DescribeLoadBalancers",
		"elasticloadbalancingv2.DescribeRules", "elasticloadbalancingv2.DescribeSSLPolicies",
		"elasticloadbalancingv2.DescribeTags", "elasticloadbalancingv2.DescribeTargetGroupAttributes", "elasticloadbalancingv2.DescribeTargetGroups",
		"elasticloadbalancingv2.DescribeTargetHealth"),
	oneBucket("EventBridge control plane", 50, undocumentedBurst, docsURL+"general/latest/gr/ev.html",
		"eventbridge.ListEventBuses", "eventbridge.ListRuleNamesByTarget", "eventbridge.ListRules",
		"eventbridge.ListTargetsByRule"),
	bucketEach("Kinesis", 20, undocumentedBurst, docsURL+"streams/latest/dev/service-sizes-and-limits.html", "kinesis.DescribeStreamSummary"),
	bucketEach("Kinesis", 5, undocumentedBurst, docsURL+"streams/latest/dev/service-sizes-and-limits.html", "kinesis.ListStreams"),
	// The developer guide's table says per stream; the API reference, "per second per account".
	bucketEach("Kinesis", 5, undocumentedBurst, docsURL+"kinesis/latest/APIReference/API_ListTagsForStream.html", "kinesis.ListTagsForStream"),
	bucketEach("KMS", 2000, undocumentedBurst, docsURL+"general/latest/gr/kms.html", "kms.DescribeKey"),
	bucketEach("KMS", 1000, undocumentedBurst, docsURL+"general/latest/gr/kms.html", "kms.GetKeyPolicy", "kms.GetKeyRotationStatus"),
	bucketEach("KMS", 500, undocumentedBurst, docsURL+"general/latest/gr/kms.html", "kms.ListAliases", "kms.ListKeys"),
	bucketEach("KMS", 100, undocumentedBurst, docsURL+"general/latest/gr/kms.html", "kms.ListGrants"),
	bucketEach("Lambda", 100, undocumentedBurst, docsURL+"lambda/latest/dg/gettingstarted-limits.html", "lambda.GetFunction"),
	bucketEach("Lambda", 15, undocumentedBurst, docsURL+"lambda/latest/dg/gettingstarted-limits.html", "lambda.GetPolicy"),
	oneBucket("Lambda remainder of the control plane", 15, undocumentedBurst, docsURL+"lambda/latest/dg/gettingstarted-limits.html",
		"lambda.ListEventSourceMappings", "lambda.ListFunctionEventInvokeConfigs", "lambda.ListFunctionUrlConfigs",
		"lambda.ListFunctions", "lambda.ListTags"),
	// DocumentDB answers on the RDS endpoint.
	oneBucket("RDS all actions", 12, 300, docsURL+"AmazonRDS/latest/UserGuide/rds-api-throttling.html",
		"docdb.DescribeDBClusterSnapshotAttributes", "docdb.DescribeDBClusterSnapshots", "docdb.DescribeDBClusters",
		"docdb.DescribeDBSubnetGroups", "docdb.DescribeGlobalClusters", "docdb.DescribePendingMaintenanceActions",
		"docdb.ListTagsForResource", "rds.DescribeDBClusterSnapshotAttributes", "rds.DescribeDBClusterSnapshots",
		"rds.DescribeDBClusters", "rds.DescribeDBEngineVersions", "rds.DescribeDBInstances",
		"rds.DescribeDBSnapshotAttributes", "rds.DescribeDBSnapshots", "rds.DescribeDBSubnetGroups", "rds.DescribeEvents",
		"rds.DescribeGlobalClusters", "rds.DescribePendingMaintenanceActions", "rds.ListTagsForResource"),
	// Each action also has a bucket of this same size, which the account's always empties first.
	oneBucket("Route 53 account", 10, 50, docsURL+"Route53/latest/DeveloperGuide/throttling-api-requests.html",
		"route53.GetHostedZone", "route53.ListHostedZones", "route53.ListHostedZonesByVPC",
		"route53.ListQueryLoggingConfigs", "route53.ListResourceRecordSets"),
	oneBucket("Secrets Manager resource policies", 50, undocumentedBurst, docsURL+"secretsmanager/latest/userguide/reference_limits.html",
		"secretsmanager.GetResourcePolicy"),
	bucketEach("Secrets Manager", 10000, undocumentedBurst, docsURL+"secretsmanager/latest/userguide/reference_limits.html", "secretsmanager.GetSecretValue"),
	bucketEach("Secrets Manager", 100, undocumentedBurst, docsURL+"secretsmanager/latest/userguide/reference_limits.html", "secretsmanager.ListSecrets"),
	// The page does not say whether the actions share the quota. A live account accepted 24 calls sent at once
	// to three of them, so each has its own.
	bucketEach("SES", 1, undocumentedBurst, docsURL+"ses/latest/dg/quotas.html",
		"ses.DescribeActiveReceiptRuleSet", "sesv2.GetAccount", "sesv2.GetConfigurationSetEventDestinations",
		"sesv2.GetEmailIdentity", "sesv2.ListEmailIdentities"),
	bucketEach("SNS", 30, undocumentedBurst, docsURL+"general/latest/gr/sns.html", "sns.ListSubscriptions", "sns.ListSubscriptionsByTopic", "sns.ListTopics"),
	bucketEach("SNS", 10, undocumentedBurst, docsURL+"general/latest/gr/sns.html", "sns.ListTagsForResource"),
	byRegion(oneBucket("SNS attribute reads", 30, undocumentedBurst, docsURL+"general/latest/gr/sns.html",
		"sns.GetSubscriptionAttributes", "sns.GetTopicAttributes"), map[RegionQuota][]string{
		{3000, undocumentedBurst}: {"us-east-1"},
		{900, undocumentedBurst}:  {"us-west-2", "eu-west-1"},
		{150, undocumentedBurst}: {"us-east-2", "us-west-1", "ap-south-1", "ap-northeast-2", "ap-southeast-1", "ap-southeast-2",
			"ap-northeast-1", "eu-central-1"},
	}),
	bucketEach("SSM", 10, undocumentedBurst, docsURL+"systems-manager/latest/userguide/parameter-store-throughput.html", "ssm.DescribeParameters"),
	oneBucket("SSM parameter reads", 40, undocumentedBurst, docsURL+"systems-manager/latest/userguide/parameter-store-throughput.html", "ssm.GetParameter"),
	bucketEach("Step Functions", 20, 200, docsURL+"general/latest/gr/step-functions.html", "sfn.DescribeStateMachine"),
	bucketEach("Step Functions", 20, 400, docsURL+"general/latest/gr/step-functions.html", "sfn.GetExecutionHistory"),
	byRegion(bucketEach("Step Functions", 2, 100, docsURL+"general/latest/gr/step-functions.html", "sfn.ListExecutions"),
		map[RegionQuota][]string{{5, 200}: {"us-east-1", "us-west-2", "eu-west-1"}}),
	byRegion(bucketEach("Step Functions", 10, 250, docsURL+"step-functions/latest/dg/service-quotas.html", "sfn.DescribeExecution"),
		map[RegionQuota][]string{{15, 300}: {"us-east-1", "us-west-2", "eu-west-1"}}),
	bucketEach("Step Functions", 5, 100, docsURL+"general/latest/gr/step-functions.html", "sfn.ListStateMachines"),
	bucketEach("Step Functions", 1, 100, docsURL+"general/latest/gr/step-functions.html", "sfn.ListTagsForResource"),
	oneBucket("STS requests", 600, undocumentedBurst, docsURL+"IAM/latest/UserGuide/reference_iam-quotas.html", "sts.GetCallerIdentity"),
	bucketEach("WAF", 1, undocumentedBurst, docsURL+"waf/latest/developerguide/limits.html", "wafv2.GetWebACLForResource", "wafv2.ListResourcesForWebACL"),
	bucketEach("WAF", 5, undocumentedBurst, docsURL+"waf/latest/developerguide/limits.html",
		"wafv2.GetLoggingConfiguration", "wafv2.GetWebACL", "wafv2.ListWebACLs"),
)

// oneBucket is one bucket for all of operations together.
func oneBucket(name string, perSecond float64, burst int, source string, operations ...string) []RequestQuota {
	return []RequestQuota{{Name: name, PerSecond: perSecond, Burst: burst, Operations: operations, Source: source}}
}

// bucketEach is a bucket of its own for every one of operations.
func bucketEach(service string, perSecond float64, burst int, source string, operations ...string) []RequestQuota {
	var out []RequestQuota
	for _, op := range operations {
		_, name, _ := strings.Cut(op, ".")
		out = append(out, oneBucket(service+" "+name, perSecond, burst, source, op)...)
	}
	return out
}

// byRegion gives quotas the values of the Regions AWS documents their own for.
func byRegion(quotas []RequestQuota, regions map[RegionQuota][]string) []RequestQuota {
	own := map[string]RegionQuota{}
	for value, names := range regions {
		for _, name := range names {
			own[name] = value
		}
	}
	for i := range quotas {
		quotas[i].Regions = own
	}
	return quotas
}

// operationsWithoutQuota are the operations a9s calls for which AWS publishes
// no request rate per account. The retryer alone answers their throttles.
var operationsWithoutQuota = []string{ //nolint:gochecknoglobals // static list of AWS operations
	"athena.GetWorkGroup", "athena.ListWorkGroups",
	"autoscaling.DescribeAutoScalingGroups", "autoscaling.DescribeInstanceRefreshes", "autoscaling.DescribeLaunchConfigurations",
	"autoscaling.DescribeLifecycleHooks", "autoscaling.DescribeNotificationConfigurations",
	"autoscaling.DescribeScalingActivities",
	"backup.DescribeBackupVault", "backup.DescribeRegionSettings", "backup.GetBackupPlan", "backup.GetBackupSelection",
	"backup.GetBackupVaultNotifications", "backup.ListBackupJobs", "backup.ListBackupPlans",
	"backup.ListBackupSelections", "backup.ListRecoveryPointsByResource",
	"cloudfront.GetDistributionConfig", "cloudfront.ListDistributionTenants",
	"cloudfront.ListDistributionTenantsByCustomization", "cloudfront.ListDistributions",
	"cloudfront.ListDistributionsByWebACLId",
	"cloudwatchlogs.DescribeDeliveries", "cloudwatchlogs.DescribeDeliverySources",
	"codebuild.BatchGetBuilds", "codebuild.BatchGetProjects", "codebuild.ListBuildsForProject",
	"codebuild.ListProjects",
	"codepipeline.GetPipeline", "codepipeline.GetPipelineState", "codepipeline.ListPipelines",
	"costexplorer.GetAnomalies", "costexplorer.GetCostAndUsage", "costexplorer.GetCostAndUsageWithResources",
	"costexplorer.GetDimensionValues",
	"dynamodb.DescribeKinesisStreamingDestination", "dynamodb.DescribeTable", "dynamodb.GetResourcePolicy",
	"dynamodb.ListTables",
	"ecr.DescribeImageScanFindings", "ecr.DescribeImages", "ecr.DescribeRepositories", "ecr.GetLifecyclePolicy",
	"ecr.GetRegistryScanningConfiguration", "ecr.GetRepositoryPolicy", "ecr.ListTagsForResource",
	"efs.DescribeAccessPoints", "efs.DescribeBackupPolicy", "efs.DescribeFileSystemPolicy", "efs.DescribeFileSystems",
	"efs.DescribeMountTargets",
	"eks.DescribeCluster", "eks.DescribeClusterVersions", "eks.DescribeNodegroup", "eks.ListClusters",
	"eks.ListNodegroups",
	"elasticache.DescribeCacheClusters", "elasticache.DescribeCacheSubnetGroups",
	"elasticache.DescribeReplicationGroups", "elasticache.ListTagsForResource",
	"elasticbeanstalk.DescribeApplicationVersions", "elasticbeanstalk.DescribeConfigurationSettings",
	"elasticbeanstalk.DescribeEnvironmentHealth", "elasticbeanstalk.DescribeEnvironmentResources",
	"elasticbeanstalk.DescribeEnvironments",
	"glue.GetConnection", "glue.GetJobRuns", "glue.GetJobs", "glue.GetSecurityConfiguration", "glue.GetTags",
	"iam.GetAccessKeyLastUsed", "iam.GetGroup", "iam.GetGroupPolicy", "iam.GetInstanceProfile", "iam.GetLoginProfile",
	"iam.GetPolicy", "iam.GetPolicyVersion", "iam.GetRole", "iam.GetRolePolicy", "iam.GetUser", "iam.GetUserPolicy",
	"iam.ListAccessKeys", "iam.ListAccountAliases", "iam.ListAttachedGroupPolicies", "iam.ListAttachedRolePolicies",
	"iam.ListAttachedUserPolicies", "iam.ListEntitiesForPolicy", "iam.ListGroupPolicies", "iam.ListGroups",
	"iam.ListGroupsForUser", "iam.ListInstanceProfilesForRole", "iam.ListMFADevices", "iam.ListPolicies",
	"iam.ListRolePolicies", "iam.ListRoles", "iam.ListUserPolicies", "iam.ListUsers",
	"kafka.DescribeClusterV2", "kafka.GetBootstrapBrokers", "kafka.ListClustersV2", "kafka.ListKafkaVersions", "kafka.ListScramSecrets",
	// AWS documents 5 per second for each stream; a bucket is per account.
	"kinesis.ListStreamConsumers",
	"mwaa.GetEnvironment", "mwaa.ListEnvironments",
	"opensearch.DescribeDomains", "opensearch.ListDomainNames", "opensearch.ListTags",
	"redshift.DescribeClusterParameters", "redshift.DescribeClusterSubnetGroups", "redshift.DescribeClusters",
	"redshift.DescribeLoggingStatus",
	"s3.GetBucketAcl", "s3.GetBucketCors", "s3.GetBucketEncryption", "s3.GetBucketLifecycleConfiguration",
	"s3.GetBucketLocation", "s3.GetBucketLogging", "s3.GetBucketNotificationConfiguration", "s3.GetBucketPolicy",
	"s3.GetBucketPolicyStatus", "s3.GetBucketTagging", "s3.GetBucketVersioning", "s3.GetObjectLockConfiguration",
	"s3.GetPublicAccessBlock", "s3.HeadBucket", "s3.ListBuckets", "s3.ListObjectsV2",
	"s3control.GetPublicAccessBlock",
	"sqs.GetQueueAttributes", "sqs.ListQueues",
	"transfer.DescribeAgreement", "transfer.DescribeCertificate", "transfer.DescribeProfile",
	"transfer.DescribeSecurityPolicy", "transfer.DescribeServer", "transfer.ListAgreements", "transfer.ListServers",
}

// RequestQuotas is the table every call made through CreateServiceClients is
// paced by.
func RequestQuotas() []RequestQuota { return slices.Clone(requestQuotas) }

// OperationsWithoutQuota is every operation a9s calls that no quota paces.
func OperationsWithoutQuota() []string { return slices.Clone(operationsWithoutQuota) }

type backgroundCheckKey struct{}

// WithBackgroundCheck marks the calls made under ctx as ones no operator waits
// for: on a full quota they go after every call that is not marked.
func WithBackgroundCheck(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundCheckKey{}, true)
}

// quotaRefusal is a call a9s did not send because its place in the request
// quota comes after its deadline. It is a throttle (isThrottle), and wraps no
// context error, so it never reads as AWS timing out.
type quotaRefusal struct{}

func (quotaRefusal) Error() string { return "no place in the AWS request quota before the deadline" }

// RetryableError is what the SDK's retryer asks before any other rule: the
// next attempt would have a later place still.
func (quotaRefusal) RetryableError() bool { return false }

func isQuotaRefusal(err error) bool {
	_, ok := errors.AsType[quotaRefusal](err)
	return ok
}

// quotaLimiter sends the attempts of one client set, which is one account in
// one Region, inside requestQuotas. The buckets count; the limiter adds what
// a rate.Limiter's own Wait does not give: an operator's read goes before a
// background check that is already waiting, a call takes a place in two
// buckets at one instant, and every cancelled call gives its place back.
type quotaLimiter struct {
	buckets map[string][]*rate.Limiter // by operation; never written after construction

	mu      sync.Mutex
	waiting []*quotaWaiter // in the order of sending (before)
	wake    *time.Timer
}

type quotaWaiter struct {
	ctx        context.Context //nolint:containedctx // a waiter is one call, and leaves the queue when that call's context ends
	buckets    []*rate.Limiter
	background bool
	turn       callTurn
	admitted   chan struct{}
}

// before reports whether w is sent before v: an operator's read before a
// background check, and by turn among either.
func (w *quotaWaiter) before(v *quotaWaiter) bool {
	if w.background != v.background {
		return v.background
	}
	return w.turn.compare(v.turn) < 0
}

func newQuotaLimiter(region string) *quotaLimiter {
	l := &quotaLimiter{buckets: map[string][]*rate.Limiter{}}
	for _, q := range requestQuotas {
		q = q.In(region)
		bucket := rate.NewLimiter(rate.Limit(q.PerSecond), q.Burst)
		for _, op := range q.Operations {
			l.buckets[op] = append(l.buckets[op], bucket)
		}
	}
	return l
}

// install puts the limiter right after the SDK's Retry middleware: each
// attempt takes a place, and is signed only once it has it.
func (l *quotaLimiter) install(stack *middleware.Stack) error {
	return stack.Finalize.Insert(middleware.FinalizeMiddlewareFunc("RequestQuota",
		func(ctx context.Context, in middleware.FinalizeInput, next middleware.FinalizeHandler) (middleware.FinalizeOutput, middleware.Metadata, error) {
			if err := l.admit(ctx, l.buckets[sdkOperation(ctx)]); err != nil {
				return middleware.FinalizeOutput{}, middleware.Metadata{}, err
			}
			return next.HandleFinalize(ctx, in)
		}), "Retry", middleware.After)
}

// sdkOperation is "<sdk package>.<Operation>" of the call a middleware runs in.
// An SDK package is named after its service ID.
func sdkOperation(ctx context.Context) string {
	return strings.ToLower(strings.ReplaceAll(awsmiddleware.GetServiceID(ctx), " ", "")) + "." + awsmiddleware.GetOperationName(ctx)
}

// admit returns when a call may be sent: at once, or when buckets have a token
// for it and no call before it can use that token.
func (l *quotaLimiter) admit(ctx context.Context, buckets []*rate.Limiter) error {
	if len(buckets) == 0 {
		return nil
	}
	w := &quotaWaiter{ctx: ctx, buckets: buckets, turn: callTurnOf(ctx), admitted: make(chan struct{})}
	w.background, _ = ctx.Value(backgroundCheckKey{}).(bool)
	if err := l.enqueue(w); err != nil {
		return err
	}
	select {
	case <-w.admitted:
		return nil
	default:
		placeOf(ctx).give()
	}
	select {
	case <-w.admitted:
		return nil
	case <-ctx.Done():
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-w.admitted:
		return nil
	default:
		l.leaveLocked()
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return quotaRefusal{}
	}
	return ctx.Err()
}

// leaveLocked takes the calls whose context ended out of the queue. They do it
// for themselves when they run, and for each other: a call that comes before
// then must not be refused for a place none of them wants.
func (l *quotaLimiter) leaveLocked() {
	l.waiting = slices.DeleteFunc(l.waiting, func(w *quotaWaiter) bool { return w.ctx.Err() != nil })
}

// enqueue gives w its place. It refuses a call whose context has ended, and one
// whose place is not before its deadline.
func (l *quotaLimiter) enqueue(w *quotaWaiter) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := w.ctx.Err(); err != nil {
		return err
	}
	l.leaveLocked()
	at := len(l.waiting)
	if i := slices.IndexFunc(l.waiting, w.before); i >= 0 {
		at = i
	}
	now := time.Now()
	if deadline, ok := w.ctx.Deadline(); ok && !now.Add(w.wait(now, l.waiting[:at])).Before(deadline) {
		return quotaRefusal{}
	}
	l.waiting = slices.Insert(l.waiting, at, w)
	l.sendLocked(now)
	return nil
}

// wait is how long after now the call goes, at the earliest, with ahead before
// it. A call ahead that also needs another bucket may still be waiting for
// that one when w goes, so it is not counted.
func (w *quotaWaiter) wait(now time.Time, ahead []*quotaWaiter) time.Duration {
	var longest time.Duration
	for _, b := range w.buckets {
		tokens := 1
		for _, v := range ahead {
			if slices.Contains(v.buckets, b) && !slices.ContainsFunc(v.buckets, func(o *rate.Limiter) bool { return !slices.Contains(w.buckets, o) }) {
				tokens++
			}
		}
		missing := float64(tokens) - b.TokensAt(now)
		longest = max(longest, time.Duration(missing/float64(b.Limit())*float64(time.Second)))
	}
	return longest
}

// sendLocked admits every waiting call its buckets have a token for, in order,
// and wakes when the next one is due.
func (l *quotaLimiter) sendLocked(now time.Time) {
	next := rate.InfDuration
	l.waiting = slices.DeleteFunc(l.waiting, func(w *quotaWaiter) bool {
		if wait := w.wait(now, nil); wait > 0 {
			next = min(next, wait)
			return false
		}
		for _, b := range w.buckets {
			b.AllowN(now, 1)
		}
		close(w.admitted)
		return true
	})
	if l.wake != nil {
		l.wake.Stop()
	}
	if len(l.waiting) > 0 {
		l.wake = time.AfterFunc(next, func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.leaveLocked()
			l.sendLocked(time.Now())
		})
	}
}
