// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package fakes

import (
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
	"github.com/aws/smithy-go"

	"github.com/k2m30/a9s/v3/core/demo/fixtures"
)

// SFNFake implements aws.SFNAPI against fixture data loaded at construction time.
type SFNFake struct {
	fix *fixtures.SFNFixtures
}

// NewSFN constructs an SFNFake backed by fixture data from the fixtures package.
func NewSFN() *SFNFake {
	return &SFNFake{fix: fixtures.NewSFNFixtures()}
}

func (f *SFNFake) ListStateMachines(_ context.Context, _ *sfn.ListStateMachinesInput, _ ...func(*sfn.Options)) (*sfn.ListStateMachinesOutput, error) {
	return &sfn.ListStateMachinesOutput{StateMachines: f.fix.StateMachines}, nil
}

func (f *SFNFake) ListExecutions(_ context.Context, input *sfn.ListExecutionsInput, _ ...func(*sfn.Options)) (*sfn.ListExecutionsOutput, error) {
	var smARN string
	if input != nil && input.StateMachineArn != nil {
		if err := validateSFNArn(*input.StateMachineArn); err != nil {
			return nil, err
		}
		smARN = *input.StateMachineArn
	}
	return &sfn.ListExecutionsOutput{Executions: f.fix.Executions[smARN]}, nil
}

// GetExecutionHistory returns the fixture's history events for the given
// execution ARN (see SFNFixtures.History), when modeled. Falls back to an
// empty event list for executions without modeled history.
func (f *SFNFake) GetExecutionHistory(_ context.Context, input *sfn.GetExecutionHistoryInput, _ ...func(*sfn.Options)) (*sfn.GetExecutionHistoryOutput, error) {
	var executionArn string
	if input != nil && input.ExecutionArn != nil {
		if err := validateSFNArn(*input.ExecutionArn); err != nil {
			return nil, err
		}
		executionArn = *input.ExecutionArn
	}
	return &sfn.GetExecutionHistoryOutput{Events: f.fix.History[executionArn]}, nil
}

// DescribeStateMachine returns the fixture's ASL definition, execution role,
// and encryption key for the given state machine ARN, when registered (see
// SFNFixtures.Definitions/RoleArns/EncryptionKeyIDs). Falls back to an empty
// definition and no role/encryption for state machines without modeled data.
func (f *SFNFake) DescribeStateMachine(_ context.Context, input *sfn.DescribeStateMachineInput, _ ...func(*sfn.Options)) (*sfn.DescribeStateMachineOutput, error) {
	var arn string
	if input != nil && input.StateMachineArn != nil {
		if err := validateSFNArn(*input.StateMachineArn); err != nil {
			return nil, err
		}
		arn = *input.StateMachineArn
	}
	machine, ok := f.stateMachine(arn)
	if !ok {
		return nil, &sfntypes.StateMachineDoesNotExist{
			Message: notFoundMessage("State Machine", arn),
		}
	}
	definition := "{}"
	if d, ok := f.fix.Definitions[arn]; ok {
		definition = d
	}
	// Real DescribeStateMachine always returns a Status — there is no
	// "unknown" state for an existing state machine.
	level := fixtures.SFNHealthyLogLevel
	if l, ok := f.fix.LoggingLevels[arn]; ok {
		level = l
	}
	out := &sfn.DescribeStateMachineOutput{
		Name:                 machine.Name,
		StateMachineArn:      &arn,
		Definition:           &definition,
		Status:               sfntypes.StateMachineStatusActive,
		LoggingConfiguration: &sfntypes.LoggingConfiguration{Level: level},
	}
	if group, ok := f.fix.LogGroups[arn]; ok {
		out.LoggingConfiguration.Destinations = []sfntypes.LogDestination{{
			CloudWatchLogsLogGroup: &sfntypes.CloudWatchLogsLogGroup{LogGroupArn: aws.String(group)},
		}}
	}
	if roleArn, ok := f.fix.RoleArns[arn]; ok {
		out.RoleArn = &roleArn
	}
	if keyID, ok := f.fix.EncryptionKeyIDs[arn]; ok {
		out.EncryptionConfiguration = &sfntypes.EncryptionConfiguration{
			Type:     sfntypes.EncryptionTypeCustomerManagedKmsKey,
			KmsKeyId: &keyID,
		}
	}
	return out, nil
}

// DescribeExecution returns the listed execution with the payloads
// SFNFixtures.ExecutionDetails models for it. An execution without them ran on
// an empty input.
func (f *SFNFake) DescribeExecution(_ context.Context, input *sfn.DescribeExecutionInput, _ ...func(*sfn.Options)) (*sfn.DescribeExecutionOutput, error) {
	arn := aws.ToString(input.ExecutionArn)
	if err := validateSFNArn(arn); err != nil {
		return nil, err
	}
	for _, executions := range f.fix.Executions {
		i := slices.IndexFunc(executions, func(e sfntypes.ExecutionListItem) bool { return aws.ToString(e.ExecutionArn) == arn })
		if i < 0 {
			continue
		}
		e, out := executions[i], f.fix.ExecutionDetails[arn]
		out.ExecutionArn, out.Name, out.StateMachineArn = e.ExecutionArn, e.Name, e.StateMachineArn
		out.Status, out.StartDate, out.StopDate = e.Status, e.StartDate, e.StopDate
		if out.Input == nil {
			out.Input = aws.String("{}")
		}
		switch e.Status {
		case sfntypes.ExecutionStatusFailed, sfntypes.ExecutionStatusTimedOut, sfntypes.ExecutionStatusAborted:
			out.RedriveStatus = sfntypes.ExecutionRedriveStatusRedrivable
		default:
			out.RedriveStatus = sfntypes.ExecutionRedriveStatusNotRedrivable
		}
		return &out, nil
	}
	return nil, &sfntypes.ExecutionDoesNotExist{Message: notFoundMessage("Execution", arn)}
}

// validateSFNArn mirrors the real SFN API which returns InvalidArn (not ValidationError)
// for non-ARN values passed to ARN-typed parameters.
func validateSFNArn(val string) error {
	if err := validateARN(val); err != nil {
		return &smithy.GenericAPIError{
			Code:    "InvalidArn",
			Message: "Invalid Arn: '" + val + "' is not a valid ARN",
		}
	}
	return nil
}

// ListTagsForResource returns an empty tag list.
func (f *SFNFake) ListTagsForResource(_ context.Context, _ *sfn.ListTagsForResourceInput, _ ...func(*sfn.Options)) (*sfn.ListTagsForResourceOutput, error) {
	return &sfn.ListTagsForResourceOutput{}, nil
}

// stateMachine is the fixture state machine with this ARN.
func (f *SFNFake) stateMachine(arn string) (sfntypes.StateMachineListItem, bool) {
	i := slices.IndexFunc(f.fix.StateMachines, func(m sfntypes.StateMachineListItem) bool {
		return aws.ToString(m.StateMachineArn) == arn
	})
	if i < 0 {
		return sfntypes.StateMachineListItem{}, false
	}
	return f.fix.StateMachines[i], true
}
