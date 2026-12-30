package unit_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	apigwtypes "github.com/aws/aws-sdk-go-v2/service/apigateway/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	eventbridgetypes "github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
	"github.com/aws/aws-sdk-go-v2/service/kafka"
	kafkatypes "github.com/aws/aws-sdk-go-v2/service/kafka/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/session"
)

func tdAssertRow(t *testing.T, res awsclient.IssueEnricherResult, id string, code domain.FindingCode, label, want string) {
	t.Helper()
	rows := res.AttentionDetails[id][code].Rows
	if i := slices.IndexFunc(rows, func(r domain.DetailRow) bool { return r.Label == label }); i < 0 || rows[i].Value != want {
		t.Errorf("%s rows = %+v, want %s %s", code, rows, label, want)
	}
}

// tdSpreadImages is a repository of 300 images in 3 pages whose push order is
// spread over the pages: "DescribeImages" documents no order. It refuses the
// second page while refuse is set.
type tdSpreadImages struct {
	awsclient.ECRAPI
	refuse bool
}

func (f *tdSpreadImages) DescribeImages(_ context.Context, in *ecr.DescribeImagesInput, _ ...func(*ecr.Options)) (*ecr.DescribeImagesOutput, error) {
	page := 0
	if in.NextToken != nil {
		_, _ = fmt.Sscan(*in.NextToken, &page)
	}
	if page == 1 && f.refuse {
		return nil, tdRefused("DescribeImages")
	}
	out := &ecr.DescribeImagesOutput{}
	for i := page; i < 300; i += 3 {
		out.ImageDetails = append(out.ImageDetails, ecrtypes.ImageDetail{
			ImageDigest:              aws.String(fmt.Sprintf("sha256:%04d", i)),
			ImagePushedAt:            aws.Time(tlCreated.Add(-time.Duration(i) * time.Minute)),
			ImageScanFindingsSummary: &ecrtypes.ImageScanFindingsSummary{},
		})
	}
	if page < 2 {
		out.NextToken = aws.String(fmt.Sprint(page + 1))
	}
	return out, nil
}

// The position of a screen is a rank in the whole list, so a list with a page
// missing gives no position: Load More fails with no rows and keeps the cursor
// it was given, and a first screen shows the images read with no cursor.
func TestTlistDev_ECRImagesGiveNoCursorFromAPartialList(t *testing.T) {
	repo := map[string]string{"repository_name": "app"}
	f := &tdSpreadImages{}
	first, err := awsclient.FetchECRImages(t.Context(), f, repo, "")
	if err != nil || first.Pagination.NextToken == "" {
		t.Fatalf("first screen: next %q, err %v", first.Pagination.NextToken, err)
	}

	f.refuse = true
	more, err := awsclient.FetchECRImages(t.Context(), f, repo, first.Pagination.NextToken)
	if err == nil || !strings.Contains(err.Error(), "describing images for app") {
		t.Errorf("load more: err = %v, want the refused DescribeImages", err)
	}
	if len(more.Resources) != 0 || more.Pagination != nil {
		t.Errorf("load more: %d rows, pagination %+v, want neither", len(more.Resources), more.Pagination)
	}

	cut, err := awsclient.FetchECRImages(t.Context(), f, repo, "")
	if err == nil || len(cut.Resources) == 0 {
		t.Fatalf("first screen of a partial list: %d rows, err %v, want the images read and the error", len(cut.Resources), err)
	}
	if p := cut.Pagination; p.NextToken != "" || p.IsTruncated || !p.RowsMissing {
		t.Errorf("first screen of a partial list: pagination %+v, want rows missing and no cursor", *p)
	}

	f.refuse = false
	ids := map[string]bool{}
	for token := ""; ; {
		res, err := awsclient.FetchECRImages(t.Context(), f, repo, token)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range res.Resources {
			ids[r.ID] = true
		}
		if token = res.Pagination.NextToken; token == "" {
			break
		}
	}
	if len(ids) != 300 {
		t.Errorf("%d images over every screen, want 300", len(ids))
	}
}

