// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	apigwtypes "github.com/aws/aws-sdk-go-v2/service/apigatewayv2/types"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	ebtypes "github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
	"github.com/aws/aws-sdk-go-v2/service/transfer"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/demo/fakes"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// A stage limit of zero is not a missing limit: API Gateway rejects every
// request over a burst or rate of 0 with HTTP 429, so the stage throttles all
// of its traffic. A stage with real limits raises nothing.
func TestT11b_APIGWZeroThrottleLimitIsAStageThatRejectsEveryRequest(t *testing.T) {
	logs := &apigwtypes.AccessLogSettings{
		DestinationArn: aws.String("arn:aws:logs:us-east-1:123456789012:log-group:/aws/apigateway/acme-orders"),
		Format:         aws.String(`{"requestId":"$context.requestId"}`),
	}
	stage := func(name string, rs *apigwtypes.RouteSettings) apigwtypes.Stage {
		return apigwtypes.Stage{StageName: aws.String(name), DeploymentId: aws.String("dpl4a1"), AutoDeploy: aws.Bool(true), DefaultRouteSettings: rs, AccessLogSettings: logs}
	}
	const burstAPI, rateAPI, healthyAPI = "api0burst01", "api0rate001", "apihealthy1"
	fake := &apigwGetStagesFake{results: map[string][]apigwtypes.Stage{
		burstAPI:   {stage("$default", &apigwtypes.RouteSettings{ThrottlingBurstLimit: aws.Int32(0), ThrottlingRateLimit: aws.Float64(1000)})},
		rateAPI:    {stage("prod", &apigwtypes.RouteSettings{ThrottlingBurstLimit: aws.Int32(500), ThrottlingRateLimit: aws.Float64(0)})},
		healthyAPI: {stage("prod", &apigwtypes.RouteSettings{ThrottlingBurstLimit: aws.Int32(500), ThrottlingRateLimit: aws.Float64(1000)})},
	}}
	result, err := awsclient.EnrichAPIGatewayStage(context.Background(), &awsclient.ServiceClients{APIGatewayV2: fake}, apigwResources(burstAPI, rateAPI, healthyAPI), nil)
	if err != nil {
		t.Fatalf("EnrichAPIGatewayStage: %v", err)
	}
	const code = domain.FindingCode("apigw.stage-config-issues")
	for _, id := range []string{burstAPI, rateAPI} {
		if !hasCode(result.Findings[id], code) {
			t.Errorf("%s: findings %v lack %s", id, result.Findings[id], code)
			continue
		}
		var issues []string
		for _, row := range result.AttentionDetails[id][code].Rows {
			if row.Label == "Issue" {
				issues = append(issues, row.Value)
			}
		}
		text := strings.Join(issues, " | ")
		if !strings.Contains(text, "429") || strings.Contains(text, "no throttling") || strings.Contains(text, "DoS") {
			t.Errorf("%s: Issue rows %q, want the stage worded as one that rejects every request with HTTP 429", id, text)
		}
	}
	if fs := result.Findings[healthyAPI]; len(fs) != 0 {
		t.Errorf("%s with real limits and access logs: findings %v, want none", healthyAPI, fs)
	}
	if d := catalog.Detail(code); strings.Contains(d, "no request throttle") || strings.Contains(d, "absorbs whatever load") {
		t.Errorf("Detail %q says the stage has no throttle; the check reads limits of zero, which throttle every request", d)
	}
}

