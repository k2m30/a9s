package unit_test

import (
	"context"
	"fmt"
	"go/ast"
	"go/constant"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/codebuild"
	cbtypes "github.com/aws/aws-sdk-go-v2/service/codebuild/types"
	"github.com/aws/aws-sdk-go-v2/service/codepipeline"
	cptypes "github.com/aws/aws-sdk-go-v2/service/codepipeline/types"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
	transfertypes "github.com/aws/aws-sdk-go-v2/service/transfer/types"
	"golang.org/x/tools/go/packages"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/tests/unit"
)

// t1bUnknown is a lifecycle value no AWS enum here contains.
const t1bUnknown = "QUIESCING"

var t1bStart = time.Date(2026, 11, 27, 9, 14, 0, 0, time.UTC)

// t1bRawPath is where AWS reports the lifecycle value on each child kind's
// struct, read independently of what the fetcher stores in Fields.
var t1bRawPath = map[string]string{
	"glue_runs":             "JobRunState",
	"sfn_executions":        "Status",
	"sfn_execution_history": "Type",
	"cb_builds":             "BuildStatus",
	"pipeline_stages":       "ActionStatus",
	"cfn_events":            "ResourceStatus",
	"cfn_resources":         "ResourceStatus",
	"asg_activities":        "StatusCode",
	"tg_health":             "TargetHealth.State",
	"ecs_tasks":             "LastStatus",
	"transfer_agreements":   "Status",
	"dbi-snap":              "Status",
	"dbc-snap":              "Status",
}

func t1bRawOf(raw any, path string) (string, bool) {
	v := reflect.ValueOf(raw)
	for _, seg := range strings.Split(path, ".") {
		for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
			if v.IsNil() {
				return "", false
			}
			v = v.Elem()
		}
		if v.Kind() != reflect.Struct {
			return "", false
		}
		v = v.FieldByName(seg)
		if !v.IsValid() {
			return "", false
		}
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return "", false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.String {
		return "", false
	}
	return v.String(), true
}

func t1bType(t *testing.T, short string) *resource.ResourceTypeDef {
	t.Helper()
	td := catalog.FindAny(short)
	if td == nil {
		t.Fatalf("%s is not registered", short)
	}
	return td
}

func t1bStatusCell(t *testing.T, short string, r resource.Resource) string {
	t.Helper()
	td := t1bType(t, short)
	return app.ExtractCellValue(app.ColumnDef{Key: td.StatusKey(), Title: "Status"}, td, r)
}

func t1bAssertTableRow(t *testing.T, short, raw string, r resource.Resource) {
	t.Helper()
	td := t1bType(t, short)
	if len(td.StateEnum) == 0 {
		t.Errorf("%s/%s (%q): the kind declares no state table", short, r.ID, raw)
		return
	}
	if got := r.Fields[td.StatusKey()]; got != raw {
		t.Errorf("%s/%s Fields[%q] = %q, want the AWS value %q", short, r.ID, td.StatusKey(), got, raw)
	}
	_, want := catalog.Lifecycle(*td, raw)
	states := t1aStateCodes(*td)
	for _, f := range r.Findings {
		_, isState := states[f.Code]
		if (isState || f.Code == td.UnknownState) && f.Code != want {
			t.Errorf("%s/%s (%q) carries state finding %s, want %q", short, r.ID, raw, f.Code, want)
		}
	}
	if want != "" && !t1aHas(r.Findings, want) {
		t.Errorf("%s/%s (%q) lacks its state finding %s; findings %v", short, r.ID, raw, want, r.Findings)
	}
	if want == "" && len(r.Findings) == 0 {
		if cell := t1bStatusCell(t, short, r); cell != "" {
			t.Errorf("%s/%s (%q, normal): Status cell = %q, want blank", short, r.ID, raw, cell)
		}
	}
}

func t1bDemoParent(t *testing.T, short string, keep func(resource.Resource) bool) resource.Resource {
	t.Helper()
	rows, ok := unit.DrainFixtures(t, *t1bType(t, short), demo.NewServiceClients())
	if !ok {
		t.Fatalf("%s demo fixtures drained no rows", short)
	}
	for _, r := range rows {
		if keep == nil || keep(r) {
			return r
		}
	}
	t.Fatalf("no %s demo row fits", short)
	return resource.Resource{}
}

func t1bChildRows(t *testing.T, clients *awsclient.ServiceClients, parentShort string, parent resource.Resource, grand map[string]string, childShort string) ([]resource.Resource, map[string]string) {
	t.Helper()
	for _, c := range t1bType(t, parentShort).Children {
		if c.ChildType != childShort {
			continue
		}
		pctx := resource.ResolveChildContext(c, &parent, grand)
		out, err := t1bType(t, childShort).ChildFetcher(context.Background(), clients, pctx, "")
		if err != nil {
			t.Fatalf("%s fetch: %v", childShort, err)
		}
		return out.Resources, pctx
	}
	t.Fatalf("%s declares no %s child", parentShort, childShort)
	return nil, nil
}

