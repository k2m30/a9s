package unit_test

// tlist_fetchers_test.go — a list that needs one AWS call per item makes those
// calls side by side, and still answers as if they had been made in order.
//
// Every fetcher runs over fakes that page as the API documents and answer each
// call after a delay, in a synctest bubble, so the elapsed time is exact and
// costs no real time. The fakes have no request quota, which is the case the
// 2 s bound is for.

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	athenatypes "github.com/aws/aws-sdk-go-v2/service/athena/types"
	"github.com/aws/aws-sdk-go-v2/service/backup"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"
	cbtypes "github.com/aws/aws-sdk-go-v2/service/codebuild/types"
	"github.com/aws/aws-sdk-go-v2/service/codepipeline"
	cptypes "github.com/aws/aws-sdk-go-v2/service/codepipeline/types"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/efs"
	efstypes "github.com/aws/aws-sdk-go-v2/service/efs/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	eventbridgetypes "github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/mwaa"
	mwaatypes "github.com/aws/aws-sdk-go-v2/service/mwaa/types"
	"github.com/aws/aws-sdk-go-v2/service/opensearch"
	opensearchtypes "github.com/aws/aws-sdk-go-v2/service/opensearch/types"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/transfer"
	transfertypes "github.com/aws/aws-sdk-go-v2/service/transfer/types"
	"github.com/aws/smithy-go"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/session"
)

const (
	tlItems   = 50
	tlLatency = 150 * time.Millisecond
	tlFailed  = 17 // the item whose call is refused
)

// tlAPI is the AWS side of one test: how long a call takes, which one is
// refused, and which items got every answer they need.
type tlAPI struct {
	delay  func(item int) time.Duration // nil for tlLatency
	refuse string                       // the operation refused for item tlFailed

	mu       sync.Mutex
	answered map[int]bool
}

// wait is one call on the wire. The SDK wraps what ends it in an
// OperationError that names the operation.
func (a *tlAPI) wait(ctx context.Context, op string, d time.Duration) error {
	err := ctx.Err()
	if err == nil {
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-time.After(d):
			return nil
		}
	}
	return &smithy.OperationError{ServiceID: "AWS", OperationName: op, Err: err}
}

func (a *tlAPI) list(ctx context.Context, op string) error { return a.wait(ctx, op, tlLatency) }

