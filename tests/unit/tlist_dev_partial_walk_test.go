package unit_test

// tlist_dev_partial_walk_test.go — a paged walk that ends before its last page,
// at the page cap or on a page that fails: what the pages read decide stands,
// and only what they leave open is marked.

import (
	"context"
	"fmt"
	"go/ast"
	"go/types"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"

	"github.com/aws/aws-sdk-go-v2/aws"
	apigwv2 "github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	apigwv2types "github.com/aws/aws-sdk-go-v2/service/apigatewayv2/types"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	cwlogstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/aws/aws-sdk-go-v2/service/efs"
	efstypes "github.com/aws/aws-sdk-go-v2/service/efs/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	eventbridgetypes "github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	"github.com/aws/smithy-go"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/session"
)

// tdWalk answers a paged call: its first page holds the item, and the walk
// never reaches a last page, because the next one is refused or, when endless,
// because every page names another.
type tdWalk struct{ endless bool }

func tdPages[T any](w tdWalk, op string, token *string, first ...T) ([]T, *string, error) {
	if aws.ToString(token) == "" {
		return first, aws.String("1"), nil
	}
	if !w.endless {
		return nil, nil, tdRefused(op)
	}
	n, _ := strconv.Atoi(*token)
	return nil, aws.String(strconv.Itoa(n + 1)), nil
}

func tdRefused(op string) error {
	return &smithy.OperationError{ServiceID: "AWS", OperationName: op, Err: &smithy.GenericAPIError{Code: "InternalFailure", Message: "internal error", Fault: smithy.FaultServer}}
}

type tdELB struct {
	awsclient.ELBv2API
	tdWalk
	listener elbv2types.Listener
}

func (f tdELB) DescribeLoadBalancerAttributes(context.Context, *elbv2.DescribeLoadBalancerAttributesInput, ...func(*elbv2.Options)) (*elbv2.DescribeLoadBalancerAttributesOutput, error) {
	return &elbv2.DescribeLoadBalancerAttributesOutput{Attributes: []elbv2types.LoadBalancerAttribute{
		{Key: aws.String("deletion_protection.enabled"), Value: aws.String("true")},
		{Key: aws.String("access_logs.s3.enabled"), Value: aws.String("true")},
	}}, nil
}

func (f tdELB) DescribeListeners(_ context.Context, in *elbv2.DescribeListenersInput, _ ...func(*elbv2.Options)) (*elbv2.DescribeListenersOutput, error) {
	page, next, err := tdPages(f.tdWalk, "DescribeListeners", in.Marker, f.listener)
	return &elbv2.DescribeListenersOutput{Listeners: page, NextMarker: next}, err
}

func (f tdELB) DescribeSSLPolicies(_ context.Context, in *elbv2.DescribeSSLPoliciesInput, _ ...func(*elbv2.Options)) (*elbv2.DescribeSSLPoliciesOutput, error) {
	page, next, err := tdPages(f.tdWalk, "DescribeSSLPolicies", in.Marker, elbv2types.SslPolicy{Name: aws.String("ELBSecurityPolicy-2016-08"), SslProtocols: []string{"TLSv1", "TLSv1.2"}})
	return &elbv2.DescribeSSLPoliciesOutput{SslPolicies: page, NextMarker: next}, err
}

type tdIAM struct {
	awsclient.IAMAPI
	devices, keys, groups tdWalk
	device                []iamtypes.MFADevice
}

func (f tdIAM) GetLoginProfile(context.Context, *iam.GetLoginProfileInput, ...func(*iam.Options)) (*iam.GetLoginProfileOutput, error) {
	return &iam.GetLoginProfileOutput{LoginProfile: &iamtypes.LoginProfile{}}, nil
}

func (f tdIAM) ListMFADevices(_ context.Context, in *iam.ListMFADevicesInput, _ ...func(*iam.Options)) (*iam.ListMFADevicesOutput, error) {
	page, next, err := tdPages(f.devices, "ListMFADevices", in.Marker, f.device...)
	return &iam.ListMFADevicesOutput{MFADevices: page, IsTruncated: next != nil, Marker: next}, err
}

func (f tdIAM) ListAccessKeys(_ context.Context, in *iam.ListAccessKeysInput, _ ...func(*iam.Options)) (*iam.ListAccessKeysOutput, error) {
	page, next, err := tdPages(f.keys, "ListAccessKeys", in.Marker,
		iamtypes.AccessKeyMetadata{AccessKeyId: aws.String("AKIAIOSFODNN7EXAMPLE"), Status: iamtypes.StatusTypeActive},
		iamtypes.AccessKeyMetadata{AccessKeyId: aws.String("AKIAI44QH8DHBEXAMPLE"), Status: iamtypes.StatusTypeActive})
	return &iam.ListAccessKeysOutput{AccessKeyMetadata: page, IsTruncated: next != nil, Marker: next}, err
}