func t1bOneChild(t *testing.T, clients *awsclient.ServiceClients, parentShort string, parent resource.Resource, childShort string) resource.Resource {
	t.Helper()
	rows, _ := t1bChildRows(t, clients, parentShort, parent, nil, childShort)
	if len(rows) != 1 {
		t.Fatalf("%s returned %d rows, want 1", childShort, len(rows))
	}
	return rows[0]
}

func t1bAssertLatest(t *testing.T, clients *awsclient.ServiceClients, parentShort string, parent resource.Resource, cellKey string, failed domain.FindingCode, childShort, raw string, child resource.Resource) {
	t.Helper()
	res := unit.ProbeWave2(t, parentShort, clients, []resource.Resource{parent})
	want := t1bStatusCell(t, childShort, child)
	got, written := res.FieldUpdates[parent.ID][cellKey]
	if !written || got != want {
		t.Errorf("%s newest %s %q: %s cell = %q (written %v), want the %s Status cell %q", parentShort, childShort, raw, cellKey, got, written, childShort, want)
	}
	class, _ := catalog.LifecycleOf(childShort, raw)
	if raised := t1aHas(res.Findings[parent.ID], failed); raised != (class == catalog.LifecycleFailedLive) {
		t.Errorf("%s newest %s %q (class %v): %s raised = %v, want %v", parentShort, childShort, raw, class, failed, raised, class == catalog.LifecycleFailedLive)
	}
}

func t1bAssertClass(t *testing.T, short, raw string, want catalog.LifecycleClass) {
	t.Helper()
	if got, _ := catalog.LifecycleOf(short, raw); got != want {
		t.Errorf("%s %q: class %v, want %v", short, raw, got, want)
	}
}

type t1bGlue struct {
	awsclient.GlueAPI
	state gluetypes.JobRunState
}

func (f t1bGlue) GetJobRuns(_ context.Context, in *glue.GetJobRunsInput, _ ...func(*glue.Options)) (*glue.GetJobRunsOutput, error) {
	return &glue.GetJobRunsOutput{JobRuns: []gluetypes.JobRun{{
		Id:              aws.String("jr_4f1c9a7e2b3d5c6a8e9f0a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8a9b0c1d2"),
		JobName:         in.JobName,
		JobRunState:     f.state,
		StartedOn:       &t1bStart,
		ExecutionTime:   312,
		WorkerType:      gluetypes.WorkerTypeG1x,
		NumberOfWorkers: aws.Int32(10),
		GlueVersion:     aws.String("4.0"),
	}}}, nil
}

// The job's Last Run cell and the run's own Status cell state one fact, the
// state of the newest run, so they read the same for every value AWS reports.
func TestT1bLatest_GlueLastRunIsTheNewestRunsStatus(t *testing.T) {
	parent := t1bDemoParent(t, "glue", nil)
	for _, v := range append(t1aEnum[gluetypes.JobRunState]().values, t1bUnknown) {
		t.Run(v, func(t *testing.T) {
			clients := demo.NewServiceClients()
			clients.Glue = t1bGlue{GlueAPI: clients.Glue, state: gluetypes.JobRunState(v)}
			child := t1bOneChild(t, clients, "glue", parent, "glue_runs")
			t1bAssertTableRow(t, "glue_runs", v, child)
			t1bAssertLatest(t, clients, "glue", parent, "last_run", "glue.latest-run-failed", "glue_runs", v, child)
		})
	}
	t1bAssertClass(t, "glue_runs", "SUCCEEDED", catalog.LifecycleNormal)
	t1bAssertClass(t, "glue_runs", "FAILED", catalog.LifecycleFailedLive)
	t1bAssertClass(t, "glue_runs", "RUNNING", catalog.LifecycleTransitional)
}

type t1bSFN struct {
	awsclient.SFNAPI
	status sfntypes.ExecutionStatus
	events []sfntypes.HistoryEventType
}

func (f t1bSFN) ListExecutions(_ context.Context, in *sfn.ListExecutionsInput, _ ...func(*sfn.Options)) (*sfn.ListExecutionsOutput, error) {
	item := sfntypes.ExecutionListItem{
		Name:            aws.String("acme-order-7c1e"),
		ExecutionArn:    aws.String(strings.Replace(aws.ToString(in.StateMachineArn), ":stateMachine:", ":execution:", 1) + ":acme-order-7c1e"),
		StateMachineArn: in.StateMachineArn,
		Status:          f.status,
		StartDate:       &t1bStart,
	}
	if f.status != sfntypes.ExecutionStatusRunning {
		stop := t1bStart.Add(4 * time.Minute)
		item.StopDate = &stop
	}
	return &sfn.ListExecutionsOutput{Executions: []sfntypes.ExecutionListItem{item}}, nil
}

