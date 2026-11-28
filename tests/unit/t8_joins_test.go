package unit

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	cloudtrailtypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	cwlogssvc "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	cwlogstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	sqssvc "github.com/aws/aws-sdk-go-v2/service/sqs"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// ── sqs: a dead-letter queue needs no dead-letter queue of its own ─────────

type t8SQS struct {
	*w5SQSFake
	names []string
}

func (f *t8SQS) ListQueues(context.Context, *sqssvc.ListQueuesInput, ...func(*sqssvc.Options)) (*sqssvc.ListQueuesOutput, error) {
	out := &sqssvc.ListQueuesOutput{}
	for _, n := range f.names {
		out.QueueUrls = append(out.QueueUrls, w5QueueURL(n))
	}
	return out, nil
}

func newT8SQS(queues map[string]map[string]string) *t8SQS {
	f := &t8SQS{w5SQSFake: newW5SQSFake()}
	for name, extra := range queues {
		attrs := map[string]string{
			"QueueArn":               w5QueueARN(name),
			"SqsManagedSseEnabled":   "true",
			"VisibilityTimeout":      "30",
			"MessageRetentionPeriod": "345600",
			"DelaySeconds":           "0",
		}
		for k, v := range extra {
			attrs[k] = v
		}
		f.attrs[w5QueueURL(name)] = attrs
		f.names = append(f.names, name)
	}
	slices.Sort(f.names)
	return f
}

func t8SQSRows(t *testing.T, f *t8SQS) []resource.Resource {
	t.Helper()
	out, err := BindPage("sqs")(awsclient.FetchSQSQueuesPage(context.Background(), f, f, ""))
	if err != nil {
		t.Fatalf("FetchSQSQueuesPage: %v", err)
	}
	return out.Resources
}

const t8SQSMissingDLQ = domain.FindingCode("sqs.missing-dlq")

func t8DeadLetterQueues() *t8SQS {
	return newT8SQS(map[string]map[string]string{
		"acme-orders": {
			"RedrivePolicy": `{"deadLetterTargetArn":"` + w5QueueARN("acme-orders-dlq") + `","maxReceiveCount":5}`,
		},
		"acme-orders-dlq": {},
		"acme-payments-dlq": {
			"RedriveAllowPolicy": `{"redrivePermission":"byQueue","sourceQueueArns":["` + w5QueueARN("acme-payments") + `"]}`,
		},
		"acme-audit": {
			"RedriveAllowPolicy": `{"redrivePermission":"denyAll"}`,
		},
		"acme-events": {},
	})
}

// A queue another queue's redrive policy targets is a dead-letter queue, and
// so is one whose redrive-allow policy admits source queues; neither needs a
// dead-letter queue of its own. The sqs→sqs pivot reads the same redrive
// relation, so a queue it shows as some queue's target never carries the
// finding.
func TestT8_SQSDeadLetterQueueNeedsNoDeadLetterQueue(t *testing.T) {
	f := t8DeadLetterQueues()
	rows := t8SQSRows(t, f)
	clients := &awsclient.ServiceClients{SQS: f}
	cache := t8SQSJudged(rows)
	folded := t8Fold(t, "sqs", rows, t8Enrich(t, "sqs", clients, rows, cache))

	for _, id := range []string{"acme-orders", "acme-orders-dlq", "acme-payments-dlq"} {
		t8RequireCodes(t, folded[id], nil, []domain.FindingCode{t8SQSMissingDLQ})
	}
	for _, id := range []string{"acme-audit", "acme-events"} {
		t8RequireCodes(t, folded[id], []domain.FindingCode{t8SQSMissingDLQ}, nil)
	}

	pivot := t8Checker(t, "sqs", "sqs")
	dlq := pivot(context.Background(), clients, folded["acme-orders-dlq"], cache)
	if !slices.Equal(dlq.ResourceIDs(), []string{"acme-orders"}) {
		t.Errorf("acme-orders-dlq sqs pivot = %v (state %v), want [acme-orders]", dlq.ResourceIDs(), dlq.State())
	}
	for _, r := range rows {
		raw, _ := r.RawStruct.(awsclient.SQSQueueAttributesRow)
		if raw.Attributes["RedrivePolicy"] != "" {
			continue
		}
		got := pivot(context.Background(), clients, r, cache)
		if got.State() == domain.RelatedResolved && got.Count() > 0 && hasCode(folded[r.ID].Findings, t8SQSMissingDLQ) {
			t.Errorf("%s: the sqs pivot lists the queues that dead-letter into it (%v) while the row says it has no dead-letter queue", r.ID, got.ResourceIDs())
		}
	}
}

