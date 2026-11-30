// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
	"github.com/aws/smithy-go"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/demo/fakes"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
)

// A detail enrichment whose event names no type still reads as one sentence:
// the subject's words are separated by one space.
func TestT11bDev_EnrichFailureLineWithNoTypeHasNoDoubleSpace(t *testing.T) {
	ctrl := newTestController(t)
	ctrl.Handle(messages.EnrichDetailResult{ResourceID: "i-0acme1234567890ab", Err: errors.New("connection reset")})
	lines := ctrl.ErrorHistoryLines()
	if len(lines) == 0 {
		t.Fatal("the enrich failure left no error log entry")
	}
	if last := lines[len(lines)-1]; strings.Contains(last, "  ") || !strings.Contains(last, "background check of i-0acme1234567890ab: connection reset") {
		t.Errorf("enrich failure line %q, want \"background check of i-0acme1234567890ab: connection reset\"", last)
	}
}

// t11bGoneTemplateEC2 answers a launch template named by name the way EC2
// answers one deleted since it was named.
type t11bGoneTemplateEC2 struct {
	*fakes.EC2Fake
}

func (t11bGoneTemplateEC2) DescribeLaunchTemplateVersions(_ context.Context, in *ec2.DescribeLaunchTemplateVersionsInput, _ ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplateVersionsOutput, error) {
	if in.LaunchTemplateName != nil {
		return nil, &smithy.GenericAPIError{Code: "InvalidLaunchTemplateName.NotFoundException", Message: "The specified launch template, with template name acme-ng-lt, does not exist."}
	}
	return nil, &smithy.GenericAPIError{Code: "InvalidLaunchTemplateId.NotFound", Message: "The specified launch template, with template ID lt-0acme00000000ng1, does not exist."}
}

func t11bRelatedChecker(t *testing.T, source, target string) resource.RelatedChecker {
	t.Helper()
	for _, def := range catalog.FindAny(source).Related {
		if def.TargetType == target {
			return def.Checker
		}
	}
	t.Fatalf("%s has no %s pivot", source, target)
	return nil
}

// A launch template deleted since a node group or an Auto Scaling group
// named it by name has no image to relate to and is no failure: EC2 answers
// InvalidLaunchTemplateName.NotFoundException for it.
func TestT11bDev_TemplateNamedByNameAndDeletedIsNone(t *testing.T) {
	ec2Fake := t11bGoneTemplateEC2{EC2Fake: fakes.NewEC2()}
	ng := &ekstypes.Nodegroup{
		NodegroupName:  aws.String("acme-workers"),
		ClusterName:    aws.String("acme-prod"),
		NodegroupArn:   aws.String("arn:aws:eks:us-east-1:123456789012:nodegroup/acme-prod/acme-workers/0ac1d2e3-f4a5-b6c7-d8e9-f0a1b2c3d4e5"),
		Status:         ekstypes.NodegroupStatusActive,
		ScalingConfig:  &ekstypes.NodegroupScalingConfig{DesiredSize: aws.Int32(1), MinSize: aws.Int32(1), MaxSize: aws.Int32(1)},
		LaunchTemplate: &ekstypes.LaunchTemplateSpecification{Name: aws.String("acme-ng-lt"), Version: aws.String("3")},
	}
	clients := &awsclient.ServiceClients{EKS: eksMinimalMocksForNG("acme-prod", "acme-workers", ng), EC2: ec2Fake}
	page, err := resource.GetPaginatedFetcher("ng")(context.Background(), clients, "")
	if err != nil {
		t.Errorf("ng fetcher over a deleted template: %v, want no failure", err)
	}
	if len(page.Resources) != 1 {
		t.Fatalf("fetched %d node groups, want 1", len(page.Resources))
	}
	if got := t11bRelatedChecker(t, "ng", "ami")(context.Background(), clients, page.Resources[0], nil); got.State() != domain.RelatedResolved || got.Err() != nil || len(got.ResourceIDs()) != 0 {
		t.Errorf("ng → ami over a deleted template = %v (state %v), want none", got.ResourceIDs(), got.State())
	}

	group := resource.Resource{ID: "acme-asg", Name: "acme-asg", RawStruct: asgtypes.AutoScalingGroup{
		AutoScalingGroupName: aws.String("acme-asg"),
		LaunchTemplate:       &asgtypes.LaunchTemplateSpecification{LaunchTemplateName: aws.String("acme-ng-lt"), Version: aws.String("3")},
	}}
	if got := t11bRelatedChecker(t, "asg", "ami")(context.Background(), &awsclient.ServiceClients{EC2: ec2Fake}, group, nil); got.State() != domain.RelatedResolved || got.Err() != nil || got.Truncated() {
		t.Errorf("asg → ami over a deleted template = %v (state %v, truncated %v), want a definite none", got.ResourceIDs(), got.State(), got.Truncated())
	}
}