// item is the call for the item id names by its last two digits.
func (a *tlAPI) item(ctx context.Context, op, id string) error {
	i := tlIndex(id)
	d := tlLatency
	if a.delay != nil {
		d = a.delay(i)
	}
	if err := a.wait(ctx, op, d); err != nil {
		return err
	}
	if a.refuse == op && i == tlFailed {
		return &smithy.OperationError{ServiceID: "AWS", OperationName: op, Err: &smithy.GenericAPIError{
			Code:    "AccessDeniedException",
			Message: "User: arn:aws:sts::123456789012:assumed-role/example-readonly/session is not authorized to perform: aws:" + op,
		}}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.answered == nil {
		a.answered = map[int]bool{}
	}
	a.answered[i] = true
	return nil
}

func tlIndex(id string) int {
	n, err := strconv.Atoi(id[len(id)-2:])
	if err != nil {
		panic("no item number in " + id)
	}
	return n
}

// tlPage is one page of n items as a token-paged list answers it.
func tlPage[T any](n int, token *string, size int32, item func(i int) T) ([]T, *string) {
	from := 0
	if token != nil {
		from, _ = strconv.Atoi(*token)
	}
	to := min(from+int(size), n)
	var page []T
	for i := from; i < to; i++ {
		page = append(page, item(i))
	}
	if to < n {
		return page, aws.String(strconv.Itoa(to))
	}
	return page, nil
}

func tlName(prefix string) func(int) string {
	return func(i int) string { return fmt.Sprintf("%s-%02d", prefix, i) }
}

var tlCreated = time.Date(2025, 3, 14, 9, 0, 0, 0, time.UTC)

type tlAthena struct {
	awsclient.AthenaAPI
	*tlAPI
}

func (f tlAthena) ListWorkGroups(ctx context.Context, in *athena.ListWorkGroupsInput, _ ...func(*athena.Options)) (*athena.ListWorkGroupsOutput, error) {
	if err := f.list(ctx, "ListWorkGroups"); err != nil {
		return nil, err
	}
	page, next := tlPage(tlItems, in.NextToken, aws.ToInt32(in.MaxResults), func(i int) athenatypes.WorkGroupSummary {
		return athenatypes.WorkGroupSummary{Name: aws.String(tlName("wg")(i)), State: athenatypes.WorkGroupStateEnabled, CreationTime: &tlCreated}
	})
	return &athena.ListWorkGroupsOutput{WorkGroups: page, NextToken: next}, nil
}

func (f tlAthena) GetWorkGroup(ctx context.Context, in *athena.GetWorkGroupInput, _ ...func(*athena.Options)) (*athena.GetWorkGroupOutput, error) {
	if err := f.item(ctx, "GetWorkGroup", *in.WorkGroup); err != nil {
		return nil, err
	}
	return &athena.GetWorkGroupOutput{WorkGroup: &athenatypes.WorkGroup{Name: in.WorkGroup, Configuration: &athenatypes.WorkGroupConfiguration{
		ResultConfiguration: &athenatypes.ResultConfiguration{OutputLocation: aws.String("s3://query-results/" + *in.WorkGroup)},
	}}}, nil
}

type tlBackup struct {
	awsclient.BackupAPI
	*tlAPI
}

func (f tlBackup) DescribeRegionSettings(ctx context.Context, _ *backup.DescribeRegionSettingsInput, _ ...func(*backup.Options)) (*backup.DescribeRegionSettingsOutput, error) {
	if err := f.list(ctx, "DescribeRegionSettings"); err != nil {
		return nil, err
	}
	return &backup.DescribeRegionSettingsOutput{ResourceTypeOptInPreference: map[string]bool{"EFS": true, "DynamoDB": true}}, nil
}

func (f tlBackup) ListBackupPlans(ctx context.Context, in *backup.ListBackupPlansInput, _ ...func(*backup.Options)) (*backup.ListBackupPlansOutput, error) {
	if err := f.list(ctx, "ListBackupPlans"); err != nil {
		return nil, err
	}
	page, next := tlPage(tlItems, in.NextToken, aws.ToInt32(in.MaxResults), func(i int) backuptypes.BackupPlansListMember {
		return backuptypes.BackupPlansListMember{BackupPlanId: aws.String(tlName("plan")(i)), BackupPlanName: aws.String(tlName("nightly")(i)), CreationDate: &tlCreated}
	})
	return &backup.ListBackupPlansOutput{BackupPlansList: page, NextToken: next}, nil
}

func (f tlBackup) ListBackupSelections(ctx context.Context, in *backup.ListBackupSelectionsInput, _ ...func(*backup.Options)) (*backup.ListBackupSelectionsOutput, error) {
	if err := f.list(ctx, "ListBackupSelections"); err != nil {
		return nil, err
	}
	return &backup.ListBackupSelectionsOutput{BackupSelectionsList: []backuptypes.BackupSelectionsListMember{
		{BackupPlanId: in.BackupPlanId, SelectionId: aws.String("selection-of-" + *in.BackupPlanId), SelectionName: aws.String("tables")},
	}}, nil
}

func (f tlBackup) GetBackupSelection(ctx context.Context, in *backup.GetBackupSelectionInput, _ ...func(*backup.Options)) (*backup.GetBackupSelectionOutput, error) {
	if err := f.item(ctx, "GetBackupSelection", *in.BackupPlanId); err != nil {
		return nil, err
	}
	return &backup.GetBackupSelectionOutput{BackupPlanId: in.BackupPlanId, SelectionId: in.SelectionId, BackupSelection: &backuptypes.BackupSelection{
		SelectionName: aws.String("tables"),
		IamRoleArn:    aws.String("arn:aws:iam::123456789012:role/backup"),
		Resources:     []string{"arn:aws:dynamodb:us-east-1:123456789012:table/orders"},
	}}, nil
}

type tlDynamoDB struct {
	awsclient.DynamoDBAPI
	*tlAPI
}

func (f tlDynamoDB) ListTables(ctx context.Context, in *dynamodb.ListTablesInput, _ ...func(*dynamodb.Options)) (*dynamodb.ListTablesOutput, error) {
	if err := f.list(ctx, "ListTables"); err != nil {
		return nil, err
	}
	page, _ := tlPage(tlItems, nil, aws.ToInt32(in.Limit), tlName("table"))
	return &dynamodb.ListTablesOutput{TableNames: page}, nil
}

func (f tlDynamoDB) DescribeTable(ctx context.Context, in *dynamodb.DescribeTableInput, _ ...func(*dynamodb.Options)) (*dynamodb.DescribeTableOutput, error) {
	if err := f.item(ctx, "DescribeTable", *in.TableName); err != nil {
		return nil, err
	}
	return &dynamodb.DescribeTableOutput{Table: &ddbtypes.TableDescription{
		TableName: in.TableName, TableStatus: ddbtypes.TableStatusActive,
		TableArn: aws.String("arn:aws:dynamodb:us-east-1:123456789012:table/" + *in.TableName),
	}}, nil
}

const tlStreamARN = "arn:aws:kinesis:us-east-1:123456789012:stream/orders"

// Every tenth table streams to tlStreamARN.
func (f tlDynamoDB) DescribeKinesisStreamingDestination(ctx context.Context, in *dynamodb.DescribeKinesisStreamingDestinationInput, _ ...func(*dynamodb.Options)) (*dynamodb.DescribeKinesisStreamingDestinationOutput, error) {
	if err := f.item(ctx, "DescribeKinesisStreamingDestination", *in.TableName); err != nil {
		return nil, err
	}
	out := &dynamodb.DescribeKinesisStreamingDestinationOutput{TableName: in.TableName}
	if tlIndex(*in.TableName)%10 == 0 {
		out.KinesisDataStreamDestinations = []ddbtypes.KinesisDataStreamDestination{{StreamArn: aws.String(tlStreamARN), DestinationStatus: ddbtypes.DestinationStatusActive}}
	}
	return out, nil
}

type tlECS struct {
	awsclient.ECSAPI
	*tlAPI
}

const tlClusterARN = "arn:aws:ecs:us-east-1:123456789012:cluster/shop"

func (f tlECS) ListClusters(ctx context.Context, _ *ecs.ListClustersInput, _ ...func(*ecs.Options)) (*ecs.ListClustersOutput, error) {
	if err := f.list(ctx, "ListClusters"); err != nil {
		return nil, err
	}
	return &ecs.ListClustersOutput{ClusterArns: []string{tlClusterARN}}, nil
}

// All tasks are stopped ones: DesiredStatus filters, and defaults to RUNNING.
func (f tlECS) ListTasks(ctx context.Context, in *ecs.ListTasksInput, _ ...func(*ecs.Options)) (*ecs.ListTasksOutput, error) {
	if err := f.list(ctx, "ListTasks"); err != nil {
		return nil, err
	}
	if in.DesiredStatus != ecstypes.DesiredStatusStopped {
		return &ecs.ListTasksOutput{}, nil
	}
	page, next := tlPage(tlItems, in.NextToken, cmp.Or(aws.ToInt32(in.MaxResults), 100), func(i int) string {
		return "arn:aws:ecs:us-east-1:123456789012:task/shop/" + tlTaskID(i)
	})
	return &ecs.ListTasksOutput{TaskArns: page, NextToken: next}, nil
}

func tlTaskID(i int) string { return fmt.Sprintf("%030d%02d", 7, i) }

// Each task runs its own task definition, and stopped because its essential
// container did; which of its two containers that is, the definition says.
func (f tlECS) DescribeTasks(ctx context.Context, in *ecs.DescribeTasksInput, _ ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error) {
	if err := f.list(ctx, "DescribeTasks"); err != nil {
		return nil, err
	}
	out := &ecs.DescribeTasksOutput{}
	for _, arn := range in.Tasks {
		out.Tasks = append(out.Tasks, ecstypes.Task{
			TaskArn: aws.String(arn), ClusterArn: aws.String(tlClusterARN),
			TaskDefinitionArn: aws.String("arn:aws:ecs:us-east-1:123456789012:task-definition/web:" + arn[len(arn)-2:]),
			LastStatus:        aws.String("STOPPED"), DesiredStatus: aws.String("STOPPED"),
			StopCode: ecstypes.TaskStopCodeEssentialContainerExited,
			Containers: []ecstypes.Container{
				{Name: aws.String("app"), ExitCode: aws.Int32(1)},
				{Name: aws.String("sidecar"), ExitCode: aws.Int32(0)},
			},
		})
	}
	return out, nil
}

func (f tlECS) DescribeTaskDefinition(ctx context.Context, in *ecs.DescribeTaskDefinitionInput, _ ...func(*ecs.Options)) (*ecs.DescribeTaskDefinitionOutput, error) {
	if err := f.item(ctx, "DescribeTaskDefinition", *in.TaskDefinition); err != nil {
		return nil, err
	}
	return &ecs.DescribeTaskDefinitionOutput{TaskDefinition: &ecstypes.TaskDefinition{
		TaskDefinitionArn: in.TaskDefinition,
		TaskRoleArn:       aws.String("arn:aws:iam::123456789012:role/web"),
		ContainerDefinitions: []ecstypes.ContainerDefinition{
			{Name: aws.String("app"), Essential: aws.Bool(true)},
			{Name: aws.String("sidecar"), Essential: aws.Bool(false)},
		},
	}}, nil
}

type tlEFS struct {
	awsclient.EFSAPI
	*tlAPI
}

func (f tlEFS) DescribeFileSystems(ctx context.Context, in *efs.DescribeFileSystemsInput, _ ...func(*efs.Options)) (*efs.DescribeFileSystemsOutput, error) {
	if err := f.list(ctx, "DescribeFileSystems"); err != nil {
		return nil, err
	}
	page, next := tlPage(tlItems, in.Marker, aws.ToInt32(in.MaxItems), func(i int) efstypes.FileSystemDescription {
		return efstypes.FileSystemDescription{FileSystemId: aws.String(tlName("fs")(i)), LifeCycleState: efstypes.LifeCycleStateAvailable, NumberOfMountTargets: 2, Encrypted: aws.Bool(true)}
	})
	return &efs.DescribeFileSystemsOutput{FileSystems: page, NextMarker: next}, nil
}

func (f tlEFS) DescribeAccessPoints(ctx context.Context, in *efs.DescribeAccessPointsInput, _ ...func(*efs.Options)) (*efs.DescribeAccessPointsOutput, error) {
	if err := f.item(ctx, "DescribeAccessPoints", *in.FileSystemId); err != nil {
		return nil, err
	}
	return &efs.DescribeAccessPointsOutput{AccessPoints: []efstypes.AccessPointDescription{{AccessPointId: aws.String("fsap-of-" + *in.FileSystemId), FileSystemId: in.FileSystemId}}}, nil
}

type tlEKS struct {
	awsclient.EKSAPI
	*tlAPI
}

func (f tlEKS) ListClusters(ctx context.Context, in *eks.ListClustersInput, _ ...func(*eks.Options)) (*eks.ListClustersOutput, error) {
	if err := f.list(ctx, "ListClusters"); err != nil {
		return nil, err
	}
	page, next := tlPage(tlItems, in.NextToken, aws.ToInt32(in.MaxResults), tlName("cluster"))
	return &eks.ListClustersOutput{Clusters: page, NextToken: next}, nil
}

func (f tlEKS) DescribeCluster(ctx context.Context, in *eks.DescribeClusterInput, _ ...func(*eks.Options)) (*eks.DescribeClusterOutput, error) {
	if err := f.item(ctx, "DescribeCluster", *in.Name); err != nil {
		return nil, err
	}
	return &eks.DescribeClusterOutput{Cluster: &ekstypes.Cluster{Name: in.Name, Status: ekstypes.ClusterStatusActive, Version: aws.String("1.33")}}, nil
}

type tlEventBridge struct {
	awsclient.EventBridgeAPI
	*tlAPI
}

func (f tlEventBridge) ListEventBuses(ctx context.Context, in *eventbridge.ListEventBusesInput, _ ...func(*eventbridge.Options)) (*eventbridge.ListEventBusesOutput, error) {
	if err := f.list(ctx, "ListEventBuses"); err != nil {
		return nil, err
	}
	page, next := tlPage(tlItems, in.NextToken, aws.ToInt32(in.Limit), func(i int) eventbridgetypes.EventBus {
		return eventbridgetypes.EventBus{Name: aws.String(tlName("bus")(i))}
	})
	return &eventbridge.ListEventBusesOutput{EventBuses: page, NextToken: next}, nil
}

func (f tlEventBridge) ListRules(ctx context.Context, in *eventbridge.ListRulesInput, _ ...func(*eventbridge.Options)) (*eventbridge.ListRulesOutput, error) {
	if err := f.item(ctx, "ListRules", *in.EventBusName); err != nil {
		return nil, err
	}
	return &eventbridge.ListRulesOutput{Rules: []eventbridgetypes.Rule{{Name: aws.String("rule"), EventBusName: in.EventBusName, State: eventbridgetypes.RuleStateEnabled}}}, nil
}

type tlIAM struct {
	awsclient.IAMAPI
	*tlAPI
}

func (f tlIAM) GetRole(ctx context.Context, in *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
	if err := f.item(ctx, "GetRole", *in.RoleName); err != nil {
		return nil, err
	}
	return &iam.GetRoleOutput{Role: &iamtypes.Role{RoleName: in.RoleName, Path: aws.String("/"), Arn: aws.String("arn:aws:iam::123456789012:role/" + *in.RoleName), CreateDate: &tlCreated}}, nil
}

func (f tlIAM) ListPolicies(ctx context.Context, _ *iam.ListPoliciesInput, _ ...func(*iam.Options)) (*iam.ListPoliciesOutput, error) {
	if err := f.list(ctx, "ListPolicies"); err != nil {
		return nil, err
	}
	return &iam.ListPoliciesOutput{}, nil
}

func (f tlIAM) ListGroups(ctx context.Context, _ *iam.ListGroupsInput, _ ...func(*iam.Options)) (*iam.ListGroupsOutput, error) {
	if err := f.list(ctx, "ListGroups"); err != nil {
		return nil, err
	}
	return &iam.ListGroupsOutput{}, nil
}

func (f tlIAM) GetPolicy(ctx context.Context, in *iam.GetPolicyInput, _ ...func(*iam.Options)) (*iam.GetPolicyOutput, error) {
	if err := f.item(ctx, "GetPolicy", *in.PolicyArn); err != nil {
		return nil, err
	}
	return &iam.GetPolicyOutput{Policy: &iamtypes.Policy{Arn: in.PolicyArn, PolicyName: aws.String((*in.PolicyArn)[strings.LastIndex(*in.PolicyArn, "/")+1:]), AttachmentCount: aws.Int32(1), IsAttachable: true}}, nil
}

func (f tlIAM) ListAttachedRolePolicies(ctx context.Context, _ *iam.ListAttachedRolePoliciesInput, _ ...func(*iam.Options)) (*iam.ListAttachedRolePoliciesOutput, error) {
	if err := f.list(ctx, "ListAttachedRolePolicies"); err != nil {
		return nil, err
	}
	return &iam.ListAttachedRolePoliciesOutput{}, nil
}

func (f tlIAM) ListRolePolicies(ctx context.Context, _ *iam.ListRolePoliciesInput, _ ...func(*iam.Options)) (*iam.ListRolePoliciesOutput, error) {
	if err := f.list(ctx, "ListRolePolicies"); err != nil {
		return nil, err
	}
	page, _ := tlPage(tlItems, nil, 100, tlName("inline"))
	return &iam.ListRolePoliciesOutput{PolicyNames: page}, nil
}

// Every inline policy makes its role an administrator.
func (f tlIAM) GetRolePolicy(ctx context.Context, in *iam.GetRolePolicyInput, _ ...func(*iam.Options)) (*iam.GetRolePolicyOutput, error) {
	if err := f.item(ctx, "GetRolePolicy", *in.PolicyName); err != nil {
		return nil, err
	}
	return &iam.GetRolePolicyOutput{RoleName: in.RoleName, PolicyName: in.PolicyName, PolicyDocument: aws.String(
		"%7B%22Version%22%3A%222012-10-17%22%2C%22Statement%22%3A%5B%7B%22Effect%22%3A%22Allow%22%2C%22Action%22%3A%22%2A%22%2C%22Resource%22%3A%22%2A%22%7D%5D%7D")}, nil
}

type tlKMS struct {
	awsclient.KMSAPI
	*tlAPI
}

func tlKeyID(i int) string { return fmt.Sprintf("1234abcd-12ab-34cd-56ef-1234567890%02d", i) }

func (f tlKMS) ListKeys(ctx context.Context, in *kms.ListKeysInput, _ ...func(*kms.Options)) (*kms.ListKeysOutput, error) {
	if err := f.list(ctx, "ListKeys"); err != nil {
		return nil, err
	}
	page, next := tlPage(tlItems, in.Marker, aws.ToInt32(in.Limit), func(i int) kmstypes.KeyListEntry {
		return kmstypes.KeyListEntry{KeyId: aws.String(tlKeyID(i)), KeyArn: aws.String("arn:aws:kms:us-east-1:123456789012:key/" + tlKeyID(i))}
	})
	return &kms.ListKeysOutput{Keys: page, NextMarker: next, Truncated: next != nil}, nil
}

func (f tlKMS) ListAliases(ctx context.Context, _ *kms.ListAliasesInput, _ ...func(*kms.Options)) (*kms.ListAliasesOutput, error) {
	if err := f.list(ctx, "ListAliases"); err != nil {
		return nil, err
	}
	return &kms.ListAliasesOutput{}, nil
}

func (f tlKMS) DescribeKey(ctx context.Context, in *kms.DescribeKeyInput, _ ...func(*kms.Options)) (*kms.DescribeKeyOutput, error) {
	if err := f.item(ctx, "DescribeKey", *in.KeyId); err != nil {
		return nil, err
	}
	return &kms.DescribeKeyOutput{KeyMetadata: &kmstypes.KeyMetadata{
		KeyId: in.KeyId, Arn: aws.String("arn:aws:kms:us-east-1:123456789012:key/" + *in.KeyId),
		KeyManager: kmstypes.KeyManagerTypeCustomer, KeyState: kmstypes.KeyStateEnabled, Enabled: true,
		KeySpec: kmstypes.KeySpecSymmetricDefault, KeyUsage: kmstypes.KeyUsageTypeEncryptDecrypt, Origin: kmstypes.OriginTypeAwsKms,
	}}, nil
}

type tlEC2 struct {
	awsclient.EC2API
	*tlAPI
}

func (f tlEC2) DescribeLaunchTemplates(ctx context.Context, in *ec2.DescribeLaunchTemplatesInput, _ ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplatesOutput, error) {
	if err := f.list(ctx, "DescribeLaunchTemplates"); err != nil {
		return nil, err
	}
	page, next := tlPage(tlItems, in.NextToken, aws.ToInt32(in.MaxResults), func(i int) ec2types.LaunchTemplate {
		return ec2types.LaunchTemplate{LaunchTemplateId: aws.String(tlName("lt")(i)), LaunchTemplateName: aws.String(tlName("web")(i)), DefaultVersionNumber: aws.Int64(1), LatestVersionNumber: aws.Int64(1), CreateTime: &tlCreated}
	})
	return &ec2.DescribeLaunchTemplatesOutput{LaunchTemplates: page, NextToken: next}, nil
}

func (f tlEC2) DescribeLaunchTemplateVersions(ctx context.Context, in *ec2.DescribeLaunchTemplateVersionsInput, _ ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplateVersionsOutput, error) {
	if err := f.item(ctx, "DescribeLaunchTemplateVersions", *in.LaunchTemplateId); err != nil {
		return nil, err
	}
	return &ec2.DescribeLaunchTemplateVersionsOutput{LaunchTemplateVersions: []ec2types.LaunchTemplateVersion{{
		LaunchTemplateId: in.LaunchTemplateId, VersionNumber: aws.Int64(1), DefaultVersion: aws.Bool(true),
		LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{InstanceType: ec2types.InstanceTypeT3Micro},
	}}}, nil
}

type tlMWAA struct{ *tlAPI }

// "MaxResults ... Valid Range: Minimum value of 1. Maximum value of 25."
func (f tlMWAA) ListEnvironments(ctx context.Context, in *mwaa.ListEnvironmentsInput, _ ...func(*mwaa.Options)) (*mwaa.ListEnvironmentsOutput, error) {
	if err := f.list(ctx, "ListEnvironments"); err != nil {
		return nil, err
	}
	if n := aws.ToInt32(in.MaxResults); n < 1 || n > 25 {
		return nil, &smithy.GenericAPIError{Code: "ValidationException", Message: "MaxResults out of range"}
	}
	page, next := tlPage(tlItems, in.NextToken, *in.MaxResults, tlName("env"))
	return &mwaa.ListEnvironmentsOutput{Environments: page, NextToken: next}, nil
}

func (f tlMWAA) GetEnvironment(ctx context.Context, in *mwaa.GetEnvironmentInput, _ ...func(*mwaa.Options)) (*mwaa.GetEnvironmentOutput, error) {
	if err := f.item(ctx, "GetEnvironment", *in.Name); err != nil {
		return nil, err
	}
	return &mwaa.GetEnvironmentOutput{Environment: &mwaatypes.Environment{Name: in.Name, Status: mwaatypes.EnvironmentStatusAvailable}}, nil
}

type tlOpenSearch struct {
	awsclient.OpenSearchAPI
	*tlAPI
}

func (f tlOpenSearch) ListDomainNames(ctx context.Context, _ *opensearch.ListDomainNamesInput, _ ...func(*opensearch.Options)) (*opensearch.ListDomainNamesOutput, error) {
	if err := f.list(ctx, "ListDomainNames"); err != nil {
		return nil, err
	}
	page, _ := tlPage(tlItems, nil, tlItems, func(i int) opensearchtypes.DomainInfo {
		return opensearchtypes.DomainInfo{DomainName: aws.String(tlName("search")(i))}
	})
	return &opensearch.ListDomainNamesOutput{DomainNames: page}, nil
}

// One request is answered or refused as a whole. a9s asks for 5 domains at a
// time; a larger request is refused here.
func (f tlOpenSearch) DescribeDomains(ctx context.Context, in *opensearch.DescribeDomainsInput, _ ...func(*opensearch.Options)) (*opensearch.DescribeDomainsOutput, error) {
	if len(in.DomainNames) > 5 {
		return nil, &smithy.GenericAPIError{Code: "ValidationException", Message: "too many domain names"}
	}
	asked := in.DomainNames[0]
	for _, name := range in.DomainNames {
		if tlIndex(name) == tlFailed {
			asked = name
		}
	}
	if err := f.item(ctx, "DescribeDomains", asked); err != nil {
		return nil, err
	}
	out := &opensearch.DescribeDomainsOutput{}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, name := range in.DomainNames {
		f.answered[tlIndex(name)] = true
		out.DomainStatusList = append(out.DomainStatusList, opensearchtypes.DomainStatus{DomainName: aws.String(name), DomainId: aws.String("123456789012/" + name), ARN: aws.String("arn:aws:es:us-east-1:123456789012:domain/" + name), ClusterConfig: &opensearchtypes.ClusterConfig{}})
	}
	return out, nil
}

type tlRoute53 struct {
	awsclient.Route53API
	*tlAPI
}

func (f tlRoute53) ListHostedZones(ctx context.Context, in *route53.ListHostedZonesInput, _ ...func(*route53.Options)) (*route53.ListHostedZonesOutput, error) {
	if err := f.list(ctx, "ListHostedZones"); err != nil {
		return nil, err
	}
	page, next := tlPage(tlItems, in.Marker, aws.ToInt32(in.MaxItems), func(i int) r53types.HostedZone {
		return r53types.HostedZone{Id: aws.String(tlName("/hostedzone/Z0EXAMPLE")(i)), Name: aws.String(tlName("zone")(i) + ".example.com."), ResourceRecordSetCount: aws.Int64(3), Config: &r53types.HostedZoneConfig{}}
	})
	return &route53.ListHostedZonesOutput{HostedZones: page, NextMarker: next, IsTruncated: next != nil}, nil
}

func (f tlRoute53) ListResourceRecordSets(ctx context.Context, in *route53.ListResourceRecordSetsInput, _ ...func(*route53.Options)) (*route53.ListResourceRecordSetsOutput, error) {
	if err := f.item(ctx, "ListResourceRecordSets", *in.HostedZoneId); err != nil {
		return nil, err
	}
	return &route53.ListResourceRecordSetsOutput{ResourceRecordSets: []r53types.ResourceRecordSet{{
		Name: aws.String("www.example.com."), Type: r53types.RRTypeA,
		AliasTarget: &r53types.AliasTarget{DNSName: aws.String("web-1234567890.us-east-1.elb.amazonaws.com."), HostedZoneId: aws.String("Z35SXDOTRQ7X7K")},
	}}}, nil
}

type tlS3 struct {
	awsclient.S3API
	*tlAPI
}

func (f tlS3) ListBuckets(ctx context.Context, in *s3.ListBucketsInput, _ ...func(*s3.Options)) (*s3.ListBucketsOutput, error) {
	if err := f.list(ctx, "ListBuckets"); err != nil {
		return nil, err
	}
	page, next := tlPage(tlItems, in.ContinuationToken, aws.ToInt32(in.MaxBuckets), func(i int) s3types.Bucket {
		return s3types.Bucket{Name: aws.String(tlName("bucket")(i)), CreationDate: &tlCreated, BucketRegion: aws.String("us-east-1")}
	})
	return &s3.ListBucketsOutput{Buckets: page, ContinuationToken: next}, nil
}

func (f tlS3) GetBucketNotificationConfiguration(ctx context.Context, in *s3.GetBucketNotificationConfigurationInput, _ ...func(*s3.Options)) (*s3.GetBucketNotificationConfigurationOutput, error) {
	if err := f.item(ctx, "GetBucketNotificationConfiguration", *in.Bucket); err != nil {
		return nil, err
	}
	return &s3.GetBucketNotificationConfigurationOutput{QueueConfigurations: []s3types.QueueConfiguration{{QueueArn: aws.String("arn:aws:sqs:us-east-1:123456789012:uploads"), Events: []s3types.Event{s3types.EventS3ObjectCreated}}}}, nil
}

type tlSQS struct{ *tlAPI }

func (f tlSQS) ListQueues(ctx context.Context, in *sqs.ListQueuesInput, _ ...func(*sqs.Options)) (*sqs.ListQueuesOutput, error) {
	if err := f.list(ctx, "ListQueues"); err != nil {
		return nil, err
	}
	page, next := tlPage(tlItems, in.NextToken, aws.ToInt32(in.MaxResults), func(i int) string {
		return "https://sqs.us-east-1.amazonaws.com/123456789012/" + tlName("queue")(i)
	})
	return &sqs.ListQueuesOutput{QueueUrls: page, NextToken: next}, nil
}

func (f tlSQS) GetQueueAttributes(ctx context.Context, in *sqs.GetQueueAttributesInput, _ ...func(*sqs.Options)) (*sqs.GetQueueAttributesOutput, error) {
	if err := f.item(ctx, "GetQueueAttributes", *in.QueueUrl); err != nil {
		return nil, err
	}
	return &sqs.GetQueueAttributesOutput{Attributes: map[string]string{"QueueArn": "arn:aws:sqs:us-east-1:123456789012:" + tlName("queue")(tlIndex(*in.QueueUrl)), "ApproximateNumberOfMessages": "0"}}, nil
}

type tlTransfer struct {
	awsclient.TransferAPI
	*tlAPI
}

const tlServerID = "s-01234567890abcdef"

func (f tlTransfer) ListServers(ctx context.Context, in *transfer.ListServersInput, _ ...func(*transfer.Options)) (*transfer.ListServersOutput, error) {
	if err := f.list(ctx, "ListServers"); err != nil {
		return nil, err
	}
	page, next := tlPage(tlItems, in.NextToken, aws.ToInt32(in.MaxResults), func(i int) transfertypes.ListedServer {
		return transfertypes.ListedServer{ServerId: aws.String(tlName("s")(i)), Arn: aws.String("arn:aws:transfer:us-east-1:123456789012:server/" + tlName("s")(i)), State: transfertypes.StateOnline}
	})
	return &transfer.ListServersOutput{Servers: page, NextToken: next}, nil
}

func (f tlTransfer) DescribeServer(ctx context.Context, in *transfer.DescribeServerInput, _ ...func(*transfer.Options)) (*transfer.DescribeServerOutput, error) {
	if err := f.item(ctx, "DescribeServer", *in.ServerId); err != nil {
		return nil, err
	}
	return &transfer.DescribeServerOutput{Server: &transfertypes.DescribedServer{ServerId: in.ServerId, Arn: aws.String("arn:aws:transfer:us-east-1:123456789012:server/" + *in.ServerId), State: transfertypes.StateOnline, LoggingRole: aws.String("arn:aws:iam::123456789012:role/transfer-logs")}}, nil
}

func (f tlTransfer) ListAgreements(ctx context.Context, in *transfer.ListAgreementsInput, _ ...func(*transfer.Options)) (*transfer.ListAgreementsOutput, error) {
	if err := f.list(ctx, "ListAgreements"); err != nil {
		return nil, err
	}
	page, next := tlPage(tlItems, in.NextToken, aws.ToInt32(in.MaxResults), func(i int) transfertypes.ListedAgreement {
		return transfertypes.ListedAgreement{AgreementId: aws.String(tlName("a")(i)), ServerId: in.ServerId, Status: transfertypes.AgreementStatusTypeActive}
	})
	return &transfer.ListAgreementsOutput{Agreements: page, NextToken: next}, nil
}

func (f tlTransfer) DescribeAgreement(ctx context.Context, in *transfer.DescribeAgreementInput, _ ...func(*transfer.Options)) (*transfer.DescribeAgreementOutput, error) {
	if err := f.item(ctx, "DescribeAgreement", *in.AgreementId); err != nil {
		return nil, err
	}
	return &transfer.DescribeAgreementOutput{Agreement: &transfertypes.DescribedAgreement{Arn: aws.String("arn:aws:transfer:us-east-1:123456789012:agreement/" + *in.AgreementId), AgreementId: in.AgreementId, ServerId: in.ServerId, Status: transfertypes.AgreementStatusTypeActive}}, nil
}

// tlCase is one fetcher that reads per item.
type tlCase struct {
	name string
	set  func(c *awsclient.ServiceClients, a *tlAPI)
	read func(ctx context.Context, c *awsclient.ServiceClients, token string) (rows []resource.Resource, next string, err error)
	// id is item i's row ID; example, the name a failure gives it when that
	// is another one.
	id, example func(i int) string
	op          string // the per-item operation
	label       string // how the error names it; "" where a failed read is no error
	page        int    // items on one page
	together    int    // items one call answers for
	before      int    // calls made before the per-item ones
	perItem     int    // calls made one after another for one item
	// known reports whether the row shows what only its own call answers.
	known func(r resource.Resource) bool
	// drops says an item without an answer has no row, only the error.
	drops bool
}

func tlDescribed(r resource.Resource) bool { return r.Fields[awsclient.DegradedFindingField] == "" }

func tlHolds(field string) func(resource.Resource) bool {
	return func(r resource.Resource) bool { return r.Fields[field] != "" }
}

func tlList(short string) func(context.Context, *awsclient.ServiceClients, string) ([]resource.Resource, string, error) {
	return func(ctx context.Context, c *awsclient.ServiceClients, token string) ([]resource.Resource, string, error) {
		return tlResult(resource.GetPaginatedFetcher(short)(ctx, c, token))
	}
}

func tlChild(short string, parent resource.ParentContext) func(context.Context, *awsclient.ServiceClients, string) ([]resource.Resource, string, error) {
	return func(ctx context.Context, c *awsclient.ServiceClients, token string) ([]resource.Resource, string, error) {
		return tlResult(resource.GetPaginatedChildFetcher(short)(ctx, c, parent, token))
	}
}

func tlResult(res resource.FetchResult, err error) ([]resource.Resource, string, error) {
	next := ""
	if res.Pagination != nil {
		next = res.Pagination.NextToken
	}
	return res.Resources, next, err
}

func tlByIDs(short string, id func(int) string) func(context.Context, *awsclient.ServiceClients, string) ([]resource.Resource, string, error) {
	return func(ctx context.Context, c *awsclient.ServiceClients, _ string) ([]resource.Resource, string, error) {
		ids, _ := tlPage(tlItems, nil, tlItems, id)
		rows, err := resource.GetFetchByIDs(short)(ctx, c, ids)
		return rows, "", err
	}
}

func tlCases() []tlCase {
	policyARN := tlName("arn:aws:iam::aws:policy/Managed")
	setIAM := func(c *awsclient.ServiceClients, a *tlAPI) { c.IAM = tlIAM{tlAPI: a} }
	setECS := func(c *awsclient.ServiceClients, a *tlAPI) { c.ECS = tlECS{tlAPI: a} }
	setKMS := func(c *awsclient.ServiceClients, a *tlAPI) { c.KMS = tlKMS{tlAPI: a} }
	setTransfer := func(c *awsclient.ServiceClients, a *tlAPI) { c.Transfer = tlTransfer{tlAPI: a} }
	cases := []tlCase{
		{name: "athena", set: func(c *awsclient.ServiceClients, a *tlAPI) { c.Athena = tlAthena{tlAPI: a} },
			read: tlList("athena"), id: tlName("wg"), op: "GetWorkGroup", label: "athena: GetWorkGroup", known: tlHolds("result_output_location")},
		{name: "backup", set: func(c *awsclient.ServiceClients, a *tlAPI) { c.Backup = tlBackup{tlAPI: a} },
			read: tlList("backup"), id: tlName("plan"), op: "GetBackupSelection", before: 2, perItem: 2, known: tlSelectionsKnown},
		{name: "ddb", set: func(c *awsclient.ServiceClients, a *tlAPI) { c.DynamoDB = tlDynamoDB{tlAPI: a} },
			read: tlList("ddb"), id: tlName("table"), op: "DescribeTable", label: "ddb: DescribeTable", known: tlDescribed},
		{name: "eb-rule", set: func(c *awsclient.ServiceClients, a *tlAPI) { c.EventBridge = tlEventBridge{tlAPI: a} },
			read: tlList("eb-rule"), id: func(i int) string { return tlName("bus")(i) + "/rule" }, example: tlName("bus"), op: "ListRules", label: "eb-rule: ListRules", drops: true},
		{name: "ecs-task", set: setECS, before: 4,
			read: tlList("ecs-task"), id: tlTaskID, op: "DescribeTaskDefinition", label: "ecs-task: DescribeTaskDefinition", known: tlHolds("task_role")},
		{name: "ecs_tasks", set: setECS, before: 3,
			read: tlChild("ecs_tasks", resource.ParentContext{"cluster": tlClusterARN, "service_name": "web"}), id: tlTaskID,
			op: "DescribeTaskDefinition", label: "ecs_tasks: DescribeTaskDefinition", known: func(r resource.Resource) bool { return r.Fields["uninspected"] == "" }},
		{name: "efs", set: func(c *awsclient.ServiceClients, a *tlAPI) { c.EFS = tlEFS{tlAPI: a} },
			read: tlList("efs"), id: tlName("fs"), op: "DescribeAccessPoints", label: "efs: DescribeAccessPoints", known: tlHolds("access_point_ids")},
		{name: "eks", set: func(c *awsclient.ServiceClients, a *tlAPI) { c.EKS = tlEKS{tlAPI: a} },
			read: tlList("eks"), id: tlName("cluster"), op: "DescribeCluster", label: "eks: DescribeCluster", known: tlDescribed},
		{name: "kms", set: setKMS, before: 2,
			read: tlList("kms"), id: tlKeyID, op: "DescribeKey", label: "kms: DescribeKey", known: tlDescribed},
		{name: "kms by ID", set: setKMS,
			read: tlByIDs("kms", tlKeyID), id: tlKeyID, op: "DescribeKey", label: "kms FetchByIDs", known: tlDescribed},
		{name: "lt", set: func(c *awsclient.ServiceClients, a *tlAPI) { c.EC2 = tlEC2{tlAPI: a} },
			read: tlList("lt"), id: tlName("lt"), op: "DescribeLaunchTemplateVersions", label: "lt: DescribeLaunchTemplateVersions", known: tlDescribed},
		{name: "mwaa", set: func(c *awsclient.ServiceClients, a *tlAPI) { c.MWAA = tlMWAA{a} }, page: 25,
			read: tlList("mwaa"), id: tlName("env"), op: "GetEnvironment", label: "mwaa-fetch: GetEnvironment", known: tlDescribed},
		{name: "opensearch", set: func(c *awsclient.ServiceClients, a *tlAPI) { c.OpenSearch = tlOpenSearch{tlAPI: a} }, together: 5,
			read: tlList("opensearch"), id: tlName("search"), op: "DescribeDomains", label: "opensearch: DescribeDomains", known: tlDescribed},
		{name: "policy by ID", set: setIAM, before: 2,
			read: tlByIDs("policy", policyARN), id: policyARN, op: "GetPolicy", label: "policy FetchByIDs", drops: true},
		{name: "r53", set: func(c *awsclient.ServiceClients, a *tlAPI) { c.Route53 = tlRoute53{tlAPI: a} },
			read: tlList("r53"), id: tlName("/hostedzone/Z0EXAMPLE"), op: "ListResourceRecordSets", label: "ListResourceRecordSets",
			known: func(r resource.Resource) bool {
				return r.Fields["alias_targets"] != "" && r.Fields["records_truncated"] == ""
			}},
		{name: "role by ID", set: setIAM,
			read: tlByIDs("role", tlName("role")), id: tlName("role"), op: "GetRole", label: "role FetchByIDs", drops: true},
		{name: "role_policies", set: setIAM, before: 2,
			read: tlChild("role_policies", resource.ParentContext{"role_name": "app"}), id: tlName("inline"),
			op: "GetRolePolicy", label: "role policy documents", known: func(r resource.Resource) bool {
				return slices.ContainsFunc(r.Findings, func(f domain.Finding) bool { return f.Code == awsclient.CodeRolePolicyAdministrator })
			}},
		{name: "s3", set: func(c *awsclient.ServiceClients, a *tlAPI) { c.S3 = tlS3{tlAPI: a} },
			read: tlList("s3"), id: tlName("bucket"), op: "GetBucketNotificationConfiguration", label: "GetBucketNotificationConfiguration",
			known: func(r resource.Resource) bool {
				return r.Fields["notification_sqs"] != "" && r.Fields["notification_error"] == ""
			}},
		{name: "sqs", set: func(c *awsclient.ServiceClients, a *tlAPI) { c.SQS = tlSQS{a} },
			read: tlList("sqs"), id: tlName("queue"), op: "GetQueueAttributes", label: "sqs: GetQueueAttributes", known: tlDescribed},
		{name: "transfer", set: setTransfer,
			read: tlList("transfer"), id: tlName("s"), op: "DescribeServer", label: "transfer: DescribeServer", known: tlDescribed},
		{name: "transfer_agreements", set: setTransfer,
			read: tlChild("transfer_agreements", resource.ParentContext{"server_id": tlServerID}), id: tlName("a"),
			op: "DescribeAgreement", label: "transfer: DescribeAgreement", known: tlDescribed},
	}
	for i := range cases {
		tc := &cases[i]
		tc.page, tc.together = cmp.Or(tc.page, tlItems), cmp.Or(tc.together, 1)
		tc.before, tc.perItem = cmp.Or(tc.before, 1), cmp.Or(tc.perItem, 1)
		if tc.example == nil {
			tc.example = tc.id
		}
	}
	return cases
}

// tlSelectionsKnown asks the pivot that reads a plan's selections: a plan
// whose selection was read and names another resource is a proven "no plan";
// one whose selection was not read leaves the answer unknown.
func tlSelectionsKnown(plan resource.Resource) bool {
	fs := efstypes.FileSystemDescription{FileSystemId: aws.String("fs-01"), FileSystemArn: aws.String("arn:aws:elasticfilesystem:us-east-1:123456789012:file-system/fs-01"), LifeCycleState: efstypes.LifeCycleStateAvailable}
	for _, def := range resource.GetRelated("efs") {
		if def.TargetType == "backup" {
			got := def.Checker(context.Background(), &awsclient.ServiceClients{Region: "us-east-1"},
				resource.Resource{ID: "fs-01", RawStruct: fs, Fields: map[string]string{"status": "available"}},
				resource.ResourceCache{"backup": {Resources: []resource.Resource{plan}}})
			return got.State() == domain.RelatedResolved && got.Coverage() == domain.CoverageComplete && got.Count() == 0
		}
	}
	panic("efs has no backup pivot")
}

func (tc tlCase) clients(a *tlAPI) *awsclient.ServiceClients {
	c := &awsclient.ServiceClients{Region: "us-east-1"}
	c.SetIAMPolicies(session.NewPolicyStore())
	c.PinToSessionRegion()
	tc.set(c, a)
	return c
}

// all reads every page and returns the row IDs.
func (tc tlCase) all(t *testing.T, a *tlAPI) []string {
	t.Helper()
	c := tc.clients(a)
	var ids []string
	for token := ""; ; {
		rows, next, err := tc.read(t.Context(), c, token)
		if err != nil {
			t.Fatalf("every call was answered, but the fetch failed: %v", err)
		}
		for _, r := range rows {
			ids = append(ids, r.ID)
			if tc.known != nil && !tc.known(r) {
				t.Errorf("%s: its call was answered, but the row does not show the answer: %v", r.ID, r.Fields)
			}
		}
		if next == "" {
			return ids
		}
		token = next
	}
}

func (tc tlCase) listed() []string {
	ids, _ := tlPage(tlItems, nil, tlItems, tc.id)
	return ids
}

func tlEach(t *testing.T, test func(t *testing.T, tc tlCase)) {
	for _, tc := range tlCases() {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { test(t, tc) })
		})
	}
}

