// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// cfn_issue_enrichment.go — Wave 2 issue enrichment for the cfn resource type.
package aws

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// cfn canonical FindingCodes.
const (
	cfnCodeRecentResourceFailure domain.FindingCode = "cfn.recent-resource-failure"
	cfnCodeStackDrifted          domain.FindingCode = "cfn.stack-drifted"
)

// EnrichCFNStackEvents calls DescribeStackEvents for each stack (first page only,
// up to EnrichmentCap stacks). It scans the events of the stack's latest
// operation for any resource event the cfn_events table calls failed; the
// stack's own events are what the stack row's status already says. A failed
// resource event produces a "!" finding: "recent resource failure:
// <ResourceType>/<LogicalResourceId>". This surfaces hidden failures that are
// not reflected in the top-level StackStatus.
func EnrichCFNStackEvents(ctx context.Context, clients *ServiceClients, resources []resource.Resource, _ resource.ResourceCache) (IssueEnricherResult, error) {
	result := IssueEnricherResult{
		Findings:     make(map[string][]domain.Finding),
		TruncatedIDs: make(map[string]string),
	}
	if clients.CloudFormation == nil {
		return result, nil
	}
	var failures []Failure
	total := 0
	resources = capAtEnrichmentCap(&result, resources, nil, resourceIDsOf)
	var mu sync.Mutex
	loopErr := ForEachRow(ctx, &result, resourceIDs(resources), EnrichmentParallelism, func(i int) {
		r := resources[i]
		stackName := r.Fields["stack_name"]
		if stackName == "" {
			stackName = r.ID
		}
		if stackName == "" {
			return
		}
		mu.Lock()
		total++
		mu.Unlock()
		out, err := firstPage(func() (*cloudformation.DescribeStackEventsOutput, error) {
			return clients.CloudFormation.DescribeStackEvents(ctx, &cloudformation.DescribeStackEventsInput{
				StackName: aws.String(stackName),
			})
		})
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			MarkSkipped(&result, r.ID, &failures, err)
			return
		}
		var failedRows []domain.DetailRow
		for _, ev := range cfnLatestOperation(out.StackEvents) {
			status := string(ev.ResourceStatus)
			if _, failed := latestItemState("cfn_events", status); !failed || cfnStackOwnEvent(ev) {
				continue
			}
			logicalID := ""
			if ev.LogicalResourceId != nil {
				logicalID = *ev.LogicalResourceId
			}
			resourceType := ""
			if ev.ResourceType != nil {
				resourceType = *ev.ResourceType
			}
			reason := ""
			if ev.ResourceStatusReason != nil {
				reason = *ev.ResourceStatusReason
			}
			name := resourceType
			if name == "" {
				name = logicalID
			} else if logicalID != "" {
				name = resourceType + "/" + logicalID
			}
			failedRows = append(failedRows,
				domain.DetailRow{Label: "Failed resource", Value: name, Tier: "!"},
				domain.DetailRow{Label: "Status", Value: domain.HumanizeStatusPhrase(status), Tier: "!"})
			if reason != "" {
				failedRows = append(failedRows, domain.DetailRow{Label: "Reason", Value: reason, Tier: "~"})
			}
		}
		if len(failedRows) == 0 {
			return
		}
		key := r.ID
		if key == "" {
			key = stackName
		}
		setWave2Finding(&result, key, cfnCodeRecentResourceFailure, failedRows)

	})

	return result, errors.Join(loopErr, AggregateFailures("DescribeStackEvents", failures, total))
}

// cfnOperationStarts are the statuses the stack's own event reports when a
// create, update, delete or import begins.
var cfnOperationStarts = stateValues(cfntypes.ResourceStatusCreateInProgress, cfntypes.ResourceStatusUpdateInProgress, //nolint:gochecknoglobals // static AWS status set
	cfntypes.ResourceStatusDeleteInProgress, cfntypes.ResourceStatusImportInProgress)

