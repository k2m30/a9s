package unit_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/aws/aws-sdk-go-v2/service/kinesis"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/redshift"
	redshifttypes "github.com/aws/aws-sdk-go-v2/service/redshift/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
)

// t7bDevMarkRefused is the mark a Wave 2 result carries for a row whose read
// err refused: the row is unreached and names the refused call.
func t7bDevMarkRefused(res *awsclient.IssueEnricherResult, id string, err error) {
	call := ""
	if opErr, ok := errors.AsType[*smithy.OperationError](err); ok {
		call = opErr.OperationName
	}
	if res.TruncatedIDs == nil {
		res.TruncatedIDs = map[string]string{}
	}
	if res.Unreached == nil {
		res.Unreached = map[string]struct{}{}
	}
	res.TruncatedIDs[id] = call
	res.Unreached[id] = struct{}{}
}

func t7bDevRefused(op string) error {
	return &smithy.OperationError{ServiceID: "test", OperationName: op, Err: &smithy.GenericAPIError{Code: "AccessDenied", Message: "not authorized"}}
}

func t7bDevHasCode(fs []domain.Finding, code domain.FindingCode) bool {
	return slices.ContainsFunc(fs, func(f domain.Finding) bool { return f.Code == code })
}

type t7bDevELB struct{ awsclient.ELBv2API }

func (t7bDevELB) DescribeLoadBalancerAttributes(context.Context, *elbv2.DescribeLoadBalancerAttributesInput, ...func(*elbv2.Options)) (*elbv2.DescribeLoadBalancerAttributesOutput, error) {
	return &elbv2.DescribeLoadBalancerAttributesOutput{Attributes: []elbv2types.LoadBalancerAttribute{
		{Key: aws.String("deletion_protection.enabled"), Value: aws.String("false")},
		{Key: aws.String("access_logs.s3.enabled"), Value: aws.String("false")},
	}}, nil
}

func (t7bDevELB) DescribeListeners(context.Context, *elbv2.DescribeListenersInput, ...func(*elbv2.Options)) (*elbv2.DescribeListenersOutput, error) {
	return nil, t7bDevRefused("DescribeListeners")
}

func TestT7bDev_ELBRefusedListenersKeepDeletionProtection(t *testing.T) {
	rows := []resource.Resource{{ID: "web", Name: "web", Fields: map[string]string{
		"load_balancer_arn": "arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/web/0123456789abcdef",
	}}}
	res, _ := awsclient.EnrichELBAttributes(context.Background(), &awsclient.ServiceClients{ELBv2: t7bDevELB{}}, rows, nil)
	if !t7bDevHasCode(res.Findings["web"], "elb.misconfigured") {
		t.Fatalf("findings = %v, want elb.misconfigured from the attributes", res.Findings["web"])
	}
	detail := res.AttentionDetails["web"]["elb.misconfigured"].Rows
	if len(detail) != 1 || detail[0].Label != "Deletion Protection" {
		t.Errorf("rows = %v, want the deletion protection row alone", detail)
	}
	if got := res.Marks["web"]["deletion protection and access logs"]; !slices.Equal(got, []string{"DescribeListeners denied"}) {
		t.Errorf("mark = %q, want DescribeListeners denied: the access-log half is unread", got)
	}
}

type t7bDevLogs struct {
	awsclient.CWLogsAPI
	filters atomic.Int32
}

func (*t7bDevLogs) DescribeLogStreams(context.Context, *cloudwatchlogs.DescribeLogStreamsInput, ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DescribeLogStreamsOutput, error) {
	return &cloudwatchlogs.DescribeLogStreamsOutput{}, nil
}

func (l *t7bDevLogs) DescribeMetricFilters(context.Context, *cloudwatchlogs.DescribeMetricFiltersInput, ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DescribeMetricFiltersOutput, error) {
	l.filters.Add(1)
	return &cloudwatchlogs.DescribeMetricFiltersOutput{}, nil
}

func TestT7bDev_LogsGroupsNoTrailNamesSpendNoCap(t *testing.T) {
	var rows []resource.Resource
	for i := range awsclient.EnrichmentCap + 10 {
		name := fmt.Sprintf("/app/group-%02d", i)
		rows = append(rows, resource.Resource{ID: name, Name: name, Fields: map[string]string{"log_group_name": name}})
	}
	logs := &t7bDevLogs{}
	res, _ := awsclient.EnrichLogsMetricFilters(context.Background(), &awsclient.ServiceClients{CloudWatchLogs: logs}, rows, nil)
	if logs.filters.Load() != 0 {
		t.Errorf("DescribeMetricFilters calls = %d, want none for groups no trail names", logs.filters.Load())
	}
	for _, r := range rows {
		if got := res.Marks[r.ID]["DescribeMetricFilters"]; len(got) != 1 || !strings.HasSuffix(got[0], "list incomplete") {
			t.Fatalf("%s mark = %q, want the trail list's check", r.ID, got)
		}
	}
}

