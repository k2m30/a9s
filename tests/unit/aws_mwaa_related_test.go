package unit_test

// aws_mwaa_related_test.go — related-resource checker tests for mwaa
// (docs/resources/mwaa.md). Checkers live in core/aws/mwaa_related.go.
//
// kms/logs/role/s3/sg/subnet are field-driven (read a field on the
// Environment, no API call) and run against the real
// FetchMWAAEnvironmentsPage output for the graph-root fixture, so no test
// guesses the internal Fields/RawStruct shape. alarm is a cache-scan checker
// matching the CloudWatch AWS/MWAA EnvironmentName dimension. ct-events is
// the universal ctEventsCheckerFor("mwaa") pivot.

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo/fakes"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// mwaaGraphRootResource fetches the real prod-airflow-etl Resource via
// FetchMWAAEnvironmentsPage backed by the shared demo fixtures/fake.
func mwaaGraphRootResource(t *testing.T) resource.Resource {
	t.Helper()
	clients := &awsclient.ServiceClients{MWAA: fakes.NewMWAA()}
	result, err := awsclient.FetchMWAAEnvironmentsPage(context.Background(), clients, "")
	if err == nil || !strings.Contains(err.Error(), fixtures.WarnAirflowDetailsDeniedID) {
		// The demo set includes the details-denied fixture, so the fetch
		// returns rows + a composite error naming that fixture; any other
		// outcome is unexpected.
		t.Fatalf("expected the details-denied composite error naming %q, got %v", fixtures.WarnAirflowDetailsDeniedID, err)
	}
	for _, r := range result.Resources {
		if r.ID == fixtures.ProdAirflowEtlID {
			return r
		}
	}
	t.Fatalf("resource %q not found in fetch result", fixtures.ProdAirflowEtlID)
	return resource.Resource{}
}

func TestRelated_MWAA_Registered(t *testing.T) {
	defs := resource.GetRelated("mwaa")
	if len(defs) == 0 {
		t.Fatal("no related defs registered for mwaa")
	}

	expected := map[string]string{
		"kms":       "KMS Key",
		"logs":      "Log Groups",
		"role":      "IAM Roles",
		"s3":        "S3 Buckets",
		"sg":        "Security Groups",
		"subnet":    "Subnets",
		"alarm":     "CW Alarms",
		"ct-events": "CloudTrail Events",
	}
	if len(defs) != len(expected) {
		t.Errorf("mwaa: len(GetRelated) = %d, want exactly %d (spec §2's excluded targets — vpc/sqs/vpce — must not sneak in as extra registrations)", len(defs), len(expected))
	}
	seen := map[string]bool{}
	for _, def := range defs {
		wantDisplay, ok := expected[def.TargetType]
		if !ok {
			continue
		}
		seen[def.TargetType] = true
		if def.Checker == nil {
			t.Errorf("mwaa %q: Checker should not be nil", def.TargetType)
		}
		if def.DisplayName != wantDisplay {
			t.Errorf("mwaa %q: DisplayName = %q, want %q", def.TargetType, def.DisplayName, wantDisplay)
		}
		if def.TargetType == "alarm" && !def.NeedsTargetCache {
			// Every "CW Alarms" registration in this codebase sets
			// NeedsTargetCache so the related panel prefetches the alarm
			// list before the row can resolve a count.
			t.Error("mwaa alarm related def: NeedsTargetCache = false, want true")
		}
	}
	for target := range expected {
		if !seen[target] {
			t.Errorf("expected related def for target %q not found", target)
		}
	}
}

func TestRelated_MWAA_ExcludedTargetsNotRegistered(t *testing.T) {
	defs := resource.GetRelated("mwaa")
	for _, excluded := range []string{"vpc", "sqs", "vpce"} {
		for _, def := range defs {
			if def.TargetType == excluded {
				t.Errorf("mwaa: target %q must not be registered (spec §2 explicitly excludes it)", excluded)
			}
		}
	}
}

func TestRelated_MWAA_GraphRootCounts(t *testing.T) {
	res := mwaaGraphRootResource(t)
	for _, tc := range []struct {
		target string
		want   int
		field  string
	}{
		{"kms", 1, "KmsKey"},
		{"logs", 5, "five per-component LoggingConfiguration log groups"},
		{"role", 1, "ExecutionRoleArn"},
		{"s3", 1, "SourceBucketArn"},
		{"sg", 2, "NetworkConfiguration.SecurityGroupIds"},
		{"subnet", 2, "NetworkConfiguration.SubnetIds"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			checker := checkerByTarget(t, "mwaa", tc.target)
			result := checker(context.Background(), nil, res, withRows(withRows(withRows(withRows(withRows(withRows(resource.ResourceCache{}, "kms", "a1b2c3d4-5678-90ab-cdef-111111111111"), "logs", "airflow-prod-airflow-etl-DAGProcessing", "airflow-prod-airflow-etl-Scheduler", "airflow-prod-airflow-etl-Task", "airflow-prod-airflow-etl-WebServer", "airflow-prod-airflow-etl-Worker"), "role", "acme-lambda-execution"), "s3", "a9s-demo-healthy"), "sg", "sg-0bbb222222222222b", "sg-0ccc333333333333c"), "subnet", "subnet-0ccc333333333333c", "subnet-0ddd444444444444d"))
			if result.Count() != tc.want {
				t.Errorf("Count = %d, want %d (%s)", result.Count(), tc.want, tc.field)
			}
		})
	}
}