func (f t1bSFN) GetExecutionHistory(context.Context, *sfn.GetExecutionHistoryInput, ...func(*sfn.Options)) (*sfn.GetExecutionHistoryOutput, error) {
	out := &sfn.GetExecutionHistoryOutput{}
	for i, typ := range f.events {
		ts := t1bStart.Add(time.Duration(i) * time.Second)
		out.Events = append(out.Events, sfntypes.HistoryEvent{Id: int64(i + 1), PreviousEventId: int64(i), Timestamp: &ts, Type: typ})
	}
	return out, nil
}

func t1bStandardMachine(r resource.Resource) bool {
	return r.Fields["arn"] != "" && r.Fields["type"] != "EXPRESS"
}

// RUNNING and PENDING_REDRIVE are executions an operator watches; the
// executions list words them like any other state, and the state machine's
// Last Run cell reads the same.
func TestT1bLatest_SFNLastRunIsTheNewestExecutionsStatus(t *testing.T) {
	parent := t1bDemoParent(t, "sfn", t1bStandardMachine)
	for _, v := range append(t1aEnum[sfntypes.ExecutionStatus]().values, t1bUnknown) {
		t.Run(v, func(t *testing.T) {
			clients := demo.NewServiceClients()
			clients.SFN = t1bSFN{SFNAPI: clients.SFN, status: sfntypes.ExecutionStatus(v)}
			child := t1bOneChild(t, clients, "sfn", parent, "sfn_executions")
			t1bAssertTableRow(t, "sfn_executions", v, child)
			t1bAssertLatest(t, clients, "sfn", parent, "last_run", "sfn.latest-execution-failed", "sfn_executions", v, child)
			if v == string(sfntypes.ExecutionStatusRunning) || v == string(sfntypes.ExecutionStatusPendingRedrive) {
				if cell := t1bStatusCell(t, "sfn_executions", child); cell == "" {
					t.Errorf("%s execution: Status cell is blank, want its phrase", v)
				}
			}
		})
	}
	t1bAssertClass(t, "sfn_executions", "SUCCEEDED", catalog.LifecycleNormal)
	t1bAssertClass(t, "sfn_executions", "FAILED", catalog.LifecycleFailedLive)
}

type t1bCodeBuild struct {
	awsclient.CodeBuildAPI
	status cbtypes.StatusType
}

func (f t1bCodeBuild) ListBuildsForProject(_ context.Context, in *codebuild.ListBuildsForProjectInput, _ ...func(*codebuild.Options)) (*codebuild.ListBuildsForProjectOutput, error) {
	return &codebuild.ListBuildsForProjectOutput{Ids: []string{aws.ToString(in.ProjectName) + ":5d2b7c1e-3a4f-4b6c-9d8e-0f1a2b3c4d5e"}}, nil
}

func (f t1bCodeBuild) BatchGetBuilds(_ context.Context, in *codebuild.BatchGetBuildsInput, _ ...func(*codebuild.Options)) (*codebuild.BatchGetBuildsOutput, error) {
	out := &codebuild.BatchGetBuildsOutput{}
	for _, id := range in.Ids {
		project, _, _ := strings.Cut(id, ":")
		b := cbtypes.Build{
			Id:            aws.String(id),
			Arn:           aws.String("arn:aws:codebuild:us-east-1:123456789012:build/" + id),
			ProjectName:   aws.String(project),
			BuildNumber:   aws.Int64(418),
			BuildStatus:   f.status,
			StartTime:     &t1bStart,
			SourceVersion: aws.String("refs/heads/main"),
			Initiator:     aws.String("codepipeline/acme-api-release"),
			CurrentPhase:  aws.String("BUILD"),
		}
		if f.status != cbtypes.StatusTypeInProgress {
			end := t1bStart.Add(6 * time.Minute)
			b.EndTime = &end
			b.BuildComplete = true
			b.CurrentPhase = aws.String("COMPLETED")
		}
		out.Builds = append(out.Builds, b)
	}
	return out, nil
}

// An unknown build status is a value a9s cannot judge: the build row says so
// in AWS's word, and the project does not claim the build failed.
func TestT1bLatest_CodeBuildLastBuildIsTheNewestBuildsStatus(t *testing.T) {
	parent := t1bDemoParent(t, "cb", nil)
	for _, v := range append(t1aEnum[cbtypes.StatusType]().values, t1bUnknown) {
		t.Run(v, func(t *testing.T) {
			clients := demo.NewServiceClients()
			clients.CodeBuild = t1bCodeBuild{CodeBuildAPI: clients.CodeBuild, status: cbtypes.StatusType(v)}
			child := t1bOneChild(t, clients, "cb", parent, "cb_builds")
			t1bAssertTableRow(t, "cb_builds", v, child)
			t1bAssertLatest(t, clients, "cb", parent, "last_build", "cb.latest-build-failed", "cb_builds", v, child)
		})
	}
	t1bAssertClass(t, "cb_builds", "SUCCEEDED", catalog.LifecycleNormal)
	t1bAssertClass(t, "cb_builds", "FAILED", catalog.LifecycleFailedLive)
}