type t7bDevDDB struct {
	awsclient.DynamoDBAPI
	policies atomic.Int32
}

func (*t7bDevDDB) DescribeContinuousBackups(context.Context, *dynamodb.DescribeContinuousBackupsInput, ...func(*dynamodb.Options)) (*dynamodb.DescribeContinuousBackupsOutput, error) {
	return &dynamodb.DescribeContinuousBackupsOutput{ContinuousBackupsDescription: &ddbtypes.ContinuousBackupsDescription{
		PointInTimeRecoveryDescription: &ddbtypes.PointInTimeRecoveryDescription{PointInTimeRecoveryStatus: ddbtypes.PointInTimeRecoveryStatusEnabled},
	}}, nil
}

func (d *t7bDevDDB) GetResourcePolicy(context.Context, *dynamodb.GetResourcePolicyInput, ...func(*dynamodb.Options)) (*dynamodb.GetResourcePolicyOutput, error) {
	d.policies.Add(1)
	return nil, &smithy.GenericAPIError{Code: "PolicyNotFoundException"}
}

func TestT7bDev_DDBTablesWithoutAnARNSpendNoPolicyCap(t *testing.T) {
	var rows []resource.Resource
	for i := range awsclient.EnrichmentCap + 5 {
		rows = append(rows, resource.Resource{ID: fmt.Sprintf("bare-%02d", i), Fields: map[string]string{}})
	}
	rows = append(rows, resource.Resource{ID: "orders", Fields: map[string]string{"arn": "arn:aws:dynamodb:us-east-1:123456789012:table/orders"}})
	ddb := &t7bDevDDB{}
	res, _ := awsclient.EnrichDynamoDBPITR(context.Background(), &awsclient.ServiceClients{DynamoDB: ddb}, rows, nil)
	if ddb.policies.Load() != 1 {
		t.Errorf("GetResourcePolicy calls = %d, want 1", ddb.policies.Load())
	}
	if got, marked := res.Marks["orders"]["GetResourcePolicy"]; marked {
		t.Errorf("orders marked %q, want its policy read", got)
	}
	if got := res.Marks["bare-00"]["GetResourcePolicy"]; !slices.Equal(got, []string{"DescribeTable"}) {
		t.Errorf("bare-00 mark = %q, want DescribeTable", got)
	}
}

type t7bDevECS struct {
	awsclient.ECSAPI
	definitions atomic.Int32
}

const t7bDevPrivilegedDefinition = "arn:aws:ecs:us-east-1:123456789012:task-definition/priv:1"

func (*t7bDevECS) DescribeTasks(_ context.Context, in *ecs.DescribeTasksInput, _ ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error) {
	status := map[string]string{"listed-running-now-stopped": "STOPPED", "no-definition-field": "RUNNING"}
	var tasks []ecstypes.Task
	for _, id := range in.Tasks {
		tasks = append(tasks, ecstypes.Task{
			TaskArn:           aws.String("arn:aws:ecs:us-east-1:123456789012:task/web/" + id),
			LastStatus:        aws.String(status[id]),
			TaskDefinitionArn: aws.String(t7bDevPrivilegedDefinition),
		})
	}
	return &ecs.DescribeTasksOutput{Tasks: tasks}, nil
}

func (e *t7bDevECS) DescribeTaskDefinition(context.Context, *ecs.DescribeTaskDefinitionInput, ...func(*ecs.Options)) (*ecs.DescribeTaskDefinitionOutput, error) {
	e.definitions.Add(1)
	return &ecs.DescribeTaskDefinitionOutput{TaskDefinition: &ecstypes.TaskDefinition{
		ContainerDefinitions: []ecstypes.ContainerDefinition{{Name: aws.String("app"), Privileged: aws.Bool(true)}},
	}}, nil
}