func (f tdIAM) ListAttachedUserPolicies(context.Context, *iam.ListAttachedUserPoliciesInput, ...func(*iam.Options)) (*iam.ListAttachedUserPoliciesOutput, error) {
	return &iam.ListAttachedUserPoliciesOutput{}, nil
}

func (f tdIAM) ListGroupsForUser(context.Context, *iam.ListGroupsForUserInput, ...func(*iam.Options)) (*iam.ListGroupsForUserOutput, error) {
	return &iam.ListGroupsForUserOutput{}, nil
}

func (f tdIAM) ListPolicies(context.Context, *iam.ListPoliciesInput, ...func(*iam.Options)) (*iam.ListPoliciesOutput, error) {
	return &iam.ListPoliciesOutput{}, nil
}

func (f tdIAM) ListGroups(_ context.Context, in *iam.ListGroupsInput, _ ...func(*iam.Options)) (*iam.ListGroupsOutput, error) {
	page, next, err := tdPages(f.groups, "ListGroups", in.Marker, iamtypes.Group{GroupName: aws.String("devs")})
	return &iam.ListGroupsOutput{Groups: page, IsTruncated: next != nil, Marker: next}, err
}

func (f tdIAM) ListGroupPolicies(context.Context, *iam.ListGroupPoliciesInput, ...func(*iam.Options)) (*iam.ListGroupPoliciesOutput, error) {
	return &iam.ListGroupPoliciesOutput{PolicyNames: []string{"s3-read"}}, nil
}

func (f tdIAM) GetPolicy(_ context.Context, in *iam.GetPolicyInput, _ ...func(*iam.Options)) (*iam.GetPolicyOutput, error) {
	return nil, &smithy.OperationError{ServiceID: "IAM", OperationName: "GetPolicy", Err: &smithy.GenericAPIError{Code: "NoSuchEntity", Message: "Policy " + *in.PolicyArn + " was not found."}}
}

type tdLambda struct {
	awsclient.LambdaAPI
	tdWalk
}

const tdLambdaARN = "arn:aws:lambda:us-east-1:123456789012:function:hook"

func (f tdLambda) GetFunction(context.Context, *lambda.GetFunctionInput, ...func(*lambda.Options)) (*lambda.GetFunctionOutput, error) {
	return &lambda.GetFunctionOutput{Configuration: &lambdatypes.FunctionConfiguration{State: lambdatypes.StateActive}}, nil
}

func (f tdLambda) GetPolicy(context.Context, *lambda.GetPolicyInput, ...func(*lambda.Options)) (*lambda.GetPolicyOutput, error) {
	return &lambda.GetPolicyOutput{Policy: aws.String(`{"Version":"2012-10-17","Statement":[
		{"Effect":"Allow","Principal":"*","Action":"lambda:InvokeFunctionUrl","Resource":"` + tdLambdaARN + `","Condition":{"StringEquals":{"lambda:FunctionUrlAuthType":"NONE"}}},
		{"Effect":"Allow","Principal":"*","Action":"lambda:InvokeFunction","Resource":"` + tdLambdaARN + `","Condition":{"Bool":{"lambda:InvokedViaFunctionUrl":"true"}}}]}`)}, nil
}

func (f tdLambda) ListFunctionUrlConfigs(_ context.Context, in *lambda.ListFunctionUrlConfigsInput, _ ...func(*lambda.Options)) (*lambda.ListFunctionUrlConfigsOutput, error) {
	page, next, err := tdPages(f.tdWalk, "ListFunctionUrlConfigs", in.Marker, lambdatypes.FunctionUrlConfig{FunctionArn: aws.String(tdLambdaARN), AuthType: lambdatypes.FunctionUrlAuthTypeNone, CreationTime: aws.String("2024-03-01T00:00:00Z")})
	return &lambda.ListFunctionUrlConfigsOutput{FunctionUrlConfigs: page, NextMarker: next}, err
}

func (f tdLambda) ListFunctionEventInvokeConfigs(_ context.Context, in *lambda.ListFunctionEventInvokeConfigsInput, _ ...func(*lambda.Options)) (*lambda.ListFunctionEventInvokeConfigsOutput, error) {
	page, next, err := tdPages(f.tdWalk, "ListFunctionEventInvokeConfigs", in.Marker, lambdatypes.FunctionEventInvokeConfig{FunctionArn: aws.String(tdLambdaARN + ":$LATEST"),
		DestinationConfig: &lambdatypes.DestinationConfig{OnFailure: &lambdatypes.OnFailure{Destination: aws.String("arn:aws:sqs:us-east-1:123456789012:failed")}}})
	return &lambda.ListFunctionEventInvokeConfigsOutput{FunctionEventInvokeConfigs: page, NextMarker: next}, err
}

