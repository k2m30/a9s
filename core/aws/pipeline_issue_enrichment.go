// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// pipeline_issue_enrichment.go — Wave 2 issue enrichment for the pipeline resource type.
package aws

import (
	"context"
	"errors"
	"slices"
	"sync"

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

// EnrichCodePipelineStatus calls GetPipelineState for each pipeline (1 per pipeline, cap ~50).
// Returns a Finding for each pipeline with a failed stage.
// Severity is "!" (broken/degraded).
func EnrichCodePipelineStatus(ctx context.Context, clients *ServiceClients, resources []resource.Resource, _ resource.ResourceCache) (IssueEnricherResult, error) {
	result := IssueEnricherResult{
		Findings:     make(map[string][]domain.Finding),
		TruncatedIDs: make(map[string]string),
		FieldUpdates: make(map[string]map[string]string),
	}
	if clients.CodePipeline == nil {
		return result, nil
	}
	var failures []Failure
	total := 0
	resources = capAtEnrichmentCap(&result, resources, nil, resourceIDsOf)
	var mu sync.Mutex
	loopErr := ForEachRow(ctx, &result, resourceIDs(resources), EnrichmentParallelism, func(i int) {
		r := resources[i]
		if r.Name == "" {
			return
		}
		mu.Lock()
		total++
		mu.Unlock()
		out, err := clients.CodePipeline.GetPipelineState(ctx, &codepipeline.GetPipelineStateInput{
			Name: aws.String(r.Name),
		})
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			MarkSkipped(&result, r.ID, &failures, err)
			return
		}
		key := r.ID
		if key == "" {
			key = r.Name
		}
		// The column names the stage that failed. A pipeline with none —
		// healthy, never run and mid-execution alike — has no such stage to
		// name, and this pass cannot tell those three apart.
		lastStatus := ""
		for _, stage := range out.StageStates {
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
				}
				break
			}
			setWave2Finding(&result, key, pipelineCodeStageFailed, rows)
		}
		result.FieldUpdates[key] = map[string]string{"last_status": lastStatus}
	})

	return result, errors.Join(loopErr, AggregateFailures("GetPipelineState", failures, total))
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