// A partial job is a job: the count before "of" and the total after it are
// both jobs of the plan in the window, never resources. A plan that ran every
// hour and had one PARTIAL job says one of its 24 jobs was partial.
func TestT11b_BackupPartialPhraseCountsJobs(t *testing.T) {
	const planID = "acme-hourly-plan"
	var jobs []backuptypes.BackupJob
	for i := range 24 {
		state := backuptypes.BackupJobStateCompleted
		if i == 5 {
			state = backuptypes.BackupJobStatePartial
		}
		jobs = append(jobs, inWindowJobAt(fmt.Sprintf("job-hourly-%02d", i), state, planID, -time.Duration(i)*time.Hour-time.Minute))
	}
	fake := &backupJobsOnlyFake{jobs: append(jobs, inWindowJobAt("job-clean-00", backuptypes.BackupJobStateCompleted, "acme-clean-plan", -time.Hour))}
	result, err := awsclient.EnrichBackupJobs(context.Background(), backupJobsFakeClients(fake), []resource.Resource{{ID: planID, Name: planID}, {ID: "acme-clean-plan", Name: "acme-clean-plan"}}, nil)
	if err != nil {
		t.Fatalf("EnrichBackupJobs: %v", err)
	}
	fs := result.Findings[planID]
	if len(fs) != 1 {
		t.Fatalf("plan findings = %v, want the partial-job finding", fs)
	}
	f := fs[0]
	if !strings.HasPrefix(f.Phrase, "partial: 1 of 24 ") || !strings.Contains(f.Phrase, "job") || strings.Contains(f.Phrase, "resource") {
		t.Errorf("Phrase = %q, want it to count jobs: 1 of the 24 jobs in the window", f.Phrase)
	}
	if got := result.FieldUpdates[planID]["status"]; got != f.Phrase {
		t.Errorf("status cell = %q, want the phrase %q", got, f.Phrase)
	}
	if d := catalog.Detail(f.Code); strings.Contains(d, "skipped some of the resources") {
		t.Errorf("Detail %q counts resources; the check counted jobs by state", d)
	}
	if fs := result.Findings["acme-clean-plan"]; len(fs) != 0 {
		t.Errorf("plan with only completed jobs: findings %v, want none", fs)
	}
}

