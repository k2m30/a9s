// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// cb_issue_enrichment.go — Wave 2 issue enrichment for the cb resource type.
package aws

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codebuild"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// cb canonical FindingCodes.
const (
	cbCodeLatestBuildFailed domain.FindingCode = "cb.latest-build-failed"
)

// EnrichCodeBuildStatus judges each project by its newest build: AWS lists a
// project's build IDs in descending build number by default.
func EnrichCodeBuildStatus(ctx context.Context, clients *ServiceClients, resources []resource.Resource, _ resource.ResourceCache) (IssueEnricherResult, error) {
	result := IssueEnricherResult{
		Findings:     make(map[string][]domain.Finding),
		TruncatedIDs: make(map[string]string),
		FieldUpdates: make(map[string]map[string]string),
	}
	if clients.CodeBuild == nil || len(resources) == 0 {
		return result, nil
	}
	names := make([]string, 0, len(resources))
	for _, r := range resources {
		if r.ID != "" {
			names = append(names, r.ID)
		}
	}
	if len(names) == 0 {
		return result, nil
	}
	buildIDToProject := make(map[string]string, len(names))
	var buildIDs []string
	names = capAtEnrichmentCap(&result, names, nil, func(n string) []string { return []string{n} })
	var failures []Failure
	var mu sync.Mutex
	loopErr := ForEachRow(ctx, &result, names, EnrichmentParallelism, func(i int) {
		name := names[i]
		// Descending is already the default, and setting the sort order at
		// all is an error once a project has more than 100 builds — exactly
		// the busy projects whose latest build matters most.
		out, err := firstPage(func() (*codebuild.ListBuildsForProjectOutput, error) {
			return clients.CodeBuild.ListBuildsForProject(ctx, &codebuild.ListBuildsForProjectInput{
				ProjectName: aws.String(name),
			})
		})
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			MarkSkipped(&result, name, &failures, err)
			return
		}
		if len(out.Ids) > 0 {
			id := out.Ids[0]
			buildIDs = append(buildIDs, id)
			buildIDToProject[id] = name
		}
	})
	listErr := errors.Join(loopErr, AggregateFailures("ListBuildsForProject", failures, len(names)))
	if len(buildIDs) == 0 {
		return result, listErr
	}
	builds, err := clients.CodeBuild.BatchGetBuilds(ctx, &codebuild.BatchGetBuildsInput{
		Ids: buildIDs,
	})
	if err != nil {
		var batchFailures []Failure
		for _, project := range buildIDToProject {
			MarkSkipped(&result, project, &batchFailures, err)
		}
		err = errors.Join(listErr, AggregateFailures("BatchGetBuilds", batchFailures, len(buildIDToProject)))
		return result, err
	}
	returned := make(map[string]bool, len(builds.Builds))
	for _, b := range builds.Builds {
		returned[aws.ToString(b.Id)] = true
	}
	// no finding: a build the answer left out (BuildsNotFound) was deleted
	// after the list call; its project was not inspected, and nothing failed.
	for id, project := range buildIDToProject {
		if !returned[id] {
			markUninspected(&result, project, "BatchGetBuilds")
		}
	}
	for _, b := range builds.Builds {
		if b.Id == nil {
			continue
		}
		projectName := buildIDToProject[*b.Id]
		if projectName == "" {
			continue
		}
		setLatestItem(&result, projectName, "last_build", "cb_builds", string(b.BuildStatus), cbCodeLatestBuildFailed, func(phrase string) []domain.DetailRow {
			rows := []domain.DetailRow{
				{Label: "Status", Value: phrase, Tier: "!"},
			}
			if b.EndTime != nil {
				rows = append(rows, domain.DetailRow{Label: "Ended", Value: b.EndTime.Format("2006-01-02")})
			}
			if !b.BuildComplete {
				if b.CurrentPhase != nil && *b.CurrentPhase != "" {
					rows = append(rows, domain.DetailRow{Label: "Current Phase", Value: cbPhaseWords(*b.CurrentPhase), Tier: "~"})
				}
				return rows
			}
			for i := len(b.Phases) - 1; i >= 0; i-- {
				ph := b.Phases[i]
				// A phase reports the build's StatusType, so the phase that
				// ended a failed build is the newest one that failed.
				if _, phaseFailed := latestItemState("cb_builds", string(ph.PhaseStatus)); phaseFailed {
					rows = append(rows, domain.DetailRow{Label: "Phase", Value: cbPhaseWords(string(ph.PhaseType)), Tier: "!"})
					break
				}
			}
			return rows
		})
	}
	return result, listErr
}

// cbPhaseWords words a CodeBuild phase name for a detail row.
// HumanizeStatusPhrase splits the underscored names ("DOWNLOAD_SOURCE") but
// returns a single all-caps word ("COMPLETED") untouched, so lowercase what
// it hands back.
func cbPhaseWords(phase string) string {
	return strings.ToLower(domain.HumanizeStatusPhrase(phase))
}