// Whether any queue dead-letters into this one is told only by the whole
// queue list.
func TestT8_SQSDeadLetterTargetJudgedOnlyAgainstACompleteList(t *testing.T) {
	f := t8DeadLetterQueues()
	rows := t8SQSRows(t, f)
	clients := &awsclient.ServiceClients{SQS: f}

	partial := t8Complete(rows)
	partial.IsTruncated = true
	for name, cache := range map[string]resource.ResourceCache{"unread": nil, "partial": {"sqs": partial}} {
		t.Run(name, func(t *testing.T) {
			res := t8Enrich(t, "sqs", clients, rows, cache)
			folded := t8Fold(t, "sqs", rows, res)
			t8RequireCodes(t, folded["acme-events"], nil, []domain.FindingCode{t8SQSMissingDLQ})
			if got := res.TruncatedIDs["acme-events"]; got != "sqs list incomplete" {
				t.Errorf("acme-events TruncatedIDs = %q, want %q", got, "sqs list incomplete")
			}
			t8RequireCodes(t, folded["acme-payments-dlq"], nil, []domain.FindingCode{t8SQSMissingDLQ})
			t8RequireCodes(t, folded["acme-orders"], nil, []domain.FindingCode{t8SQSMissingDLQ})
			if name == "partial" {
				t8RequireCodes(t, folded["acme-orders-dlq"], nil, []domain.FindingCode{t8SQSMissingDLQ})
			}
		})
	}
}

// ── logs: a trail's log group is the one the trail names ──────────────────

type t8Logs struct {
	awsclient.CWLogsAPI
	groups []cwlogstypes.LogGroup

	mu      sync.Mutex
	filters []string
}

func (f *t8Logs) DescribeLogGroups(context.Context, *cwlogssvc.DescribeLogGroupsInput, ...func(*cwlogssvc.Options)) (*cwlogssvc.DescribeLogGroupsOutput, error) {
	return &cwlogssvc.DescribeLogGroupsOutput{LogGroups: f.groups}, nil
}

func (f *t8Logs) DescribeMetricFilters(_ context.Context, in *cwlogssvc.DescribeMetricFiltersInput, _ ...func(*cwlogssvc.Options)) (*cwlogssvc.DescribeMetricFiltersOutput, error) {
	f.mu.Lock()
	f.filters = append(f.filters, aws.ToString(in.LogGroupName))
	f.mu.Unlock()
	return &cwlogssvc.DescribeMetricFiltersOutput{}, nil
}

func (f *t8Logs) DescribeLogStreams(context.Context, *cwlogssvc.DescribeLogStreamsInput, ...func(*cwlogssvc.Options)) (*cwlogssvc.DescribeLogStreamsOutput, error) {
	return &cwlogssvc.DescribeLogStreamsOutput{}, nil
}

type t8Trails struct{ trails []cloudtrailtypes.Trail }

func (f *t8Trails) DescribeTrails(context.Context, *cloudtrail.DescribeTrailsInput, ...func(*cloudtrail.Options)) (*cloudtrail.DescribeTrailsOutput, error) {
	return &cloudtrail.DescribeTrailsOutput{TrailList: f.trails}, nil
}

func (f *t8Trails) GetTrailStatus(context.Context, *cloudtrail.GetTrailStatusInput, ...func(*cloudtrail.Options)) (*cloudtrail.GetTrailStatusOutput, error) {
	return &cloudtrail.GetTrailStatusOutput{IsLogging: aws.Bool(true)}, nil
}