type tdEC2 struct {
	awsclient.EC2API
	tdWalk
}

func (f tdEC2) DescribeFlowLogs(_ context.Context, in *ec2.DescribeFlowLogsInput, _ ...func(*ec2.Options)) (*ec2.DescribeFlowLogsOutput, error) {
	page, next, err := tdPages(f.tdWalk, "DescribeFlowLogs", in.NextToken, ec2types.FlowLog{ResourceId: aws.String("vpc-logged"), FlowLogStatus: aws.String("ACTIVE"), DeliverLogsStatus: aws.String("SUCCESS")})
	return &ec2.DescribeFlowLogsOutput{FlowLogs: page, NextToken: next}, err
}

func (f tdEC2) DescribeTransitGatewayAttachments(_ context.Context, in *ec2.DescribeTransitGatewayAttachmentsInput, _ ...func(*ec2.Options)) (*ec2.DescribeTransitGatewayAttachmentsOutput, error) {
	page, next, err := tdPages(f.tdWalk, "DescribeTransitGatewayAttachments", in.NextToken, ec2types.TransitGatewayAttachment{TransitGatewayAttachmentId: aws.String("tgw-attach-1"), State: ec2types.TransitGatewayAttachmentStateFailed})
	return &ec2.DescribeTransitGatewayAttachmentsOutput{TransitGatewayAttachments: page, NextToken: next}, err
}

func (f tdEC2) DescribeImages(_ context.Context, in *ec2.DescribeImagesInput, _ ...func(*ec2.Options)) (*ec2.DescribeImagesOutput, error) {
	page, next, err := tdPages(f.tdWalk, "DescribeImages", in.NextToken, ec2types.Image{ImageId: aws.String("ami-read")})
	return &ec2.DescribeImagesOutput{Images: page, NextToken: next}, err
}

type tdASG struct {
	awsclient.ASGAPI
	tdWalk
}

func (f tdASG) DescribeLaunchConfigurations(_ context.Context, in *autoscaling.DescribeLaunchConfigurationsInput, _ ...func(*autoscaling.Options)) (*autoscaling.DescribeLaunchConfigurationsOutput, error) {
	page, next, err := tdPages(f.tdWalk, "DescribeLaunchConfigurations", in.NextToken, asgtypes.LaunchConfiguration{LaunchConfigurationName: aws.String("lc-read"), AssociatePublicIpAddress: aws.Bool(true), ImageId: aws.String("ami-read")})
	return &autoscaling.DescribeLaunchConfigurationsOutput{LaunchConfigurations: page, NextToken: next}, err
}

func (f tdASG) DescribeScalingActivities(context.Context, *autoscaling.DescribeScalingActivitiesInput, ...func(*autoscaling.Options)) (*autoscaling.DescribeScalingActivitiesOutput, error) {
	return &autoscaling.DescribeScalingActivitiesOutput{}, nil
}

type tdEFS struct {
	awsclient.EFSAPI
	tdWalk
}

func (f tdEFS) DescribeFileSystemPolicy(context.Context, *efs.DescribeFileSystemPolicyInput, ...func(*efs.Options)) (*efs.DescribeFileSystemPolicyOutput, error) {
	return nil, &efstypes.PolicyNotFound{}
}

func (f tdEFS) DescribeBackupPolicy(context.Context, *efs.DescribeBackupPolicyInput, ...func(*efs.Options)) (*efs.DescribeBackupPolicyOutput, error) {
	return &efs.DescribeBackupPolicyOutput{BackupPolicy: &efstypes.BackupPolicy{Status: efstypes.StatusEnabled}}, nil
}

func (f tdEFS) DescribeMountTargets(_ context.Context, in *efs.DescribeMountTargetsInput, _ ...func(*efs.Options)) (*efs.DescribeMountTargetsOutput, error) {
	page, next, err := tdPages(f.tdWalk, "DescribeMountTargets", in.Marker, efstypes.MountTargetDescription{MountTargetId: aws.String("fsmt-1"), LifeCycleState: efstypes.LifeCycleStateError})
	return &efs.DescribeMountTargetsOutput{MountTargets: page, NextMarker: next}, err
}

type tdEvents struct {
	awsclient.EventBridgeAPI
	tdWalk
}