type t1bPipeline struct {
	awsclient.CodePipelineAPI
	action cptypes.ActionExecutionStatus
}

func (f t1bPipeline) GetPipelineState(_ context.Context, in *codepipeline.GetPipelineStateInput, _ ...func(*codepipeline.Options)) (*codepipeline.GetPipelineStateOutput, error) {
	stage := map[cptypes.ActionExecutionStatus]cptypes.StageExecutionStatus{
		cptypes.ActionExecutionStatusInProgress: cptypes.StageExecutionStatusInProgress,
		cptypes.ActionExecutionStatusAbandoned:  cptypes.StageExecutionStatusStopped,
		cptypes.ActionExecutionStatusSucceeded:  cptypes.StageExecutionStatusSucceeded,
		cptypes.ActionExecutionStatusFailed:     cptypes.StageExecutionStatusFailed,
	}[f.action]
	exec := &cptypes.ActionExecution{
		Status:            f.action,
		Summary:           aws.String("Deployment to acme-api-prod"),
		LastStatusChange:  &t1bStart,
		ActionExecutionId: aws.String("0f6b2c4e-8a1d-4e3b-9c7f-1a2b3c4d5e6f"),
	}
	if f.action == cptypes.ActionExecutionStatusFailed {
		exec.ErrorDetails = &cptypes.ErrorDetails{Code: aws.String("JobFailed"), Message: aws.String("Deployment acme-api-prod failed: health checks did not pass")}
	}
	return &codepipeline.GetPipelineStateOutput{
		PipelineName: in.Name,
		StageStates: []cptypes.StageState{
			{
				StageName:       aws.String("Source"),
				LatestExecution: &cptypes.StageExecution{PipelineExecutionId: aws.String("a1b2c3d4-0000-4000-8000-000000000001"), Status: cptypes.StageExecutionStatusSucceeded},
				ActionStates: []cptypes.ActionState{{
					ActionName:      aws.String("Checkout"),
					LatestExecution: &cptypes.ActionExecution{Status: cptypes.ActionExecutionStatusSucceeded, LastStatusChange: &t1bStart},
				}},
			},
			{
				StageName:       aws.String("Deploy"),
				LatestExecution: &cptypes.StageExecution{PipelineExecutionId: aws.String("a1b2c3d4-0000-4000-8000-000000000001"), Status: stage},
				ActionStates:    []cptypes.ActionState{{ActionName: aws.String("DeployToECS"), LatestExecution: exec}},
			},
		},
	}, nil
}

// A pipeline's failure finding and the action row's state are one judgement
// of the action's status, made by the action kind's table.
func TestT1bPipeline_ActionRowAndPipelineFindingShareOneTable(t *testing.T) {
	parent := t1bDemoParent(t, "pipeline", nil)
	for _, v := range t1aEnum[cptypes.ActionExecutionStatus]().values {
		t.Run(v, func(t *testing.T) {
			clients := demo.NewServiceClients()
			clients.CodePipeline = t1bPipeline{CodePipelineAPI: clients.CodePipeline, action: cptypes.ActionExecutionStatus(v)}
			rows, _ := t1bChildRows(t, clients, "pipeline", parent, nil, "pipeline_stages")
			idx := slices.IndexFunc(rows, func(r resource.Resource) bool { return r.Fields["action_name"] == "DeployToECS" })
			if idx < 0 {
				t.Fatalf("no DeployToECS action row among %d rows", len(rows))
			}
			t1bAssertTableRow(t, "pipeline_stages", v, rows[idx])
			res := unit.ProbeWave2(t, "pipeline", clients, []resource.Resource{parent})
			class, _ := catalog.LifecycleOf("pipeline_stages", v)
			if raised := t1aHas(res.Findings[parent.ID], "pipeline.stage-failed"); raised != (class == catalog.LifecycleFailedLive) {
				t.Errorf("action %q (class %v): pipeline.stage-failed raised = %v, want %v", v, class, raised, class == catalog.LifecycleFailedLive)
			}
		})
	}
	t1bAssertClass(t, "pipeline_stages", "Failed", catalog.LifecycleFailedLive)
	t1bAssertClass(t, "pipeline_stages", "Succeeded", catalog.LifecycleNormal)
}

type t1bCFN struct {
	awsclient.CFNAPI
	status cfntypes.ResourceStatus
}