// The scan findings read before a page failed are the image's: the row keeps
// the critical finding and the counts as a lower bound, and stays marked.
func TestTlistDev_AnImageKeepsTheFindingsReadBeforeAFailedPage(t *testing.T) {
	for name, w := range map[string]tdWalk{"a page refused": {}, "stopped at the page cap": {endless: true}} {
		t.Run(name, func(t *testing.T) {
			res, err := awsclient.FetchECRImages(t.Context(), tdECR{tdWalk: w}, map[string]string{"repository_name": "app"}, "")
			if (err != nil) == w.endless {
				t.Errorf("err = %v, want one only for the refused page", err)
			}
			if len(res.Resources) != 1 {
				t.Fatalf("%d rows, want 1", len(res.Resources))
			}
			r := res.Resources[0]
			for _, code := range []domain.FindingCode{awsclient.CodeECRImageCritical, awsclient.CodeECRImageScanUnread} {
				if !tqR2HasCode(r.Findings, code) {
					t.Errorf("no %s: %v", code, r.Findings)
				}
			}
			if i := slices.IndexFunc(r.Findings, func(f domain.Finding) bool { return f.Code == awsclient.CodeECRImageCritical }); i >= 0 && !strings.Contains(r.Findings[i].Phrase, "+ ") {
				t.Errorf("phrase = %q, want the count as a lower bound", r.Findings[i].Phrase)
			}
			if got := r.Fields["finding_counts"]; !strings.HasSuffix(got, "+C") {
				t.Errorf("Findings column = %q, want the critical findings read as a lower bound", got)
			}
			if got := resource.GetChildType("ecr_images").ResolveColor(r); got != resource.ColorBroken {
				t.Errorf("colour = %v, want %v", got, resource.ColorBroken)
			}
		})
	}
}

// tdHalfDeployed is a REST API with an open method in one deployment, and a
// second deployment whose read is refused.
type tdHalfDeployed struct{ awsclient.APIGatewayV1API }

func (tdHalfDeployed) GetDeployment(_ context.Context, in *apigateway.GetDeploymentInput, _ ...func(*apigateway.Options)) (*apigateway.GetDeploymentOutput, error) {
	if aws.ToString(in.DeploymentId) == "refused" {
		return nil, tdRefused("GetDeployment")
	}
	return &apigateway.GetDeploymentOutput{ApiSummary: map[string]map[string]apigwtypes.MethodSnapshot{"/orders": {"GET": {AuthorizationType: aws.String("NONE")}}}}, nil
}

func (tdHalfDeployed) GetStages(context.Context, *apigateway.GetStagesInput, ...func(*apigateway.Options)) (*apigateway.GetStagesOutput, error) {
	return &apigateway.GetStagesOutput{Item: []apigwtypes.Stage{
		{StageName: aws.String("prod"), DeploymentId: aws.String("read")}, {StageName: aws.String("beta"), DeploymentId: aws.String("refused")},
	}}, nil
}

// An open method of a deployment that answered is an exposure whatever another
// deployment answers, and the count is a lower bound while one is unread.
func TestTlistDev_AnOpenMethodStandsBesideAnUnreadDeployment(t *testing.T) {
	row := resource.Resource{ID: "r1", Fields: map[string]string{"protocol": "REST", "endpoint": "regional"}, RawStruct: apigwtypes.RestApi{Id: aws.String("r1")}}
	res, err := awsclient.EnrichAPIGatewayStage(t.Context(), &awsclient.ServiceClients{Region: "us-east-1", APIGatewayV1: tdHalfDeployed{}, APIGatewayV2: tdAPIGateway{}}, []resource.Resource{row}, nil)
	if err == nil || !strings.Contains(err.Error(), "GetDeployment") {
		t.Errorf("err = %v, want the refused GetDeployment", err)
	}
	if mark := res.TruncatedIDs["r1"]; !strings.Contains(mark, "GetDeployment") {
		t.Errorf("mark = %q, want one naming GetDeployment", mark)
	}
	tdAssertRow(t, res, "r1", awsclient.CodeAPIGWNoAuthorizerPublic, "Open methods", "1+")
}

// "Open routes" counts the routes of the pages read, so it is a lower bound
// when a page was not, refused or past the page cap.
func TestTlistDev_OpenRoutesOfACutWalkAreALowerBound(t *testing.T) {
	for name, w := range map[string]tdWalk{"a page refused": {}, "stopped at the page cap": {endless: true}} {
		t.Run(name, func(t *testing.T) {
			row := resource.Resource{ID: "a1", Fields: map[string]string{"protocol": "HTTP"}}
			res, _ := awsclient.EnrichAPIGatewayStage(t.Context(), &awsclient.ServiceClients{APIGatewayV2: tdAPIGateway{tdWalk: w}}, []resource.Resource{row}, nil)
			tdAssertRow(t, res, "a1", awsclient.CodeAPIGWNoAuthorizer, "Open routes", "1+")
		})
	}
}

