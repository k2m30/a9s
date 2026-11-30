// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// cfnEventStatuses is what StackEvent.ResourceStatus carries: a resource's
// ResourceStatus, and on the event of the stack itself the stack's
// StackStatus.
func cfnEventStatuses() []string {
	out := enumValues[cfntypes.ResourceStatus]()
	for _, s := range enumValues[cfntypes.StackStatus]() {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// cfnEventInProgress is a resource operation in flight, and the in-flight
// stack statuses only the stack's own event reports.
var cfnEventInProgress = slices.Concat(cfnResourceInProgress, stateValues( //nolint:gochecknoglobals // static AWS status partition
	cfntypes.StackStatusUpdateCompleteCleanupInProgress, cfntypes.StackStatusUpdateRollbackCompleteCleanupInProgress,
	cfntypes.StackStatusReviewInProgress))

// FetchCfnEvents calls the CloudFormation DescribeStackEvents API and converts
// the response into a FetchResult with pagination support. A single API call is
// made per invocation; IsTruncated and NextToken are forwarded as pagination
// metadata for the caller to request the next page.
func FetchCfnEvents(
	ctx context.Context,
	api CFNDescribeStackEventsAPI,
	stackName string,
	continuationToken string,
) (resource.FetchResult, error) {
	if stackName == "" {
		return resource.FetchResult{}, nil
	}

	input := &cloudformation.DescribeStackEventsInput{
		StackName: &stackName,
	}
	if continuationToken != "" {
		input.NextToken = &continuationToken
	}

	output, err := api.DescribeStackEvents(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("describing CloudFormation stack events for %s: %w", stackName, err)
	}

	var resources []resource.Resource
	for _, event := range output.StackEvents {
		resources = append(resources, convertCfnEvent(event))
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

// convertCfnEvent converts a single CloudFormation StackEvent into a generic Resource.
func convertCfnEvent(event cfntypes.StackEvent) resource.Resource {
	id := ""
	if event.EventId != nil {
		id = *event.EventId
	}

	timestamp := ""
	name := ""
	if event.Timestamp != nil {
		timestamp = domain.TimeValue(*event.Timestamp)
		name = timeText(timestamp)
	}

	logicalResourceID := ""
	if event.LogicalResourceId != nil {
		logicalResourceID = *event.LogicalResourceId
	}

	resourceType := ""
	if event.ResourceType != nil {
		resourceType = *event.ResourceType
	}

	resourceStatus := string(event.ResourceStatus)

	resourceStatusReason := ""
	if event.ResourceStatusReason != nil {
		resourceStatusReason = strings.ReplaceAll(*event.ResourceStatusReason, "\n", " ")
		resourceStatusReason = strings.ReplaceAll(resourceStatusReason, "\r", " ")
	}

	stackArn := ""
	if event.StackId != nil {
		stackArn = *event.StackId
	}

	return withWave1(resource.Resource{
		ID:   id,
		Name: name,
		Fields: map[string]string{
			"timestamp":              timestamp,
			"logical_resource_id":    logicalResourceID,
			"resource_type":          resourceType,
			"resource_status":        resourceStatus,
			"resource_status_reason": resourceStatusReason,
			"stack_arn":              stackArn,
		},
		RawStruct: event,
	}, withState("cfn_events", resourceStatus, nil)...)
}
