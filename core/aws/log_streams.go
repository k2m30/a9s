// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	cwlogstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// FetchLogStreams calls the CloudWatchLogs DescribeLogStreams API for a given
// log group and converts the response into a FetchResult with pagination
// support. A single API call is made per invocation; IsTruncated and NextToken
// are forwarded as pagination metadata for the caller to request the next page.
func FetchLogStreams(ctx context.Context, api CWLogsDescribeLogStreamsAPI, logGroupName string, continuationToken string) (resource.FetchResult, error) {
	input := &cloudwatchlogs.DescribeLogStreamsInput{
		LogGroupName: &logGroupName,
		OrderBy:      cwlogstypes.OrderByLastEventTime,
		Descending:   aws.Bool(true),
	}
	if continuationToken != "" {
		input.NextToken = &continuationToken
	}

	output, err := api.DescribeLogStreams(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("fetching log streams: %w", err)
	}

	var resources []resource.Resource
	for _, s := range output.LogStreams {
		resources = append(resources, convertLogStream(s, logGroupName))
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

// convertLogStream converts a single CloudWatch LogStream into a generic
// Resource. logGroupName is threaded through to Fields["log_group"] so the
// console-link builder can pair it with the row's own stream name.
func convertLogStream(s cwlogstypes.LogStream, logGroupName string) resource.Resource {
	name := ""
	if s.LogStreamName != nil {
		name = *s.LogStreamName
	}

	lastEvent := ""
	if s.LastEventTimestamp != nil {
		lastEvent = epochMillisValue(*s.LastEventTimestamp)
	}

	firstEvent := ""
	if s.FirstEventTimestamp != nil {
		firstEvent = epochMillisValue(*s.FirstEventTimestamp)
	}

	return resource.Resource{
		ID:   name,
		Name: name,
		Fields: map[string]string{
			"stream_name": name,
			"last_event":  lastEvent,
			"first_event": firstEvent,
			"log_group":   logGroupName,
		},
		RawStruct: s,
	}
}

// epochMillisValue is the machine form of an instant in epoch milliseconds.
func epochMillisValue(ms int64) string {
	return domain.TimeValue(time.UnixMilli(ms))
}

// stringTimeValue is the machine form of a timestamp an SDK models as a
// string (an AMI's CreationDate, a Lambda's LastModified); a string that is
// no timestamp is kept as AWS wrote it.
func stringTimeValue(s string) string {
	if t, ok := lambdaTime(s); ok {
		return domain.TimeValue(t)
	}
	return s
}

// timeText is a machine-form instant as text in the one time layout, for a
// row's name; "" stays "".
func timeText(v string) string {
	if v == "" {
		return ""
	}
	return domain.FormatValue(domain.KindTime, v, time.Time{})
}