func TestT7bDev_ECSTaskPostureFollowsTheDescribe(t *testing.T) {
	cluster := "arn:aws:ecs:us-east-1:123456789012:cluster/web"
	rows := []resource.Resource{
		{ID: "listed-running-now-stopped", Fields: map[string]string{"cluster": cluster, "task_id": "listed-running-now-stopped", "status": "RUNNING", "task_definition": t7bDevPrivilegedDefinition}},
		{ID: "no-definition-field", Fields: map[string]string{"cluster": cluster, "task_id": "no-definition-field", "status": "RUNNING"}},
	}
	svc := &t7bDevECS{}
	res, _ := awsclient.EnrichECSTasks(context.Background(), &awsclient.ServiceClients{ECS: svc}, rows, nil)
	if t7bDevHasCode(res.Findings["listed-running-now-stopped"], "ecs-task.privileged") {
		t.Error("a task the describe reports stopped carries the posture of its definition")
	}
	if !t7bDevHasCode(res.Findings["no-definition-field"], "ecs-task.privileged") {
		t.Errorf("findings = %v, want the posture of the definition the describe names", res.Findings["no-definition-field"])
	}
	if svc.definitions.Load() != 1 {
		t.Errorf("DescribeTaskDefinition calls = %d, want 1", svc.definitions.Load())
	}
}

type t7bDevRedshift struct {
	awsclient.RedshiftAPI
	mu    sync.Mutex
	reads map[string]int
}

func (*t7bDevRedshift) DescribeLoggingStatus(context.Context, *redshift.DescribeLoggingStatusInput, ...func(*redshift.Options)) (*redshift.DescribeLoggingStatusOutput, error) {
	return &redshift.DescribeLoggingStatusOutput{LoggingEnabled: aws.Bool(true)}, nil
}

func (r *t7bDevRedshift) DescribeClusterParameters(_ context.Context, in *redshift.DescribeClusterParametersInput, _ ...func(*redshift.Options)) (*redshift.DescribeClusterParametersOutput, error) {
	r.mu.Lock()
	r.reads[aws.ToString(in.ParameterGroupName)]++
	r.mu.Unlock()
	return &redshift.DescribeClusterParametersOutput{Parameters: []redshifttypes.Parameter{
		{ParameterName: aws.String("require_ssl"), ParameterValue: aws.String("false")},
	}}, nil
}

func TestT7bDev_RedshiftReadsEachParameterGroupOnce(t *testing.T) {
	cluster := func(id string, groups ...string) resource.Resource {
		c := redshifttypes.Cluster{ClusterIdentifier: aws.String(id)}
		for _, g := range groups {
			c.ClusterParameterGroups = append(c.ClusterParameterGroups, redshifttypes.ClusterParameterGroupStatus{ParameterGroupName: aws.String(g)})
		}
		return resource.Resource{ID: id, Fields: map[string]string{}, RawStruct: c}
	}
	rs := &t7bDevRedshift{reads: map[string]int{}}
	rows := []resource.Resource{cluster("one", "shared"), cluster("two", "shared", "own")}
	if _, err := awsclient.EnrichRedshiftPosture(context.Background(), &awsclient.ServiceClients{Redshift: rs}, rows, nil); err != nil {
		t.Fatal(err)
	}
	if rs.reads["shared"] != 1 || rs.reads["own"] != 1 {
		t.Errorf("reads = %v, want each group once", rs.reads)
	}
}

type t7bDevS3 struct {
	awsclient.S3API
	after atomic.Int32
}

func (*t7bDevS3) GetPublicAccessBlock(context.Context, *s3.GetPublicAccessBlockInput, ...func(*s3.Options)) (*s3.GetPublicAccessBlockOutput, error) {
	on := aws.Bool(true)
	return &s3.GetPublicAccessBlockOutput{PublicAccessBlockConfiguration: &s3types.PublicAccessBlockConfiguration{
		BlockPublicAcls: on, IgnorePublicAcls: on, BlockPublicPolicy: on, RestrictPublicBuckets: on,
	}}, nil
}

func (*t7bDevS3) GetBucketPolicyStatus(context.Context, *s3.GetBucketPolicyStatusInput, ...func(*s3.Options)) (*s3.GetBucketPolicyStatusOutput, error) {
	return &s3.GetBucketPolicyStatusOutput{}, nil
}

func (*t7bDevS3) GetBucketAcl(context.Context, *s3.GetBucketAclInput, ...func(*s3.Options)) (*s3.GetBucketAclOutput, error) {
	return &s3.GetBucketAclOutput{}, nil
}

func (*t7bDevS3) GetBucketVersioning(context.Context, *s3.GetBucketVersioningInput, ...func(*s3.Options)) (*s3.GetBucketVersioningOutput, error) {
	return nil, &s3types.NoSuchBucket{Message: aws.String("The specified bucket does not exist")}
}

