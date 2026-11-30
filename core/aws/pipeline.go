// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codepipeline"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// FetchCodePipelinesPageWithClients fetches a single page of CodePipeline
// pipelines and constructs Fields["arn"] for each pipeline
// (arn:<partition>:codepipeline:<region>:<account>:<name>) using the session's
// resolved region/account. Account resolution is best-effort — on failure
// Fields["arn"] is left empty rather than constructed from a wrong account.
func FetchCodePipelinesPageWithClients(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
	account := accountIDFromClients(ctx, c, c.IdentityStore())
	region := sessionRegion(c)
	return fetchCodePipelinesPage(ctx, c.CodePipeline, region, account, continuationToken)
}

// fetchCodePipelinesPage is the shared implementation. When region and
// account are both non-empty, Fields["arn"] is constructed as
// arn:<partition>:codepipeline:<region>:<account>:<name>, the partition being
// the region's — CodePipeline ARNs have no
// "pipeline/" resource-type segment, unlike most other services; otherwise
// it is "".
func fetchCodePipelinesPage(ctx context.Context, api CodePipelineListPipelinesAPI, region, account, continuationToken string) (resource.FetchResult, error) {
	input := &codepipeline.ListPipelinesInput{
		MaxResults: aws.Int32(DefaultPageSize),
	}
	if continuationToken != "" {
		input.NextToken = &continuationToken
	}

	output, err := api.ListPipelines(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("fetching CodePipeline pipelines: %w", err)
	}

	var resources []resource.Resource

	for _, pl := range output.Pipelines {
		name := ""
		if pl.Name != nil {
			name = *pl.Name
		}

		pipelineType := string(pl.PipelineType)

		created := ""
		if pl.Created != nil {
			created = domain.TimeValue(*pl.Created)
		}

		updated := ""
		if pl.Updated != nil {
			updated = domain.TimeValue(*pl.Updated)
		}

		version := ""
		if pl.Version != nil {
			version = fmt.Sprintf("%d", *pl.Version)
		}

		arn := ""
		if region != "" && account != "" && name != "" {
			arn = "arn:" + PartitionForRegion(region) + ":codepipeline:" + region + ":" + account + ":" + name
		}

		r := resource.Resource{
			ID:   name,
			Name: name,
			Fields: map[string]string{
				"name":          name,
				"pipeline_type": pipelineType,
				"created":       created,
				"updated":       updated,
				"version":       version,
				"arn":           arn,
			},
			RawStruct: pl,
		}

		resources = append(resources, r)
	}

	nextToken := ""
	isTruncated := false
	if output.NextToken != nil {
		nextToken = *output.NextToken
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
	}, nil
}
