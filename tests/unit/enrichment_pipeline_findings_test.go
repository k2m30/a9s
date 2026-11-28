package unit

// enrichment_pipeline_findings_test.go — Behavioral tests for EnrichCodePipelineStatus.

import (
	"context"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codepipeline"
	cptypes "github.com/aws/aws-sdk-go-v2/service/codepipeline/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// pipelineStateFake implements CodePipelineAPI subset for enrichment testing.
type pipelineStateFake struct {
	awsclient.CodePipelineAPI
	// states maps pipeline name → GetPipelineStateOutput
	states map[string]*codepipeline.GetPipelineStateOutput
	err    error
}

func (f *pipelineStateFake) GetPipelineState(
	_ context.Context,
	params *codepipeline.GetPipelineStateInput,
	_ ...func(*codepipeline.Options),
) (*codepipeline.GetPipelineStateOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	name := aws.ToString(params.Name)
	if out, ok := f.states[name]; ok {
		return out, nil
	}
	return &codepipeline.GetPipelineStateOutput{}, nil
}

// stageState is a stage as GetPipelineState returns it. A stage fails because
// one of its actions failed, so a Failed stage carries that Failed action.
func stageState(stageName string, status cptypes.StageExecutionStatus) cptypes.StageState {
	s := cptypes.StageState{
		StageName: aws.String(stageName),
		LatestExecution: &cptypes.StageExecution{
			Status: status,
		},
	}
	if status == cptypes.StageExecutionStatusFailed {
		s.ActionStates = []cptypes.ActionState{{
			ActionName: aws.String(stageName + "Action"),
			LatestExecution: &cptypes.ActionExecution{
				Status: cptypes.ActionExecutionStatusFailed,
				ErrorDetails: &cptypes.ErrorDetails{
					Code:    aws.String("JobFailed"),
					Message: aws.String("Action " + stageName + "Action failed"),
				},
			},
		}}
	}
	return s
}

// TestEnrichCodePipelineStatus_FailedStageKeyedByResourceID verifies findings
// are keyed by r.ID (matching the row-marker lookup contract). Pipeline fetcher
// sets ID == Name, so real-world lookups work under either key.
func TestEnrichCodePipelineStatus_FailedStageKeyedByResourceID(t *testing.T) {
	fake := &pipelineStateFake{
		states: map[string]*codepipeline.GetPipelineStateOutput{
			"my-pipeline": {
				StageStates: []cptypes.StageState{
					stageState("Deploy", "Failed"),
				},
			},
		},
	}
	clients := &awsclient.ServiceClients{CodePipeline: fake}
	resources := []resource.Resource{{ID: "pipe-id", Name: "my-pipeline"}}

	result, err := awsclient.EnrichCodePipelineStatus(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := result.Findings["pipe-id"]; !ok {
		t.Errorf("expected finding keyed by r.ID %q, got %d key(s)", "pipe-id", len(result.Findings))
	}
	if _, ok := result.Findings["my-pipeline"]; ok {
		t.Error("finding must not be keyed by r.Name")
	}
	fs := result.Findings["pipe-id"]
	if len(fs) != 1 {
		t.Fatalf("Findings[%q] = %+v, want one stage-failed finding", "pipe-id", fs)
	}
	if got := fs[0].Severity; got != domain.SevBroken {
		t.Errorf("Findings[%q].Severity = %v, want SevBroken", "pipe-id", got)
	}
}

// TestEnrichCodePipelineStatus_SummaryIsTheCodesPhrase: the wording belongs
// to pipeline.stage-failed and the stage is a Failed Stage row, so a second
// failed stage can be named too; the stage name is not inside the phrase.
func TestEnrichCodePipelineStatus_SummaryIsTheCodesPhrase(t *testing.T) {
	fake := &pipelineStateFake{
		states: map[string]*codepipeline.GetPipelineStateOutput{
			"summary-pipeline": {
				StageStates: []cptypes.StageState{
					stageState("Integration-Test", "Failed"),
				},
			},
		},
	}
	clients := &awsclient.ServiceClients{CodePipeline: fake}
	resources := []resource.Resource{{Name: "summary-pipeline"}}

	result, err := awsclient.EnrichCodePipelineStatus(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	fs := result.Findings["summary-pipeline"]
	if len(fs) != 1 {
		t.Fatalf("Findings = %+v, want one stage-failed finding", fs)
	}
	finding := fs[0]
	if want := catalog.Phrase("pipeline.stage-failed"); finding.Phrase != want {
		t.Errorf("Phrase = %q, want the catalog's %q", finding.Phrase, want)
	}
	rows := result.AttentionDetails["summary-pipeline"]["pipeline.stage-failed"].Rows
	if len(rows) == 0 || rows[0].Label != "Failed Stage" || rows[0].Value != "Integration-Test" {
		t.Errorf("rows = %v, want the stage name in a Failed Stage row", rows)
	}
	if got := finding.Severity; got != domain.SevBroken {
		t.Errorf("Findings[%q].Severity = %v, want SevBroken", "summary-pipeline", got)
	}
}

// TestEnrichCodePipelineStatus_NoFailedStageExcluded verifies pipelines with
// no failed stages do not appear in Findings.
func TestEnrichCodePipelineStatus_NoFailedStageExcluded(t *testing.T) {
	fake := &pipelineStateFake{
		states: map[string]*codepipeline.GetPipelineStateOutput{
			"ok-pipeline": {
				StageStates: []cptypes.StageState{
					stageState("Source", cptypes.StageExecutionStatusSucceeded),
					stageState("Build", cptypes.StageExecutionStatusSucceeded),
				},
			},
		},
	}
	clients := &awsclient.ServiceClients{CodePipeline: fake}
	resources := []resource.Resource{{Name: "ok-pipeline"}}

	result, err := awsclient.EnrichCodePipelineStatus(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := result.Findings["ok-pipeline"]; ok {
		t.Error("pipeline with no failed stages must NOT appear in Findings")
	}
}

// TestEnrichCodePipelineStatus_TruncatedWhenResourcesExceedCap verifies the rows past the cap are marked not inspected.
func TestEnrichCodePipelineStatus_TruncatedWhenResourcesExceedCap(t *testing.T) {
	count := awsclient.EnrichmentCap + 1
	resources := make([]resource.Resource, count)
	states := make(map[string]*codepipeline.GetPipelineStateOutput, count)
	for i := range count {
		name := fmt.Sprintf("pipeline-%03d", i)
		resources[i] = resource.Resource{ID: name, Name: name}
		states[name] = &codepipeline.GetPipelineStateOutput{
			StageStates: []cptypes.StageState{stageState("Deploy", cptypes.StageExecutionStatusSucceeded)},
		}
	}
	fake := &pipelineStateFake{states: states}
	clients := &awsclient.ServiceClients{CodePipeline: fake}

	result, err := awsclient.EnrichCodePipelineStatus(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.TruncatedIDs) == 0 {
		t.Error("the cut marked no row not inspected")
	}
}

// TestEnrichCodePipelineStatus_EmptyResourcesReturnsEmptyFindings verifies empty
// resources returns non-nil empty Findings.
func TestEnrichCodePipelineStatus_EmptyResourcesReturnsEmptyFindings(t *testing.T) {
	fake := &pipelineStateFake{states: map[string]*codepipeline.GetPipelineStateOutput{}}
	clients := &awsclient.ServiceClients{CodePipeline: fake}

	result, err := awsclient.EnrichCodePipelineStatus(context.Background(), clients, nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Findings == nil {
		t.Error("Findings must not be nil on empty resources")
	}
	if len(result.Findings) != 0 {
		t.Errorf("expected empty Findings, got %d entries", len(result.Findings))
	}
}
