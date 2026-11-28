// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// sfn_issue_enrichment.go — Wave 2 issue enrichment for the sfn resource type.
package aws

import (
	"context"
	"errors"
	"sync"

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

// EnrichStepFunctionsStatus calls ListExecutions(max:1) for each state
// machine (1 per SFN, cap ~50); AWS lists the most recent execution first.
func EnrichStepFunctionsStatus(ctx context.Context, clients *ServiceClients, resources []resource.Resource, _ resource.ResourceCache) (IssueEnricherResult, error) {
	result := IssueEnricherResult{
		Findings:     make(map[string][]domain.Finding),
		TruncatedIDs: make(map[string]string),
		FieldUpdates: make(map[string]map[string]string),
	}
	if clients.SFN == nil {
		return result, nil
	}
	var failures []Failure
	total := 0
	resources = capAtEnrichmentCap(&result, resources, nil, resourceIDsOf)
	var mu sync.Mutex
	loopErr := ForEachRow(ctx, &result, resourceIDs(resources), EnrichmentParallelism, func(i int) {
		r := resources[i]
		if r.ID == "" {
			return
		}
		// ListExecutions requires the state-machine ARN. The sfn fetcher
		// (sfn.go) sets ID = bare name and stores the ARN in Fields["arn"].
		// Passing r.ID errors with "Invalid ARN prefix" against real AWS.
		smARN := r.Fields["arn"]
		if smARN == "" {
			return
		}
		mu.Lock()
		total++
		mu.Unlock()
		// The configuration checks read DescribeStateMachine, which every
		// state machine answers. They run before the execution listing and
		// are not subject to its EXPRESS skip.
		sfnConfigurationPosture(ctx, clients, &result, &mu, &failures, r.ID, smARN)

		// EXPRESS state machines reject ListExecutions outright
		// (StateMachineTypeNotSupported) — skip THAT CALL rather than the
		// whole item, which would exempt an EXPRESS workflow from every
		// configuration check above.
		if r.Fields["type"] == "EXPRESS" {
			return
		}
		out, err := firstPage(func() (*sfn.ListExecutionsOutput, error) {
			return clients.SFN.ListExecutions(ctx, &sfn.ListExecutionsInput{
				StateMachineArn: aws.String(smARN),
				MaxResults:      1,
			})
		})
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			// Defense in depth: if an EXPRESS machine still reaches here
			// (e.g. Fields["type"] was unset/stale), AWS rejects the call with
			// StateMachineTypeNotSupported — that is a benign, expected skip,
			// not a real failure.
			if ErrCodeIs(err, "StateMachineTypeNotSupported") {
				return
			}
			MarkSkipped(&result, r.ID, &failures, err)
			return
		}
		if len(out.Executions) > 0 {
			exec := out.Executions[0]
			setLatestItem(&result, r.ID, "last_run", "sfn_executions", string(exec.Status), sfnCodeLatestExecutionFailed, func(phrase string) []domain.DetailRow {
				rows := []domain.DetailRow{
					{Label: "Latest Status", Value: phrase, Tier: "!"},
				}
				if exec.StopDate != nil {
					rows = append(rows, domain.DetailRow{Label: "Ended", Value: exec.StopDate.Format("2006-01-02")})
				}
				if exec.Name != nil && *exec.Name != "" {
					rows = append(rows, domain.DetailRow{Label: "Execution Name", Value: *exec.Name})
				}
				return rows
			})
		}
	})

	return result, errors.Join(loopErr, AggregateFailures("state machine executions and configuration", failures, total))
}

// sfnConfigurationPosture reads DescribeStateMachine and records the three
// configuration signals it carries: execution logging, the encryption key,
// and whether a credential is pasted into the definition. Takes the
// enricher's mutex itself, so it can be called from the parallel body.
func sfnConfigurationPosture(ctx context.Context, clients *ServiceClients, result *IssueEnricherResult, mu *sync.Mutex, failures *[]Failure, id, smARN string) {
	out, err := clients.SFN.DescribeStateMachine(ctx, &sfn.DescribeStateMachineInput{
		StateMachineArn: aws.String(smARN),
	})
	mu.Lock()
	defer mu.Unlock()
	if err != nil {
		MarkSkipped(result, id, failures, err)
		return
	}
	// Absent configuration and an explicit OFF are the same fact: nothing is
	// being recorded.
	if out.LoggingConfiguration == nil || out.LoggingConfiguration.Level == "" || out.LoggingConfiguration.Level == sfntypes.LogLevelOff {
		setWave2Finding(result, id, sfnCodeLoggingOff, []domain.DetailRow{{Label: "Logging level", Value: "off", Tier: tierOf(sfnCodeLoggingOff)}})
	}
	if out.EncryptionConfiguration == nil || out.EncryptionConfiguration.Type != sfntypes.EncryptionTypeCustomerManagedKmsKey {
		setWave2Finding(result, id, sfnCodeNoCMK, []domain.DetailRow{{Label: "Key owner", Value: "amazon", Tier: tierOf(sfnCodeNoCMK)}})
	}
	if rows := secretScanTextRows(aws.ToString(out.Definition)); len(rows) > 0 {
		setWave2Finding(result, id, sfnCodeDefinitionSecret, rows)
	}
}