// tdSomeBatches refuses the batch that holds the ID refused.
type tdSomeBatches struct {
	*t571EC2DescribeByID
	refused string
}

func (f tdSomeBatches) DescribeInstances(ctx context.Context, in *ec2.DescribeInstancesInput, o ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	if slices.Contains(in.InstanceIds, f.refused) {
		return nil, tdRefused("DescribeInstances")
	}
	return f.t571EC2DescribeByID.DescribeInstances(ctx, in, o...)
}

// One batch of IDs that fails costs its own rows alone, and the error counts
// them.
func TestTlistDev_AFailedBatchKeepsTheOtherBatches(t *testing.T) {
	ids := t571InstanceIDs(2500)
	rows, err := resource.GetFetchByIDs("ec2")(t.Context(), &awsclient.ServiceClients{EC2: tdSomeBatches{&t571EC2DescribeByID{}, ids[1500]}}, ids)
	if len(rows) != 1500 || rows[0].ID != ids[0] || rows[1499].ID != ids[2499] {
		t.Fatalf("%d rows, want the 1500 of the two batches that answered, in order", len(rows))
	}
	if err == nil || !strings.Contains(err.Error(), "DescribeInstances") || !strings.Contains(err.Error(), "1000 of 2500") {
		t.Errorf("err = %v, want DescribeInstances for 1000 of 2500", err)
	}
}

// tdTwoTargets lists one rule, whose first page of targets has the queue as a
// dead-letter queue, on a bus whose second page of rules is refused.
type tdTwoTargets struct{ awsclient.EventBridgeAPI }

func (tdTwoTargets) ListEventBuses(context.Context, *eventbridge.ListEventBusesInput, ...func(*eventbridge.Options)) (*eventbridge.ListEventBusesOutput, error) {
	return &eventbridge.ListEventBusesOutput{EventBuses: []eventbridgetypes.EventBus{{Name: aws.String("default")}}}, nil
}

func (tdTwoTargets) ListRules(_ context.Context, in *eventbridge.ListRulesInput, _ ...func(*eventbridge.Options)) (*eventbridge.ListRulesOutput, error) {
	page, next, err := tdPages(tdWalk{}, "ListRules", in.NextToken, eventbridgetypes.Rule{Name: aws.String("nightly")})
	if err != nil {
		return nil, err
	}
	return &eventbridge.ListRulesOutput{Rules: page, NextToken: next}, nil
}

const tdQueueARN = "arn:aws:sqs:us-east-1:123456789012:dead"

func (tdTwoTargets) ListTargetsByRule(_ context.Context, in *eventbridge.ListTargetsByRuleInput, _ ...func(*eventbridge.Options)) (*eventbridge.ListTargetsByRuleOutput, error) {
	page, next, err := tdPages(tdWalk{}, "ListTargetsByRule", in.NextToken, eventbridgetypes.Target{Id: aws.String("t"), Arn: aws.String(tdLambdaARN), DeadLetterConfig: &eventbridgetypes.DeadLetterConfig{Arn: aws.String(tdQueueARN)}})
	if err != nil {
		return nil, err
	}
	return &eventbridge.ListTargetsByRuleOutput{Targets: page, NextToken: next}, nil
}

func (tdTwoTargets) ListRuleNamesByTarget(context.Context, *eventbridge.ListRuleNamesByTargetInput, ...func(*eventbridge.Options)) (*eventbridge.ListRuleNamesByTargetOutput, error) {
	return &eventbridge.ListRuleNamesByTargetOutput{}, nil
}

// The rules of the pages read stay on the list when a later page of the only
// bus fails.
func TestTlistDev_TheRulesReadBeforeAFailedPageStay(t *testing.T) {
	res, err := resource.GetPaginatedFetcher("eb-rule")(t.Context(), &awsclient.ServiceClients{EventBridge: tdTwoTargets{}}, "")
	if len(res.Resources) != 1 || res.Pagination == nil || !res.Pagination.LowerBoundOnly {
		t.Errorf("rows %v, pagination %+v, want the rule read as a lower bound", res.Resources, res.Pagination)
	}
	if err == nil || !strings.Contains(err.Error(), "ListRules") {
		t.Errorf("err = %v, want the refused ListRules", err)
	}
}