// The repository row and the image list name the same newest image: two
// images pushed at one instant are ordered by digest in both.
func TestT11bDev_ECRNewestImageIsOneFact(t *testing.T) {
	pushed := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	images := []ecrtypes.ImageDetail{
		{ImageDigest: aws.String("sha256:bbbb"), ImagePushedAt: aws.Time(pushed), RepositoryName: aws.String(ecrRepo1),
			ImageScanFindingsSummary: &ecrtypes.ImageScanFindingsSummary{FindingSeverityCounts: map[string]int32{string(ecrtypes.FindingSeverityCritical): 3}}},
		{ImageDigest: aws.String("sha256:aaaa"), ImagePushedAt: aws.Time(pushed), RepositoryName: aws.String(ecrRepo1),
			ImageScanFindingsSummary: &ecrtypes.ImageScanFindingsSummary{FindingSeverityCounts: map[string]int32{}}},
	}
	list, err := awsclient.FetchECRImages(context.Background(), t11bECRFake{images: images}, map[string]string{"repository_name": ecrRepo1}, "")
	if err != nil || len(list.Resources) != 2 {
		t.Fatalf("FetchECRImages: %v, %d rows", err, len(list.Resources))
	}
	result, err := awsclient.EnrichECRRepository(context.Background(), &awsclient.ServiceClients{ECR: t11bECRRepoFake{ECRFake: fakes.NewECR(), images: images}}, ecrRepoResources(ecrRepo1), nil)
	if err != nil {
		t.Fatalf("EnrichECRRepository: %v", err)
	}
	wantCritical := "0"
	if list.Resources[0].ID == "sha256:bbbb" {
		wantCritical = "3"
	}
	if got := result.FieldUpdates[ecrRepo1]["critical_vulns"]; got != wantCritical {
		t.Errorf("repository critical_vulns = %q, want %q: the newest image the list shows first is %s", got, wantCritical, list.Resources[0].ID)
	}
}

type t11bECRRepoFake struct {
	*fakes.ECRFake
	images []ecrtypes.ImageDetail
}

func (f t11bECRRepoFake) DescribeImages(ctx context.Context, in *ecr.DescribeImagesInput, o ...func(*ecr.Options)) (*ecr.DescribeImagesOutput, error) {
	return t11bECRFake{images: f.images}.DescribeImages(ctx, in, o...)
}

// A state name may hold a newline; the AWS token after it still reaches AWS
// whole.
func TestT11bDev_SFNStateNameWithNewlineCrossesPages(t *testing.T) {
	entered := t11bEvent(2, sfntypes.HistoryEventTypeTaskStateEntered)
	entered.StateEnteredEventDetails = &sfntypes.StateEnteredEventDetails{Name: aws.String("Charge\nCard")}
	fake := t11bSFNFake{pages: map[string]*sfn.GetExecutionHistoryOutput{
		"":                   {Events: []sfntypes.HistoryEvent{entered}, NextToken: aws.String("sfn-history-page-2")},
		"sfn-history-page-2": {Events: []sfntypes.HistoryEvent{t11bEvent(3, sfntypes.HistoryEventTypeTaskStarted)}},
	}}
	parent := map[string]string{"execution_arn": "arn:aws:states:us-east-1:123456789012:execution:acme-checkout:run-1001"}
	first, err := awsclient.FetchSFNExecutionHistory(context.Background(), fake, parent, "")
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	second, err := awsclient.FetchSFNExecutionHistory(context.Background(), fake, parent, first.Pagination.NextToken)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if got := second.Resources[0].Fields["state_name"]; got != "Charge\nCard" {
		t.Errorf("page 2 State = %q, want %q", got, "Charge\nCard")
	}
}

// A YAML or JSON view of the detail already open is a view of it: the
// detail's enrichment is not run again and its failure is logged once.
func TestT11bDev_TextViewOfAnOpenDetailDoesNotRerunItsEnrichment(t *testing.T) {
	for _, kind := range []app.ActionKind{app.ActionOpenYAML, app.ActionOpenJSON} {
		b := t11bOpenAgreement(t)
		_, tasks := b.ctrl.Apply(app.Action{Kind: kind})
		if n := b.runEnrich(t, tasks); n != 0 {
			t.Errorf("%v over the open detail dispatched %d detail enrichments, want 0", kind, n)
		}
		if got := b.enrichLines(); len(got) != 1 {
			t.Errorf("%v: error log holds %d enrich entries, want the one from the open: %q", kind, len(got), got)
		}
	}
}