func (b *t7bDevS3) GetBucketLogging(context.Context, *s3.GetBucketLoggingInput, ...func(*s3.Options)) (*s3.GetBucketLoggingOutput, error) {
	b.after.Add(1)
	return &s3.GetBucketLoggingOutput{}, nil
}

func (b *t7bDevS3) GetBucketLifecycleConfiguration(context.Context, *s3.GetBucketLifecycleConfigurationInput, ...func(*s3.Options)) (*s3.GetBucketLifecycleConfigurationOutput, error) {
	b.after.Add(1)
	return &s3.GetBucketLifecycleConfigurationOutput{}, nil
}

func (b *t7bDevS3) GetObjectLockConfiguration(context.Context, *s3.GetObjectLockConfigurationInput, ...func(*s3.Options)) (*s3.GetObjectLockConfigurationOutput, error) {
	b.after.Add(1)
	return &s3.GetObjectLockConfigurationOutput{}, nil
}

func TestT7bDev_S3BucketFoundGoneStopsTheRemainingCalls(t *testing.T) {
	bucket := &t7bDevS3{}
	rows := []resource.Resource{{ID: "acme-deleted-mid-pass", Fields: map[string]string{}}}
	if _, err := awsclient.EnrichS3Posture(context.Background(), &awsclient.ServiceClients{S3: bucket}, rows, nil); err != nil {
		t.Fatalf("error = %v, want none: a deleted bucket is no failure", err)
	}
	if bucket.after.Load() != 0 {
		t.Errorf("calls after NoSuchBucket = %d, want none", bucket.after.Load())
	}
}

type t7bDevKinesis struct{ awsclient.KinesisAPI }

func (t7bDevKinesis) DescribeStreamSummary(context.Context, *kinesis.DescribeStreamSummaryInput, ...func(*kinesis.Options)) (*kinesis.DescribeStreamSummaryOutput, error) {
	return &kinesis.DescribeStreamSummaryOutput{}, nil
}

func TestT7bDev_KinesisEmptySummaryCause(t *testing.T) {
	rows := []resource.Resource{{ID: "clicks", Name: "clicks", Fields: map[string]string{}}}
	res, _ := awsclient.EnrichKinesisStreamSummary(context.Background(), &awsclient.ServiceClients{Kinesis: t7bDevKinesis{}}, rows, nil)
	if got, want := res.TruncatedIDs["clicks"], "DescribeStreamSummary returned no stream summary"; got != want {
		t.Errorf("cause = %q, want %q", got, want)
	}
}

func TestT7bDev_FoldKeepsDeclarationOrder(t *testing.T) {
	td := resource.TypeDef("sqs")
	if td == nil {
		t.Fatal("no sqs type")
	}
	rows := []resource.Resource{{ID: "orders", Findings: []domain.Finding{{Code: "sqs.missing-dlq", Phrase: "no dead-letter queue", Source: "wave2:sqs"}}}}
	runtime.FoldWave2Answer(rows, *td,
		map[string][]domain.Finding{"orders": {{Code: "sqs.no-kms", Phrase: "not encrypted"}}},
		nil, map[string]string{"orders": "stopped at the Wave 2 deadline"},
		map[string][]domain.FindingCode{"orders": {"sqs.no-kms", "sqs.public-policy", "sqs.cross-account-policy"}})
	var codes []domain.FindingCode
	for _, f := range rows[0].Findings {
		codes = append(codes, f.Code)
	}
	if !slices.Equal(codes, []domain.FindingCode{"sqs.no-kms", "sqs.missing-dlq"}) {
		t.Errorf("codes = %v, want the declared order", codes)
	}
}

type t7bDevKMS struct {
	awsclient.KMSAPI
	rotation atomic.Int32
}

func (*t7bDevKMS) GetKeyPolicy(context.Context, *kms.GetKeyPolicyInput, ...func(*kms.Options)) (*kms.GetKeyPolicyOutput, error) {
	return nil, &smithy.OperationError{ServiceID: "KMS", OperationName: "GetKeyPolicy", Err: &smithy.GenericAPIError{Code: "NotFoundException", Message: "key does not exist"}}
}

func (k *t7bDevKMS) GetKeyRotationStatus(context.Context, *kms.GetKeyRotationStatusInput, ...func(*kms.Options)) (*kms.GetKeyRotationStatusOutput, error) {
	k.rotation.Add(1)
	return &kms.GetKeyRotationStatusOutput{}, nil
}