// cfnLatestOperation is the newest-first events of the stack's latest
// operation: everything down to and including the newest event of the stack
// itself that starts a create, update, delete or import. A rollback or
// cleanup phase belongs to the operation that started it. DescribeStackEvents keeps every
// past operation, so a failure an earlier one recovered from is history.
func cfnLatestOperation(events []cfntypes.StackEvent) []cfntypes.StackEvent {
	for i, ev := range events {
		if !cfnStackOwnEvent(ev) {
			continue
		}
		if slices.Contains(cfnOperationStarts, string(ev.ResourceStatus)) {
			return events[:i+1]
		}
	}
	return events
}

// cfnStackOwnEvent reports whether ev is an event of the stack itself rather
// than of one of its resources: its PhysicalResourceId is the stack ID. A
// nested stack's events carry the nested stack's ID.
func cfnStackOwnEvent(ev cfntypes.StackEvent) bool {
	id := aws.ToString(ev.StackId)
	return id != "" && aws.ToString(ev.PhysicalResourceId) == id
}

// EnrichCFNCombined merges findings from EnrichCFNStackEvents and EnrichCFNDrift.
// CFNStackEvents provides "!" findings for recent resource failures; EnrichCFNDrift
// adds "~" findings for stacks that have drifted from their template. Both
// fold through mergeRowResult, so a stack that failed and drifted keeps both
// findings, events first.
// Partial findings from each sub-enricher are preserved even when they return an error.
func EnrichCFNCombined(ctx context.Context, clients *ServiceClients, resources []resource.Resource, _ resource.ResourceCache) (IssueEnricherResult, error) {
	eventsResult, eventsErr := EnrichCFNStackEvents(ctx, clients, resources, nil)
	driftResult, driftErr := EnrichCFNDrift(ctx, clients, resources, nil)

	merged := newRowResult()
	var mu sync.Mutex
	var failures []Failure
	mergeRowResult(&mu, &merged, &failures, eventsResult, nil)
	mergeRowResult(&mu, &merged, &failures, driftResult, nil)
	return merged, errors.Join(eventsErr, driftErr)
}

// EnrichCFNDrift calls DescribeStacks per stack (up to EnrichmentCap stacks) to
// read DriftInformation.StackDriftStatus. A status of DRIFTED produces a "~" finding
// "stack drifted from template". IN_SYNC and NOT_CHECKED stacks produce no finding.
func EnrichCFNDrift(ctx context.Context, clients *ServiceClients, resources []resource.Resource, _ resource.ResourceCache) (IssueEnricherResult, error) {
	result := IssueEnricherResult{
		Findings:     make(map[string][]domain.Finding),
		TruncatedIDs: make(map[string]string),
		FieldUpdates: make(map[string]map[string]string),
	}
	if clients.CloudFormation == nil {
		return result, nil
	}
	var failures []Failure
	total := 0
	resources = capAtEnrichmentCap(&result, resources, nil, resourceIDsOf)
	var mu sync.Mutex
	loopErr := ForEachRow(ctx, &result, resourceIDs(resources), EnrichmentParallelism, func(i int) {
		r := resources[i]
		stackName := r.Fields["stack_name"]
		if stackName == "" {
			stackName = r.ID
		}
		if stackName == "" {
			return
		}
		mu.Lock()
		total++
		mu.Unlock()
		out, err := firstPage(func() (*cloudformation.DescribeStacksOutput, error) {
			return clients.CloudFormation.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{
				StackName: aws.String(stackName),
			})
		})
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			MarkSkipped(&result, r.ID, &failures, err)
			return
		}
		if len(out.Stacks) == 0 {
			return
		}
		stack := out.Stacks[0]
		key := r.ID
		if key == "" {
			key = stackName
		}
		if stack.DriftInformation != nil {
			driftStatus := string(stack.DriftInformation.StackDriftStatus)
			result.FieldUpdates[key] = map[string]string{
				"drift_status": domain.HumanizeStatusPhrase(driftStatus),
			}
			if driftStatus == "DRIFTED" {
				setWave2Finding(&result, key, cfnCodeStackDrifted, []domain.DetailRow{
					{Label: "Drift Status", Value: domain.HumanizeStatusPhrase(driftStatus), Tier: "~"},
				})

			}
		}
	})

	return result, errors.Join(loopErr, AggregateFailures("DescribeStacks", failures, total))
}