func tdPivot(t *testing.T, c *awsclient.ServiceClients, from, to string, row resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	t.Helper()
	for _, def := range resource.GetRelated(from) {
		if def.TargetType == to {
			return def.Checker(t.Context(), c, row, cache)
		}
	}
	t.Fatalf("%s has no %s pivot", from, to)
	return resource.RelatedCheckResult{}
}

// A rule whose dead-letter target is on a page that was read refers to the
// queue, whatever the page after it answers.
func TestTlistDev_ADeadLetterTargetReadBeforeAFailedPageCounts(t *testing.T) {
	rule := resource.Resource{ID: "default/nightly", Name: "nightly", Type: "eb-rule", Fields: map[string]string{"name": "nightly", "event_bus": "default"}}
	queue := resource.Resource{ID: "dead", Name: "dead", Type: "sqs", RawStruct: awsclient.SQSQueueAttributesRow{Attributes: map[string]string{"QueueArn": tdQueueARN}}}
	got := tdPivot(t, &awsclient.ServiceClients{Region: "us-east-1", EventBridge: tdTwoTargets{}}, "sqs", "eb-rule", queue, resource.ResourceCache{"eb-rule": {Resources: []resource.Resource{rule}}})
	if !slices.Equal(got.ResourceIDs(), []string{rule.ID}) || !got.Truncated() {
		t.Errorf("sqs → eb-rule: %v truncated=%v err=%v, want %s as a lower bound", got.ResourceIDs(), got.Truncated(), got.Err(), rule.ID)
	}
}

type tdTaggedNode struct{ awsclient.EC2API }

func (tdTaggedNode) DescribeInstances(_ context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	page, next, err := tdPages(tdWalk{}, "DescribeInstances", in.NextToken, ec2types.Reservation{Instances: []ec2types.Instance{{InstanceId: aws.String("i-0a1b2c3d4e5f60718")}}})
	if err != nil {
		return nil, err
	}
	return &ec2.DescribeInstancesOutput{Reservations: page, NextToken: next}, nil
}

type tdNoNodegroups struct{ awsclient.EKSAPI }

func (tdNoNodegroups) ListNodegroups(context.Context, *eks.ListNodegroupsInput, ...func(*eks.Options)) (*eks.ListNodegroupsOutput, error) {
	return &eks.ListNodegroupsOutput{}, nil
}

type tdSCRAM struct{ awsclient.MSKAPI }

func (tdSCRAM) ListScramSecrets(_ context.Context, in *kafka.ListScramSecretsInput, _ ...func(*kafka.Options)) (*kafka.ListScramSecretsOutput, error) {
	page, next, err := tdPages(tdWalk{}, "ListScramSecrets", in.NextToken, tdSecretARN)
	if err != nil {
		return nil, err
	}
	return &kafka.ListScramSecretsOutput{SecretArnList: page, NextToken: next}, nil
}

const tdSecretARN = "arn:aws:secretsmanager:us-east-1:123456789012:secret:AmazonMSK_orders-a1b2c3"

// The SCRAM secrets of the pages read are the cluster's when a later page
// fails.
func TestTlistDev_TheSCRAMSecretsReadBeforeAFailedPageCount(t *testing.T) {
	arn := "arn:aws:kafka:us-east-1:123456789012:cluster/orders/11111111-2222-3333-4444-555555555555-1"
	row := resource.Resource{ID: "orders", Name: "orders", Type: "msk", RawStruct: kafkatypes.Cluster{ClusterArn: aws.String(arn), Provisioned: &kafkatypes.Provisioned{
		ClientAuthentication: &kafkatypes.ClientAuthentication{Sasl: &kafkatypes.Sasl{Scram: &kafkatypes.Scram{Enabled: aws.Bool(true)}}}}}}
	secret := resource.Resource{ID: "AmazonMSK_orders", Name: "AmazonMSK_orders", Type: "secrets", Fields: map[string]string{"arn": tdSecretARN, "secret_name": "AmazonMSK_orders"}}
	got := tdPivot(t, &awsclient.ServiceClients{Region: "us-east-1", MSK: tdSCRAM{}}, "msk", "secrets", row, resource.ResourceCache{"secrets": {Resources: []resource.Resource{secret}}})
	if len(got.ResourceIDs()) != 1 || !got.Truncated() || got.Failure() == nil {
		t.Errorf("msk → secrets: %v truncated=%v failure=%v err=%v, want the secret read as a lower bound with the failure", got.ResourceIDs(), got.Truncated(), got.Failure(), got.Err())
	}
}