func t8LogGroup(name string) cwlogstypes.LogGroup {
	arn := "arn:aws:logs:us-east-1:123456789012:log-group:" + name
	return cwlogstypes.LogGroup{
		LogGroupName:    aws.String(name),
		Arn:             aws.String(arn + ":*"),
		LogGroupArn:     aws.String(arn),
		CreationTime:    aws.Int64(time.Now().Add(-200 * 24 * time.Hour).UnixMilli()),
		StoredBytes:     aws.Int64(52_428_800),
		RetentionInDays: aws.Int32(365),
		KmsKeyId:        aws.String("arn:aws:kms:us-east-1:123456789012:key/aaaa1111-bbbb-2222-cccc-333344445555"),
		LogGroupClass:   cwlogstypes.LogGroupClassStandard,
	}
}

func t8Trail(name, logGroupARN string) cloudtrailtypes.Trail {
	tr := cloudtrailtypes.Trail{
		Name:                       aws.String(name),
		TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/" + name),
		HomeRegion:                 aws.String("us-east-1"),
		S3BucketName:               aws.String("acme-cloudtrail-logs"),
		IsMultiRegionTrail:         aws.Bool(true),
		IncludeGlobalServiceEvents: aws.Bool(true),
		LogFileValidationEnabled:   aws.Bool(true),
		KmsKeyId:                   aws.String("arn:aws:kms:us-east-1:123456789012:key/aaaa1111-bbbb-2222-cccc-333344445555"),
	}
	if logGroupARN != "" {
		tr.CloudWatchLogsLogGroupArn = aws.String(logGroupARN)
		tr.CloudWatchLogsRoleArn = aws.String("arn:aws:iam::123456789012:role/acme-cloudtrail-to-logs")
	}
	return tr
}

func t8TrailBench(t *testing.T) (*t8Logs, []resource.Resource, []resource.Resource, *awsclient.ServiceClients) {
	t.Helper()
	logs := &t8Logs{groups: []cwlogstypes.LogGroup{
		t8LogGroup("acme-org-audit"),
		t8LogGroup("/aws/cloudtrail/acme-legacy"),
		t8LogGroup("/aws/lambda/acme-api"),
	}}
	trails := &t8Trails{trails: []cloudtrailtypes.Trail{
		t8Trail("acme-org-trail", "arn:aws:logs:us-east-1:123456789012:log-group:acme-org-audit:*"),
		t8Trail("acme-data-events", ""),
	}}
	groupPage, err := BindPage("logs")(awsclient.FetchCloudWatchLogGroupsPage(context.Background(), logs, ""))
	if err != nil {
		t.Fatalf("FetchCloudWatchLogGroupsPage: %v", err)
	}
	trailRows, err := BindRows("trail")(awsclient.FetchCloudTrailTrails(context.Background(), trails))
	if err != nil {
		t.Fatalf("FetchCloudTrailTrails: %v", err)
	}
	clients := bk551Clients()
	clients.CloudWatchLogs = logs
	return logs, groupPage.Resources, trailRows, clients
}

// A trail delivers to the log group its CloudWatchLogsLogGroupArn names,
// whatever that group is called, and a group under /aws/cloudtrail/ that no
// trail names receives nothing from CloudTrail. The trail→logs pivot reads the
// same field, so the groups the finding judges are the groups the pivots list.
func TestT8_TrailLogGroupIsTheOneTheTrailNames(t *testing.T) {
	_, groups, trails, clients := t8TrailBench(t)
	cache := resource.ResourceCache{"logs": t8Complete(groups), "trail": t8Complete(trails)}
	res := t8Enrich(t, "logs", clients, groups, cache)
	folded := t8Fold(t, "logs", groups, res)

	code := domain.FindingCode("logs.missing-metric-filters")
	t8RequireCodes(t, folded["acme-org-audit"], []domain.FindingCode{code}, nil)
	t8RequireCodes(t, folded["/aws/cloudtrail/acme-legacy"], nil, []domain.FindingCode{code})
	t8RequireCodes(t, folded["/aws/lambda/acme-api"], nil, []domain.FindingCode{code})

	pivot := t8Checker(t, "trail", "logs")
	var listed []string
	for _, tr := range trails {
		listed = append(listed, pivot(context.Background(), clients, tr, cache).ResourceIDs()...)
	}
	var carriers []string
	for id, r := range folded {
		if hasCode(r.Findings, code) {
			carriers = append(carriers, id)
		}
	}
	slices.Sort(listed)
	slices.Sort(carriers)
	if !slices.Equal(listed, carriers) {
		t.Errorf("trail→logs pivots list %v; the trail-logs finding judged %v", listed, carriers)
	}
}