func TestT7bDev_KMSKeyFoundGoneGetsNoRotationRead(t *testing.T) {
	keys := &t7bDevKMS{}
	rows := []resource.Resource{{ID: "1234abcd-12ab-34cd-56ef-1234567890ab", Fields: map[string]string{"key_manager": "CUSTOMER", "key_state": "Enabled"}}}
	res, err := awsclient.EnrichKMSRotation(context.Background(), &awsclient.ServiceClients{KMS: keys}, rows, nil)
	if err != nil {
		t.Fatalf("error = %v, want none: a deleted key is no failure", err)
	}
	if keys.rotation.Load() != 0 {
		t.Errorf("GetKeyRotationStatus calls = %d, want none for a key found gone", keys.rotation.Load())
	}
	if got := res.TruncatedIDs[rows[0].ID]; got != "GetKeyPolicy" {
		t.Errorf("mark = %q, want GetKeyPolicy alone", got)
	}
}

type t7bDevLambda struct {
	awsclient.LambdaAPI
	gone     bool
	policies atomic.Int32
}

func (l *t7bDevLambda) GetFunction(context.Context, *lambda.GetFunctionInput, ...func(*lambda.Options)) (*lambda.GetFunctionOutput, error) {
	if l.gone {
		return nil, &smithy.OperationError{ServiceID: "Lambda", OperationName: "GetFunction", Err: &smithy.GenericAPIError{Code: "ResourceNotFoundException", Message: "Function not found"}}
	}
	return &lambda.GetFunctionOutput{Configuration: &lambdatypes.FunctionConfiguration{
		State: lambdatypes.StateActive, LastUpdateStatus: lambdatypes.LastUpdateStatusFailed,
	}}, nil
}

func (l *t7bDevLambda) GetPolicy(context.Context, *lambda.GetPolicyInput, ...func(*lambda.Options)) (*lambda.GetPolicyOutput, error) {
	l.policies.Add(1)
	return &lambda.GetPolicyOutput{Policy: aws.String(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"lambda:InvokeFunction","Resource":"*"}]}`)}, nil
}

func (*t7bDevLambda) ListFunctionUrlConfigs(context.Context, *lambda.ListFunctionUrlConfigsInput, ...func(*lambda.Options)) (*lambda.ListFunctionUrlConfigsOutput, error) {
	return &lambda.ListFunctionUrlConfigsOutput{}, nil
}

func (*t7bDevLambda) ListFunctionEventInvokeConfigs(context.Context, *lambda.ListFunctionEventInvokeConfigsInput, ...func(*lambda.Options)) (*lambda.ListFunctionEventInvokeConfigsOutput, error) {
	return &lambda.ListFunctionEventInvokeConfigsOutput{}, nil
}

func t7bDevLambdaRows() []resource.Resource {
	return []resource.Resource{{ID: "orders-api", Name: "orders-api", Fields: map[string]string{
		"arn": "arn:aws:lambda:us-east-1:123456789012:function:orders-api", "dlq_target_arn": "arn:aws:sqs:us-east-1:123456789012:orders-dlq",
	}}}
}

func TestT7bDev_LambdaGoneFunctionMakesNoPolicyRead(t *testing.T) {
	fn := &t7bDevLambda{gone: true}
	rows := t7bDevLambdaRows()
	res, err := awsclient.EnrichLambdaPosture(context.Background(), &awsclient.ServiceClients{Lambda: fn}, rows, nil)
	if err != nil {
		t.Fatalf("error = %v, want none: a deleted function is no failure", err)
	}
	if fn.policies.Load() != 0 {
		t.Errorf("GetPolicy calls = %d, want none for a function found gone", fn.policies.Load())
	}
	if got := res.Marks["orders-api"]["GetPolicy and ListFunctionUrlConfigs"]; !slices.Equal(got, []string{"GetFunction"}) {
		t.Errorf("exposure mark = %q, want GetFunction", got)
	}
}

func TestT7bDev_LambdaFindingsKeepTheirListedOrder(t *testing.T) {
	res, _ := awsclient.EnrichLambdaPosture(context.Background(), &awsclient.ServiceClients{Lambda: &t7bDevLambda{}}, t7bDevLambdaRows(), nil)
	var codes []domain.FindingCode
	for _, f := range res.Findings["orders-api"] {
		codes = append(codes, f.Code)
	}
	if !slices.Equal(codes, []domain.FindingCode{"lambda.public-policy", "lambda.last-update.failed"}) {
		t.Fatalf("codes = %v, want the exposure finding first", codes)
	}
	if top, _ := domain.TopFinding(res.Findings["orders-api"]); top.Code != "lambda.public-policy" {
		t.Errorf("Status cell names %s, want lambda.public-policy", top.Code)
	}
}