func (f tdEvents) ListTargetsByRule(_ context.Context, in *eventbridge.ListTargetsByRuleInput, _ ...func(*eventbridge.Options)) (*eventbridge.ListTargetsByRuleOutput, error) {
	page, next, err := tdPages(f.tdWalk, "ListTargetsByRule", in.NextToken, eventbridgetypes.Target{Id: aws.String("t1"), Arn: aws.String(tdLambdaARN)})
	return &eventbridge.ListTargetsByRuleOutput{Targets: page, NextToken: next}, err
}

type tdSNS struct {
	awsclient.SNSAPI
	tdWalk
}

func (f tdSNS) GetTopicAttributes(context.Context, *sns.GetTopicAttributesInput, ...func(*sns.Options)) (*sns.GetTopicAttributesOutput, error) {
	return &sns.GetTopicAttributesOutput{Attributes: map[string]string{"KmsMasterKeyId": "alias/aws/sns"}}, nil
}

func (f tdSNS) ListSubscriptionsByTopic(_ context.Context, in *sns.ListSubscriptionsByTopicInput, _ ...func(*sns.Options)) (*sns.ListSubscriptionsByTopicOutput, error) {
	page, next, err := tdPages(f.tdWalk, "ListSubscriptionsByTopic", in.NextToken, snstypes.Subscription{SubscriptionArn: aws.String("arn:aws:sns:us-east-1:123456789012:orders:1")})
	return &sns.ListSubscriptionsByTopicOutput{Subscriptions: page, NextToken: next}, err
}

type tdRoute53 struct {
	awsclient.Route53API
}

func (tdRoute53) ListResourceRecordSets(context.Context, *route53.ListResourceRecordSetsInput, ...func(*route53.Options)) (*route53.ListResourceRecordSetsOutput, error) {
	return &route53.ListResourceRecordSetsOutput{}, nil
}

func (tdRoute53) ListQueryLoggingConfigs(context.Context, *route53.ListQueryLoggingConfigsInput, ...func(*route53.Options)) (*route53.ListQueryLoggingConfigsOutput, error) {
	return &route53.ListQueryLoggingConfigsOutput{QueryLoggingConfigs: []r53types.QueryLoggingConfig{{CloudWatchLogsLogGroupArn: aws.String("arn:aws:logs:us-east-1:123456789012:log-group:zone")}}, NextToken: aws.String("1")}, nil
}

type tdEKS struct {
	awsclient.EKSAPI
	tdWalk
}

func (f tdEKS) DescribeClusterVersions(_ context.Context, in *eks.DescribeClusterVersionsInput, _ ...func(*eks.Options)) (*eks.DescribeClusterVersionsOutput, error) {
	page, next, err := tdPages(f.tdWalk, "DescribeClusterVersions", in.NextToken, ekstypes.ClusterVersionInformation{ClusterVersion: aws.String("1.24"), VersionStatus: ekstypes.VersionStatusExtendedSupport})
	return &eks.DescribeClusterVersionsOutput{ClusterVersions: page, NextToken: next}, err
}

type tdAPIGateway struct {
	awsclient.APIGatewayV2API
	tdWalk
}

func (f tdAPIGateway) GetStages(context.Context, *apigwv2.GetStagesInput, ...func(*apigwv2.Options)) (*apigwv2.GetStagesOutput, error) {
	return &apigwv2.GetStagesOutput{Items: []apigwv2types.Stage{{StageName: aws.String("$default"), AutoDeploy: aws.Bool(true), DeploymentId: aws.String("d1"), AccessLogSettings: &apigwv2types.AccessLogSettings{}}}}, nil
}

func (f tdAPIGateway) GetRoutes(_ context.Context, in *apigwv2.GetRoutesInput, _ ...func(*apigwv2.Options)) (*apigwv2.GetRoutesOutput, error) {
	page, next, err := tdPages(f.tdWalk, "GetRoutes", in.NextToken, apigwv2types.Route{RouteKey: aws.String("GET /orders"), AuthorizationType: apigwv2types.AuthorizationTypeNone})
	return &apigwv2.GetRoutesOutput{Items: page, NextToken: next}, err
}

type tdDistributions struct {
	awsclient.CloudFrontAPI
	tdWalk
}

const tdDistributionARN = "arn:aws:cloudfront::123456789012:distribution/E1EXAMPLE"

func (f tdDistributions) GetDistributionConfig(context.Context, *cloudfront.GetDistributionConfigInput, ...func(*cloudfront.Options)) (*cloudfront.GetDistributionConfigOutput, error) {
	return &cloudfront.GetDistributionConfigOutput{DistributionConfig: &cftypes.DistributionConfig{DefaultRootObject: aws.String("index.html")}}, nil
}

