// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

var camelSplitter = regexp.MustCompile("([a-z])([A-Z])")

// FetchSFNExecutionHistory calls the SFN GetExecutionHistory API once per
// invocation and converts the response into a FetchResult with pagination
// support. GetExecutionHistory pages by event, so a Task or Lambda event can
// sit on the page after the StateEntered event that names its state: the
// continuation token carries the last state name with the AWS token, and the
// next page starts from it.
func FetchSFNExecutionHistory(
	ctx context.Context,
	api SFNGetExecutionHistoryAPI,
	parentCtx map[string]string,
	continuationToken string,
) (resource.FetchResult, error) {
	executionArn := parentCtx["execution_arn"]

	input := &sfn.GetExecutionHistoryInput{
		ExecutionArn: &executionArn,
	}
	var lastStateName string
	if continuationToken != "" {
		i := strings.LastIndex(continuationToken, sfnHistoryTokenSep)
		if i < 0 {
			return resource.FetchResult{}, fmt.Errorf("execution history of %s: continuation token %q names no page", executionArn, continuationToken)
		}
		lastStateName = continuationToken[:i]
		input.NextToken = aws.String(continuationToken[i+len(sfnHistoryTokenSep):])
	}

	output, err := api.GetExecutionHistory(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("getting execution history for %s: %w", executionArn, err)
	}

	var resources []resource.Resource
	for _, event := range output.Events {
		r := ConvertHistoryEvent(event, &lastStateName)
		r.Fields["execution_arn"] = executionArn
		resources = append(resources, r)
	}

	nextToken := ""
	isTruncated := false
	if output.NextToken != nil {
		nextToken = lastStateName + sfnHistoryTokenSep + *output.NextToken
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

// sfnHistoryTokenSep ends the state name in a history continuation token. The
// token is split at its last separator, so a newline inside a state name stays
// in the name.
const sfnHistoryTokenSep = "\n"

// ConvertHistoryEvent converts a single SFN HistoryEvent into a generic Resource.
// The lastStateName pointer tracks state context across sequential events so that
// task-level events can inherit the state name from a preceding StateEntered event.
func ConvertHistoryEvent(event sfntypes.HistoryEvent, lastStateName *string) resource.Resource {
	eventType := string(event.Type)

	timestamp := ""
	if event.Timestamp != nil {
		timestamp = domain.TimeValue(*event.Timestamp)
	}

	stateName := resolveStateName(event, lastStateName)

	return withWave1(resource.Resource{
		ID:   fmt.Sprintf("%d", event.Id),
		Name: HumanizeEventType(eventType),
		Fields: map[string]string{
			"status":            eventType,
			"timestamp":         timestamp,
			"event_type":        eventType,
			"event_type_short":  HumanizeEventType(eventType),
			"state_name":        stateName,
			"event_detail":      ExtractEventDetail(event),
			"event_id":          fmt.Sprintf("%d", event.Id),
			"previous_event_id": fmt.Sprintf("%d", event.PreviousEventId),
		},
		RawStruct: event,
	}, withState("sfn_execution_history", eventType, nil)...)
}

// resolveStateName determines the state name for a history event.
// 1. If event has StateEnteredEventDetails.Name: use it, update *lastStateName
// 2. If event has StateExitedEventDetails.Name: use it, update *lastStateName
// 3. If event type starts with "Execution": return em-dash (execution-level)
// 4. If *lastStateName != "": use inherited state name
// 5. Otherwise: em-dash
func resolveStateName(event sfntypes.HistoryEvent, lastStateName *string) string {
	if event.StateEnteredEventDetails != nil && event.StateEnteredEventDetails.Name != nil {
		*lastStateName = *event.StateEnteredEventDetails.Name
		return *lastStateName
	}
	if event.StateExitedEventDetails != nil && event.StateExitedEventDetails.Name != nil {
		*lastStateName = *event.StateExitedEventDetails.Name
		return *lastStateName
	}
	if strings.HasPrefix(string(event.Type), "Execution") {
		return "\u2014"
	}
	if *lastStateName != "" {
		return *lastStateName
	}
	return "\u2014"
}

// HumanizeEventType converts a CamelCase event type string to a space-separated
// form. For example, "TaskFailed" becomes "Task Failed".
func HumanizeEventType(eventType string) string {
	return camelSplitter.ReplaceAllString(eventType, "${1} ${2}")
}

// ExtractEventDetail extracts a human-readable detail string from a history event.
// It checks failure details, state I/O, execution I/O, and task details.
// Newlines are stripped from the result.
func ExtractEventDetail(event sfntypes.HistoryEvent) string {
	if detail := extractFailedDetail(event); detail != "" {
		return sanitizeDetail(detail)
	}

	if event.StateEnteredEventDetails != nil && event.StateEnteredEventDetails.Input != nil {
		return sanitizeDetail(*event.StateEnteredEventDetails.Input)
	}
	if event.StateExitedEventDetails != nil && event.StateExitedEventDetails.Output != nil {
		return sanitizeDetail(*event.StateExitedEventDetails.Output)
	}

	if event.ExecutionStartedEventDetails != nil && event.ExecutionStartedEventDetails.Input != nil {
		return sanitizeDetail(*event.ExecutionStartedEventDetails.Input)
	}
	if event.ExecutionSucceededEventDetails != nil && event.ExecutionSucceededEventDetails.Output != nil {
		return sanitizeDetail(*event.ExecutionSucceededEventDetails.Output)
	}

	if event.TaskScheduledEventDetails != nil && event.TaskScheduledEventDetails.Resource != nil {
		return sanitizeDetail(*event.TaskScheduledEventDetails.Resource)
	}
	if event.TaskSubmittedEventDetails != nil && event.TaskSubmittedEventDetails.Output != nil {
		return sanitizeDetail(*event.TaskSubmittedEventDetails.Output)
	}

	if event.TaskSucceededEventDetails != nil && event.TaskSucceededEventDetails.Output != nil {
		return sanitizeDetail(*event.TaskSucceededEventDetails.Output)
	}

	return "\u2014"
}

// extractFailedDetail checks all failure detail fields and returns Error: Cause
// or just Error if present.
func extractFailedDetail(event sfntypes.HistoryEvent) string {
	type failDetail struct {
		Error *string
		Cause *string
	}

	var fd *failDetail

	switch {
	case event.TaskFailedEventDetails != nil:
		fd = &failDetail{event.TaskFailedEventDetails.Error, event.TaskFailedEventDetails.Cause}
	case event.ExecutionFailedEventDetails != nil:
		fd = &failDetail{event.ExecutionFailedEventDetails.Error, event.ExecutionFailedEventDetails.Cause}
	case event.ActivityFailedEventDetails != nil:
		fd = &failDetail{event.ActivityFailedEventDetails.Error, event.ActivityFailedEventDetails.Cause}
	case event.LambdaFunctionFailedEventDetails != nil:
		fd = &failDetail{event.LambdaFunctionFailedEventDetails.Error, event.LambdaFunctionFailedEventDetails.Cause}
	case event.ExecutionTimedOutEventDetails != nil:
		fd = &failDetail{event.ExecutionTimedOutEventDetails.Error, event.ExecutionTimedOutEventDetails.Cause}
	case event.TaskTimedOutEventDetails != nil:
		fd = &failDetail{event.TaskTimedOutEventDetails.Error, event.TaskTimedOutEventDetails.Cause}
	case event.LambdaFunctionTimedOutEventDetails != nil:
		fd = &failDetail{event.LambdaFunctionTimedOutEventDetails.Error, event.LambdaFunctionTimedOutEventDetails.Cause}
	case event.ActivityTimedOutEventDetails != nil:
		fd = &failDetail{event.ActivityTimedOutEventDetails.Error, event.ActivityTimedOutEventDetails.Cause}
	case event.ExecutionAbortedEventDetails != nil:
		fd = &failDetail{event.ExecutionAbortedEventDetails.Error, event.ExecutionAbortedEventDetails.Cause}
	case event.TaskStartFailedEventDetails != nil:
		fd = &failDetail{event.TaskStartFailedEventDetails.Error, event.TaskStartFailedEventDetails.Cause}
	case event.TaskSubmitFailedEventDetails != nil:
		fd = &failDetail{event.TaskSubmitFailedEventDetails.Error, event.TaskSubmitFailedEventDetails.Cause}
	case event.LambdaFunctionScheduleFailedEventDetails != nil:
		fd = &failDetail{event.LambdaFunctionScheduleFailedEventDetails.Error, event.LambdaFunctionScheduleFailedEventDetails.Cause}
	case event.LambdaFunctionStartFailedEventDetails != nil:
		fd = &failDetail{event.LambdaFunctionStartFailedEventDetails.Error, event.LambdaFunctionStartFailedEventDetails.Cause}
	case event.ActivityScheduleFailedEventDetails != nil:
		fd = &failDetail{event.ActivityScheduleFailedEventDetails.Error, event.ActivityScheduleFailedEventDetails.Cause}
	case event.MapRunFailedEventDetails != nil:
		fd = &failDetail{event.MapRunFailedEventDetails.Error, event.MapRunFailedEventDetails.Cause}
	}

	if fd == nil {
		return ""
	}

	errStr := ""
	if fd.Error != nil {
		errStr = *fd.Error
	}
	causeStr := ""
	if fd.Cause != nil {
		causeStr = *fd.Cause
	}

	if errStr != "" && causeStr != "" {
		return errStr + ": " + causeStr
	}
	if errStr != "" {
		return errStr
	}
	if causeStr != "" {
		return causeStr
	}
	return ""
}

// sanitizeDetail strips newlines from detail strings.
func sanitizeDetail(s string) string {
	return strings.ReplaceAll(s, "\n", " ")
}
