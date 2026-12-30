// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	cwlogstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// maxInvocationLogLines caps the result set for a single invocation's logs.
const maxInvocationLogLines = 500

// maxInvocationLogScanPages caps the number of FilterLogEvents calls. Empty
// pages carrying a NextToken are the documented normal case here (scanning
// across log streams that don't match the request ID), so maxInvocationLogLines
// alone never fires while that happens; without this cap a request ID with no
// matching logs scans the full 24h lookback window page by page forever.
const maxInvocationLogScanPages = 100

// lambdaMaxInvocation is the longest an invocation can run: a function's
// timeout goes "up to a maximum value of 900 seconds (15 minutes)"
// (docs.aws.amazon.com/lambda/latest/dg/configuration-timeout.html).
const lambdaMaxInvocation = 15 * time.Minute

// FetchLambdaInvocationLogs reads the log of an invocation whose stream is not
// known: the lines of the group in the last 24 hours that carry its request
// ID.
func FetchLambdaInvocationLogs(ctx context.Context, api CWLogsFilterLogEventsAPI, logGroup, requestID string, continuationToken string) (resource.FetchResult, error) {
	input := &cloudwatchlogs.FilterLogEventsInput{
		LogGroupName:  aws.String(logGroup),
		FilterPattern: aws.String(fmt.Sprintf("%q", requestID)),
		StartTime:     aws.Int64(time.Now().Add(-24 * time.Hour).UnixMilli()),
	}
	if continuationToken != "" {
		input.NextToken = aws.String(continuationToken)
	}
	started := true
	rows, next, err := readInvocationLog(ctx, api, input, logGroup, "", &started)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("fetching lambda invocation logs: %w", err)
	}
	return resource.FetchResult{Resources: rows, Pagination: logReadPagination(len(rows), next)}, nil
}

// invocationLogCursor is where fetchInvocationStreamLog goes on: token is the
// NextToken of the step it stopped in, "" when the step had not begun. Load
// More carries it as "<step>/<startMs>/<token>".
type invocationLogCursor struct {
	step    string
	startMs int64
	token   string
}

// The steps of fetchInvocationStreamLog: looking for the START line, reading
// the lines from startMs with the START not seen among them, and reading on
// after it.
const (
	invocationLogFind = "find"
	invocationLogSeek = "seek"
	invocationLogRead = "read"
)

func (c invocationLogCursor) result(rows []resource.Resource) resource.FetchResult {
	next := fmt.Sprintf("%s/%d/%s", c.step, c.startMs, c.token)
	return resource.FetchResult{Resources: rows, Pagination: logReadPagination(len(rows), next)}
}

func parseInvocationLogCursor(continuationToken string) (invocationLogCursor, error) {
	step, rest, _ := strings.Cut(continuationToken, "/")
	at, token, ok := strings.Cut(rest, "/")
	startMs, err := strconv.ParseInt(at, 10, 64)
	if err != nil || !ok || step != invocationLogFind && step != invocationLogSeek && step != invocationLogRead {
		return invocationLogCursor{}, fmt.Errorf("continuation token %q is not a log read position", continuationToken)
	}
	return invocationLogCursor{step: step, startMs: startMs, token: token}, nil
}

