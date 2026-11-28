// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// logs_issue_enrichment.go — Wave 2 issue enrichment for the logs resource type.
package aws

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cloudtrailtypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	cwlogssvc "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	cwlogstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// logs canonical FindingCodes.
const (
	logsCodeMissingMetricFilters domain.FindingCode = "logs.missing-metric-filters"
)

// EnrichLogsMetricFilters calls DescribeMetricFilters per CloudTrail log group
// (capped at EnrichmentCap) to detect audit log groups without metric filters.
// It also writes last_event_at for up to EnrichmentCap log groups via DescribeLogStreams.
//
// Findings:
//   - a log group a trail delivers to (trailLogGroups) with no metric filters
//     → "~" finding "audit log group missing metric filters"
func EnrichLogsMetricFilters(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	result := IssueEnricherResult{
		Findings:     make(map[string][]domain.Finding),
		TruncatedIDs: make(map[string]string),
		FieldUpdates: make(map[string]map[string]string),
	}
	if clients.CloudWatchLogs == nil {
		return result, nil
	}
	metricFiltersAPI, ok := clients.CloudWatchLogs.(CWLogsDescribeMetricFiltersAPI)
	if !ok {
		return result, nil
	}
	logStreamsAPI, hasStreams := clients.CloudWatchLogs.(CWLogsDescribeLogStreamsAPI)

	var failures []Failure
	var mu sync.Mutex

	var streamsErr error
	var streamFailures []Failure
	groups := fieldOnlyCap(&result, resources, resourceIDsOf)
	if !hasStreams {
		for _, r := range groups {
			markUnreached(&result, r.ID)
		}
	} else {
		streamsErr = forEachFieldRow(ctx, &result, resourceIDs(groups), EnrichmentParallelism, func(i int) {
			r := groups[i]
			name := logGroupNameOf(r)
			if name == "" {
				return
			}
			out, err := firstPage(func() (*cwlogssvc.DescribeLogStreamsOutput, error) {
				return logStreamsAPI.DescribeLogStreams(ctx, &cwlogssvc.DescribeLogStreamsInput{
					LogGroupName: aws.String(name),
					OrderBy:      "LastEventTime",
					Descending:   aws.Bool(true),
					Limit:        aws.Int32(1),
				})
			})
			if err != nil {
				mu.Lock()
				MarkSkipped(&result, r.ID, &streamFailures, err)
				mu.Unlock()
				return
			}
			// no finding: last_event_at is a column, left empty when the group has no stream.
			if len(out.LogStreams) == 0 || out.LogStreams[0].LastEventTimestamp == nil {
				return
			}
			t := time.UnixMilli(*out.LogStreams[0].LastEventTimestamp)
			var rel string
			switch dur := time.Since(t); {
			case dur < time.Hour:
				rel = fmt.Sprintf("%dm ago", int(dur.Minutes()))
			case dur < 24*time.Hour:
				rel = fmt.Sprintf("%dh ago", int(dur.Hours()))
			case dur < 7*24*time.Hour:
				rel = fmt.Sprintf("%dd ago", int(dur.Hours()/24))
			default:
				rel = t.Format("2006-01-02")
			}
			mu.Lock()
			if result.FieldUpdates[r.ID] == nil {
				result.FieldUpdates[r.ID] = make(map[string]string)
			}
			result.FieldUpdates[r.ID]["last_event_at"] = rel
			mu.Unlock()
		})
	}

	delivered, trailCheck := trailLogGroups(clients, cache)
	for _, r := range resources {
		if !delivered[r.ID] && trailCheck != "" && rowAppliesAny("logs", r, logsCodeMissingMetricFilters) {
			markUninspected(&result, r.ID, trailCheck)
		}
	}
	audit := capAtEnrichmentCap(&result, resources, func(r resource.Resource) bool {
		return delivered[r.ID] && rowAppliesAny("logs", r, logsCodeMissingMetricFilters)
	}, resourceIDsOf)
	loopErr := ForEachRow(ctx, &result, resourceIDs(audit), EnrichmentParallelism, func(i int) {
		r := audit[i]
		logGroupName := logGroupNameOf(r)
		// DescribeMetricFilters pages by NextToken
		// (https://docs.aws.amazon.com/AmazonCloudWatchLogs/latest/APIReference/API_DescribeMetricFilters.html).
		filters, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]cwlogstypes.MetricFilter, *string, error) {
			out, err := metricFiltersAPI.DescribeMetricFilters(ctx, &cwlogssvc.DescribeMetricFiltersInput{
				LogGroupName: aws.String(logGroupName),
				NextToken:    token,
			})
			if err != nil {
				return nil, nil, err
			}
			return out.MetricFilters, out.NextToken, nil
		})
		if err == nil && len(filters) == 0 && !complete {
			err = errPageCap
		}
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			MarkSkipped(&result, r.ID, &failures, err)
			return
		}

		if len(filters) > 0 {
			return
		}

		setWave2Finding(&result, r.ID, logsCodeMissingMetricFilters, []domain.DetailRow{
			{Label: "Log Group", Value: logGroupName, Tier: "~"},
			{Label: "Metric Filters", Value: "none", Tier: "~"},
		})
	})

	return result, errors.Join(streamsErr, AggregateFailures("DescribeLogStreams", streamFailures, len(groups)), loopErr, AggregateFailures("DescribeMetricFilters", failures, len(audit)))
}

// trailLogGroups is the log groups a trail of the complete trail list delivers
// its events to (trailLogGroup), and the list's check when it is not complete:
// a group no read trail names may receive from a trail nobody read.
func trailLogGroups(clients *ServiceClients, cache resource.ResourceCache) (map[string]bool, string) {
	trails, check := completeList(cache, "trail")
	rc := refContext(clients, cache, "logs")
	delivered := make(map[string]bool)
	for _, r := range trails {
		if trail, ok := assertStruct[cloudtrailtypes.Trail](r.RawStruct); ok {
			if name, ok := trailLogGroup(trail, rc); ok {
				delivered[name] = true
			}
		}
	}
	return delivered, check
}

// logGroupNameOf is the name the CloudWatch Logs calls take for a row.
func logGroupNameOf(r resource.Resource) string {
	if name := r.Fields["log_group_name"]; name != "" {
		return name
	}
	return r.ID
}
