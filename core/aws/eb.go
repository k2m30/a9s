// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// FetchEBEnvironmentsPage fetches a single page of Elastic Beanstalk environments.
func FetchEBEnvironmentsPage(ctx context.Context, api EBDescribeEnvironmentsAPI, continuationToken string) (resource.FetchResult, error) {
	// A terminated environment is listed: the list names its Terminated state.
	input := &elasticbeanstalk.DescribeEnvironmentsInput{
		MaxRecords:     aws.Int32(DefaultPageSize),
		IncludeDeleted: aws.Bool(true),
	}
	if continuationToken != "" {
		input.NextToken = &continuationToken
	}

	output, err := api.DescribeEnvironments(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("fetching Elastic Beanstalk environments: %w", err)
	}

	var resources []resource.Resource

	for _, env := range output.Environments {
		envName := ""
		if env.EnvironmentName != nil {
			envName = *env.EnvironmentName
		}

		envID := ""
		if env.EnvironmentId != nil {
			envID = *env.EnvironmentId
		}

		appName := ""
		if env.ApplicationName != nil {
			appName = *env.ApplicationName
		}

		status := string(env.Status)
		health := string(env.Health)

		versionLabel := ""
		if env.VersionLabel != nil {
			versionLabel = *env.VersionLabel
		}

		solutionStack := ""
		if env.SolutionStackName != nil {
			solutionStack = *env.SolutionStackName
		}

		platformArn := ""
		if env.PlatformArn != nil {
			platformArn = *env.PlatformArn
		}

		endpointURL := ""
		if env.EndpointURL != nil {
			endpointURL = *env.EndpointURL
		}

		dateCreated := ""
		if env.DateCreated != nil {
			dateCreated = domain.TimeValue(*env.DateCreated)
		}

		envArn := ""
		if env.EnvironmentArn != nil {
			envArn = *env.EnvironmentArn
		}

		r := withWave1(resource.Resource{
			ID:   envID,
			Name: envName,
			Fields: map[string]string{
				"environment_name": envName,
				"environment_id":   envID,
				"application_name": appName,
				"status":           status,
				"health":           health,
				"version_label":    versionLabel,
				"solution_stack":   solutionStack,
				"platform_arn":     platformArn,
				"endpoint_url":     endpointURL,
				"date_created":     dateCreated,
				"environment_arn":  envArn,
			},
			RawStruct: env,
		}, ebEnvironmentFindings(status, health)...)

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
