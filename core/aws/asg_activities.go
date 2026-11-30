// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// FetchAsgActivities calls the AutoScaling DescribeScalingActivities API and
// converts the response into a FetchResult with pagination support. A single
// API call is made per invocation; IsTruncated and NextToken are forwarded as
// pagination metadata for the caller to request the next page.
func FetchAsgActivities(
	ctx context.Context,
	api ASGDescribeScalingActivitiesAPI,
	parentCtx map[string]string,
	continuationToken string,
) (resource.FetchResult, error) {
	asgName := parentCtx["asg_name"]

	input := &autoscaling.DescribeScalingActivitiesInput{
		AutoScalingGroupName: &asgName,
	}
	if continuationToken != "" {
		input.NextToken = &continuationToken
	}

	output, err := api.DescribeScalingActivities(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("describing scaling activities for %s: %w", asgName, err)
	}

	var resources []resource.Resource
	for _, activity := range output.Activities {
		resources = append(resources, convertAsgActivity(activity, asgName))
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

// convertAsgActivity converts a single AutoScaling Activity into a generic
// Resource. asgName is threaded through to Fields["asg_name"] so the
// console-link builder can deep-link to the parent ASG's page.
func convertAsgActivity(activity asgtypes.Activity, asgName string) resource.Resource {
	id := ""
	if activity.ActivityId != nil {
		id = *activity.ActivityId
	}

	startTime := ""
	name := ""
	if activity.StartTime != nil {
		startTime = domain.TimeValue(*activity.StartTime)
		name = timeText(startTime)
	}

	statusCode := string(activity.StatusCode)

	description := ""
	if activity.Description != nil {
		description = strings.ReplaceAll(*activity.Description, "\n", " ")
		description = strings.ReplaceAll(description, "\r", " ")
	}

	cause := ""
	if activity.Cause != nil {
		cause = strings.ReplaceAll(*activity.Cause, "\n", " ")
		cause = strings.ReplaceAll(cause, "\r", " ")
	}

	return withWave1(resource.Resource{
		ID:   id,
		Name: name,
		Fields: map[string]string{
			"start_time":  startTime,
			"status_code": statusCode,
			"description": description,
			"cause":       cause,
			"asg_name":    asgName,
		},
		RawStruct: activity,
	}, withState("asg_activities", statusCode, nil)...)
}

var asgActivityInProgress = stateValues( //nolint:gochecknoglobals // static AWS status partition
	asgtypes.ScalingActivityStatusCodePendingSpotBidPlacement, asgtypes.ScalingActivityStatusCodeWaitingForSpotInstanceRequestId,
	asgtypes.ScalingActivityStatusCodeWaitingForSpotInstanceId, asgtypes.ScalingActivityStatusCodeWaitingForInstanceId,
	asgtypes.ScalingActivityStatusCodePreInService, asgtypes.ScalingActivityStatusCodeInProgress,
	asgtypes.ScalingActivityStatusCodeWaitingForELBConnectionDraining, asgtypes.ScalingActivityStatusCodeMidLifecycleAction,
	asgtypes.ScalingActivityStatusCodeWaitingForInstanceWarmup, asgtypes.ScalingActivityStatusCodeWaitingForConnectionDraining,
	asgtypes.ScalingActivityStatusCodeWaitingForInPlaceUpdateToStart, asgtypes.ScalingActivityStatusCodeWaitingForInPlaceUpdateToFinalize,
	asgtypes.ScalingActivityStatusCodeInPlaceUpdateInProgress,
)
