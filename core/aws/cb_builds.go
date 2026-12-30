// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/service/codebuild"
	cbtypes "github.com/aws/aws-sdk-go-v2/service/codebuild/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// FetchCBBuilds performs a two-step fetch:
// 1. ListBuildsForProject (single page) to collect build IDs
// 2. BatchGetBuilds in chunks of 100 (API limit) to get full build details
//
// When continuationToken is provided, it resumes ListBuildsForProject from
// that token. A single ListBuildsForProject call is made per invocation;
// IsTruncated and NextToken are forwarded as pagination metadata for the
// caller to request the next page.
func FetchCBBuilds(
	ctx context.Context,
	listAPI CodeBuildListBuildsForProjectAPI,
	batchAPI CodeBuildBatchGetBuildsAPI,
	parentCtx map[string]string,
	continuationToken string,
) (resource.FetchResult, error) {
	projectName := parentCtx["project_name"]

	listInput := &codebuild.ListBuildsForProjectInput{
		ProjectName: &projectName,
	}
	if continuationToken != "" {
		listInput.NextToken = &continuationToken
	}

	listOutput, err := listAPI.ListBuildsForProject(ctx, listInput)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("listing builds for %s: %w", projectName, err)
	}

	pageIDs := listOutput.Ids

	var resources []resource.Resource
	var failures []Failure
	for _, got := range readEach(ctx, slices.Collect(slices.Chunk(pageIDs, 100)), func(ctx context.Context, chunk []string) (*codebuild.BatchGetBuildsOutput, error) {
		return batchAPI.BatchGetBuilds(ctx, &codebuild.BatchGetBuildsInput{Ids: chunk})
	}) {
		ans := listedAnswer{gone: map[string]bool{}}
		if got.err == nil {
			for _, id := range got.answer.BuildsNotFound {
				ans.gone[id] = true
			}
			for _, build := range got.answer.Builds {
				ans.rows = append(ans.rows, convertCBBuild(build))
			}
		}
		rows, chunkFailures := keepListed("BatchGetBuilds", got.item, listedNameIsID, ans, got.err, func(id string, err error) resource.Resource {
			r := degradedRow(id, err)
			r.Fields["build_id"] = id
			return r
		})
		resources = append(resources, rows...)
		failures = append(failures, chunkFailures...)
	}

	nextToken := ""
	isTruncated := false
	if listOutput.NextToken != nil {
		nextToken = *listOutput.NextToken
		isTruncated = true
	}

	totalHint := len(resources)
	if isTruncated {
		totalHint = -1
	}

	return resource.FetchResult{
		Resources: resources,
		Pagination: &resource.PaginationMeta{
			IsTruncated: isTruncated,
			NextToken:   nextToken,
			PageSize:    len(resources),
			TotalHint:   totalHint,
		},
	}, AggregateFailures("cb_builds: BatchGetBuilds", failures, len(pageIDs))
}

// convertCBBuild converts a single cbtypes.Build into a generic Resource.
func convertCBBuild(build cbtypes.Build) resource.Resource {
	buildID := ""
	if build.Id != nil {
		buildID = *build.Id
	}

	buildNumber := ""
	name := ""
	if build.BuildNumber != nil {
		buildNumber = fmt.Sprintf("%d", *build.BuildNumber)
		name = "#" + buildNumber
	}

	status := string(build.BuildStatus)

	startTime := ""
	if build.StartTime != nil {
		startTime = domain.TimeValue(*build.StartTime)
	}

	endTime := ""
	if build.EndTime != nil {
		endTime = domain.TimeValue(*build.EndTime)
	}

	// A build still running has no duration yet; its status says it runs.
	duration := ""
	if build.EndTime != nil && build.StartTime != nil {
		duration = domain.DurationValue(build.EndTime.Sub(*build.StartTime))
	}

	sourceVersion := ""
	if build.SourceVersion != nil {
		sourceVersion = *build.SourceVersion
	}

	resolvedSourceVersion := ""
	if build.ResolvedSourceVersion != nil {
		resolvedSourceVersion = *build.ResolvedSourceVersion
	}

	sourceVersionShort := shortSHA(sourceVersion, resolvedSourceVersion)

	initiator := ""
	if build.Initiator != nil {
		initiator = *build.Initiator
	}

	buildArn := ""
	if build.Arn != nil {
		buildArn = *build.Arn
	}

	currentPhase := ""
	if build.CurrentPhase != nil {
		currentPhase = *build.CurrentPhase
	}

	logGroupName := ""
	logStreamName := ""
	if build.Logs != nil {
		if build.Logs.GroupName != nil {
			logGroupName = *build.Logs.GroupName
		}
		if build.Logs.StreamName != nil {
			logStreamName = *build.Logs.StreamName
		}
	}

	return withWave1(resource.Resource{
		ID:   buildID,
		Name: name,
		Fields: map[string]string{
			"build_number":            buildNumber,
			"build_status":            status,
			"start_time":              startTime,
			"end_time":                endTime,
			"duration":                duration,
			"source_version_short":    sourceVersionShort,
			"initiator":               initiator,
			"build_id":                buildID,
			"build_arn":               buildArn,
			"current_phase":           currentPhase,
			"source_version":          sourceVersion,
			"resolved_source_version": resolvedSourceVersion,
			"log_group_name":          logGroupName,
			"log_stream_name":         logStreamName,
		},
		RawStruct: build,
	}, withState("cb_builds", status, nil)...)
}

// shortSHA returns the first 8 characters of the source version or resolved
// source version. Prefers SourceVersion, falls back to ResolvedSourceVersion.
func shortSHA(sourceVersion, resolvedSourceVersion string) string {
	v := sourceVersion
	if v == "" {
		v = resolvedSourceVersion
	}
	if len(v) > 8 {
		return v[:8]
	}
	return v
}
