// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// pipeline_issue_enrichment.go — Wave 2 issue enrichment for the pipeline resource type.
package aws

import (
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codepipeline"
	cptypes "github.com/aws/aws-sdk-go-v2/service/codepipeline/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// pipeline canonical FindingCodes.
const (
	pipelineCodeStageFailed domain.FindingCode = "pipeline.stage-failed"
)

// EnrichCodePipelineStatus runs pipelineSignals: GetPipelineState for each
// pipeline, a Finding for each pipeline with a failed stage.
// Severity is "!" (broken/degraded).
func EnrichCodePipelineStatus(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, pipelineSignals...)
}

var pipelineSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[[]cptypes.StageState]{
		Name:    "GetPipelineState",
		Codes:   []domain.FindingCode{pipelineCodeStageFailed},
		Fields:  []string{"last_status"},
		Applies: func(_ SignalPass, r resource.Resource) bool { return r.Name != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) ([]cptypes.StageState, error) {
			if p.Clients.CodePipeline == nil {
				return nil, nil
			}
			out, err := p.Clients.CodePipeline.GetPipelineState(ctx, &codepipeline.GetPipelineStateInput{
				Name: aws.String(r.Name),
			})
			if err != nil {
				return nil, err
			}
			return out.StageStates, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, stages []cptypes.StageState) error {
			// The column names the stage that failed. A pipeline with none —
			// healthy, never run and mid-execution alike — has no such stage
			// to name, and this pass cannot tell those three apart.
			lastStatus := ""
			for _, stage := range stages {
				if !pipelineStageFailed(stage) {
					continue
				}
				stageName := aws.ToString(stage.StageName)
				if lastStatus == "" {
					lastStatus = stageName
				}
				rows := []domain.DetailRow{{Label: "Failed Stage", Value: stageName, Tier: "!"}}
				if stage.LatestExecution != nil {
					rows = append(rows, domain.DetailRow{Label: "Status", Value: domain.HumanizeStatusPhrase(string(stage.LatestExecution.Status))})
				}
				if i := slices.IndexFunc(stage.ActionStates, pipelineActionFailed); i >= 0 {
					rows = append(rows, domain.DetailRow{Label: "Failed Action", Value: pipelineActionRowID(stageName, aws.ToString(stage.ActionStates[i].ActionName)), Tier: "!"})
				}
				for _, a := range stage.ActionStates {
					if !pipelineActionFailed(a) || a.LatestExecution.ErrorDetails == nil || a.LatestExecution.ErrorDetails.Message == nil {
						continue
					}
					if msg := *a.LatestExecution.ErrorDetails.Message; msg != "" {
						rows = append(rows, domain.DetailRow{Label: "Error", Value: msg, Tier: "!"})
						break
					}
				}
				setWave2Finding(out, r.ID, pipelineCodeStageFailed, rows)
			}
			out.FieldUpdates[r.ID] = map[string]string{"last_status": lastStatus}
			return nil
		},
	},
}

// pipelineActionFailed is the pipeline_stages table's judgement of the action
// row a stage-action pair renders.
func pipelineActionFailed(a cptypes.ActionState) bool {
	if a.LatestExecution == nil {
		return false
	}
	_, failed := latestItemState("pipeline_stages", string(a.LatestExecution.Status))
	return failed
}

// pipelineStageFailed is the stage's own verdict, a second axis beside its
// action rows: AWS reports a stage Failed when an action in it failed and
// when a stage condition (an entry or on-success rule with the Fail result)
// failed it with every action succeeded.
func pipelineStageFailed(stage cptypes.StageState) bool {
	return stage.LatestExecution != nil && stage.LatestExecution.Status == cptypes.StageExecutionStatusFailed
}