// The nodes of the pages read are the cluster's when the page after them fails
// under every tag.
func TestTlistDev_TheNodesReadBeforeAFailedPageCount(t *testing.T) {
	c := &awsclient.ServiceClients{Region: "us-east-1", EC2: tdTaggedNode{}, EKS: tdNoNodegroups{}}
	row := resource.Resource{ID: "prod", Name: "prod", Type: "eks", RawStruct: ekstypes.Cluster{Name: aws.String("prod")}}
	got := tdPivot(t, c, "eks", "ec2", row, nil)
	if !slices.Equal(got.ResourceIDs(), []string{"i-0a1b2c3d4e5f60718"}) || !got.Truncated() {
		t.Errorf("eks → ec2: %v truncated=%v err=%v, want the node read as a lower bound", got.ResourceIDs(), got.Truncated(), got.Err())
	}
}

// Everything one open detail reads (its enrichment, its row check, its related
// checkers, and a re-check beside them) shares one limit: a service with no
// published quota never has more than EnrichmentParallelism calls out.
func TestTlistDev_AnOpenDetailSharesOneLimit(t *testing.T) {
	out := &tdOut{}
	loop := func(ctx context.Context) {
		out.call(tlLatency)
		_ = awsclient.ForEachParallel(ctx, 20, awsclient.EnrichmentParallelism, func(context.Context, int) { out.call(tlLatency) })
		out.call(tlLatency)
	}
	const typ = "eks"
	defs := make([]resource.RelatedDef, 10)
	for i, target := range []string{"ec2", "asg", "ami", "ng", "vpc", "sg", "role", "kms", "logs", "subnet"} {
		defs[i] = resource.RelatedDef{TargetType: target, DisplayName: target, Checker: func(ctx context.Context, _ any, _ resource.Resource, _ resource.ResourceCache) resource.RelatedCheckResult {
			loop(ctx)
			return awsclient.NotRead(target)
		}}
	}
	resource.SetRelatedForTest(typ, defs)
	t.Cleanup(func() { resource.CleanupRelatedForTest(typ) })
	resource.SetDetailEnricherForTest(typ, func(ctx context.Context, _ any, r resource.Resource) (resource.Resource, error) {
		loop(ctx)
		return r, nil
	})
	t.Cleanup(func() { resource.CleanupDetailEnricherForTest(typ) })
	awsclient.SetWave2EnricherForTest(t, typ, awsclient.IssueEnricher{Signals: awsclient.CannedSignalsForTest(func(ctx context.Context, _ *awsclient.ServiceClients, _ []resource.Resource, _ resource.ResourceCache) (awsclient.IssueEnricherResult, error) {
		loop(ctx)
		return awsclient.IssueEnricherResult{}, nil
	}, awsclient.CodeEKSVersionUnsupported)})

	core := runtime.New(session.New(), nil)
	core.Session().Clients = &awsclient.ServiceClients{Region: "us-east-1"}
	row := resource.Resource{ID: "prod", Name: "prod", Type: typ, Fields: map[string]string{"status": "ACTIVE"}, RawStruct: ekstypes.Cluster{Name: aws.String("prod")}}
	core.Session().RowStore.Observe(typ, []resource.Resource{row}, nil, session.OriginFetch, false)
	core.Session().EnrichmentTruncatedIDs[typ] = map[string]string{"prod": awsclient.CheckCap}
	synctest.Test(t, func(t *testing.T) {
		_, tasks := core.BeginDetailOperation(typ, row, "", false)
		tasks = append(tasks, core.RecheckDetail(typ, row, "", false, true)...)
		var kinds []runtime.TaskKind
		for _, task := range tasks {
			kinds = append(kinds, task.Key.Kind)
		}
		if want := []runtime.TaskKind{runtime.KindEnrichDetail, runtime.KindEnrichRow, runtime.KindRelatedCheck, runtime.KindRelatedCheck}; !slices.Equal(kinds, want) {
			t.Fatalf("tasks = %v, want %v", kinds, want)
		}
		var wg sync.WaitGroup
		for _, task := range tasks {
			wg.Go(func() {
				if _, err := core.ExecuteTask(t.Context(), task); err != nil {
					t.Errorf("%v: %v", task.Key, err)
				}
			})
		}
		wg.Wait()
	})
	if want := 22 * 22; out.calls != want {
		t.Errorf("%d calls, want %d", out.calls, want)
	}
	if out.most != awsclient.EnrichmentParallelism {
		t.Errorf("at most %d calls were out at once, want %d", out.most, awsclient.EnrichmentParallelism)
	}
}