// Row 1. An item that needs two calls, one after the other, gets twice the
// time.
func TestTlist_FiftyItemsAnswerInsideTwoSeconds(t *testing.T) {
	tlEach(t, func(t *testing.T, tc tlCase) {
		began := time.Now()
		ids := tc.all(t, &tlAPI{})
		took := time.Since(began)
		if len(ids) != tlItems {
			t.Fatalf("got %d rows, want %d", len(ids), tlItems)
		}
		if limit := time.Duration(tc.perItem) * 2 * time.Second; took > limit {
			t.Errorf("%d items at %v a call took %v, want at most %v", tlItems, tlLatency, took, limit)
		}
	})
}

// Row 2. The later an item is in the list, the sooner its call ends.
func TestTlist_RowsKeepTheOrderOfTheList(t *testing.T) {
	tlEach(t, func(t *testing.T, tc tlCase) {
		ids := tc.all(t, &tlAPI{delay: func(i int) time.Duration { return time.Duration(tlItems-i) * 3 * time.Millisecond }})
		if want := tc.listed(); !slices.Equal(ids, want) {
			t.Errorf("rows are not in list order:\n got %v\nwant %v", ids, want)
		}
	})
}

// tlCheckRows compares the first page of rows with what AWS answered: a row
// shows its own call's answer exactly when there was one, and an item without
// one keeps its row, unless the type has no row to show without it.
func tlCheckRows(t *testing.T, tc tlCase, a *tlAPI, rows []resource.Resource) (unread int) {
	t.Helper()
	byID := map[string]resource.Resource{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	var want []string
	for i := range tc.page {
		if !a.answered[i] {
			unread++
		}
		if a.answered[i] || !tc.drops {
			want = append(want, tc.id(i))
		}
		r, shown := byID[tc.id(i)]
		if shown && tc.known != nil && tc.known(r) != a.answered[i] {
			t.Errorf("%s: call answered = %v, but the row shows the opposite: %v %v", r.ID, a.answered[i], r.Fields, r.Findings)
		}
	}
	var got []string
	for _, r := range rows {
		got = append(got, r.ID)
	}
	if !slices.Equal(got, want) {
		t.Errorf("rows:\n got %v\nwant %v", got, want)
	}
	return unread
}

// Row 3.
func TestTlist_OneRefusedItemLeavesTheOthers(t *testing.T) {
	tlEach(t, func(t *testing.T, tc tlCase) {
		a := &tlAPI{refuse: tc.op}
		rows, _, err := tc.read(t.Context(), tc.clients(a), "")
		if unread := tlCheckRows(t, tc, a, rows); unread != tc.together {
			t.Fatalf("%d items without an answer, want %d", unread, tc.together)
		}
		if tc.label == "" {
			if err != nil {
				t.Errorf("error = %v, want none: the row itself says its answer is unknown", err)
			}
			return
		}
		if err == nil {
			t.Fatal("one call was refused and no error says so")
		}
		first := tlFailed - tlFailed%tc.together
		for _, want := range []string{
			fmt.Sprintf("%s failed for %d of %d IDs: ", tc.label, tc.together, tc.page),
			tc.op,
			fmt.Sprintf("(e.g. %s)", tc.example(first)),
		} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not say %q", err, want)
			}
		}
		if got := awsclient.ErrClass(err); got != "access-denied" {
			t.Errorf("error class = %q, want access-denied", got)
		}
	})
}

