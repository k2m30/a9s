package unit_test

import (
	"context"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	cbtypes "github.com/aws/aws-sdk-go-v2/service/codebuild/types"
	"github.com/aws/aws-sdk-go-v2/service/codepipeline"
	cptypes "github.com/aws/aws-sdk-go-v2/service/codepipeline/types"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/tests/unit"
)

// AWS reports unhealthy.draining for a target that failed its health checks
// and is in the unhealthy draining interval: it is an unhealthy target.
func TestT1bDev2_TGUnhealthyDrainingIsUnhealthy(t *testing.T) {
	class, code := catalog.LifecycleOf("tg_health", string(elbv2types.TargetHealthStateEnumUnhealthyDraining))
	if class != catalog.LifecycleFailedLive || code != awsclient.CodeTGHealthUnhealthy {
		t.Errorf("unhealthy.draining: (%v, %s), want (FailedLive, %s)", class, code, awsclient.CodeTGHealthUnhealthy)
	}
	if class, _ := catalog.LifecycleOf("tg_health", string(elbv2types.TargetHealthStateEnumUnhealthy)); class != catalog.LifecycleFailedLive {
		t.Errorf("unhealthy: class %v, want FailedLive", class)
	}
	parent := t1bDemoParent(t, "tg", nil)
	clients := demo.NewServiceClients()
	clients.ELBv2 = t1bELB{ELBv2API: clients.ELBv2, state: elbv2types.TargetHealthStateEnumUnhealthyDraining, reason: elbv2types.TargetHealthReasonEnumFailedHealthChecks}
	res := unit.ProbeWave2(t, "tg", clients, []resource.Resource{parent})
	if !t1aHas(res.Findings[parent.ID], "tg.all-targets-unhealthy") {
		t.Errorf("a group whose one target is unhealthy.draining: findings %v, want tg.all-targets-unhealthy", d1Codes(res.Findings[parent.ID]))
	}
}

// The demo prod-api group holds one healthy target beside one target in each
// of draining, initial, unused and unavailable; only healthy counts healthy,
// and none of the four is a failing target.
func TestT1bDev2_TGFiveStateGroupReadsOneOfFiveHealthy(t *testing.T) {
	td := t1bType(t, "tg")
	rows, _ := unit.DrainFixtures(t, *td, demo.NewServiceClients())
	idx := slices.IndexFunc(rows, func(r resource.Resource) bool { return r.ID == "acme-api-tg" })
	if idx < 0 {
		t.Fatal("no acme-api-tg demo row")
	}
	res := unit.ProbeWave2(t, "tg", demo.NewServiceClients(), rows[idx:idx+1])
	if got := res.FieldUpdates["acme-api-tg"]["health_summary"]; got != "1/5 healthy" {
		t.Errorf("acme-api-tg health_summary = %q, want 1/5 healthy", got)
	}
	if fs := res.Findings["acme-api-tg"]; len(fs) != 0 {
		t.Errorf("acme-api-tg findings %v, want none", d1Codes(fs))
	}
}

// A target state the table does not know is worded with AWS's own word, not
// with the reason passed for the slot.
func TestT1bDev2_UnknownTargetStateNamesTheState(t *testing.T) {
	parent := t1bDemoParent(t, "tg", nil)
	clients := demo.NewServiceClients()
	clients.ELBv2 = t1bELB{ELBv2API: clients.ELBv2, state: t1bUnknown, reason: elbv2types.TargetHealthReasonEnumFailedHealthChecks}
	child := t1bOneChild(t, clients, "tg", parent, "tg_health")
	if got := t1bStatusCell(t, "tg_health", child); got != "quiescing (unrecognised)" {
		t.Errorf("unknown state cell = %q, want %q", got, "quiescing (unrecognised)")
	}
}

type t1bDev2Pipeline struct {
	awsclient.CodePipelineAPI
	stage cptypes.StageExecutionStatus
}

func (f t1bDev2Pipeline) GetPipelineState(_ context.Context, in *codepipeline.GetPipelineStateInput, _ ...func(*codepipeline.Options)) (*codepipeline.GetPipelineStateOutput, error) {
	return &codepipeline.GetPipelineStateOutput{PipelineName: in.Name, StageStates: []cptypes.StageState{{
		StageName:       aws.String("Deploy"),
		LatestExecution: &cptypes.StageExecution{PipelineExecutionId: aws.String("a1b2c3d4-0000-4000-8000-000000000002"), Status: f.stage},
		ActionStates:    []cptypes.ActionState{{ActionName: aws.String("DeployToECS"), LatestExecution: &cptypes.ActionExecution{Status: cptypes.ActionExecutionStatusSucceeded, LastStatusChange: &t1bStart}}},
		OnSuccessConditionState: &cptypes.StageConditionState{
			LatestExecution: &cptypes.StageConditionsExecution{Status: cptypes.ConditionExecutionStatusFailed, Summary: aws.String("Rule DeploymentWindow failed")},
		},
	}}}, nil
}

// A stage an on-success condition failed is Failed with every action
// succeeded; the pipeline reports the failed stage and names no action.
func TestT1bDev2_PipelineStageFailedByAConditionIsReported(t *testing.T) {
	parent := t1bDemoParent(t, "pipeline", nil)
	for _, tc := range []struct {
		stage cptypes.StageExecutionStatus
		want  bool
	}{{cptypes.StageExecutionStatusFailed, true}, {cptypes.StageExecutionStatusSucceeded, false}} {
		clients := demo.NewServiceClients()
		clients.CodePipeline = t1bDev2Pipeline{CodePipelineAPI: clients.CodePipeline, stage: tc.stage}
		res := unit.ProbeWave2(t, "pipeline", clients, []resource.Resource{parent})
		if got := t1aHas(res.Findings[parent.ID], "pipeline.stage-failed"); got != tc.want {
			t.Errorf("stage %s, every action succeeded: stage-failed = %v, want %v", tc.stage, got, tc.want)
		}
		for _, row := range res.AttentionDetails[parent.ID]["pipeline.stage-failed"].Rows {
			if row.Label == "Failed Action" {
				t.Errorf("stage %s: Failed Action row %q, want none when no action failed", tc.stage, row.Value)
			}
		}
	}
}

