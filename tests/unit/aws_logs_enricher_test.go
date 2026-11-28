package unit

import (
	"context"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	cloudtrailtypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	cwlogstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// cwLogsMetricFilterFake implements CWLogsAPI for logs enrichment testing:
// DescribeMetricFilters answers from filtersByGroup, keyed by LogGroupName,
// and DescribeLogStreams answers as for groups that hold no streams yet.
type cwLogsMetricFilterFake struct {
	awsclient.CWLogsAPI

	// filtersByGroup maps LogGroupName → slice of MetricFilter.
	filtersByGroup map[string][]cwlogstypes.MetricFilter
}

func (f *cwLogsMetricFilterFake) DescribeMetricFilters(
	_ context.Context,
	in *cloudwatchlogs.DescribeMetricFiltersInput,
	_ ...func(*cloudwatchlogs.Options),
) (*cloudwatchlogs.DescribeMetricFiltersOutput, error) {
	name := ""
	if in != nil && in.LogGroupName != nil {
		name = *in.LogGroupName
	}
	filters := f.filtersByGroup[name]
	return &cloudwatchlogs.DescribeMetricFiltersOutput{MetricFilters: filters}, nil
}

func (f *cwLogsMetricFilterFake) DescribeLogStreams(
	_ context.Context,
	_ *cloudwatchlogs.DescribeLogStreamsInput,
	_ ...func(*cloudwatchlogs.Options),
) (*cloudwatchlogs.DescribeLogStreamsOutput, error) {
	return &cloudwatchlogs.DescribeLogStreamsOutput{}, nil
}

var _ awsclient.CWLogsAPI = (*cwLogsMetricFilterFake)(nil)

// logsGroupResource builds a logs Resource stub for the given log group name.
func logsGroupResource(logGroupName string) resource.Resource {
	return resource.Resource{
		ID:   logGroupName,
		Name: logGroupName,
		Fields: map[string]string{
			"log_group_name": logGroupName,
			"stored_bytes":   "4096",
			"retention":      "30 days",
			"creation_time":  "2025-01-01 00:00",
		},
	}
}

// logsTrailCache is a complete trail list in which one trail delivers to each
// named group through CloudWatchLogsLogGroupArn, the field that makes a log
// group a trail's audit log group.
func logsTrailCache(groups ...string) resource.ResourceCache {
	rows := make([]resource.Resource, 0, len(groups))
	for i, g := range groups {
		name := fmt.Sprintf("acme-trail-%d", i+1)
		rows = append(rows, resource.Resource{
			ID: name, Name: name, Type: "trail",
			Fields: map[string]string{"trail_name": name, "trail_arn": "arn:aws:cloudtrail:us-east-1:123456789012:trail/" + name},
			RawStruct: cloudtrailtypes.Trail{
				Name:                      aws.String(name),
				TrailARN:                  aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/" + name),
				HomeRegion:                aws.String("us-east-1"),
				S3BucketName:              aws.String("acme-cloudtrail-logs"),
				CloudWatchLogsLogGroupArn: aws.String("arn:aws:logs:us-east-1:123456789012:log-group:" + g + ":*"),
				CloudWatchLogsRoleArn:     aws.String("arn:aws:iam::123456789012:role/acme-cloudtrail-to-logs"),
			},
		})
	}
	return resource.ResourceCache{"trail": resource.ResourceCacheEntry{Resources: rows}}
}

var LogsTrailCache = logsTrailCache

// cwMetricFilter builds a minimal MetricFilter for the given log group.
func cwMetricFilter(logGroupName, filterName string) cwlogstypes.MetricFilter {
	return cwlogstypes.MetricFilter{
		LogGroupName:  aws.String(logGroupName),
		FilterName:    aws.String(filterName),
		FilterPattern: aws.String("{ $.eventName = \"ConsoleLogin\" }"),
	}
}

// TestEnrichLogsMetricFilters_AuditWithFiltersProducesNoFindings verifies that a
// log group a trail delivers to, with at least one metric filter, produces no
// findings.
func TestEnrichLogsMetricFilters_AuditWithFiltersProducesNoFindings(t *testing.T) {
	auditGroup := "/aws/cloudtrail/audit"
	lambdaGroup := "/aws/lambda/my-function"
	fake := &cwLogsMetricFilterFake{
		filtersByGroup: map[string][]cwlogstypes.MetricFilter{
			auditGroup: {cwMetricFilter(auditGroup, "ConsoleLoginFilter")},
		},
	}
	clients := &awsclient.ServiceClients{CloudWatchLogs: fake}
	resources := []resource.Resource{
		logsGroupResource(auditGroup),
		logsGroupResource(lambdaGroup),
	}

	result, err := awsclient.EnrichLogsMetricFilters(context.Background(), clients, resources, logsTrailCache(auditGroup))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Findings == nil {
		t.Fatal("Findings must not be nil")
	}
	if len(result.Findings) != 0 {
		t.Errorf("expected 0 findings, got %d: %v", len(result.Findings), result.Findings)
	}
}

// TestEnrichLogsMetricFilters_AuditNoFiltersProducesFindingSevTilde verifies that
// a log group a trail delivers to, with no metric filters, produces a finding
// with severity "~".
func TestEnrichLogsMetricFilters_AuditNoFiltersProducesFindingSevTilde(t *testing.T) {
	auditGroup := "/aws/cloudtrail/audit"
	lambdaGroup := "/aws/lambda/my-function"
	fake := &cwLogsMetricFilterFake{
		filtersByGroup: map[string][]cwlogstypes.MetricFilter{
			auditGroup: {}, // no filters
		},
	}
	clients := &awsclient.ServiceClients{CloudWatchLogs: fake}
	resources := []resource.Resource{
		logsGroupResource(auditGroup),
		logsGroupResource(lambdaGroup),
	}

	result, err := awsclient.EnrichLogsMetricFilters(context.Background(), clients, resources, logsTrailCache(auditGroup))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	fs, ok := result.Findings[auditGroup]
	if !ok {
		t.Fatalf("expected finding keyed by %q (no metric filters)", auditGroup)
	}
	f := fs[0]
	if f.Severity != domain.SevWarn {
		t.Errorf("severity = %v, want %v", f.Severity, "~")
	}
	if _, ok := result.Findings[lambdaGroup]; ok {
		t.Error("lambda group must NOT appear in Findings — no trail delivers to it")
	}
}

// TestEnrichLogsMetricFilters_NonAuditGroupSkipped verifies that a log group no
// trail delivers to produces no finding regardless of metric filter state.
func TestEnrichLogsMetricFilters_NonAuditGroupSkipped(t *testing.T) {
	lambdaGroup := "/aws/lambda/my-function"
	fake := &cwLogsMetricFilterFake{
		filtersByGroup: map[string][]cwlogstypes.MetricFilter{
			// A non-audit group is skipped whatever its filters.
		},
	}
	clients := &awsclient.ServiceClients{CloudWatchLogs: fake}
	resources := []resource.Resource{
		logsGroupResource(lambdaGroup),
		logsGroupResource("/app/service/api"),
		logsGroupResource("/custom/app-logs"),
	}

	result, err := awsclient.EnrichLogsMetricFilters(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Findings == nil {
		t.Fatal("Findings must not be nil")
	}
	if len(result.Findings) != 0 {
		t.Errorf("expected 0 findings for non-audit groups, got %d: %v", len(result.Findings), result.Findings)
	}
}

// TestEnrichLogsMetricFilters_NilClientReturnsEmptyFindingsNoError verifies that
// when clients.CloudWatchLogs is nil the enricher returns a non-nil empty Findings
// map and no error.
func TestEnrichLogsMetricFilters_NilClientReturnsEmptyFindingsNoError(t *testing.T) {
	clients := &awsclient.ServiceClients{CloudWatchLogs: nil}
	resources := []resource.Resource{
		logsGroupResource("/aws/cloudtrail/audit"),
		logsGroupResource("/aws/lambda/my-function"),
		logsGroupResource("/app/service/api"),
	}

	result, err := awsclient.EnrichLogsMetricFilters(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Findings == nil {
		t.Error("Findings must not be nil when CloudWatchLogs client is nil")
	}
	if len(result.Findings) != 0 {
		t.Errorf("expected empty Findings, got %d entries", len(result.Findings))
	}
}