func (f t1bCFN) DescribeStackEvents(_ context.Context, in *cloudformation.DescribeStackEventsInput, _ ...func(*cloudformation.Options)) (*cloudformation.DescribeStackEventsOutput, error) {
	return &cloudformation.DescribeStackEventsOutput{StackEvents: []cfntypes.StackEvent{{
		EventId:              aws.String("AcmeApiService-UPDATE-2026-11-27T09:14:00.000Z"),
		StackId:              aws.String("arn:aws:cloudformation:us-east-1:123456789012:stack/" + aws.ToString(in.StackName) + "/7e1c2b3a-4d5e-11ef-9a8b-0a1b2c3d4e5f"),
		StackName:            in.StackName,
		LogicalResourceId:    aws.String("AcmeApiService"),
		PhysicalResourceId:   aws.String("arn:aws:ecs:us-east-1:123456789012:service/acme-prod/acme-api"),
		ResourceType:         aws.String("AWS::ECS::Service"),
		ResourceStatus:       f.status,
		ResourceStatusReason: aws.String("Resource handler returned message: \"Service acme-api did not stabilize.\""),
		Timestamp:            &t1bStart,
	}}}, nil
}

func (f t1bCFN) ListStackResources(context.Context, *cloudformation.ListStackResourcesInput, ...func(*cloudformation.Options)) (*cloudformation.ListStackResourcesOutput, error) {
	return &cloudformation.ListStackResourcesOutput{StackResourceSummaries: []cfntypes.StackResourceSummary{{
		LogicalResourceId:    aws.String("AcmeNetworkStack"),
		PhysicalResourceId:   aws.String("arn:aws:cloudformation:us-east-1:123456789012:stack/acme-prod-AcmeNetworkStack-1Q2W3E4R5T6Y/0b1c2d3e-4f5a-11ef-8b9c-0d1e2f3a4b5c"),
		ResourceType:         aws.String("AWS::CloudFormation::Stack"),
		ResourceStatus:       f.status,
		LastUpdatedTimestamp: &t1bStart,
	}}}, nil
}

// A stack event and a resource row report values from the stack's own
// vocabulary; a value both enums carry means the same thing on each, so it
// is in the class the stack's table gives it.
func TestT1bCFN_ChildRowsClassifyLikeTheStack(t *testing.T) {
	stack := t1aEnum[cfntypes.StackStatus]().values
	for _, kind := range []string{"cfn_events", "cfn_resources"} {
		for _, v := range t1aEnum[cfntypes.ResourceStatus]().values {
			if !slices.Contains(stack, v) {
				continue
			}
			want, _ := catalog.LifecycleOf("cfn", v)
			t1bAssertClass(t, kind, v, want)
		}
	}
	for _, v := range stack {
		want, _ := catalog.LifecycleOf("cfn", v)
		t1bAssertClass(t, "cfn_events", v, want)
	}
	t1bAssertClass(t, "cfn_resources", "ROLLBACK_COMPLETE", catalog.LifecycleFailedLive)

	parent := t1bDemoParent(t, "cfn", nil)
	for _, v := range append(t1aEnum[cfntypes.ResourceStatus]().values, t1bUnknown) {
		clients := demo.NewServiceClients()
		clients.CloudFormation = t1bCFN{CFNAPI: clients.CloudFormation, status: cfntypes.ResourceStatus(v)}
		for _, kind := range []string{"cfn_events", "cfn_resources"} {
			t1bAssertTableRow(t, kind, v, t1bOneChild(t, clients, "cfn", parent, kind))
		}
	}
}

type t1bASG struct {
	awsclient.ASGAPI
	code asgtypes.ScalingActivityStatusCode
}

func (f t1bASG) DescribeScalingActivities(_ context.Context, in *autoscaling.DescribeScalingActivitiesInput, _ ...func(*autoscaling.Options)) (*autoscaling.DescribeScalingActivitiesOutput, error) {
	return &autoscaling.DescribeScalingActivitiesOutput{Activities: []asgtypes.Activity{{
		ActivityId:           aws.String("5e8a1c2b-7d3f-4a9e-b6c0-1f2e3d4c5b6a"),
		AutoScalingGroupName: in.AutoScalingGroupName,
		Cause:                aws.String("At 2026-11-27T09:13:58Z a user request update of AutoScalingGroup constraints to min: 3, max: 9, desired: 4 changing the desired capacity from 3 to 4."),
		Description:          aws.String("Launching a new EC2 instance: i-0a1b2c3d4e5f60718"),
		StartTime:            &t1bStart,
		Progress:             aws.Int32(30),
		StatusCode:           f.code,
	}}}, nil
}