func TestT1bDev2_PipelineNamesTheFailedAction(t *testing.T) {
	parent := t1bDemoParent(t, "pipeline", nil)
	clients := demo.NewServiceClients()
	clients.CodePipeline = t1bPipeline{CodePipelineAPI: clients.CodePipeline, action: cptypes.ActionExecutionStatusFailed}
	res := unit.ProbeWave2(t, "pipeline", clients, []resource.Resource{parent})
	rows := res.AttentionDetails[parent.ID]["pipeline.stage-failed"].Rows
	if !slices.ContainsFunc(rows, func(r domain.DetailRow) bool { return r.Label == "Failed Action" && r.Value == "Deploy/DeployToECS" }) {
		t.Errorf("rows %v, want a Failed Action row naming Deploy/DeployToECS", rows)
	}
}

// A kind whose AWS field the SDK documents as required raises its
// unrecognised finding on an empty value; a kind whose field is optional
// reads an empty value as normal.
func TestT1bDev2_EmptyStatusIsUnknownOnlyWhereAWSAlwaysSetsIt(t *testing.T) {
	required := []string{"sfn_executions", "sfn_execution_history", "cfn_resources", "asg_activities"}
	optional := []string{"glue_runs", "cb_builds", "pipeline_stages", "cfn_events", "tg_health", "ecs_tasks", "transfer_agreements", "dbi-snap", "dbc-snap"}
	for _, short := range required {
		td := t1bType(t, short)
		if _, code := catalog.Lifecycle(*td, ""); code != td.UnknownState {
			t.Errorf("%s empty status: code %q, want %s", short, code, td.UnknownState)
		}
		if f, ok := awsclient.StateFinding(short, ""); !ok || f.Phrase != "no status (unrecognised)" {
			t.Errorf("%s empty status: finding %q (%v), want \"no status (unrecognised)\"", short, f.Phrase, ok)
		}
	}
	for _, short := range optional {
		td := t1bType(t, short)
		if class, code := catalog.Lifecycle(*td, ""); class != catalog.LifecycleNormal || code != "" {
			t.Errorf("%s empty status: (%v, %q), want Normal", short, class, code)
		}
	}
}

func TestT1bDev2_SnapshotStatusesAWSNames(t *testing.T) {
	want := map[string]catalog.LifecycleClass{
		"available": catalog.LifecycleNormal, "creating": catalog.LifecycleTransitional, "copying": catalog.LifecycleTransitional,
		"modifying": catalog.LifecycleTransitional, "rebooting": catalog.LifecycleTransitional, "resetting-master-credentials": catalog.LifecycleTransitional,
		"deleting": catalog.LifecycleTearingDown, "deleted": catalog.LifecycleEnded,
		"failed": catalog.LifecycleFailedLive, "incompatible-restore": catalog.LifecycleFailedLive, "incompatible-parameters": catalog.LifecycleFailedLive,
	}
	for _, short := range []string{"dbi-snap", "dbc-snap"} {
		td := t1bType(t, short)
		for v, c := range want {
			if got, code := catalog.Lifecycle(*td, v); got != c || code == td.UnknownState {
				t.Errorf("%s %q: (%v, %s), want %v", short, v, got, code, c)
			}
		}
	}
}

func TestT1bDev2_CBLatestBuildFailedForTheFailedStatuses(t *testing.T) {
	parent := t1bDemoParent(t, "cb", nil)
	for v, want := range map[cbtypes.StatusType]bool{
		cbtypes.StatusTypeFailed: true, cbtypes.StatusTypeFault: true, cbtypes.StatusTypeTimedOut: true,
		cbtypes.StatusTypeSucceeded: false, cbtypes.StatusTypeStopped: false, cbtypes.StatusTypeInProgress: false,
	} {
		clients := demo.NewServiceClients()
		clients.CodeBuild = t1bCodeBuild{CodeBuildAPI: clients.CodeBuild, status: v}
		res := unit.ProbeWave2(t, "cb", clients, []resource.Resource{parent})
		if got := t1aHas(res.Findings[parent.ID], "cb.latest-build-failed"); got != want {
			t.Errorf("newest build %s: latest-build-failed = %v, want %v", v, got, want)
		}
	}
}

func TestT1bDev2_SFNLatestExecutionFailedForTheFailedStatuses(t *testing.T) {
	parent := t1bDemoParent(t, "sfn", t1bStandardMachine)
	for v, want := range map[sfntypes.ExecutionStatus]bool{
		sfntypes.ExecutionStatusFailed: true, sfntypes.ExecutionStatusTimedOut: true,
		sfntypes.ExecutionStatusSucceeded: false, sfntypes.ExecutionStatusAborted: false, sfntypes.ExecutionStatusRunning: false,
	} {
		clients := demo.NewServiceClients()
		clients.SFN = t1bSFN{SFNAPI: clients.SFN, status: v}
		res := unit.ProbeWave2(t, "sfn", clients, []resource.Resource{parent})
		if got := t1aHas(res.Findings[parent.ID], "sfn.latest-execution-failed"); got != want {
			t.Errorf("newest execution %s: latest-execution-failed = %v, want %v", v, got, want)
		}
	}
}
