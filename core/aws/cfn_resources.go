// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// The cfn_resources state table, partitioning ResourceStatus in the classes
// the stack table gives the statuses the two share.
var ( //nolint:gochecknoglobals // static AWS status partition
	cfnResourceNormal = stateValues(cfntypes.ResourceStatusCreateComplete, cfntypes.ResourceStatusUpdateComplete,
		cfntypes.ResourceStatusImportComplete, cfntypes.ResourceStatusExportComplete, cfntypes.ResourceStatusDeleteSkipped)
	cfnResourceFailed = stateValues(cfntypes.ResourceStatusCreateFailed, cfntypes.ResourceStatusUpdateFailed,
		cfntypes.ResourceStatusDeleteFailed, cfntypes.ResourceStatusImportFailed, cfntypes.ResourceStatusExportFailed,
		cfntypes.ResourceStatusRollbackFailed, cfntypes.ResourceStatusUpdateRollbackFailed,
		cfntypes.ResourceStatusImportRollbackFailed, cfntypes.ResourceStatusExportRollbackFailed)
	cfnResourceRollback = stateValues(cfntypes.ResourceStatusRollbackComplete, cfntypes.ResourceStatusUpdateRollbackComplete,
		cfntypes.ResourceStatusImportRollbackComplete, cfntypes.ResourceStatusExportRollbackComplete)
	cfnResourceInProgress = stateValues(cfntypes.ResourceStatusCreateInProgress, cfntypes.ResourceStatusUpdateInProgress,
		cfntypes.ResourceStatusImportInProgress, cfntypes.ResourceStatusExportInProgress,
		cfntypes.ResourceStatusRollbackInProgress, cfntypes.ResourceStatusUpdateRollbackInProgress,
		cfntypes.ResourceStatusImportRollbackInProgress, cfntypes.ResourceStatusExportRollbackInProgress)
)

// FetchCfnResources calls the CloudFormation ListStackResources API and converts
// the response into a FetchResult with pagination support. A single API call is
// made per invocation; IsTruncated and NextToken are forwarded as pagination
// metadata for the caller to request the next page.
func FetchCfnResources(
	ctx context.Context,
	api CFNListStackResourcesAPI,
	stackName string,
	continuationToken string,
) (resource.FetchResult, error) {
	input := &cloudformation.ListStackResourcesInput{
		StackName: &stackName,
	}
	if continuationToken != "" {
		input.NextToken = &continuationToken
	}

	output, err := api.ListStackResources(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("listing CloudFormation stack resources for %s: %w", stackName, err)
	}

	var resources []resource.Resource
	for _, summary := range output.StackResourceSummaries {
		resources = append(resources, convertCfnResource(summary))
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

// convertCfnResource converts a single CloudFormation StackResourceSummary into a generic Resource.
func convertCfnResource(summary cfntypes.StackResourceSummary) resource.Resource {
	logicalResourceID := ""
	if summary.LogicalResourceId != nil {
		logicalResourceID = *summary.LogicalResourceId
	}

	physicalResourceID := ""
	if summary.PhysicalResourceId != nil {
		physicalResourceID = *summary.PhysicalResourceId
	}

	resourceType := ""
	if summary.ResourceType != nil {
		resourceType = *summary.ResourceType
	}

	resourceStatus := string(summary.ResourceStatus)

	driftStatus := ""
	if summary.DriftInformation != nil {
		driftStatus = domain.HumanizeStatusPhrase(string(summary.DriftInformation.StackResourceDriftStatus))
	}

	lastUpdated := ""
	if summary.LastUpdatedTimestamp != nil {
		lastUpdated = summary.LastUpdatedTimestamp.UTC().Format(time.RFC3339)
	}

	return withWave1(resource.Resource{
		ID:   logicalResourceID,
		Name: logicalResourceID,
		Fields: map[string]string{
			"logical_resource_id":  logicalResourceID,
			"physical_resource_id": physicalResourceID,
			"resource_type":        resourceType,
			"resource_status":      resourceStatus,
			"drift_status":         driftStatus,
			"last_updated":         lastUpdated,
		},
		RawStruct: summary,
	}, withState("cfn_resources", resourceStatus, nil)...)
}