// Every in-progress scaling activity code is an operation in flight: the row
// says which, and is not a clean row.
func TestT1bASG_InProgressActivitiesAreTransitional(t *testing.T) {
	parent := t1bDemoParent(t, "asg", nil)
	settled := []string{"Successful", "Failed", "Cancelled"}
	for _, v := range append(t1aEnum[asgtypes.ScalingActivityStatusCode]().values, t1bUnknown) {
		clients := demo.NewServiceClients()
		clients.AutoScaling = t1bASG{ASGAPI: clients.AutoScaling, code: asgtypes.ScalingActivityStatusCode(v)}
		child := t1bOneChild(t, clients, "asg", parent, "asg_activities")
		t1bAssertTableRow(t, "asg_activities", v, child)
		if slices.Contains(settled, v) || v == t1bUnknown {
			continue
		}
		t1bAssertClass(t, "asg_activities", v, catalog.LifecycleTransitional)
		if cell := t1bStatusCell(t, "asg_activities", child); cell == "" {
			t.Errorf("activity %q: Status cell is blank, want its phrase", v)
		}
	}
	t1bAssertClass(t, "asg_activities", "Successful", catalog.LifecycleNormal)
	t1bAssertClass(t, "asg_activities", "Failed", catalog.LifecycleFailedLive)
}

type t1bELB struct {
	awsclient.ELBv2API
	state  elbv2types.TargetHealthStateEnum
	reason elbv2types.TargetHealthReasonEnum
}

func (f t1bELB) DescribeTargetHealth(context.Context, *elbv2.DescribeTargetHealthInput, ...func(*elbv2.Options)) (*elbv2.DescribeTargetHealthOutput, error) {
	return &elbv2.DescribeTargetHealthOutput{TargetHealthDescriptions: []elbv2types.TargetHealthDescription{{
		Target:          &elbv2types.TargetDescription{Id: aws.String("i-0a1b2c3d4e5f60718"), Port: aws.Int32(8080), AvailabilityZone: aws.String("us-east-1a")},
		HealthCheckPort: aws.String("8080"),
		TargetHealth:    &elbv2types.TargetHealth{State: f.state, Reason: f.reason},
	}}}, nil
}

// Target health is read through the table, and a target row says why in the
// reason code AWS gives, as AWS wrote it, or in the state's own phrase when
// AWS gives none.
func TestT1bTGHealth_TableDrivenWithTheSamePhrases(t *testing.T) {
	parent := t1bDemoParent(t, "tg", nil)
	cases := []struct {
		state  elbv2types.TargetHealthStateEnum
		reason elbv2types.TargetHealthReasonEnum
		phrase string
	}{
		{elbv2types.TargetHealthStateEnumHealthy, "", ""},
		{elbv2types.TargetHealthStateEnumUnhealthy, elbv2types.TargetHealthReasonEnumFailedHealthChecks, "Target.FailedHealthChecks"},
		{elbv2types.TargetHealthStateEnumUnhealthy, "", "unhealthy"},
		{elbv2types.TargetHealthStateEnumUnhealthyDraining, elbv2types.TargetHealthReasonEnumDeregistrationInProgress, "Target.DeregistrationInProgress"},
		{elbv2types.TargetHealthStateEnumDraining, elbv2types.TargetHealthReasonEnumDeregistrationInProgress, "Target.DeregistrationInProgress"},
		{elbv2types.TargetHealthStateEnumDraining, "", "draining"},
		{elbv2types.TargetHealthStateEnumInitial, elbv2types.TargetHealthReasonEnumRegistrationInProgress, "Elb.RegistrationInProgress"},
		{elbv2types.TargetHealthStateEnumInitial, "", "initial health check pending"},
		{elbv2types.TargetHealthStateEnumUnavailable, elbv2types.TargetHealthReasonEnumInternalError, "Elb.InternalError"},
		{elbv2types.TargetHealthStateEnumUnavailable, "", "target unavailable"},
		{elbv2types.TargetHealthStateEnumUnused, elbv2types.TargetHealthReasonEnumNotRegistered, ""},
		{t1bUnknown, "", ""},
	}
	for _, c := range cases {
		clients := demo.NewServiceClients()
		clients.ELBv2 = t1bELB{ELBv2API: clients.ELBv2, state: c.state, reason: c.reason}
		child := t1bOneChild(t, clients, "tg", parent, "tg_health")
		t1bAssertTableRow(t, "tg_health", string(c.state), child)
		_, code := catalog.LifecycleOf("tg_health", string(c.state))
		f, ok := domain.TopFinding(child.Findings)
		switch {
		case c.phrase != "" && (!ok || f.Phrase != c.phrase):
			t.Errorf("target %s (%s): phrase %q, want %q", c.state, c.reason, f.Phrase, c.phrase)
		case c.phrase == "" && code == "" && ok:
			t.Errorf("target %s: finding %s, want none for a normal value", c.state, f.Code)
		}
	}
}