// Row 4. The deadline comes while per-item calls are out, so some items were
// answered, some calls are cut off and some were never sent.
func TestTlist_AnItemTheDeadlineStoppedIsReported(t *testing.T) {
	tlEach(t, func(t *testing.T, tc tlCase) {
		a := &tlAPI{}
		ctx, cancel := context.WithTimeout(t.Context(), time.Duration(tc.before+tc.perItem)*tlLatency+tlLatency/2)
		defer cancel()
		rows, _, err := tc.read(ctx, tc.clients(a), "")
		unread := tlCheckRows(t, tc, a, rows)
		if unread == 0 || unread == tc.page {
			t.Fatalf("%d of %d items without an answer: the deadline did not come between them", unread, tc.page)
		}
		if tc.label == "" {
			return
		}
		if err == nil {
			t.Fatalf("%d items have no answer and no error says so", unread)
		}
		if want := fmt.Sprintf("%s failed for %d of %d IDs: ", tc.label, unread, tc.page); !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not say %q", err, want)
		}
		if got := awsclient.ErrClass(err); got != "timeout" {
			t.Errorf("error class = %q, want timeout: %v", got, err)
		}
	})
}

type tlCodePipeline struct {
	awsclient.CodePipelineAPI
	*tlAPI
}

// Every tenth pipeline builds the project "web" and pushes to the repository
// "web".
func (f tlCodePipeline) GetPipeline(ctx context.Context, in *codepipeline.GetPipelineInput, _ ...func(*codepipeline.Options)) (*codepipeline.GetPipelineOutput, error) {
	if err := f.item(ctx, "GetPipeline", *in.Name); err != nil {
		return nil, err
	}
	target := "other"
	if tlIndex(*in.Name)%10 == 0 {
		target = "web"
	}
	action := func(provider, key string) cptypes.ActionDeclaration {
		return cptypes.ActionDeclaration{Name: aws.String(provider), ActionTypeId: &cptypes.ActionTypeId{Provider: aws.String(provider), Owner: cptypes.ActionOwnerAws, Version: aws.String("1")}, Configuration: map[string]string{key: target}}
	}
	return &codepipeline.GetPipelineOutput{Pipeline: &cptypes.PipelineDeclaration{Name: in.Name, Stages: []cptypes.StageDeclaration{
		{Name: aws.String("Release"), Actions: []cptypes.ActionDeclaration{action("ECR", "RepositoryName"), action("CodeBuild", "ProjectName")}},
	}}}, nil
}