// fetchInvocationStreamLog reads an invocation's log from its own stream:
// every line from its START to its REPORT, those its runtime wrote without
// the request ID (a print, an uncaught stack trace) included. An execution
// environment runs one invocation at a time and writes one stream, so what
// lies between the two lines is this invocation's. The START is found by the
// request ID in the stream within the longest an invocation can run before
// the REPORT; the lines are then the stream's in [START, REPORT]. A fetch that
// ctx leaves no time for ends with what it read, and Load More goes on in the
// step it stopped in.
func fetchInvocationStreamLog(ctx context.Context, api CWLogsFilterLogEventsAPI, logGroup, logStream, requestID string, reportMs int64, continuationToken string) (resource.FetchResult, error) {
	cur := invocationLogCursor{step: invocationLogFind, startMs: reportMs - lambdaMaxInvocation.Milliseconds() - time.Minute.Milliseconds()}
	if continuationToken != "" {
		var err error
		if cur, err = parseInvocationLogCursor(continuationToken); err != nil {
			return resource.FetchResult{}, err
		}
	}
	find := &cloudwatchlogs.FilterLogEventsInput{
		LogGroupName:   aws.String(logGroup),
		LogStreamNames: []string{logStream},
		FilterPattern:  aws.String(fmt.Sprintf("%q", requestID)),
		StartTime:      aws.Int64(cur.startMs),
		EndTime:        aws.Int64(reportMs),
	}
	if cur.token != "" {
		find.NextToken = aws.String(cur.token)
	}
	calls := 0
	for cur.step == invocationLogFind && calls < maxInvocationLogScanPages {
		out, err := api.FilterLogEvents(ctx, find)
		if calls > 0 && outOfTime(ctx, err) {
			cur.token = aws.ToString(find.NextToken)
			return cur.result(nil), nil
		}
		calls++
		if err != nil {
			return resource.FetchResult{}, fmt.Errorf("fetching lambda invocation logs: %w", err)
		}
		if i := slices.IndexFunc(out.Events, func(e cwlogstypes.FilteredLogEvent) bool {
			return invocationMarker(aws.ToString(e.Message), requestID) == "start"
		}); i >= 0 {
			cur.startMs = aws.ToInt64(out.Events[i].Timestamp)
			break
		}
		if aws.ToString(out.NextToken) == "" {
			break
		}
		find.NextToken = out.NextToken
	}

	input := &cloudwatchlogs.FilterLogEventsInput{
		LogGroupName:   aws.String(logGroup),
		LogStreamNames: []string{logStream},
		StartTime:      aws.Int64(cur.startMs),
		EndTime:        aws.Int64(reportMs),
	}
	if cur.step == invocationLogFind {
		cur.step, cur.token = invocationLogSeek, ""
	}
	if cur.token != "" {
		input.NextToken = aws.String(cur.token)
	}
	started := cur.step == invocationLogRead
	rows, next, err := readInvocationLog(ctx, api, input, logGroup, requestID, &started)
	switch {
	case calls > 0 && outOfTime(ctx, err):
		return cur.result(nil), nil
	case err != nil:
		return resource.FetchResult{}, fmt.Errorf("fetching lambda invocation logs: %w", err)
	case next == "":
		return resource.FetchResult{Resources: rows, Pagination: logReadPagination(len(rows), "")}, nil
	}
	cur.token = next
	if started {
		cur.step = invocationLogRead
	}
	return cur.result(rows), nil
}

// invocationMarker reports whether message is the "start" or "report" line of
// requestID, in either log format: text "START RequestId: <id>" and
// "REPORT RequestId: <id>", or JSON platform.start and platform.report
// (docs.aws.amazon.com/lambda/latest/dg/telemetry-schema-reference.html).
func invocationMarker(message, requestID string) string {
	switch {
	case strings.HasPrefix(message, "START RequestId: "+requestID):
		return "start"
	case strings.HasPrefix(message, "REPORT RequestId: "+requestID):
		return "report"
	}
	if e, ok := parsePlatformEvent(message); ok && e.Record.RequestID == requestID {
		switch e.Type {
		case "platform.start":
			return "start"
		case "platform.report":
			return "report"
		}
	}
	return ""
}

// readInvocationLog pages through input into log rows. next is the NextToken
// to go on with when it stopped before the end. With bounded set, rows begin
// at that invocation's START line, unless started says an earlier read passed
// it, and end at its REPORT line: the edges of [START, REPORT] can share a
// millisecond with the invocations before and after it.
func readInvocationLog(ctx context.Context, api CWLogsFilterLogEventsAPI, input *cloudwatchlogs.FilterLogEventsInput, logGroup, bounded string, started *bool) (resources []resource.Resource, next string, err error) {

	pages := 0
	for {
		output, err := api.FilterLogEvents(ctx, input)
		if pages > 0 && outOfTime(ctx, err) {
			return resources, aws.ToString(input.NextToken), nil
		}
		if err != nil {
			return nil, "", err
		}
		pages++

		for _, event := range output.Events {
			message := ""
			if event.Message != nil {
				message = strings.TrimRight(*event.Message, "\n\r")
			}
			marker := ""
			if bounded != "" {
				marker = invocationMarker(message, bounded)
			}
			if !*started {
				if marker != "start" {
					continue
				}
				*started = true
			}

			ts := ""
			if event.Timestamp != nil {
				ts = epochMillisValue(*event.Timestamp)
			}

			id := ""
			if event.EventId != nil {
				id = *event.EventId
			} else if event.Timestamp != nil {
				id = eventRowIDFromMillis(*event.Timestamp, message)
			}

			status := classifyLogEventStatus(message)

			resources = append(resources, withWave1(resource.Resource{
				ID:   id,
				Name: logEventDisplayName(message),
				Fields: map[string]string{
					"timestamp":  ts,
					"message":    message,
					"status":     status,
					"log_group":  logGroup,
					"log_stream": aws.ToString(event.LogStreamName),
				},
				RawStruct: event,
			}, logEventFindings(status)...))
			if marker == "report" {
				return resources, "", nil
			}
		}

		apiNextToken := aws.ToString(output.NextToken)
		if len(resources) >= maxInvocationLogLines || pages >= maxInvocationLogScanPages || apiNextToken == "" {
			// IsTruncated only ever claims what apiNextToken can resume: a
			// dead cursor (IsTruncated=true, NextToken="") would make Load
			// More restart from page 1 forever.
			return resources, apiNextToken, nil
		}
		input.NextToken = output.NextToken
	}
}