// An execution-history row's Status cell is the event type read through the
// table: AWS's own event name, never a word guessed from its suffix.
func TestT1bSFNHistory_StatusCellComesFromTheEventType(t *testing.T) {
	machine := t1bDemoParent(t, "sfn", t1bStandardMachine)
	all := t1aEnum[sfntypes.HistoryEventType]().values
	var events []sfntypes.HistoryEventType
	for _, v := range append(slices.Clone(all), t1bUnknown) {
		events = append(events, sfntypes.HistoryEventType(v))
	}
	clients := demo.NewServiceClients()
	clients.SFN = t1bSFN{SFNAPI: clients.SFN, status: sfntypes.ExecutionStatusFailed, events: events}
	execs, sfnCtx := t1bChildRows(t, clients, "sfn", machine, nil, "sfn_executions")
	if len(execs) != 1 {
		t.Fatalf("sfn_executions returned %d rows, want 1", len(execs))
	}
	rows, _ := t1bChildRows(t, clients, "sfn_executions", execs[0], sfnCtx, "sfn_execution_history")
	if len(rows) != len(events) {
		t.Fatalf("history returned %d rows for %d events", len(rows), len(events))
	}
	for i, r := range rows {
		v := string(events[i])
		t1bAssertTableRow(t, "sfn_execution_history", v, r)
		if slices.Contains([]string{"MapRunAborted", "TaskSubmitted", "ExecutionRedriven", "FailStateEntered"}, v) {
			if cell := t1bStatusCell(t, "sfn_execution_history", r); cell == "active" || cell == "pending" {
				t.Errorf("%s: Status cell = %q, a word the event type does not say", v, cell)
			}
		}
	}
}

// A snapshot row stores the status AWS reported, so a row replayed from the
// disk cache without its struct still shows it in the detail, and a healthy
// snapshot's Status cell is blank.
func TestT1bSnapshots_LifecycleFieldHoldsTheStatus(t *testing.T) {
	byType, _ := buildVisibilityTypeCache(t)
	for _, short := range []string{"dbi-snap", "dbc-snap"} {
		t.Run(short, func(t *testing.T) {
			td := t1bType(t, short)
			rows := byType[short]
			var available, other int
			for _, r := range rows {
				raw, ok := t1bRawOf(r.RawStruct, "Status")
				if !ok {
					continue
				}
				t1bAssertTableRow(t, short, raw, r)
				if raw == "available" {
					available++
					if len(r.Findings) == 0 {
						if cell, _ := listStatusCellFor(t, *td, rows, r.ID); cell != "" {
							t.Errorf("%s (available): list Status cell = %q, want blank", r.ID, cell)
						}
					}
				} else {
					other++
				}
				replayed := r
				replayed.RawStruct = nil
				got, ok := t1aDetailValue(t, replayed, short, "Status")
				if !ok || (got != raw && got != domain.HumanizeStatusPhrase(raw)) {
					t.Errorf("%s replayed from cache: detail Status = %q (row %v), want %q", r.ID, got, ok, raw)
				}
			}
			if available == 0 || other == 0 {
				t.Fatalf("%d available and %d other demo %s rows; the bench needs both", available, other, short)
			}
		})
	}
}

// An agreement row stores the status AWS reported, not the phrase its
// finding renders.
func TestT1bTransferAgreements_LifecycleFieldHoldsTheStatus(t *testing.T) {
	values := t1aEnum[transfertypes.AgreementStatusType]().values
	n := 0
	for _, row := range t9bDemoRows(t) {
		if row.typ != "transfer_agreements" {
			continue
		}
		n++
		raw, ok := t1bRawOf(row.res.RawStruct, "Status")
		if !ok || !slices.Contains(values, raw) {
			t.Fatalf("%s: struct status %q is not an AgreementStatusType", row.res.ID, raw)
		}
		if got := row.res.Fields["status"]; got != raw {
			t.Errorf("%s Fields[status] = %q, want %q", row.res.ID, got, raw)
		}
	}
	if n < 2 {
		t.Fatalf("%d demo agreements; the bench carries an active and an inactive one", n)
	}
}

// Every demo row of a tabled child kind is classified by the table, from the
// value its struct reports.
func TestT1bDemo_ChildRowsCarryTheirTablesStateFinding(t *testing.T) {
	seen := map[string]int{}
	for _, row := range t9bDemoRows(t) {
		path, ok := t1bRawPath[row.typ]
		if !ok || row.res.Fields[awsclient.DegradedFindingField] != "" {
			continue
		}
		raw, ok := t1bRawOf(row.res.RawStruct, path)
		if !ok || raw == "" {
			continue
		}
		seen[row.typ]++
		t1bAssertTableRow(t, row.typ, raw, row.res)
	}
	for kind := range t1bRawPath {
		if kind != "sfn_execution_history" && seen[kind] == 0 {
			t.Errorf("no demo %s row was checked", kind)
		}
	}
}

