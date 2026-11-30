// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// sfn_issue_enrichment.go — Wave 2 issue enrichment for the sfn resource type.
package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// sfn canonical FindingCodes.
const (
	sfnCodeLatestExecutionFailed domain.FindingCode = "sfn.latest-execution-failed"
	sfnCodeLoggingOff            domain.FindingCode = "sfn.logging-off"
	sfnCodeNoCMK                 domain.FindingCode = "sfn.no-cmk"
	//nolint:gosec // G101 false positive: a finding code, not a credential
	sfnCodeDefinitionSecret domain.FindingCode = "sfn.definition-secret"
)

// EnrichStepFunctionsStatus runs sfnSignals: DescribeStateMachine per state
// machine for its configuration posture, and ListExecutions(max:1) for its
// latest execution; AWS lists the most recent execution first.
func EnrichStepFunctionsStatus(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, sfnSignals...)
}

// sfnARN is the state machine's ARN: ListExecutions and DescribeStateMachine
// require it, and the sfn fetcher sets ID to the bare name and keeps the ARN
// in Fields["arn"]. Passing the ID errors with "Invalid ARN prefix" against
// real AWS.
func sfnARN(r resource.Resource) string { return r.Fields["arn"] }

var sfnSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	// The configuration checks read DescribeStateMachine, which every state
	// machine answers, EXPRESS ones included.
	&Signal[*sfn.DescribeStateMachineOutput]{
		Name:    "DescribeStateMachine",
		Codes:   []domain.FindingCode{sfnCodeLoggingOff, sfnCodeNoCMK, sfnCodeDefinitionSecret},
		Applies: func(_ SignalPass, r resource.Resource) bool { return sfnARN(r) != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (*sfn.DescribeStateMachineOutput, error) {
			if p.Clients.SFN == nil {
				return nil, nil
			}
			return p.Clients.SFN.DescribeStateMachine(ctx, &sfn.DescribeStateMachineInput{StateMachineArn: aws.String(sfnARN(r))})
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, sm *sfn.DescribeStateMachineOutput) error {
			if sm == nil {
				return nil
			}
			// Absent configuration and an explicit OFF are the same fact: nothing is
			// being recorded.
			if sm.LoggingConfiguration == nil || sm.LoggingConfiguration.Level == "" || sm.LoggingConfiguration.Level == sfntypes.LogLevelOff {
				setWave2Finding(out, r.ID, sfnCodeLoggingOff, []domain.DetailRow{{Label: "Logging level", Value: "off", Tier: tierOf(sfnCodeLoggingOff)}})
			}
			if sm.EncryptionConfiguration == nil || sm.EncryptionConfiguration.Type != sfntypes.EncryptionTypeCustomerManagedKmsKey {
				setWave2Finding(out, r.ID, sfnCodeNoCMK, []domain.DetailRow{{Label: "Key owner", Value: "amazon", Tier: tierOf(sfnCodeNoCMK)}})
			}
			if rows := secretScanTextRows(aws.ToString(sm.Definition)); len(rows) > 0 {
				setWave2Finding(out, r.ID, sfnCodeDefinitionSecret, rows)
			}
			return nil
		},
	},
	// EXPRESS state machines reject ListExecutions outright
	// (StateMachineTypeNotSupported), so they are not asked.
	&Signal[[]sfntypes.ExecutionListItem]{
		Name:    "ListExecutions",
		Codes:   []domain.FindingCode{sfnCodeLatestExecutionFailed},
		Fields:  []string{"last_run"},
		Applies: func(_ SignalPass, r resource.Resource) bool { return sfnARN(r) != "" && r.Fields["type"] != "EXPRESS" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) ([]sfntypes.ExecutionListItem, error) {
			if p.Clients.SFN == nil {
				return nil, nil
			}
			out, err := firstPage(func() (*sfn.ListExecutionsOutput, error) {
				return p.Clients.SFN.ListExecutions(ctx, &sfn.ListExecutionsInput{
					StateMachineArn: aws.String(sfnARN(r)),
					MaxResults:      1,
				})
			})
			// If an EXPRESS machine still reaches here (Fields["type"] unset or
			// stale), AWS rejects the call: a benign, expected skip, not a failure.
			if ErrCodeIs(err, "StateMachineTypeNotSupported") {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			return out.Executions, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, execs []sfntypes.ExecutionListItem) error {
			if len(execs) == 0 {
				return nil
			}
			exec := execs[0]
			setLatestItem(out, r.ID, "last_run", "sfn_executions", string(exec.Status), sfnCodeLatestExecutionFailed, func(phrase string) []domain.DetailRow {
				rows := []domain.DetailRow{
					{Label: "Latest Status", Value: phrase, Tier: "!"},
				}
				if exec.StopDate != nil {
					rows = append(rows, domain.DetailRow{Label: "Ended", Value: exec.StopDate.UTC().Format(domain.TimeLayout)})
				}
				if exec.Name != nil && *exec.Name != "" {
					rows = append(rows, domain.DetailRow{Label: "Execution Name", Value: *exec.Name})
				}
				return rows
			})
			return nil
		},
	},
}
