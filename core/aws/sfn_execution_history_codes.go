// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	"github.com/k2m30/a9s/v3/core/domain"
)

// SFN execution-history findings: the sfn_execution_history state table
// raises one for an event type that reports a failure or an abort.
const (
	CodeSFNHistoryEventFailed       domain.FindingCode = "sfn-execution-history.broken.event_failed"
	CodeSFNHistoryEventAborted      domain.FindingCode = "sfn-execution-history.dim.event_aborted"
	CodeSFNHistoryEventUnrecognised domain.FindingCode = "sfn-execution-history.unrecognised"
)

var sfnHistoryFailedEvents = stateValues( //nolint:gochecknoglobals // static AWS event-type partition
	sfntypes.HistoryEventTypeActivityFailed, sfntypes.HistoryEventTypeActivityScheduleFailed,
	sfntypes.HistoryEventTypeActivityTimedOut, sfntypes.HistoryEventTypeExecutionFailed,
	sfntypes.HistoryEventTypeExecutionTimedOut, sfntypes.HistoryEventTypeLambdaFunctionFailed,
	sfntypes.HistoryEventTypeLambdaFunctionScheduleFailed, sfntypes.HistoryEventTypeLambdaFunctionStartFailed,
	sfntypes.HistoryEventTypeLambdaFunctionTimedOut, sfntypes.HistoryEventTypeMapIterationFailed,
	sfntypes.HistoryEventTypeMapStateFailed, sfntypes.HistoryEventTypeParallelStateFailed,
	sfntypes.HistoryEventTypeTaskFailed, sfntypes.HistoryEventTypeTaskStartFailed,
	sfntypes.HistoryEventTypeTaskSubmitFailed, sfntypes.HistoryEventTypeTaskTimedOut,
	sfntypes.HistoryEventTypeMapRunFailed, sfntypes.HistoryEventTypeEvaluationFailed,
)

var sfnHistoryAbortedEvents = stateValues( //nolint:gochecknoglobals // static AWS event-type partition
	sfntypes.HistoryEventTypeExecutionAborted, sfntypes.HistoryEventTypeMapIterationAborted,
	sfntypes.HistoryEventTypeMapStateAborted, sfntypes.HistoryEventTypeParallelStateAborted,
	sfntypes.HistoryEventTypeTaskStateAborted, sfntypes.HistoryEventTypeWaitStateAborted,
	sfntypes.HistoryEventTypeMapRunAborted,
)

// sfnHistoryNormalEvents are the event types of a workflow making progress:
// a state entered or exited, a step scheduled, started, submitted or
// succeeded, an execution or map run started, succeeded or redriven. A Fail
// state being entered is the workflow's own design; the failure it leads to
// is the ExecutionFailed event after it.
var sfnHistoryNormalEvents = stateValues( //nolint:gochecknoglobals // static AWS event-type partition
	sfntypes.HistoryEventTypeActivityScheduled, sfntypes.HistoryEventTypeActivityStarted,
	sfntypes.HistoryEventTypeActivitySucceeded, sfntypes.HistoryEventTypeChoiceStateEntered,
	sfntypes.HistoryEventTypeChoiceStateExited, sfntypes.HistoryEventTypeExecutionStarted,
	sfntypes.HistoryEventTypeExecutionSucceeded, sfntypes.HistoryEventTypeFailStateEntered,
	sfntypes.HistoryEventTypeLambdaFunctionScheduled, sfntypes.HistoryEventTypeLambdaFunctionStarted,
	sfntypes.HistoryEventTypeLambdaFunctionSucceeded, sfntypes.HistoryEventTypeMapIterationStarted,
	sfntypes.HistoryEventTypeMapIterationSucceeded, sfntypes.HistoryEventTypeMapStateEntered,
	sfntypes.HistoryEventTypeMapStateExited, sfntypes.HistoryEventTypeMapStateStarted,
	sfntypes.HistoryEventTypeMapStateSucceeded, sfntypes.HistoryEventTypeParallelStateEntered,
	sfntypes.HistoryEventTypeParallelStateExited, sfntypes.HistoryEventTypeParallelStateStarted,
	sfntypes.HistoryEventTypeParallelStateSucceeded, sfntypes.HistoryEventTypePassStateEntered,
	sfntypes.HistoryEventTypePassStateExited, sfntypes.HistoryEventTypeSucceedStateEntered,
	sfntypes.HistoryEventTypeSucceedStateExited, sfntypes.HistoryEventTypeTaskScheduled,
	sfntypes.HistoryEventTypeTaskStarted, sfntypes.HistoryEventTypeTaskStateEntered,
	sfntypes.HistoryEventTypeTaskStateExited, sfntypes.HistoryEventTypeTaskSubmitted,
	sfntypes.HistoryEventTypeTaskSucceeded, sfntypes.HistoryEventTypeWaitStateEntered,
	sfntypes.HistoryEventTypeWaitStateExited, sfntypes.HistoryEventTypeMapRunStarted,
	sfntypes.HistoryEventTypeMapRunSucceeded, sfntypes.HistoryEventTypeExecutionRedriven,
	sfntypes.HistoryEventTypeMapRunRedriven,
)