// A cancelled item and an in-flight item mean the same on every kind that
// reports one, so each reads in one class at one severity unless its table
// declares the departure.
func TestT1bClasses_CancelledAndInFlightAgreeAcrossKinds(t *testing.T) {
	groups := map[string][][2]string{
		"cancelled": {{"cb_builds", "STOPPED"}, {"glue_runs", "STOPPED"}, {"asg_activities", "Cancelled"}, {"sfn_executions", "ABORTED"}},
		"in flight": {{"cb_builds", "IN_PROGRESS"}, {"glue_runs", "RUNNING"}, {"sfn_executions", "RUNNING"}, {"asg_activities", "InProgress"}, {"pipeline_stages", "InProgress"}},
	}
	for name, items := range groups {
		classes := map[catalog.LifecycleClass][]string{}
		for _, it := range items {
			td := t1bType(t, it[0])
			class, code := catalog.Lifecycle(*td, it[1])
			classes[class] = append(classes[class], it[0])
			if code == "" {
				t.Errorf("%s %s %q raises no state finding", name, it[0], it[1])
				continue
			}
			def := t1aStateCodes(*td)[code]
			if def.Severity != class.DefaultSeverity() && !def.SeverityDeviates {
				t.Errorf("%s %s %q: %s at %v, class %v defaults to %v and the table declares no deviation", name, it[0], it[1], code, def.Severity, class, class.DefaultSeverity())
			}
		}
		if len(classes) != 1 {
			t.Errorf("%s items fall in %d classes: %v", name, len(classes), classes)
		}
		if _, normal := classes[catalog.LifecycleNormal]; normal {
			t.Errorf("%s items are in the Normal class: %v", name, classes[catalog.LifecycleNormal])
		}
	}
	if c, _ := catalog.LifecycleOf("sfn_executions", "RUNNING"); c != catalog.LifecycleTransitional {
		t.Errorf("an in-flight item is Transitional, got %v", c)
	}
}

func t1bFuncDecls(p *packages.Package) []*ast.FuncDecl {
	var out []*ast.FuncDecl
	for _, f := range p.Syntax {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				out = append(out, fd)
			}
		}
	}
	return out
}

// t1bEnumDerived reports whether fd builds a declaration from an enum's own
// values (enumValues), which compares the enum against itself, not a row's
// value against the table.
func t1bEnumDerived(fd *ast.FuncDecl) bool {
	found := false
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			fun := call.Fun
			if ix, isIndex := fun.(*ast.IndexExpr); isIndex {
				fun = ix.X
			}
			if id := t1aDevCallee(fun); id.Name == "enumValues" {
				found = true
			}
		}
		return !found
	})
	return found
}

// A child kind's lifecycle value is classified by its table, never by a
// suffix or prefix it shares with other values: a literal that is a proper
// affix of several values of a child kind's domain, passed to a strings test
// in core/aws, is such a guess.
func TestT1bGuard_NoLifecycleSuffixMatching(t *testing.T) {
	// resolveStateName reads an event type's prefix to find which state an
	// event belongs to; it says nothing about the event's status.
	notStatus := map[string]bool{"resolveStateName": true}
	child := map[string]bool{"dbi-snap": true, "dbc-snap": true}
	for _, td := range catalog.AllChildren() {
		child[td.ShortName] = true
	}
	domains := map[string][]string{}
	for short, d := range t1aStateDomains {
		if child[short] {
			domains[short] = slices.Clone(d.values)
		}
	}
	for _, td := range t1aTables(t) {
		if child[td.ShortName] {
			domains[td.ShortName] = append(domains[td.ShortName], td.StateEnum...)
		}
	}
	for short, vals := range domains {
		slices.Sort(vals)
		domains[short] = slices.Compact(vals)
	}
	affixOf := func(lit string) string {
		if len(lit) < 3 {
			return ""
		}
		for short, vals := range domains {
			n := 0
			for _, v := range vals {
				if v != lit && (strings.HasSuffix(v, lit) || strings.HasPrefix(v, lit)) {
					n++
				}
			}
			if n >= 2 {
				return short
			}
		}
		return ""
	}
	cfg := &packages.Config{Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo, Dir: filepath.Join("..", "..")}
	pkgs, err := loadPackagesOnce(cfg, "./core/aws")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	var sites []string
	for _, p := range pkgs {
		for _, fd := range t1bFuncDecls(p) {
			if notStatus[fd.Name.Name] || t1bEnumDerived(fd) {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) != 2 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || !slices.Contains([]string{"HasSuffix", "HasPrefix", "Contains"}, sel.Sel.Name) {
					return true
				}
				if pkg, isIdent := sel.X.(*ast.Ident); !isIdent || pkg.Name != "strings" {
					return true
				}
				tv, ok := p.TypesInfo.Types[call.Args[1]]
				if !ok || tv.Value == nil || tv.Value.Kind() != constant.String {
					return true
				}
				lit := constant.StringVal(tv.Value)
				if short := affixOf(lit); short != "" {
					at := p.Fset.Position(call.Pos())
					sites = append(sites, fmt.Sprintf("%s:%d %s(%q) over %s values", filepath.Base(at.Filename), at.Line, sel.Sel.Name, lit, short))
				}
				return true
			})
		}
	}
	slices.Sort(sites)
	if len(sites) > 0 {
		t.Errorf("%d lifecycle values classified by affix: %v", len(sites), sites)
	}
}
