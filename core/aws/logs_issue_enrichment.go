// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// logs_issue_enrichment.go — Wave 2 issue enrichment for the logs resource type.
package aws

import (
	"context"
	"fmt"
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

// EnrichLogsMetricFilters runs logsSignals: the last_event_at column from
// DescribeLogStreams, and DescribeMetricFilters for each log group a trail
// delivers to (trailLogGroups), which raises "audit log group missing metric
// filters" when the group has none.
func EnrichLogsMetricFilters(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, logsSignals...)
}

// logsTrailGroups is trailLogGroups once per pass.
type logsTrailGroups struct {
	delivered map[string]bool
	check     string
}

func logsDelivered(p SignalPass) logsTrailGroups {
	groups, _ := passOnce(p, "logs/trail-groups", func() (logsTrailGroups, error) {
		delivered, check := trailLogGroups(p.Clients, p.Cache)
		return logsTrailGroups{delivered: delivered, check: check}, nil
	})
	return groups
}

var logsSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[string]{
		Name:            "DescribeLogStreams",
		Fields:          []string{"last_event_at"},
		FieldOnly:       true,
		RefusalUnmarked: true,
		Applies:         func(_ SignalPass, r resource.Resource) bool { return logGroupNameOf(r) != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (string, error) {
			api, ok := p.Clients.CloudWatchLogs.(CWLogsDescribeLogStreamsAPI)
			if !ok {
				return "", nil
			}
			out, err := firstPage(func() (*cwlogssvc.DescribeLogStreamsOutput, error) {
				return api.DescribeLogStreams(ctx, &cwlogssvc.DescribeLogStreamsInput{
					LogGroupName: aws.String(logGroupNameOf(r)),
					OrderBy:      "LastEventTime",
					Descending:   aws.Bool(true),
					Limit:        aws.Int32(1),
				})
			})
			if err != nil {
				return "", err
			}
			// no finding: last_event_at is a column, left empty when the group has no stream.
			if len(out.LogStreams) == 0 || out.LogStreams[0].LastEventTimestamp == nil {
				return "", nil
			}
			t := time.UnixMilli(*out.LogStreams[0].LastEventTimestamp)
			switch dur := time.Since(t); {
			case dur < time.Hour:
				return fmt.Sprintf("%dm ago", int(dur.Minutes())), nil
			case dur < 24*time.Hour:
				return fmt.Sprintf("%dh ago", int(dur.Hours())), nil
			case dur < 7*24*time.Hour:
				return fmt.Sprintf("%dd ago", int(dur.Hours()/24)), nil
			}
			return t.Format("2006-01-02"), nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, last string) error {
			if last != "" {
				out.FieldUpdates[r.ID] = map[string]string{"last_event_at": last}
			}
			return nil
		},
	},
	// Only a group a trail delivers to is an audit log group. While the trail
	// list is incomplete, a group no read trail names may receive from a trail
	// nobody read, so it is not inspected under the list's check, which costs
	// no call and no place under the cap.
	&Signal[bool]{
		Name:  "DescribeMetricFilters",
		Codes: []domain.FindingCode{logsCodeMissingMetricFilters},
		Applies: func(p SignalPass, r resource.Resource) bool {
			groups := logsDelivered(p)
			return (groups.delivered[logGroupNameOf(r)] || groups.check != "") && rowAppliesAny("logs", r, logsCodeMissingMetricFilters)
		},
		Free: func(p SignalPass, r resource.Resource) bool { return !logsDelivered(p).delivered[logGroupNameOf(r)] },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (bool, error) {
			if groups := logsDelivered(p); !groups.delivered[logGroupNameOf(r)] {
				return false, notInspected(groups.check)
			}
			api, ok := p.Clients.CloudWatchLogs.(CWLogsDescribeMetricFiltersAPI)
			if !ok {
				return false, nil
			}
			// DescribeMetricFilters pages by NextToken
			// (https://docs.aws.amazon.com/AmazonCloudWatchLogs/latest/APIReference/API_DescribeMetricFilters.html).
			filters, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]cwlogstypes.MetricFilter, *string, error) {
				out, err := api.DescribeMetricFilters(ctx, &cwlogssvc.DescribeMetricFiltersInput{
					LogGroupName: aws.String(logGroupNameOf(r)),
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
			return len(filters) == 0, err
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, missing bool) error {
			if missing {
				setWave2Finding(out, r.ID, logsCodeMissingMetricFilters, []domain.DetailRow{
					{Label: "Log Group", Value: logGroupNameOf(r), Tier: "~"},
					{Label: "Metric Filters", Value: "none", Tier: "~"},
				})
			}
			return nil
		},
	},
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
