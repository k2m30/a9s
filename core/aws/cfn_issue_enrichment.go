// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// cfn_issue_enrichment.go — Wave 2 issue enrichment for the cfn resource type.
package aws

import (
	"cmp"
	"context"
	"slices"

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

// cfnStackName is the name the stack is read by: its own, or the row's ID
// for a row that carries none.
func cfnStackName(r resource.Resource) string { return cmp.Or(r.Fields["stack_name"], r.ID) }

// cfnSignals are cfn's Wave 2 reads, each one call per stack: the events of
// the stack's latest operation, and the stack's drift status. A failed
// resource event produces a "!" finding: "recent resource failure:
// <ResourceType>/<LogicalResourceId>", which surfaces failures the top-level
// StackStatus does not show; a status of DRIFTED produces a "~" finding
// "stack drifted from template", and IN_SYNC and NOT_CHECKED produce none.
var cfnSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[[]cfntypes.StackEvent]{
		Name:    "DescribeStackEvents",
		Codes:   []domain.FindingCode{cfnCodeRecentResourceFailure},
		Applies: func(_ SignalPass, r resource.Resource) bool { return cfnStackName(r) != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) ([]cfntypes.StackEvent, error) {
			if p.Clients.CloudFormation == nil {
				return nil, nil
			}
			out, err := firstPage(func() (*cloudformation.DescribeStackEventsOutput, error) {
				return p.Clients.CloudFormation.DescribeStackEvents(ctx, &cloudformation.DescribeStackEventsInput{
					StackName: aws.String(cfnStackName(r)),
				})
			})
			if err != nil {
				return nil, err
			}
			return out.StackEvents, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, events []cfntypes.StackEvent) error {
			var failedRows []domain.DetailRow
			for _, ev := range cfnLatestOperation(events) {
				status := string(ev.ResourceStatus)
				if _, failed := latestItemState("cfn_events", status); !failed || cfnStackOwnEvent(ev) {
					continue
				}
				logicalID := aws.ToString(ev.LogicalResourceId)
				resourceType := aws.ToString(ev.ResourceType)
				name := resourceType
				if name == "" {
					name = logicalID
				} else if logicalID != "" {
					name = resourceType + "/" + logicalID
				}
				failedRows = append(failedRows,
					domain.DetailRow{Label: "Failed resource", Value: name, Tier: "!"},
					domain.DetailRow{Label: "Status", Value: domain.HumanizeStatusPhrase(status), Tier: "!"})
				if reason := aws.ToString(ev.ResourceStatusReason); reason != "" {
					failedRows = append(failedRows, domain.DetailRow{Label: "Reason", Value: reason, Tier: "~"})
				}
			}
			if len(failedRows) > 0 {
				setWave2Finding(out, r.ID, cfnCodeRecentResourceFailure, failedRows)
			}
			return nil
		},
	},
	&Signal[*cfntypes.Stack]{
		Name:    "DescribeStacks",
		Codes:   []domain.FindingCode{cfnCodeStackDrifted},
		Fields:  []string{"drift_status"},
		Applies: func(_ SignalPass, r resource.Resource) bool { return cfnStackName(r) != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (*cfntypes.Stack, error) {
			if p.Clients.CloudFormation == nil {
				return nil, nil
			}
			out, err := firstPage(func() (*cloudformation.DescribeStacksOutput, error) {
				return p.Clients.CloudFormation.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{
					StackName: aws.String(cfnStackName(r)),
				})
			})
			if err != nil {
				return nil, err
			}
			// no finding: a stack the answer left out was deleted after the list
			// call; it has no drift to report, and nothing failed.
			if len(out.Stacks) == 0 {
				return nil, nil
			}
			return &out.Stacks[0], nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, stack *cfntypes.Stack) error {
			if stack == nil || stack.DriftInformation == nil {
				return nil
			}
			driftStatus := string(stack.DriftInformation.StackDriftStatus)
			out.FieldUpdates[r.ID] = map[string]string{"drift_status": domain.HumanizeStatusPhrase(driftStatus)}
			if driftStatus == "DRIFTED" {
				setWave2Finding(out, r.ID, cfnCodeStackDrifted, []domain.DetailRow{
					{Label: "Drift Status", Value: domain.HumanizeStatusPhrase(driftStatus), Tier: "~"},
				})
			}
			return nil
		},
	},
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

// EnrichCFNCombined runs cfnSignals: a stack that failed and drifted keeps
// both findings.
func EnrichCFNCombined(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, cfnSignals...)
}