type tlLambda struct {
	awsclient.LambdaAPI
	*tlAPI
}

const tlRepoURI = "123456789012.dkr.ecr.us-east-1.amazonaws.com/web"

// Every tenth function runs an image of tlRepoURI.
func (f tlLambda) GetFunction(ctx context.Context, in *lambda.GetFunctionInput, _ ...func(*lambda.Options)) (*lambda.GetFunctionOutput, error) {
	if err := f.item(ctx, "GetFunction", *in.FunctionName); err != nil {
		return nil, err
	}
	image := "123456789012.dkr.ecr.us-east-1.amazonaws.com/other:1"
	if tlIndex(*in.FunctionName)%10 == 0 {
		image = tlRepoURI + ":1"
	}
	return &lambda.GetFunctionOutput{Code: &lambdatypes.FunctionCodeLocation{ImageUri: aws.String(image)}}, nil
}

// Row 5. A pivot over 60 rows reads the 50 its cap allows, side by side; the
// rows past the cap, and one whose read was refused, leave the count a lower
// bound. Rows 00, 10, ... 40 are related, and so is row 50, past the cap.
func TestTlist_RelatedReadsKeepTheirCapAndRunSideBySide(t *testing.T) {
	for _, tc := range []struct {
		source, target, op string
		set                func(c *awsclient.ServiceClients, a *tlAPI)
		row                resource.Resource
		fields             map[string]string
	}{
		{source: "kinesis", target: "ddb", op: "DescribeKinesisStreamingDestination",
			set: func(c *awsclient.ServiceClients, a *tlAPI) { c.DynamoDB = tlDynamoDB{tlAPI: a} },
			row: resource.Resource{ID: "orders", Fields: map[string]string{"stream_arn": tlStreamARN, "status": "ACTIVE"}}},
		{source: "cb", target: "pipeline", op: "GetPipeline",
			set: func(c *awsclient.ServiceClients, a *tlAPI) { c.CodePipeline = tlCodePipeline{tlAPI: a} },
			row: resource.Resource{ID: "web", Name: "web", RawStruct: cbtypes.Project{Name: aws.String("web")}}},
		{source: "ecr", target: "pipeline", op: "GetPipeline",
			set: func(c *awsclient.ServiceClients, a *tlAPI) { c.CodePipeline = tlCodePipeline{tlAPI: a} },
			row: resource.Resource{ID: "web", Name: "web", RawStruct: ecrtypes.Repository{RepositoryName: aws.String("web"), RepositoryUri: aws.String(tlRepoURI)}}},
		{source: "ecr", target: "lambda", op: "GetFunction",
			set:    func(c *awsclient.ServiceClients, a *tlAPI) { c.Lambda = tlLambda{tlAPI: a} },
			row:    resource.Resource{ID: "web", Name: "web", RawStruct: ecrtypes.Repository{RepositoryName: aws.String("web"), RepositoryUri: aws.String(tlRepoURI)}},
			fields: map[string]string{"package_type": "Image"}},
	} {
		ask := func(ctx context.Context, t *testing.T, a *tlAPI, rows int) (resource.RelatedCheckResult, time.Duration) {
			c := &awsclient.ServiceClients{Region: "us-east-1"}
			tc.set(c, a)
			list, _ := tlPage(rows, nil, int32(rows), func(i int) resource.Resource {
				return resource.Resource{ID: tlName("row")(i), Name: tlName("row")(i), Fields: tc.fields}
			})
			began := time.Now()
			got := checkerByTarget(t, tc.source, tc.target)(ctx, c, tc.row, resource.ResourceCache{tc.target: {Resources: list}})
			return got, time.Since(began)
		}
		run := func(name string, test func(t *testing.T)) {
			t.Run(tc.source+" to "+tc.target+"/"+name, func(t *testing.T) { synctest.Test(t, test) })
		}
		related := []string{"row-00", "row-10", "row-20", "row-30", "row-40"}

		run("whole list", func(t *testing.T) {
			got, took := ask(t.Context(), t, &tlAPI{}, tlItems)
			if !slices.Equal(got.ResourceIDs(), related) || got.Coverage() != domain.CoverageComplete || got.Failure() != nil {
				t.Errorf("got %v, coverage %v, failure %v; want exactly %v", got.ResourceIDs(), got.Coverage(), got.Failure(), related)
			}
			if took > 2*time.Second {
				t.Errorf("%d reads at %v took %v, want at most 2s", tlItems, tlLatency, took)
			}
		})
		run("past the cap", func(t *testing.T) {
			a := &tlAPI{}
			got, _ := ask(t.Context(), t, a, 60)
			if len(a.answered) != awsclient.EnrichmentCap || a.answered[50] {
				t.Errorf("read %d rows, want the first %d", len(a.answered), awsclient.EnrichmentCap)
			}
			if !slices.Equal(got.ResourceIDs(), related) || got.Coverage() != domain.CoveragePartial {
				t.Errorf("got %v, coverage %v; want %v as a lower bound", got.ResourceIDs(), got.Coverage(), related)
			}
		})
		run("one refused", func(t *testing.T) {
			got, _ := ask(t.Context(), t, &tlAPI{refuse: tc.op}, tlItems)
			if !slices.Equal(got.ResourceIDs(), related) || got.Coverage() != domain.CoveragePartial {
				t.Errorf("got %v, coverage %v; want %v as a lower bound", got.ResourceIDs(), got.Coverage(), related)
			}
			if err := got.Failure(); err == nil || !strings.Contains(err.Error(), tc.op) || !strings.Contains(err.Error(), "failed for 1 of 50 IDs: ") || !strings.Contains(err.Error(), "row-17") {
				t.Errorf("failure = %v, want %s failed for 1 of 50, naming row-17", err, tc.op)
			}
		})
		run("none read before the deadline", func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			got, _ := ask(ctx, t, &tlAPI{delay: func(int) time.Duration { return time.Hour }}, tlItems)
			if got.EffectiveState() == domain.RelatedResolved || got.Count() != 0 {
				t.Errorf("no row was read, but the answer is %d, state %v", got.Count(), got.EffectiveState())
			}
		})
	}
}