// EC2 reports a volume's CreateTime and no detach time, so the age an orphan
// check can state is the volume's own. A volume created 400 days ago and
// detached an hour ago is 400 days old; nothing says how long it has been
// unattached.
func TestT11b_EBSOrphanAgeIsTheVolumeAge(t *testing.T) {
	created := time.Now().Add(-400*24*time.Hour - time.Hour)
	mock := &mockEC2DescribeVolumesClient{output: &ec2.DescribeVolumesOutput{Volumes: []ec2types.Volume{
		{VolumeId: aws.String("vol-0acme400days0001"), State: ec2types.VolumeStateAvailable, Size: aws.Int32(100), VolumeType: ec2types.VolumeTypeGp3, Encrypted: aws.Bool(true), AvailabilityZone: aws.String("us-east-1a"), CreateTime: &created},
		{VolumeId: aws.String("vol-0acmeattached0002"), State: ec2types.VolumeStateInUse, Size: aws.Int32(100), VolumeType: ec2types.VolumeTypeGp3, Encrypted: aws.Bool(true), AvailabilityZone: aws.String("us-east-1a"), CreateTime: &created,
			Attachments: []ec2types.VolumeAttachment{{InstanceId: aws.String("i-0acme0000000001"), State: ec2types.VolumeAttachmentStateAttached}}},
	}}}
	rows, err := collectAllPages(func(token string) (resource.FetchResult, error) {
		return awsclient.FetchEBSVolumesPage(context.Background(), mock, token)
	})
	if err != nil {
		t.Fatalf("FetchEBSVolumesPage: %v", err)
	}
	byID := map[string]resource.Resource{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	orphan := byID["vol-0acme400days0001"]
	if !hasCode(orphan.Findings, awsclient.CodeEBSOrphanUnattached) {
		t.Fatalf("unattached 400-day-old volume: findings %v lack %s", orphan.Findings, awsclient.CodeEBSOrphanUnattached)
	}
	var phrase string
	for _, f := range orphan.Findings {
		if f.Code == awsclient.CodeEBSOrphanUnattached {
			phrase = f.Phrase
		}
	}
	saysVolumeAge := strings.Contains(phrase, "old") || strings.Contains(phrase, "created") || strings.Contains(phrase, "age")
	if !strings.Contains(phrase, "400d") || !saysVolumeAge || phrase == "orphan: unattached 400d" {
		t.Errorf("Phrase = %q, want the 400d stated as the volume's age, not as time spent unattached", phrase)
	}
	if d := catalog.Detail(awsclient.CodeEBSOrphanUnattached); strings.Contains(d, "since it was created") || strings.Contains(d, "never") {
		t.Errorf("Detail %q claims the volume has been unattached since creation; AWS reports no detach time", d)
	}
	if hasCode(byID["vol-0acmeattached0002"].Findings, awsclient.CodeEBSOrphanUnattached) {
		t.Errorf("attached volume carries %s", awsclient.CodeEBSOrphanUnattached)
	}
}

// The cluster check reads two counts: tasks pending, and running tasks
// against registered container instances. It reads no service and no desired
// count, so its Detail compares nothing with what services asked for.
func TestT11b_ECSClusterDetailStatesOnlyTheCountsTheCheckReads(t *testing.T) {
	d := catalog.Detail("ecs.cluster-issue")
	if strings.Contains(d, "asked for") || strings.Contains(d, "fewer running") {
		t.Errorf("Detail %q compares running tasks with a desired count the check never reads", d)
	}
	if !strings.Contains(d, "pending") || !strings.Contains(d, "container instance") {
		t.Errorf("Detail %q, want it to name the two facts read: pending tasks, and registered container instances with no running task", d)
	}
}

// AWS refuses DeleteVpcPeeringConnection for a connection that is failed or
// rejected, and keeps an ended request listed for a while on its own; the step
// open to the operator is a new request.
func TestT11b_VpcPeerEndedStatesDoNotSayDelete(t *testing.T) {
	for _, code := range []domain.FindingCode{"vpc-peer.warn.expired", "vpc-peer.broken.rejected", "vpc-peer.broken.failed"} {
		d := catalog.Detail(code)
		if d == "" {
			t.Errorf("%s has no Detail", code)
			continue
		}
		if strings.Contains(strings.ToLower(d), "delete") {
			t.Errorf("%s Detail %q tells the operator to delete the connection", code, d)
		}
		if !strings.Contains(d, "listed") || !strings.Contains(d, "new") || !strings.Contains(d, "request") {
			t.Errorf("%s Detail %q, want: AWS keeps the record listed for a time, and the next step is a new request", code, d)
		}
	}
}

// A request in initiating-request has not reached pending-acceptance, and
// AcceptVpcPeeringConnection takes only a request in pending-acceptance.
func TestT11b_VpcPeerInitiatingCannotBeAcceptedYet(t *testing.T) {
	d := catalog.Detail("vpc-peer.warn.initiating")
	if strings.Contains(d, "approve") || strings.Contains(d, "Have the accepter") {
		t.Errorf("Detail %q asks for an acceptance AWS does not take in this state", d)
	}
	if !strings.Contains(d, "pending-acceptance") && !strings.Contains(d, "pending acceptance") {
		t.Errorf("Detail %q, want it to say the request is not yet in pending-acceptance", d)
	}
}

// t11bECRFake pages DescribeImages the way ECR does: MaxResults images a
// page, 100 when unset, at most 1000.
type t11bECRFake struct {
	images []ecrtypes.ImageDetail
}

func (f t11bECRFake) DescribeImages(_ context.Context, in *ecr.DescribeImagesInput, _ ...func(*ecr.Options)) (*ecr.DescribeImagesOutput, error) {
	size := int(aws.ToInt32(in.MaxResults))
	if size == 0 {
		size = 100
	}
	size = min(size, 1000)
	start := 0
	if in.NextToken != nil {
		n, err := strconv.Atoi(strings.TrimPrefix(*in.NextToken, "ecr-page-"))
		if err != nil {
			return nil, fmt.Errorf("InvalidParameterException: bad nextToken %q", *in.NextToken)
		}
		start = n
	}
	end := min(start+size, len(f.images))
	out := &ecr.DescribeImagesOutput{ImageDetails: append([]ecrtypes.ImageDetail(nil), f.images[start:end]...)}
	if end < len(f.images) {
		out.NextToken = aws.String("ecr-page-" + strconv.Itoa(end))
	}
	return out, nil
}

// A repository of 150 images whose newest image is the 121st DescribeImages
// returns. The first screen either shows that image first, or keeps the order
// AWS returned instead of a sort of one page presented as the list's order.
func TestT11b_ECRImagesFirstScreenShowsTheNewestImage(t *testing.T) {
	base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	const newest = 120
	var images []ecrtypes.ImageDetail
	for i := range 150 {
		pushed := base.Add(time.Duration(i) * time.Hour)
		if i == newest {
			pushed = base.Add(1000 * time.Hour)
		}
		images = append(images, ecrtypes.ImageDetail{
			ImageDigest:      aws.String(fmt.Sprintf("sha256:%064x", i+1)),
			ImageTags:        []string{fmt.Sprintf("v1.%d.0", i)},
			ImagePushedAt:    aws.Time(pushed),
			ImageSizeInBytes: aws.Int64(52428800),
			RepositoryName:   aws.String("acme-api"),
			RegistryId:       aws.String("123456789012"),
		})
	}
	res, err := awsclient.FetchECRImages(context.Background(), t11bECRFake{images: images}, map[string]string{
		"repository_name": "acme-api",
		"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/acme-api",
	}, "")
	if err != nil {
		t.Fatalf("FetchECRImages: %v", err)
	}
	if len(res.Resources) == 0 {
		t.Fatal("no images on the first screen")
	}
	newestDigest := aws.ToString(images[newest].ImageDigest)
	if res.Resources[0].ID == newestDigest {
		return
	}
	for i, r := range res.Resources {
		if r.ID != aws.ToString(images[i].ImageDigest) {
			t.Fatalf("first row is %s, not the newest image %s, and the rows are not in the order DescribeImages returned (row %d is %s, want %s): one page sorted is shown as the repository's order",
				res.Resources[0].ID, newestDigest, i, r.ID, aws.ToString(images[i].ImageDigest))
		}
	}
}

type t11bSFNFake struct {
	pages map[string]*sfn.GetExecutionHistoryOutput
}

func (f t11bSFNFake) GetExecutionHistory(_ context.Context, in *sfn.GetExecutionHistoryInput, _ ...func(*sfn.Options)) (*sfn.GetExecutionHistoryOutput, error) {
	key := aws.ToString(in.NextToken)
	out, ok := f.pages[key]
	if !ok {
		return nil, fmt.Errorf("InvalidToken: %q", key)
	}
	return out, nil
}

func t11bEvent(id int64, typ sfntypes.HistoryEventType) sfntypes.HistoryEvent {
	return sfntypes.HistoryEvent{Id: id, PreviousEventId: id - 1, Type: typ, Timestamp: aws.Time(time.Date(2026, 6, 1, 12, 0, int(id), 0, time.UTC))}
}

// GetExecutionHistory pages by event, so a state entered on one page has its
// Task and Lambda events on the next. The state they belong to is the one
// last entered before them, whichever page it was read on.
func TestT11b_SFNHistoryNextPageKeepsTheStateName(t *testing.T) {
	entered := t11bEvent(2, sfntypes.HistoryEventTypeTaskStateEntered)
	entered.StateEnteredEventDetails = &sfntypes.StateEnteredEventDetails{Name: aws.String("ChargeCard"), Input: aws.String(`{"order":"acme-1001"}`)}
	scheduled := t11bEvent(3, sfntypes.HistoryEventTypeTaskScheduled)
	scheduled.TaskScheduledEventDetails = &sfntypes.TaskScheduledEventDetails{Resource: aws.String("invoke"), ResourceType: aws.String("lambda"), Region: aws.String("us-east-1"), Parameters: aws.String(`{}`)}
	lambdaStarted := t11bEvent(5, sfntypes.HistoryEventTypeLambdaFunctionStarted)
	execFailed := t11bEvent(6, sfntypes.HistoryEventTypeExecutionFailed)
	execFailed.ExecutionFailedEventDetails = &sfntypes.ExecutionFailedEventDetails{Error: aws.String("States.TaskFailed")}
	fake := t11bSFNFake{pages: map[string]*sfn.GetExecutionHistoryOutput{
		"":                   {Events: []sfntypes.HistoryEvent{t11bEvent(1, sfntypes.HistoryEventTypeExecutionStarted), entered, scheduled}, NextToken: aws.String("sfn-history-page-2")},
		"sfn-history-page-2": {Events: []sfntypes.HistoryEvent{t11bEvent(4, sfntypes.HistoryEventTypeTaskStarted), lambdaStarted, execFailed}},
	}}
	parent := map[string]string{"execution_arn": "arn:aws:states:us-east-1:123456789012:execution:acme-checkout:run-1001"}
	first, err := awsclient.FetchSFNExecutionHistory(context.Background(), fake, parent, "")
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if first.Pagination == nil || !first.Pagination.IsTruncated || first.Pagination.NextToken == "" {
		t.Fatalf("first page pagination = %+v, want a continuation", first.Pagination)
	}
	second, err := awsclient.FetchSFNExecutionHistory(context.Background(), fake, parent, first.Pagination.NextToken)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	want := map[string]string{"4": "ChargeCard", "5": "ChargeCard", "6": "—"}
	for _, r := range second.Resources {
		if w, ok := want[r.ID]; ok && r.Fields["state_name"] != w {
			t.Errorf("page 2 event %s (%s) State = %q, want %q", r.ID, r.Fields["event_type"], r.Fields["state_name"], w)
		}
	}
	if len(second.Resources) != 3 {
		t.Errorf("page 2 holds %d events, want 3", len(second.Resources))
	}
}

type t11bTransferFake struct {
	awsclient.TransferAPI
	denyProfile string
}

func (f *t11bTransferFake) DescribeProfile(ctx context.Context, in *transfer.DescribeProfileInput, opts ...func(*transfer.Options)) (*transfer.DescribeProfileOutput, error) {
	if aws.ToString(in.ProfileId) == f.denyProfile {
		return nil, t577Denied("Transfer", "DescribeProfile", "transfer:DescribeProfile")
	}
	return f.TransferAPI.DescribeProfile(ctx, in, opts...)
}

// The agreement enricher reads two profiles and their certificates; a refusal
// on one of them is phrased by the one partial-batch phrasing, which names
// the profile it could not read.
func TestT11b_TransferAgreementEnrichFailureNamesTheProfile(t *testing.T) {
	child := transferAgreementsChildShortName(t)
	enrich := resource.GetDetailEnricher(child)
	if enrich == nil {
		t.Fatalf("no DetailEnricher registered for %q", child)
	}
	agreement := mustFindTransferResource(t, fetchTransferAgreementsForServer(t, fixtures.ProdAS2GatewayID), fixtures.AgreementProdPartnerID)
	fake := &t11bTransferFake{TransferAPI: fakes.NewTransfer(), denyProfile: fixtures.PartnerProfileID}
	_, err := enrich(context.Background(), &awsclient.DetailEnrichmentCtx{Clients: &awsclient.ServiceClients{Transfer: fake}}, agreement)
	if err == nil {
		t.Fatal("enricher returned nil error with DescribeProfile refused")
	}
	if msg := err.Error(); !strings.Contains(msg, "DescribeProfile") || !strings.Contains(msg, "(e.g. "+fixtures.PartnerProfileID+")") {
		t.Errorf("enrich error = %q, want the partial-batch line naming DescribeProfile and (e.g. %s)", msg, fixtures.PartnerProfileID)
	}

	_, err = enrich(context.Background(), &awsclient.DetailEnrichmentCtx{Clients: &awsclient.ServiceClients{Transfer: fakes.NewTransfer()}}, agreement)
	if err != nil {
		t.Errorf("enricher with every read answered: %v, want nil", err)
	}
}

type t11bEventBridgeFake struct {
	awsclient.EventBridgeAPI
	targetBuses map[string][]string
}

func (f *t11bEventBridgeFake) ListEventBuses(context.Context, *eventbridge.ListEventBusesInput, ...func(*eventbridge.Options)) (*eventbridge.ListEventBusesOutput, error) {
	return &eventbridge.ListEventBusesOutput{EventBuses: []ebtypes.EventBus{
		{Name: aws.String("default"), Arn: aws.String("arn:aws:events:us-east-1:123456789012:event-bus/default")},
		{Name: aws.String("acme-orders"), Arn: aws.String("arn:aws:events:us-east-1:123456789012:event-bus/acme-orders")},
	}}, nil
}

func (f *t11bEventBridgeFake) ListRules(_ context.Context, in *eventbridge.ListRulesInput, _ ...func(*eventbridge.Options)) (*eventbridge.ListRulesOutput, error) {
	switch aws.ToString(in.EventBusName) {
	case "acme-orders":
		return &eventbridge.ListRulesOutput{Rules: []ebtypes.Rule{{
			Name:         aws.String("acme-order-placed"),
			Arn:          aws.String("arn:aws:events:us-east-1:123456789012:rule/acme-orders/acme-order-placed"),
			State:        ebtypes.RuleStateEnabled,
			EventPattern: aws.String(`{"source":["acme.orders"]}`),
		}}}, nil
	case "", "default":
		return &eventbridge.ListRulesOutput{Rules: []ebtypes.Rule{{
			Name:               aws.String("acme-nightly"),
			Arn:                aws.String("arn:aws:events:us-east-1:123456789012:rule/acme-nightly"),
			EventBusName:       aws.String("default"),
			State:              ebtypes.RuleStateEnabled,
			ScheduleExpression: aws.String("cron(0 3 * * ? *)"),
		}}}, nil
	}
	return &eventbridge.ListRulesOutput{}, nil
}

func (f *t11bEventBridgeFake) ListTargetsByRule(_ context.Context, in *eventbridge.ListTargetsByRuleInput, _ ...func(*eventbridge.Options)) (*eventbridge.ListTargetsByRuleOutput, error) {
	rule := aws.ToString(in.Rule)
	f.targetBuses[rule] = append(f.targetBuses[rule], aws.ToString(in.EventBusName))
	return &eventbridge.ListTargetsByRuleOutput{Targets: []ebtypes.Target{{Id: aws.String("t1"), Arn: aws.String("arn:aws:lambda:us-east-1:123456789012:function:acme-" + rule)}}}, nil
}

// ListRules answers for the bus it was asked about, so a rule listed from a
// custom bus is on that bus even when the answer leaves EventBusName empty.
// The row and every targets read after it name that bus.
func TestT11b_EBRuleListedFromACustomBusStaysOnIt(t *testing.T) {
	fake := &t11bEventBridgeFake{targetBuses: map[string][]string{}}
	page, err := awsclient.FetchEventBridgeRulesPage(context.Background(), fake, "")
	if err != nil {
		t.Fatalf("FetchEventBridgeRulesPage: %v", err)
	}
	byName := map[string]resource.Resource{}
	for _, r := range page.Resources {
		byName[r.Name] = r
	}
	custom, ok := byName["acme-order-placed"]
	if !ok {
		t.Fatalf("no acme-order-placed row among %v", page.Resources)
	}
	if custom.ID != "acme-orders/acme-order-placed" || custom.Fields["event_bus"] != "acme-orders" {
		t.Errorf("custom-bus rule: ID %q, event_bus %q, want acme-orders/acme-order-placed on bus acme-orders", custom.ID, custom.Fields["event_bus"])
	}
	if d := byName["acme-nightly"]; d.ID != "default/acme-nightly" || d.Fields["event_bus"] != "default" {
		t.Errorf("default-bus rule: ID %q, event_bus %q, want default/acme-nightly on bus default", d.ID, d.Fields["event_bus"])
	}

	clients := &awsclient.ServiceClients{EventBridge: fake}
	if _, err := awsclient.EnrichEventBridgeRuleTargets(context.Background(), clients, []resource.Resource{custom}, nil); err != nil {
		t.Fatalf("EnrichEventBridgeRuleTargets: %v", err)
	}
	td := catalog.FindAny("eb-rule")
	for _, def := range td.Related {
		def.Checker(context.Background(), clients, custom, nil)
	}
	buses := fake.targetBuses["acme-order-placed"]
	if len(buses) == 0 {
		t.Fatal("no ListTargetsByRule call for the custom-bus rule")
	}
	for _, b := range buses {
		if b != "acme-orders" {
			t.Errorf("ListTargetsByRule for acme-order-placed named buses %q, want acme-orders on every call", buses)
			break
		}
	}
}

// t11bLaunchTemplateFake answers DescribeLaunchTemplateVersions by template
// id or by template name, as EC2 does: either one identifies the template.
type t11bLaunchTemplateFake struct {
	*fakes.EC2Fake
	calls []*ec2.DescribeLaunchTemplateVersionsInput
}

func (f *t11bLaunchTemplateFake) DescribeLaunchTemplateVersions(_ context.Context, in *ec2.DescribeLaunchTemplateVersionsInput, _ ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplateVersionsOutput, error) {
	f.calls = append(f.calls, in)
	if len(in.Versions) == 0 || in.Versions[0] != "3" {
		return &ec2.DescribeLaunchTemplateVersionsOutput{}, nil
	}
	if aws.ToString(in.LaunchTemplateId) != "lt-0acme00000000ng1" && aws.ToString(in.LaunchTemplateName) != "acme-ng-lt" {
		return &ec2.DescribeLaunchTemplateVersionsOutput{}, nil
	}
	return &ec2.DescribeLaunchTemplateVersionsOutput{LaunchTemplateVersions: []ec2types.LaunchTemplateVersion{{
		LaunchTemplateId:   aws.String("lt-0acme00000000ng1"),
		LaunchTemplateName: aws.String("acme-ng-lt"),
		VersionNumber:      aws.Int64(3),
		LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{ImageId: aws.String("ami-0acme000000000ng1")},
	}}}, nil
}

// DescribeLaunchTemplateVersions takes a template's id or its name, so a node
// group whose launch template is named by name and version has a template AMI
// to read, the same as one named by id.
func TestT11b_NodeGroupTemplateNamedByNameHasItsAMIRead(t *testing.T) {
	for name, spec := range map[string]*ekstypes.LaunchTemplateSpecification{
		"by-name": {Name: aws.String("acme-ng-lt"), Version: aws.String("3")},
		"by-id":   {Id: aws.String("lt-0acme00000000ng1"), Version: aws.String("3")},
	} {
		t.Run(name, func(t *testing.T) {
			ng := &ekstypes.Nodegroup{
				NodegroupName:  aws.String("acme-workers"),
				ClusterName:    aws.String("acme-prod"),
				NodegroupArn:   aws.String("arn:aws:eks:us-east-1:123456789012:nodegroup/acme-prod/acme-workers/0ac1d2e3-f4a5-b6c7-d8e9-f0a1b2c3d4e5"),
				Status:         ekstypes.NodegroupStatusActive,
				InstanceTypes:  []string{"m6i.large"},
				ScalingConfig:  &ekstypes.NodegroupScalingConfig{DesiredSize: aws.Int32(3), MinSize: aws.Int32(1), MaxSize: aws.Int32(6)},
				LaunchTemplate: spec,
			}
			lt := &t11bLaunchTemplateFake{EC2Fake: fakes.NewEC2()}
			clients := &awsclient.ServiceClients{EKS: eksMinimalMocksForNG("acme-prod", "acme-workers", ng), EC2: lt}
			page, err := resource.GetPaginatedFetcher("ng")(context.Background(), clients, "")
			if err != nil {
				t.Fatalf("ng fetcher: %v", err)
			}
			if len(page.Resources) != 1 {
				t.Fatalf("fetched %d node groups, want 1", len(page.Resources))
			}
			row := page.Resources[0]
			if got := row.Fields["image_id"]; got != "ami-0acme000000000ng1" {
				t.Errorf("image_id = %q, want the template's ami-0acme000000000ng1 (DescribeLaunchTemplateVersions calls: %d)", got, len(lt.calls))
			}
			var ami *domain.RelatedDef
			for i, def := range catalog.FindAny("ng").Related {
				if def.TargetType == "ami" {
					ami = &catalog.FindAny("ng").Related[i]
				}
			}
			if ami == nil {
				t.Fatal("ng has no ami pivot")
			}
			got := ami.Checker(context.Background(), clients, row, withRows(nil, "ami", "ami-0acme000000000ng1"))
			if ids := got.ResourceIDs(); len(ids) != 1 || ids[0] != "ami-0acme000000000ng1" {
				t.Errorf("ng → ami pivot = %v (state %v), want [ami-0acme000000000ng1]", ids, got.State())
			}
		})
	}
}