func (f tdDistributions) ListDistributionsByWebACLId(_ context.Context, in *cloudfront.ListDistributionsByWebACLIdInput, _ ...func(*cloudfront.Options)) (*cloudfront.ListDistributionsByWebACLIdOutput, error) {
	page, next, err := tdPages(f.tdWalk, "ListDistributionsByWebACLId", in.Marker, cftypes.DistributionSummary{Id: aws.String("E1EXAMPLE")})
	return &cloudfront.ListDistributionsByWebACLIdOutput{DistributionList: &cftypes.DistributionList{Items: page, NextMarker: next}}, err
}

type tdLogs struct {
	awsclient.CWLogsAPI
	tdWalk
}

func (f tdLogs) DescribeDeliveries(_ context.Context, in *cloudwatchlogs.DescribeDeliveriesInput, _ ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DescribeDeliveriesOutput, error) {
	page, next, err := tdPages(f.tdWalk, "DescribeDeliveries", in.NextToken, cwlogstypes.Delivery{DeliverySourceName: aws.String("src")})
	return &cloudwatchlogs.DescribeDeliveriesOutput{Deliveries: page, NextToken: next}, err
}

func (f tdLogs) DescribeDeliverySources(context.Context, *cloudwatchlogs.DescribeDeliverySourcesInput, ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DescribeDeliverySourcesOutput, error) {
	return &cloudwatchlogs.DescribeDeliverySourcesOutput{DeliverySources: []cwlogstypes.DeliverySource{{Name: aws.String("src"), ResourceArns: []string{tdDistributionARN}}}}, nil
}

type tdECR struct {
	awsclient.ECRAPI
	tdWalk
}

func (f tdECR) DescribeImages(context.Context, *ecr.DescribeImagesInput, ...func(*ecr.Options)) (*ecr.DescribeImagesOutput, error) {
	return &ecr.DescribeImagesOutput{ImageDetails: []ecrtypes.ImageDetail{{ImageDigest: aws.String("sha256:1"), ImagePushedAt: &tlCreated}}}, nil
}

func (f tdECR) DescribeImageScanFindings(_ context.Context, in *ecr.DescribeImageScanFindingsInput, _ ...func(*ecr.Options)) (*ecr.DescribeImageScanFindingsOutput, error) {
	page, next, err := tdPages(f.tdWalk, "DescribeImageScanFindings", in.NextToken, ecrtypes.ImageScanFinding{Severity: ecrtypes.FindingSeverityCritical})
	if err != nil {
		return nil, err
	}
	return &ecr.DescribeImageScanFindingsOutput{ImageScanStatus: &ecrtypes.ImageScanStatus{Status: ecrtypes.ScanStatusComplete}, ImageScanFindings: &ecrtypes.ImageScanFindings{Findings: page}, NextToken: next}, nil
}

// tdCase is one check over a walk whose first page holds item, and the last
// page of which is never read.
type tdCase struct {
	name    string
	clients func(w tdWalk) *awsclient.ServiceClients
	row     resource.Resource
	enrich  awsclient.IssueEnricherFunc
	code    domain.FindingCode
	raised  bool   // the pages read hold an offender
	mark    string // the operation the row is marked with when a page is refused; empty when the pages read leave nothing open
}