// Which groups a trail delivers to is told only by the whole trail list.
func TestT8_TrailLogGroupJudgedOnlyAgainstACompleteTrailList(t *testing.T) {
	_, groups, _, clients := t8TrailBench(t)
	res := t8Enrich(t, "logs", clients, groups, resource.ResourceCache{"logs": t8Complete(groups)})
	row := t8Fold(t, "logs", groups, res)["acme-org-audit"]
	t8RequireCodes(t, row, nil, []domain.FindingCode{"logs.missing-metric-filters"})
	if got := res.TruncatedIDs["acme-org-audit"]; got != "trail list incomplete" {
		t.Errorf("acme-org-audit TruncatedIDs = %q, want %q", got, "trail list incomplete")
	}
}

// ── ebs: a plan that backs up the instance backs up its volumes ──────────

func t8AttachedVolume(instanceID string) resource.Resource {
	r := bk551Volume(map[string]string{"Name": "acme-ledger-data"})
	vol := r.RawStruct.(ec2types.Volume)
	vol.Attachments = []ec2types.VolumeAttachment{{
		InstanceId:          aws.String(instanceID),
		VolumeId:            aws.String(bk551VolumeID),
		Device:              aws.String("/dev/xvdf"),
		State:               ec2types.VolumeAttachmentStateAttached,
		DeleteOnTermination: aws.Bool(false),
		AttachTime:          aws.Time(time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)),
	}}
	r.RawStruct = vol
	r.Fields["attached_to"] = instanceID
	return r
}

func t8InstanceCache(tags map[string]string) resource.ResourceCacheEntry {
	inst := ec2types.Instance{
		InstanceId:   aws.String(bk551InstanceID),
		InstanceType: ec2types.InstanceTypeM6iLarge,
		State:        &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning, Code: aws.Int32(16)},
	}
	for k, v := range tags {
		inst.Tags = append(inst.Tags, ec2types.Tag{Key: aws.String(k), Value: aws.String(v)})
	}
	return t8Complete([]resource.Resource{{
		ID: bk551InstanceID, Name: "acme-ledger-api",
		Fields:    map[string]string{"instance_id": bk551InstanceID},
		RawStruct: inst,
	}})
}

// AWS Backup protects an EC2 instance as an AMI together with a snapshot of
// every EBS volume attached to it, so a plan that selects the instance — by
// ARN or by its tags — covers the volume. The ebs→backup pivot evaluates the
// same targets: the volume and each instance it is attached to.
func TestT8_VolumeCoveredThroughItsInstance(t *testing.T) {
	cases := []struct {
		name    string
		sel     backuptypes.BackupSelection
		tags    map[string]string
		covered bool
	}{
		{"instance ARN", backuptypes.BackupSelection{Resources: []string{bk551InstanceARN}}, nil, true},
		{"instance tag", backuptypes.BackupSelection{ListOfTags: []backuptypes.Condition{bk551ListTag("backup", "nightly")}}, map[string]string{"backup": "nightly"}, true},
		{"another instance", backuptypes.BackupSelection{Resources: []string{"arn:aws:ec2:us-east-1:123456789012:instance/i-0f9e8d7c6b5a40099"}}, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := bk551Plan(t, tc.sel)
			vol := t8AttachedVolume(bk551InstanceID)
			cache := bkScopeEBSCache(plan)
			cache["ec2"] = t8InstanceCache(tc.tags)

			res := bk551EnrichEBS(t, vol, cache)
			pivot := t8Checker(t, "ebs", "backup")(context.Background(), bk551Clients(), vol, cache)
			if tc.covered {
				w4AssertNoCode(t, res.Findings[bk551VolumeID], awsclient.CodeEBSNotInBackupPlan)
				bk551AssertPlans(t, pivot, []string{bk551PlanID})
				return
			}
			w4AssertFinding(t, res.Findings[bk551VolumeID], awsclient.CodeEBSNotInBackupPlan,
				"not covered by a backup plan", domain.SevWarn, "wave2")
			if pivot.State() != domain.RelatedResolved || pivot.Count() != 0 {
				t.Errorf("pivot = %v (state %v), want resolved 0", pivot.ResourceIDs(), pivot.State())
			}
		})
	}
}
