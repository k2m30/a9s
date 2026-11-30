package unit

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cwlogssvc "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	cwlogstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	ec2svc "github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	wafv2svc "github.com/aws/aws-sdk-go-v2/service/wafv2"
	wafv2types "github.com/aws/aws-sdk-go-v2/service/wafv2/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

type wafFullFake struct {
	awsclient.WAFv2API

	loggingResults  map[string]*wafv2svc.GetLoggingConfigurationOutput
	loggingErrByARN map[string]error

	resourcesResults  map[string]*wafv2svc.ListResourcesForWebACLOutput
	resourcesErrByARN map[string]error

	getACLOutput *wafv2svc.GetWebACLOutput
	getACLErr    error
}

func (f *wafFullFake) GetLoggingConfiguration(
	_ context.Context,
	in *wafv2svc.GetLoggingConfigurationInput,
	_ ...func(*wafv2svc.Options),
) (*wafv2svc.GetLoggingConfigurationOutput, error) {
	arn := ""
	if in != nil && in.ResourceArn != nil {
		arn = *in.ResourceArn
	}
	if f.loggingErrByARN != nil {
		if err, ok := f.loggingErrByARN[arn]; ok {
			return nil, err
		}
	}
	if out, ok := f.loggingResults[arn]; ok {
		return out, nil
	}
	return &wafv2svc.GetLoggingConfigurationOutput{}, nil
}

func (f *wafFullFake) ListResourcesForWebACL(
	_ context.Context,
	in *wafv2svc.ListResourcesForWebACLInput,
	_ ...func(*wafv2svc.Options),
) (*wafv2svc.ListResourcesForWebACLOutput, error) {
	arn := ""
	if in != nil && in.WebACLArn != nil {
		arn = *in.WebACLArn
	}
	if f.resourcesErrByARN != nil {
		if err, ok := f.resourcesErrByARN[arn]; ok {
			return nil, err
		}
	}
	if out, ok := f.resourcesResults[arn]; ok {
		return out, nil
	}
	return &wafv2svc.ListResourcesForWebACLOutput{}, nil
}

func (f *wafFullFake) GetWebACL(
	_ context.Context,
	_ *wafv2svc.GetWebACLInput,
	_ ...func(*wafv2svc.Options),
) (*wafv2svc.GetWebACLOutput, error) {
	if f.getACLErr != nil {
		return nil, f.getACLErr
	}
	if f.getACLOutput != nil {
		return f.getACLOutput, nil
	}
	return &wafv2svc.GetWebACLOutput{}, nil
}

var _ awsclient.WAFv2API = (*wafFullFake)(nil)

var _ awsclient.WAFv2GetWebACLAPI = (*wafFullFake)(nil)

// wafWebACLResourceWithNameID builds a WAF resource stub with name, id, arn, and
// optional scope fields — required for the GetWebACL path to be reached.
func wafWebACLResourceWithNameID(arn, name, id, scope string) resource.Resource {
	fields := map[string]string{
		"arn":  arn,
		"name": name,
		"id":   id,
	}
	if scope != "" {
		fields["scope"] = scope
	}
	return resource.Resource{
		ID:     arn,
		Name:   name,
		Fields: fields,
	}
}