func tdCases() []tdCase {
	asg := func(lc string) resource.Resource {
		return resource.Resource{ID: "asg-" + lc, Name: "asg-" + lc, RawStruct: asgtypes.AutoScalingGroup{AutoScalingGroupName: aws.String("asg-" + lc), LaunchConfigurationName: aws.String(lc)}}
	}
	elb := func(l elbv2types.Listener) func(w tdWalk) *awsclient.ServiceClients {
		return func(w tdWalk) *awsclient.ServiceClients {
			return &awsclient.ServiceClients{Region: "us-east-1", ELBv2: tdELB{tdWalk: w, listener: l}}
		}
	}
	lbRow := resource.Resource{ID: "web", Name: "web", Fields: map[string]string{"load_balancer_arn": "arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/web/1"}}
	plain := elbv2types.Listener{Port: aws.Int32(80), Protocol: elbv2types.ProtocolEnumHttp}
	oldTLS := elbv2types.Listener{Port: aws.Int32(443), Protocol: elbv2types.ProtocolEnumHttps, SslPolicy: aws.String("ELBSecurityPolicy-2016-08")}
	user := resource.Resource{ID: "ops", Name: "ops", Fields: map[string]string{"create_date": "2026-12-01T00:00:00Z", "password_last_used": "2026-12-29T00:00:00Z"}}
	mfa := func(devices ...iamtypes.MFADevice) func(w tdWalk) *awsclient.ServiceClients {
		return func(w tdWalk) *awsclient.ServiceClients {
			return &awsclient.ServiceClients{Region: "us-east-1", IAM: tdIAM{devices: w, keys: tdWalk{endless: true}, device: devices}}
		}
	}
	ec2Clients := func(w tdWalk) *awsclient.ServiceClients {
		return &awsclient.ServiceClients{Region: "us-east-1", EC2: tdEC2{tdWalk: w}}
	}
	lambdaClients := func(w tdWalk) *awsclient.ServiceClients {
		return &awsclient.ServiceClients{Region: "us-east-1", Lambda: tdLambda{tdWalk: w}}
	}
	function := resource.Resource{ID: "hook", Name: "hook", Fields: map[string]string{"arn": tdLambdaARN}}
	acl := resource.Resource{ID: "acl", Name: "acl", Fields: map[string]string{"scope": "CLOUDFRONT", "arn": "arn:aws:wafv2:us-east-1:123456789012:global/webacl/acl/1"}}
	return []tdCase{
		{"elb, a cleartext listener on the first page", elb(plain), lbRow, awsclient.EnrichELBAttributes, "elb.plain-http-listener", true, "DescribeListeners"},
		{"elb, no cleartext listener on the pages read", elb(oldTLS), lbRow, awsclient.EnrichELBAttributes, "elb.plain-http-listener", false, "DescribeListeners"},
		{"elb, an old TLS policy on the first page", elb(oldTLS), lbRow, awsclient.EnrichELBAttributes, "elb.weak-tls-policy", true, "DescribeListeners"},
		{"iam-user, no MFA device on the pages read", mfa(), user, awsclient.EnrichIAMUserMFA, "iam-user.no-mfa", false, "ListMFADevices"},
		{"iam-user, two active keys on the first page", mfa(iamtypes.MFADevice{SerialNumber: aws.String("mfa")}), user, awsclient.EnrichIAMUserMFA, "iam-user.two-active-keys", true, "page limit"},
		{"lambda, an open URL on the first page", lambdaClients, function, awsclient.EnrichLambdaPosture, "lambda.function-url-public", true, "ListFunctionUrlConfigs"},
		{"lambda, an on-failure destination on the first page", lambdaClients, function, awsclient.EnrichLambdaPosture, awsclient.CodeLambdaNoDLQ, false, "ListFunctionUrlConfigs"},
		{"vpc, a flow log on the first page", ec2Clients, resource.Resource{ID: "vpc-logged", Fields: map[string]string{}}, awsclient.EnrichVPCFlowLogs, "vpc.no-flow-logs", false, ""},
		{"vpc, no flow log on the pages read", ec2Clients, resource.Resource{ID: "vpc-other", Fields: map[string]string{}}, awsclient.EnrichVPCFlowLogs, "vpc.no-flow-logs", false, "DescribeFlowLogs"},
		{"tgw, a failed attachment on the first page", ec2Clients, resource.Resource{ID: "tgw-1"}, awsclient.EnrichTGWAttachments, "tgw.attachment-failed", true, "DescribeTransitGatewayAttachments"},
		{"efs, a mount target down on the first page", func(w tdWalk) *awsclient.ServiceClients { return &awsclient.ServiceClients{EFS: tdEFS{tdWalk: w}} },
			resource.Resource{ID: "fs-1"}, awsclient.EnrichEFSMountTargets, "efs.mount-target-down", true, "DescribeMountTargets"},
		{"eb-rule, a target without a dead-letter queue on the first page", func(w tdWalk) *awsclient.ServiceClients {
			return &awsclient.ServiceClients{EventBridge: tdEvents{tdWalk: w}}
		},
			resource.Resource{ID: "default/r", Fields: map[string]string{"name": "r", "state": "ENABLED"}}, awsclient.EnrichEventBridgeRuleTargets, "eb-rule.target-issue", true, "ListTargetsByRule"},
		{"sns, a confirmed subscriber on the first page", func(w tdWalk) *awsclient.ServiceClients { return &awsclient.ServiceClients{SNS: tdSNS{tdWalk: w}} },
			resource.Resource{ID: "arn:aws:sns:us-east-1:123456789012:orders"}, awsclient.EnrichSNSSubscriptions, "sns.no-subscribers", false, ""},
		{"eks, a version on the first page", func(w tdWalk) *awsclient.ServiceClients { return &awsclient.ServiceClients{EKS: tdEKS{tdWalk: w}} },
			resource.Resource{ID: "c", Fields: map[string]string{"version": "1.24", "status": "ACTIVE"}}, awsclient.EnrichEKSVersionSupport, awsclient.CodeEKSVersionUnsupported, true, ""},
		{"eks, a version on no page read", func(w tdWalk) *awsclient.ServiceClients { return &awsclient.ServiceClients{EKS: tdEKS{tdWalk: w}} },
			resource.Resource{ID: "c", Fields: map[string]string{"version": "1.33", "status": "ACTIVE"}}, awsclient.EnrichEKSVersionSupport, awsclient.CodeEKSVersionUnsupported, false, "DescribeClusterVersions"},
		{"apigw, an open route on the first page", func(w tdWalk) *awsclient.ServiceClients {
			return &awsclient.ServiceClients{APIGatewayV2: tdAPIGateway{tdWalk: w}}
		},
			resource.Resource{ID: "a1", Fields: map[string]string{"protocol": "HTTP"}}, awsclient.EnrichAPIGatewayStage, awsclient.CodeAPIGWNoAuthorizer, true, "GetRoutes"},
		{"cf, a v2 delivery on the first page", func(w tdWalk) *awsclient.ServiceClients {
			return &awsclient.ServiceClients{Region: "us-east-1", CloudFront: tdDistributions{tdWalk: w}, CloudWatchLogs: tdLogs{tdWalk: w}}
		},
			resource.Resource{ID: "E1EXAMPLE", Fields: map[string]string{"arn": tdDistributionARN}}, awsclient.EnrichCloudFrontDistribution, awsclient.CodeCFLoggingOff, false, ""},
		{"waf, a distribution on the first page", func(w tdWalk) *awsclient.ServiceClients {
			return &awsclient.ServiceClients{Region: "us-east-1", WAFv2: &tqDevWAF{}, CloudFront: tdDistributions{tdWalk: w}}
		},
			acl, awsclient.EnrichWAFLogging, "waf.orphan", false, ""},
		{"asg, a launch configuration on the first page", func(w tdWalk) *awsclient.ServiceClients {
			return &awsclient.ServiceClients{Region: "us-east-1", AutoScaling: tdASG{tdWalk: w}, EC2: tdEC2{tdWalk: w}}
		},
			asg("lc-read"), awsclient.EnrichASGScalingActivities, "asg.launch-config.public-ip", true, ""},
		{"asg, a launch configuration on no page read", func(w tdWalk) *awsclient.ServiceClients {
			return &awsclient.ServiceClients{Region: "us-east-1", AutoScaling: tdASG{tdWalk: w}}
		},
			asg("lc-other"), awsclient.EnrichASGScalingActivities, "asg.launch-config.public-ip", false, "DescribeLaunchConfigurations"},
		{"asg, an image on the first page", func(w tdWalk) *awsclient.ServiceClients {
			return &awsclient.ServiceClients{Region: "us-east-1", AutoScaling: tdASG{tdWalk: w}, EC2: tdEC2{tdWalk: w}}
		},
			asg("lc-read"), awsclient.EnrichASGScalingActivities, "asg.launch-config.imdsv1", true, ""},
		{"ecr, a critical finding on the first page", func(w tdWalk) *awsclient.ServiceClients { return &awsclient.ServiceClients{ECR: tdECR{tdWalk: w}} },
			resource.Resource{ID: "app", Name: "app"}, awsclient.EnrichECRRepository, "ecr.vulnerabilities", true, "DescribeImageScanFindings"},
	}
}