func TestRelated_MWAA_Alarm_MatchesByEnvironmentNameDimension(t *testing.T) {
	res := mwaaGraphRootResource(t)
	checker := checkerByTarget(t, "mwaa", "alarm")

	mkAlarm := func(id, namespace, dimName, dimValue string) resource.Resource {
		return resource.Resource{
			ID:   id,
			Name: id,
			RawStruct: cwtypes.MetricAlarm{
				AlarmName: aws.String(id),
				Namespace: aws.String(namespace),
				Dimensions: []cwtypes.Dimension{
					{Name: aws.String(dimName), Value: aws.String(dimValue)},
				},
			},
		}
	}
	matching1 := mkAlarm("mwaa-scheduler-heartbeat", "AWS/MWAA", "EnvironmentName", fixtures.ProdAirflowEtlID)
	matching2 := mkAlarm("mwaa-queued-tasks", "AWS/MWAA", "EnvironmentName", fixtures.ProdAirflowEtlID)
	otherEnv := mkAlarm("mwaa-other-env-heartbeat", "AWS/MWAA", "EnvironmentName", fixtures.ProdAirflowReportingID)
	otherNamespace := mkAlarm("ec2-cpu-alarm", "AWS/EC2", "InstanceId", "i-0a1b2c3d")

	cache := resource.ResourceCache{
		"alarm": resource.ResourceCacheEntry{
			Resources: []resource.Resource{matching1, matching2, otherEnv, otherNamespace},
		},
	}

	result := checker(context.Background(), &awsclient.ServiceClients{}, res, cache)

	if result.Count() != 2 {
		t.Errorf("Count = %d, want 2", result.Count())
	}
	if len(result.ResourceIDs()) != 2 {
		t.Fatalf("ResourceIDs = %v, want 2 entries", result.ResourceIDs())
	}
}

func TestRelated_MWAA_Alarm_ColdCache_NoErr(t *testing.T) {
	res := mwaaGraphRootResource(t)
	checker := checkerByTarget(t, "mwaa", "alarm")

	result := checker(context.Background(), nil, res, resource.ResourceCache{})

	if result.Err() != nil {
		t.Errorf("Err = %v, want nil — a cold cache renders a blank navigable row, not an error state", result.Err())
	}
	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (cold cache)", result.Count())
	}
}

// mwaaFailingCloudWatchFake implements awsclient.CloudWatchAPI, failing every
// call — used to exercise the alarm checker's live-fetch-on-cache-miss error
// path.
type mwaaFailingCloudWatchFake struct{}

func (f *mwaaFailingCloudWatchFake) DescribeAlarms(
	_ context.Context, _ *cloudwatch.DescribeAlarmsInput, _ ...func(*cloudwatch.Options),
) (*cloudwatch.DescribeAlarmsOutput, error) {
	return nil, fmt.Errorf("cloudwatch: DescribeAlarms: AccessDeniedException")
}

func (f *mwaaFailingCloudWatchFake) DescribeAlarmHistory(
	_ context.Context, _ *cloudwatch.DescribeAlarmHistoryInput, _ ...func(*cloudwatch.Options),
) (*cloudwatch.DescribeAlarmHistoryOutput, error) {
	return nil, fmt.Errorf("cloudwatch: DescribeAlarmHistory: AccessDeniedException")
}

var _ awsclient.CloudWatchAPI = (*mwaaFailingCloudWatchFake)(nil)

func TestRelated_MWAA_Alarm_LiveFetchErrorSurfacesErr(t *testing.T) {
	res := mwaaGraphRootResource(t)
	checker := checkerByTarget(t, "mwaa", "alarm")

	clients := &awsclient.ServiceClients{CloudWatch: &mwaaFailingCloudWatchFake{}}
	result := checker(context.Background(), clients, res, resource.ResourceCache{})

	if result.Err() == nil {
		t.Fatal("mwaa alarm checker must surface Err when the alarm list must be live-fetched (cache miss) " +
			"and DescribeAlarms fails")
	}
}

// ct-events is the universal ctEventsCheckerFor("mwaa") pivot: deferred,
// server-side FetchFilter, drillable.

func TestRelated_MWAA_CtEvents_Drillable(t *testing.T) {
	res := mwaaGraphRootResource(t)
	checker := checkerByTarget(t, "mwaa", "ct-events")

	result := checker(context.Background(), nil, res, resource.ResourceCache{})

	if result.State() != domain.RelatedDeferred {
		t.Errorf("State = %v, want RelatedDeferred (ct-events is a universal server-side pivot, "+
			"drillable by resource name)", result.State())
	}
	if len(result.FetchFilter()) == 0 {
		t.Error("FetchFilter is empty, want a CloudTrail LookupEvents filter keyed on the environment name")
	}
}