// TestEnrichWAFLogging_GetWebACLPathPopulatesBlockRulesSummary verifies that when
// the WAFv2 client also implements WAFv2GetWebACLAPI and the resource has name+id
// fields, the rules_summary FieldUpdate is populated with the block count format
// "N/T BLOCK" rather than the default "0 rules".
func TestEnrichWAFLogging_GetWebACLPathPopulatesBlockRulesSummary(t *testing.T) {
	const arn = "arn:aws:wafv2:us-east-1:123456789012:regional/webacl/prod-acl/aaaa0001"
	const name = "prod-acl"
	const id = "aaaa0001"

	fake := &wafFullFake{
		loggingResults: map[string]*wafv2svc.GetLoggingConfigurationOutput{
			arn: {
				LoggingConfiguration: &wafv2types.LoggingConfiguration{
					ResourceArn:           aws.String(arn),
					LogDestinationConfigs: []string{"arn:aws:logs:us-east-1:123456789012:log-group:aws-waf-logs-prod"},
				},
			},
		},
		resourcesResults: map[string]*wafv2svc.ListResourcesForWebACLOutput{
			arn: {ResourceArns: []string{"arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/prod/abc"}},
		},
		getACLOutput: &wafv2svc.GetWebACLOutput{
			WebACL: &wafv2types.WebACL{
				Rules: []wafv2types.Rule{
					{
						Name:   aws.String("BlockBadBots"),
						Action: &wafv2types.RuleAction{Block: &wafv2types.BlockAction{}},
					},
					{
						Name:   aws.String("AllowGoodBots"),
						Action: &wafv2types.RuleAction{Allow: &wafv2types.AllowAction{}},
					},
					{
						Name:   aws.String("RateLimit"),
						Action: &wafv2types.RuleAction{Block: &wafv2types.BlockAction{}},
					},
				},
			},
		},
	}

	clients := &awsclient.ServiceClients{WAFv2: fake}
	resources := []resource.Resource{wafWebACLResourceWithNameID(arn, name, id, "")}

	result, err := awsclient.EnrichWAFLogging(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	fu, ok := result.FieldUpdates[arn]
	if !ok {
		t.Fatalf("FieldUpdates missing entry for %q", arn)
	}
	rulesSummary := fu["rules_summary"]
	if !strings.Contains(rulesSummary, "BLOCK") {
		t.Errorf("rules_summary = %q, expected to contain \"BLOCK\" (type-assertion path)", rulesSummary)
	}
	if !strings.Contains(rulesSummary, "2") {
		t.Errorf("rules_summary = %q, expected block count 2", rulesSummary)
	}
	if !strings.Contains(rulesSummary, "3") {
		t.Errorf("rules_summary = %q, expected total count 3", rulesSummary)
	}
	if len(result.Findings) != 0 {
		t.Errorf("expected 0 findings, got %d", len(result.Findings))
	}
}

// TestEnrichWAFLogging_EmptyScopeDefaultsToREGIONAL verifies that when r.Fields["scope"]
// is empty the enricher uses "REGIONAL" as the default scope when calling GetWebACL.
func TestEnrichWAFLogging_EmptyScopeDefaultsToREGIONAL(t *testing.T) {
	const arn = "arn:aws:wafv2:us-east-1:123456789012:regional/webacl/scope-test/bbbb0002"
	const name = "scope-test"
	const id = "bbbb0002"

	getACLCalled := false
	fake := &wafFullFake{
		loggingResults: map[string]*wafv2svc.GetLoggingConfigurationOutput{
			arn: {LoggingConfiguration: &wafv2types.LoggingConfiguration{ResourceArn: aws.String(arn)}},
		},
		resourcesResults: map[string]*wafv2svc.ListResourcesForWebACLOutput{
			arn: {ResourceArns: []string{"arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/x/y"}},
		},
		getACLOutput: &wafv2svc.GetWebACLOutput{
			WebACL: &wafv2types.WebACL{Rules: []wafv2types.Rule{}, DefaultAction: &wafv2types.DefaultAction{Allow: &wafv2types.AllowAction{}}},
		},
	}
	wrapped := &scopeCaptureFake{wafFullFake: fake, scopeCapture: &getACLCalled}
	clients := &awsclient.ServiceClients{WAFv2: wrapped}
	resources := []resource.Resource{wafWebACLResourceWithNameID(arn, name, id, "")}

	result, err := awsclient.EnrichWAFLogging(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	fu := result.FieldUpdates[arn]
	if fu["rules_summary"] != "0 rules" {
		t.Errorf("rules_summary = %q, want %q (empty WebACL via REGIONAL scope)", fu["rules_summary"], "0 rules")
	}
	if !getACLCalled {
		t.Error("GetWebACL was not called — scope-default branch not reached")
	}
	if got := wrapped.capturedScopeSafe(); got != string(wafv2types.ScopeRegional) {
		t.Errorf("scope passed to GetWebACL = %q, want %q", got, string(wafv2types.ScopeRegional))
	}
}

// scopeCaptureFake wraps wafFullFake and records the Scope argument passed to
// GetWebACL. mu guards scopeCapture/capturedScope: EnrichWAFLogging fans out
// GetWebACL calls per resource via core/aws.ForEachParallel
// (EnrichmentParallelism goroutines), so concurrent writers are possible.
type scopeCaptureFake struct {
	*wafFullFake
	mu            sync.Mutex
	scopeCapture  *bool
	capturedScope string
}

func (f *scopeCaptureFake) GetWebACL(
	ctx context.Context,
	in *wafv2svc.GetWebACLInput,
	opts ...func(*wafv2svc.Options),
) (*wafv2svc.GetWebACLOutput, error) {
	f.mu.Lock()
	*f.scopeCapture = true
	if in != nil {
		f.capturedScope = string(in.Scope)
	}
	f.mu.Unlock()
	return f.wafFullFake.GetWebACL(ctx, in, opts...)
}

// capturedScopeSafe returns capturedScope, safe for concurrent use with
// GetWebACL.
func (f *scopeCaptureFake) capturedScopeSafe() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.capturedScope
}

var _ awsclient.WAFv2API = (*scopeCaptureFake)(nil)
var _ awsclient.WAFv2GetWebACLAPI = (*scopeCaptureFake)(nil)

// TestEnrichWAFLogging_ListResourcesErrorMarksRowTruncatedIDNotBadge verifies that
// when ListResourcesForWebACL returns an error, the enricher sets
// TruncatedIDs[ID]=true for each failing ACL, continues to the next resource
// without a finding, and surfaces a composite error containing the enricher
// prefix and the failing ARN. waf only ever emits "~" (informational) findings and a
// coverage gap must never lower-bound the issue badge.
func TestEnrichWAFLogging_ListResourcesErrorMarksRowTruncatedIDNotBadge(t *testing.T) {
	assocErr := errors.New("wafv2: ListResourcesForWebACL throttled")
	fake := &wafLoggingFake{
		loggingResults: map[string]*wafv2svc.GetLoggingConfigurationOutput{
			wafACLARN1: {LoggingConfiguration: &wafv2types.LoggingConfiguration{ResourceArn: aws.String(wafACLARN1)}},
			wafACLARN2: {LoggingConfiguration: &wafv2types.LoggingConfiguration{ResourceArn: aws.String(wafACLARN2)}},
		},
		resourcesErrByARN: map[string]error{
			wafACLARN1: assocErr,
			wafACLARN2: assocErr,
		},
	}
	clients := &awsclient.ServiceClients{WAFv2: fake}
	resources := wafWebACLResources(wafACLARN1, wafACLARN2)

	result, err := awsclient.EnrichWAFLogging(context.Background(), clients, resources, nil)
	if err == nil {
		t.Fatal("enricher must surface a composite error when ListResourcesForWebACL fails")
	}
	// Each read of the web ACL pass is its own signal, and the failure is
	// labelled with the call that was refused: here the association read. The
	// type is not in the label — it comes from the registry key at the
	// surface, and a type here would render twice ("enrich waf: waf: ...").
	const wafAggregateOp = "ListResourcesForWebACL"
	if errStr := err.Error(); !strings.Contains(errStr, wafAggregateOp) {
		t.Errorf("composite error must name the check, %q, got: %q", wafAggregateOp, errStr)
	}
	if errStr := err.Error(); !strings.Contains(errStr, wafACLARN1) {
		t.Errorf("composite error must contain failing ARN %q, got: %q", wafACLARN1, errStr)
	}
	if len(result.Findings) != 0 {
		t.Errorf("expected 0 findings on ListResourcesForWebACL error, got %d", len(result.Findings))
	}
	if _, marked := result.TruncatedIDs[wafACLARN1]; !marked {
		t.Errorf("TruncatedIDs[%q] must be true", wafACLARN1)
	}
	if _, marked := result.TruncatedIDs[wafACLARN2]; !marked {
		t.Errorf("TruncatedIDs[%q] must be true", wafACLARN2)
	}
}

// TestEnrichWAFLogging_TypeAssertionFailsRulesSummaryZero verifies that when the
// WAFv2 client does NOT implement WAFv2GetWebACLAPI (type assertion fails in
// EnrichWAFLogging), rules_summary defaults to "0 rules" without an error.
func TestEnrichWAFLogging_TypeAssertionFailsRulesSummaryZero(t *testing.T) {
	// wafLoggingFake (defined in aws_waf_enricher_test.go) does NOT implement GetWebACL.
	fake := &wafLoggingFake{
		loggingResults: map[string]*wafv2svc.GetLoggingConfigurationOutput{
			wafACLARN1: {LoggingConfiguration: &wafv2types.LoggingConfiguration{ResourceArn: aws.String(wafACLARN1)}},
		},
		resourcesResults: map[string]*wafv2svc.ListResourcesForWebACLOutput{
			wafACLARN1: {ResourceArns: []string{"arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/x/y"}},
		},
	}
	// Resource must have name+id for the type-assertion gate to be reached.
	resources := []resource.Resource{
		{
			ID:   wafACLARN1,
			Name: "webacl-1",
			Fields: map[string]string{
				"arn":  wafACLARN1,
				"name": "webacl-1",
				"id":   "aaaabbbb-1111-2222-3333-444444444444",
			},
		},
	}
	clients := &awsclient.ServiceClients{WAFv2: fake}

	result, err := awsclient.EnrichWAFLogging(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	fu := result.FieldUpdates[wafACLARN1]
	if fu == nil {
		t.Fatalf("FieldUpdates[%q] must not be nil", wafACLARN1)
	}
	if fu["rules_summary"] != "0 rules" {
		t.Errorf("rules_summary = %q, want %q (type assertion fails — no GetWebACL)", fu["rules_summary"], "0 rules")
	}
}

// cwLogsFullFake implements CWLogsAPI including DescribeLogStreams.
type cwLogsFullFake struct {
	awsclient.CWLogsAPI

	filtersByGroup   map[string][]cwlogstypes.MetricFilter
	metricFiltersErr error

	streamsByGroup map[string]*cwlogssvc.DescribeLogStreamsOutput
	streamsErr     error
}

func (f *cwLogsFullFake) DescribeMetricFilters(
	_ context.Context,
	in *cwlogssvc.DescribeMetricFiltersInput,
	_ ...func(*cwlogssvc.Options),
) (*cwlogssvc.DescribeMetricFiltersOutput, error) {
	if f.metricFiltersErr != nil {
		return nil, f.metricFiltersErr
	}
	name := ""
	if in != nil && in.LogGroupName != nil {
		name = *in.LogGroupName
	}
	filters := f.filtersByGroup[name]
	return &cwlogssvc.DescribeMetricFiltersOutput{MetricFilters: filters}, nil
}

func (f *cwLogsFullFake) DescribeLogStreams(
	_ context.Context,
	in *cwlogssvc.DescribeLogStreamsInput,
	_ ...func(*cwlogssvc.Options),
) (*cwlogssvc.DescribeLogStreamsOutput, error) {
	if f.streamsErr != nil {
		return nil, f.streamsErr
	}
	name := ""
	if in != nil && in.LogGroupName != nil {
		name = *in.LogGroupName
	}
	if out, ok := f.streamsByGroup[name]; ok {
		return out, nil
	}
	return &cwlogssvc.DescribeLogStreamsOutput{}, nil
}

var _ awsclient.CWLogsAPI = (*cwLogsFullFake)(nil)
var _ awsclient.CWLogsDescribeLogStreamsAPI = (*cwLogsFullFake)(nil)
var _ awsclient.CWLogsDescribeMetricFiltersAPI = (*cwLogsFullFake)(nil)

// TestEnrichLogsMetricFilters_GroupWithoutStreamsHasNoLastEventAt: a log
// group nothing has written to yet holds no log streams, so DescribeLogStreams
// answers an empty list and the group has no last event time.
func TestEnrichLogsMetricFilters_GroupWithoutStreamsHasNoLastEventAt(t *testing.T) {
	auditGroup := "/aws/cloudtrail/no-streams"
	fake := &cwLogsFullFake{
		filtersByGroup: map[string][]cwlogstypes.MetricFilter{
			auditGroup: {cwMetricFilter(auditGroup, "SomeFilter")},
		},
	}
	clients := &awsclient.ServiceClients{CloudWatchLogs: fake}
	resources := []resource.Resource{logsGroupResource(auditGroup)}

	result, err := awsclient.EnrichLogsMetricFilters(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.Findings) != 0 {
		t.Errorf("expected 0 findings, got %d", len(result.Findings))
	}
	if v := result.FieldUpdates[auditGroup]["last_event_at"]; v != "" {
		t.Errorf("last_event_at = %q for a group with no log streams, want empty", v)
	}
}

// TestEnrichLogsMetricFilters_StreamsErrorNoLastEventAt: when
// DescribeLogStreams returns an error the group's last_event_at is blank and
// the failure is recorded, and the group is not marked not inspected:
// last_event_at decides no finding, so none of its checks went unrun.
func TestEnrichLogsMetricFilters_StreamsErrorNoLastEventAt(t *testing.T) {
	auditGroup := "/aws/cloudtrail/streams-err"
	fake := &cwLogsFullFake{
		filtersByGroup: map[string][]cwlogstypes.MetricFilter{
			auditGroup: {cwMetricFilter(auditGroup, "SomeFilter")},
		},
		streamsErr: errors.New("cloudwatchlogs: DescribeLogStreams throttled"),
	}
	clients := &awsclient.ServiceClients{CloudWatchLogs: fake}
	resources := []resource.Resource{logsGroupResource(auditGroup)}

	result, err := awsclient.EnrichLogsMetricFilters(context.Background(), clients, resources, logsTrailCache(auditGroup))
	if err == nil {
		t.Error("a failed DescribeLogStreams must reach the operator through the composite error")
	}
	if check, marked := result.TruncatedIDs[auditGroup]; marked {
		t.Errorf("the group whose last event could not be read is marked not inspected (%q)", check)
	}
	if len(result.Findings) != 0 {
		t.Errorf("expected 0 findings, got %d", len(result.Findings))
	}
	v, written := result.FieldUpdates[auditGroup]["last_event_at"]
	_, unreached := result.Unreached[auditGroup]
	if v != "" || !written && unreached {
		t.Errorf("last_event_at written %v as %q and unreached %v; want it blank", written, v, unreached)
	}
}

// TestEnrichLogsMetricFilters_DescribeMetricFiltersErrorMarksRowNotBadge verifies
// that when DescribeMetricFilters returns an error the enricher sets
// TruncatedIDs[ID]=true for the failing log group's row, surfaces a
// composite error containing the enricher prefix and the failing log group
// ID. logs is a
// "~"-only enricher (IssueCount always 0), so a coverage gap must never
// lower-bound the issue badge.
func TestEnrichLogsMetricFilters_DescribeMetricFiltersErrorMarksRowNotBadge(t *testing.T) {
	auditGroup := "/aws/cloudtrail/mf-err"
	fake := &cwLogsFullFake{
		metricFiltersErr: errors.New("cloudwatchlogs: DescribeMetricFilters throttled"),
	}
	clients := &awsclient.ServiceClients{CloudWatchLogs: fake}
	resources := []resource.Resource{logsGroupResource(auditGroup)}

	result, err := awsclient.EnrichLogsMetricFilters(context.Background(), clients, resources, logsTrailCache(auditGroup))
	if err == nil {
		t.Fatal("enricher must surface a composite error when DescribeMetricFilters fails")
	}
	// The aggregate names the call, not the type: the type comes from the
	// registry key at the surface, and a type in the label would render it
	// twice ("enrich logs: logs: DescribeMetricFilters ...").
	if errStr := err.Error(); !strings.Contains(errStr, "DescribeMetricFilters") {
		t.Errorf("composite error must name the call, %q, got: %q", "DescribeMetricFilters", errStr)
	}
	if errStr := err.Error(); !strings.Contains(errStr, auditGroup) {
		t.Errorf("composite error must contain the failing log group ID %q, got: %q", auditGroup, errStr)
	}
	if len(result.Findings) != 0 {
		t.Errorf("expected 0 findings on DescribeMetricFilters error, got %d", len(result.Findings))
	}
	if _, marked := result.TruncatedIDs[auditGroup]; !marked {
		t.Errorf("TruncatedIDs[%q] must be true", auditGroup)
	}
}

// logsLastEventIsInstant reports whether v is the RFC 3339 UTC instant of the
// epoch milliseconds ms, to the second.
func logsLastEventIsInstant(t *testing.T, v string, ms int64) bool {
	t.Helper()
	at, err := time.Parse(time.RFC3339, v)
	return err == nil && at.Equal(time.UnixMilli(ms).Truncate(time.Second))
}

// TestEnrichLogsMetricFilters_LastEventAt_MinutesAgo verifies that the last_event_at
// FieldUpdate is the instant of the most-recent stream event, which reads as
// "%dm ago" when it is < 1 hour ago.
func TestEnrichLogsMetricFilters_LastEventAt_MinutesAgo(t *testing.T) {
	logGroup := "/aws/lambda/recent-func"
	tsMillis := time.Now().Add(-25 * time.Minute).UnixMilli()
	fake := &cwLogsFullFake{
		streamsByGroup: map[string]*cwlogssvc.DescribeLogStreamsOutput{
			logGroup: {
				LogStreams: []cwlogstypes.LogStream{
					{LastEventTimestamp: aws.Int64(tsMillis)},
				},
			},
		},
		filtersByGroup: map[string][]cwlogstypes.MetricFilter{},
	}
	clients := &awsclient.ServiceClients{CloudWatchLogs: fake}
	resources := []resource.Resource{logsGroupResource(logGroup)}

	result, err := awsclient.EnrichLogsMetricFilters(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	fu := result.FieldUpdates[logGroup]
	if fu == nil {
		t.Fatalf("FieldUpdates[%q] must not be nil", logGroup)
	}
	lastEventAt := fu["last_event_at"]
	if !logsLastEventIsInstant(t, lastEventAt, tsMillis) || !strings.HasSuffix(domain.FormatValue(domain.KindAge, lastEventAt, time.Now()), "m ago") {
		t.Errorf("last_event_at = %q, want the instant, which reads as \"%%dm ago\" (< 1 hour)", lastEventAt)
	}
}

// TestEnrichLogsMetricFilters_LastEventAt_HoursAgo verifies that the last_event_at
// FieldUpdate is the instant, which reads as "%dh ago" when the most-recent
// stream event is ≥1h but < 24h ago.
func TestEnrichLogsMetricFilters_LastEventAt_HoursAgo(t *testing.T) {
	logGroup := "/aws/lambda/hours-ago-func"
	tsMillis := time.Now().Add(-5 * time.Hour).UnixMilli()
	fake := &cwLogsFullFake{
		streamsByGroup: map[string]*cwlogssvc.DescribeLogStreamsOutput{
			logGroup: {
				LogStreams: []cwlogstypes.LogStream{
					{LastEventTimestamp: aws.Int64(tsMillis)},
				},
			},
		},
		filtersByGroup: map[string][]cwlogstypes.MetricFilter{},
	}
	clients := &awsclient.ServiceClients{CloudWatchLogs: fake}
	resources := []resource.Resource{logsGroupResource(logGroup)}

	result, err := awsclient.EnrichLogsMetricFilters(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	fu := result.FieldUpdates[logGroup]
	if fu == nil {
		t.Fatalf("FieldUpdates[%q] must not be nil", logGroup)
	}
	lastEventAt := fu["last_event_at"]
	if !logsLastEventIsInstant(t, lastEventAt, tsMillis) || !strings.HasSuffix(domain.FormatValue(domain.KindAge, lastEventAt, time.Now()), "h ago") {
		t.Errorf("last_event_at = %q, want the instant, which reads as \"%%dh ago\" (1h–24h)", lastEventAt)
	}
}

// TestEnrichLogsMetricFilters_LastEventAt_DaysAgo verifies that the last_event_at
// FieldUpdate is the instant, which reads as "%dd ago" when the most-recent
// stream event is ≥1d ago.
func TestEnrichLogsMetricFilters_LastEventAt_DaysAgo(t *testing.T) {
	logGroup := "/aws/lambda/days-ago-func"
	tsMillis := time.Now().Add(-3 * 24 * time.Hour).UnixMilli()
	fake := &cwLogsFullFake{
		streamsByGroup: map[string]*cwlogssvc.DescribeLogStreamsOutput{
			logGroup: {
				LogStreams: []cwlogstypes.LogStream{
					{LastEventTimestamp: aws.Int64(tsMillis)},
				},
			},
		},
		filtersByGroup: map[string][]cwlogstypes.MetricFilter{},
	}
	clients := &awsclient.ServiceClients{CloudWatchLogs: fake}
	resources := []resource.Resource{logsGroupResource(logGroup)}

	result, err := awsclient.EnrichLogsMetricFilters(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	fu := result.FieldUpdates[logGroup]
	if fu == nil {
		t.Fatalf("FieldUpdates[%q] must not be nil", logGroup)
	}
	lastEventAt := fu["last_event_at"]
	if !logsLastEventIsInstant(t, lastEventAt, tsMillis) || !strings.HasSuffix(domain.FormatValue(domain.KindAge, lastEventAt, time.Now()), "d ago") {
		t.Errorf("last_event_at = %q, want the instant, which reads as \"%%dd ago\" (1d–7d)", lastEventAt)
	}
}

// TestEnrichLogsMetricFilters_LastEventAt_DateFormat verifies that the last_event_at
// FieldUpdate is the instant for an event ≥7d ago too, which reads in days.
func TestEnrichLogsMetricFilters_LastEventAt_DateFormat(t *testing.T) {
	logGroup := "/aws/lambda/old-func"
	tsMillis := time.Now().Add(-10 * 24 * time.Hour).UnixMilli()
	fake := &cwLogsFullFake{
		streamsByGroup: map[string]*cwlogssvc.DescribeLogStreamsOutput{
			logGroup: {
				LogStreams: []cwlogstypes.LogStream{
					{LastEventTimestamp: aws.Int64(tsMillis)},
				},
			},
		},
		filtersByGroup: map[string][]cwlogstypes.MetricFilter{},
	}
	clients := &awsclient.ServiceClients{CloudWatchLogs: fake}
	resources := []resource.Resource{logsGroupResource(logGroup)}

	result, err := awsclient.EnrichLogsMetricFilters(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	fu := result.FieldUpdates[logGroup]
	if fu == nil {
		t.Fatalf("FieldUpdates[%q] must not be nil", logGroup)
	}
	lastEventAt := fu["last_event_at"]
	if !logsLastEventIsInstant(t, lastEventAt, tsMillis) || domain.FormatValue(domain.KindAge, lastEventAt, time.Now()) != "10d ago" {
		t.Errorf("last_event_at = %q, want the instant, which reads as \"10d ago\"", lastEventAt)
	}
}

// TestEnrichEBSVolumeStatus_NilEC2ClientReturnsEmptyNoError verifies that when
// clients.EC2 is nil the enricher returns a non-nil empty Findings map and no error.
func TestEnrichEBSVolumeStatus_NilEC2ClientReturnsEmptyNoError(t *testing.T) {
	clients := &awsclient.ServiceClients{EC2: nil}

	result, err := awsclient.EnrichEBSVolumeStatus(context.Background(), clients, nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Findings == nil {
		t.Error("Findings must not be nil when EC2 client is nil")
	}
	if len(result.Findings) != 0 {
		t.Errorf("expected empty Findings, got %d entries", len(result.Findings))
	}
	if len(result.TruncatedIDs) != 0 {
		t.Errorf("rows marked not inspected: %v", result.TruncatedIDs)
	}
}

// TestEnrichEBSVolumeStatus_APIErrorReturnsError verifies that when DescribeVolumeStatus
// returns an error the enricher propagates the error (not just truncation).
func TestEnrichEBSVolumeStatus_APIErrorReturnsError(t *testing.T) {
	apiErr := errors.New("ec2: DescribeVolumeStatus throttled")
	fake := &ebsStatusFake{volumeErr: apiErr}
	clients := &awsclient.ServiceClients{EC2: fake}

	_, err := awsclient.EnrichEBSVolumeStatus(context.Background(), clients, ebsVolumeResources("vol-0abc123"), nil)
	if err == nil {
		t.Fatal("expected error from DescribeVolumeStatus, got nil")
	}
	if !strings.Contains(err.Error(), "throttled") {
		t.Errorf("error = %q, expected it to contain %q", err.Error(), "throttled")
	}
}

// TestEnrichEBSVolumeStatus_WarningStatusProducesFinding verifies that a volume
// with "warning" status produces a "!" finding with summary "volume I/O degraded".
func TestEnrichEBSVolumeStatus_WarningStatusProducesFinding(t *testing.T) {
	out := &ec2svc.DescribeVolumeStatusOutput{
		VolumeStatuses: []ec2types.VolumeStatusItem{
			{
				VolumeId:     aws.String("vol-warn"),
				VolumeStatus: &ec2types.VolumeStatusInfo{Status: "warning"},
			},
		},
	}
	clients := &awsclient.ServiceClients{EC2: &ebsStatusFake{volumeOutput: out}}

	result, err := awsclient.EnrichEBSVolumeStatus(context.Background(), clients, ebsVolumeResources("vol-warn"), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	fs, ok := result.Findings["vol-warn"]
	if !ok {
		t.Fatalf("expected finding for volume with status 'warning'")
	}
	f := fs[0]
	if f.Severity != domain.SevBroken {
		t.Errorf("severity = %v, want %v", f.Severity, "!")
	}
	if f.Phrase != "volume I/O degraded" {
		t.Errorf("summary = %q, want %q", f.Phrase, "volume I/O degraded")
	}
	volWarnRows := result.AttentionDetails["vol-warn"][f.Code].Rows
	if len(volWarnRows) == 0 {
		t.Fatal("expected at least one finding row")
	}
	if volWarnRows[0].Value != "warning" {
		t.Errorf("I/O State row value = %q, want %q", volWarnRows[0].Value, "warning")
	}
}

// TestEnrichEBSVolumeStatus_EventAndActionRowsPopulated verifies that when a
// non-ok volume has Events and Actions, the finding rows include "Event" and
// "Action Code" entries.
func TestEnrichEBSVolumeStatus_EventAndActionRowsPopulated(t *testing.T) {
	out := &ec2svc.DescribeVolumeStatusOutput{
		VolumeStatuses: []ec2types.VolumeStatusItem{
			{
				VolumeId:     aws.String("vol-events"),
				VolumeStatus: &ec2types.VolumeStatusInfo{Status: "impaired"},
				Events: []ec2types.VolumeStatusEvent{
					{
						EventType:   aws.String("io-performance:degraded"),
						Description: aws.String("I/O throughput is degraded due to hardware issue"),
					},
				},
				Actions: []ec2types.VolumeStatusAction{
					{Code: aws.String("enable-volume-io")},
				},
			},
		},
	}
	clients := &awsclient.ServiceClients{EC2: &ebsStatusFake{volumeOutput: out}}

	result, err := awsclient.EnrichEBSVolumeStatus(context.Background(), clients, ebsVolumeResources("vol-events"), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	fs, ok := result.Findings["vol-events"]
	if !ok {
		t.Fatalf("expected finding for impaired volume with events/actions")
	}
	f := fs[0]

	hasEvent := false
	hasAction := false
	for _, row := range result.AttentionDetails["vol-events"][f.Code].Rows {
		if row.Label == "Event" {
			hasEvent = true
			if !strings.Contains(row.Value, "degraded") {
				t.Errorf("Event row value = %q, expected to contain %q", row.Value, "degraded")
			}
		}
		if row.Label == "Action Code" {
			hasAction = true
			if row.Value != "enable-volume-io" {
				t.Errorf("Action Code row value = %q, want %q", row.Value, "enable-volume-io")
			}
		}
	}
	if !hasEvent {
		t.Error("finding rows must contain an 'Event' row")
	}
	if !hasAction {
		t.Error("finding rows must contain an 'Action Code' row")
	}
}

// TestEnrichEBSVolumeStatus_KnownIDsFilterExcludesUnmatchedVolumes verifies that
// when a non-empty resource list is provided, volumes NOT in that list are excluded
// from findings even if the API returns them.
func TestEnrichEBSVolumeStatus_KnownIDsFilterExcludesUnmatchedVolumes(t *testing.T) {
	out := &ec2svc.DescribeVolumeStatusOutput{
		VolumeStatuses: []ec2types.VolumeStatusItem{
			{
				VolumeId:     aws.String("vol-known"),
				VolumeStatus: &ec2types.VolumeStatusInfo{Status: "impaired"},
			},
			{
				VolumeId:     aws.String("vol-foreign"),
				VolumeStatus: &ec2types.VolumeStatusInfo{Status: "impaired"},
			},
		},
	}
	clients := &awsclient.ServiceClients{EC2: &ebsStatusFake{volumeOutput: out}}
	resources := []resource.Resource{
		{ID: "vol-known", Name: "known-volume"},
	}

	result, err := awsclient.EnrichEBSVolumeStatus(context.Background(), clients, resources, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := result.Findings["vol-known"]; !ok {
		t.Error("vol-known must appear in Findings")
	}
	if _, ok := result.Findings["vol-foreign"]; ok {
		t.Error("vol-foreign must NOT appear in Findings (not in input resource list)")
	}
}

// TestEnrichEBSVolumeStatus_NilVolumeIdSkipped verifies that a VolumeStatusItem
// with a nil VolumeId is silently skipped without a panic or error.
func TestEnrichEBSVolumeStatus_NilVolumeIdSkipped(t *testing.T) {
	out := &ec2svc.DescribeVolumeStatusOutput{
		VolumeStatuses: []ec2types.VolumeStatusItem{
			{
				VolumeId:     nil, // nil — must be skipped
				VolumeStatus: &ec2types.VolumeStatusInfo{Status: "impaired"},
			},
			{
				VolumeId:     aws.String("vol-real"),
				VolumeStatus: &ec2types.VolumeStatusInfo{Status: "impaired"},
			},
		},
	}
	clients := &awsclient.ServiceClients{EC2: &ebsStatusFake{volumeOutput: out}}

	result, err := awsclient.EnrichEBSVolumeStatus(context.Background(), clients, ebsVolumeResources("vol-real"), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := result.Findings["vol-real"]; !ok {
		t.Error("vol-real must appear in Findings")
	}
	if len(result.Findings) != 1 {
		t.Errorf("len(Findings) = %d, want 1 (nil VolumeId entry must be skipped, not written under an empty-string key)", len(result.Findings))
	}
}

// TestEnrichWAFLogging_GetWebACLFails_RowSkippedNotZeroRules: a WebACL whose
// rules could not be read (missing wafv2:GetWebACL, a timeout) is unread, not
// empty. The row is marked uninspected and the failure is aggregated instead
// of persisting "0 rules" as if the ACL had been inspected.
func TestEnrichWAFLogging_GetWebACLFails_RowSkippedNotZeroRules(t *testing.T) {
	fake := &wafFullFake{
		loggingResults: map[string]*wafv2svc.GetLoggingConfigurationOutput{
			wafACLARN1: {LoggingConfiguration: &wafv2types.LoggingConfiguration{ResourceArn: aws.String(wafACLARN1)}},
		},
		resourcesResults: map[string]*wafv2svc.ListResourcesForWebACLOutput{
			wafACLARN1: {ResourceArns: []string{"arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/x/y"}},
		},
		getACLErr: errors.New("AccessDeniedException: wafv2:GetWebACL"),
	}
	resources := []resource.Resource{wafWebACLResourceWithNameID(wafACLARN1, "webacl-1", "aaaabbbb-1111-2222-3333-444444444444", "")}

	result, err := awsclient.EnrichWAFLogging(context.Background(), &awsclient.ServiceClients{WAFv2: fake}, resources, nil)
	if err == nil {
		t.Fatal("expected the failed GetWebACL to surface as an enricher error")
	}
	if _, marked := result.TruncatedIDs[wafACLARN1]; !marked {
		t.Errorf("TruncatedIDs[%q] missing — the ACL was not read", wafACLARN1)
	}
	if fu := result.FieldUpdates[wafACLARN1]; fu["rules_summary"] != "" {
		t.Errorf("rules_summary = %q on an unread ACL, want no update", fu["rules_summary"])
	}
}