// PerParentPageCap: "a verdict the pages read already decide stands, and one
// they leave open marks the signal". A page that fails is the same as a page
// past the cap.
func TestTlistDev_AVerdictOnAWalkThatStoppedShort(t *testing.T) {
	for _, tc := range tdCases() {
		for _, w := range []struct {
			name string
			walk tdWalk
			mark string
		}{
			{"a page refused", tdWalk{}, tc.mark},
			{"stopped at the page cap", tdWalk{endless: true}, "page limit"},
		} {
			t.Run(tc.name+"/"+w.name, func(t *testing.T) {
				res, _ := tc.enrich(t.Context(), tc.clients(w.walk), []resource.Resource{tc.row}, nil)
				if got := tqR2HasCode(res.Findings[tc.row.ID], tc.code); got != tc.raised {
					t.Errorf("%s raised = %v, want %v: %v", tc.code, got, tc.raised, res.Findings[tc.row.ID])
				}
				mark := res.TruncatedIDs[tc.row.ID]
				// The "+" on target_count reports a capped rule's walk, and an
				// open route decides the API whatever a capped walk left out.
				if tc.mark == "" || w.walk.endless && (tc.code == "eb-rule.target-issue" || tc.code == awsclient.CodeAPIGWNoAuthorizer) {
					w.mark = ""
				}
				if (w.mark == "") != (mark == "") || !strings.Contains(mark, w.mark) {
					t.Errorf("mark = %q, want one naming %q", mark, w.mark)
				}
			})
		}
	}
}