// A related re-check under the still-active operation reads AWS again: its
// calls are a pass of their own and are not answered from the memo the
// operation's first pass filled.
func TestT11bDev_RelatedRecheckReadsAWSAgain(t *testing.T) {
	child := transferAgreementsChildShortName(t)
	resource.SetRelatedForTest(child, []resource.RelatedDef{{TargetType: "sg", DisplayName: "Security Groups", Checker: noopChecker}})
	t.Cleanup(func() { resource.CleanupRelatedForTest(child) })
	b := t11bOpenAgreement(t)
	_, first := b.ctrl.Apply(app.Action{Kind: app.ActionToggleRelated})
	_, again := b.ctrl.Apply(app.Action{Kind: app.ActionToggleRelated})
	var passes []uint64
	for _, tasks := range [][]runtime.TaskRequest{first, again} {
		for _, task := range tasks {
			if p, ok := task.Payload.(runtime.RelatedCheckPayload); ok {
				passes = append(passes, p.Op.Pass)
			}
		}
	}
	if len(passes) != 1 || passes[0] == 0 {
		t.Fatalf("related re-check passes = %v, want one re-check in a pass after the first", passes)
	}

	ledger := awsclient.NewCallLedger()
	api := awsclient.NewCoalescingSFNWithLedger(fakes.NewSFN(), ledger)
	in := &sfn.DescribeStateMachineInput{StateMachineArn: aws.String("arn:aws:states:us-east-1:123456789012:stateMachine:order-fulfillment-workflow")}
	for _, pass := range []uint64{0, 0, passes[0]} {
		ctx := awsclient.WithDetailPass(awsclient.WithDetailOp(context.Background(), 7), pass)
		_, _ = api.DescribeStateMachine(ctx, in)
	}
	executed := 0
	for _, r := range ledger.Records() {
		if r.Outcome == awsclient.CallExecuted {
			executed++
		}
	}
	if executed != 2 {
		t.Errorf("DescribeStateMachine executed %d times over two calls of pass 0 and one of pass %d, want 2", executed, passes[0])
	}
}

// A row the sweep left at its cap is checked on demand when its detail opens.
// A detail opened above it before that check reported discards the answer, so
// going back runs the check again; once it has reported, going back does not.
func TestT11bDev_BackRerunsARowCheckANewerOperationDiscarded(t *testing.T) {
	c, core := newDetailParityHeadlessController(t)
	const typ, a, b = "ecs", "acme-services", "acme-batch"
	row := func(id string) resource.Resource {
		return resource.Resource{ID: id, Name: id, Type: typ, Fields: map[string]string{"name": id, "status": "ACTIVE"},
			RawStruct: ecstypes.Cluster{ClusterName: aws.String(id), ClusterArn: aws.String("arn:aws:ecs:us-east-1:123456789012:cluster/" + id), Status: aws.String("ACTIVE")}}
	}
	c.Apply(app.Action{Kind: app.ActionCommand, Arg: typ})
	c.ApplyResourcesLoaded(typ, []resource.Resource{row(a), row(b)}, nil, false)
	core.Session().EnrichmentTruncatedIDs[typ] = map[string]string{a: awsclient.CheckCap}
	_, open := c.Apply(app.Action{Kind: app.ActionSelect})
	if findTaskKind(open, runtime.KindEnrichRow) == nil {
		t.Fatalf("precondition: opening the capped row dispatched %v, want its row check", taskKindsOf(open))
	}

	pushB := func() {
		c.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{ID: runtime.ScreenDetail, Context: runtime.ScreenContext{ResourceType: typ, ResourceID: b}}})
		c.EnsureDetailState(row(b), typ)
		c.BeginDetailWorkload(typ, row(b), false, false)
	}
	pushB()
	_, back := c.Apply(app.Action{Kind: app.ActionBack})
	if findTaskKind(back, runtime.KindEnrichRow) == nil {
		t.Errorf("Back onto a detail whose row check was discarded dispatched %v, want the row check again", taskKindsOf(back))
	}

	delete(core.Session().EnrichmentTruncatedIDs[typ], a)
	pushB()
	_, back = c.Apply(app.Action{Kind: app.ActionBack})
	if findTaskKind(back, runtime.KindEnrichRow) != nil {
		t.Errorf("Back onto a detail whose row check reported dispatched %v, want no row check", taskKindsOf(back))
	}
}