// A row's column holds the devices the walk proved, whatever the page after
// them answered.
func TestTlistDev_AnMFADeviceReadIsMFA(t *testing.T) {
	c := &awsclient.ServiceClients{Region: "us-east-1", IAM: tdIAM{keys: tdWalk{endless: true}, device: []iamtypes.MFADevice{{SerialNumber: aws.String("mfa")}}}}
	res, _ := awsclient.EnrichIAMUserMFA(t.Context(), c, []resource.Resource{{ID: "ops", Name: "ops"}}, nil)
	if got := res.FieldUpdates["ops"]["mfa"]; got != "true" {
		t.Errorf("mfa = %q, want true: a device was listed", got)
	}
	if slices.Contains(res.Marks["ops"]["MFA"], "ListMFADevices") {
		t.Error("the MFA check is marked, but the device read decides it")
	}
}

// An inline policy whose group is past the group walk's cap was never listed,
// which is what the error says; GetPolicy reads no inline policy.
func TestTlistDev_AnInlinePolicyPastTheCapNamesTheCap(t *testing.T) {
	store := session.NewPolicyStore()
	for range 2 {
		rows, err := awsclient.FetchIAMPoliciesByIDsFull(t.Context(), tdIAM{groups: tdWalk{endless: true}}, []string{"inline/devs/s3-read", "inline/ops/admin"}, store, "aws")
		if len(rows) != 1 || rows[0].ID != "inline/devs/s3-read" {
			t.Errorf("rows = %v, want the policy of the group that was listed", rows)
		}
		if err == nil || !strings.Contains(err.Error(), awsclient.CheckPageCap) || !strings.Contains(err.Error(), "inline/ops/admin") || strings.Contains(err.Error(), "GetPolicy") {
			t.Errorf("error = %v, want the page cap named for inline/ops/admin", err)
		}
	}
}

// A page of groups that fails keeps the groups listed before it.
func TestTlistDev_AFailedGroupPageKeepsTheGroupsRead(t *testing.T) {
	rows, err := awsclient.FetchIAMPoliciesByIDsFull(t.Context(), tdIAM{}, []string{"inline/devs/s3-read"}, session.NewPolicyStore(), "aws")
	if len(rows) != 1 {
		t.Errorf("rows = %v, want inline/devs/s3-read", rows)
	}
	if err == nil || !strings.Contains(err.Error(), "ListGroups") {
		t.Errorf("error = %v, want the refused ListGroups page", err)
	}
}

// tdFlagDropped names the walks whose completeness is left out on purpose.
var tdFlagDropped = map[string]string{
	"launchConfigurations": "the request names the one launch configuration",
	"checkEbTG":            "the request names the one load balancer",
	"dbcRDSSubnetGroup":    "the request names the one subnet group",
	"dbcDocDBSubnetGroup":  "the request names the one subnet group",
	"redisMemberCluster":   "the request names the one cluster",
	"redisSubnetGroup":     "the request names the one subnet group",
	"checkRedshiftSubnet":  "the request names the one subnet group",
	"efsAccessPointIDs":    "an access point not read resolves to no file system, so the pivot is a lower bound",
	"buildLocalPolicies":   "a policy past the cap resolves by GetPolicy",
	"FetchCallerIdentity":  "the first alias is the one shown",
}

// The completeness of a walk is read by whoever calls it: a caller that drops
// it takes the pages read for all of them.
func TestTlistDev_NoWalkDropsItsCompleteness(t *testing.T) {
	unused := map[string]bool{}
	for fn := range tdFlagDropped {
		unused[fn] = true
	}
	var walkers map[types.Object]bool
	t570EachFunc(t, func(pkg *packages.Package, path string, fn *ast.FuncDecl) {
		if walkers == nil {
			walkers = t571Walkers(pkg)
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			if !ok || len(as.Lhs) != 3 || len(as.Rhs) != 1 || !t571WalkCall(pkg.TypesInfo, walkers, as.Rhs[0]) {
				return true
			}
			if id, ok := as.Lhs[1].(*ast.Ident); !ok || id.Name != "_" {
				return true
			}
			if tdFlagDropped[fn.Name.Name] == "" {
				t.Errorf("%s drops the completeness of its walk", filepath.Base(path)+":"+fmt.Sprint(pkg.Fset.Position(as.Pos()).Line)+" "+fn.Name.Name)
			}
			delete(unused, fn.Name.Name)
			return true
		})
	})
	for fn := range unused {
		t.Errorf("%s is listed, but no walk in it drops its completeness", fn)
	}
}
