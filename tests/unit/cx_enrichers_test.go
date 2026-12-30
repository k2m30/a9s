package unit_test

import (
	"cmp"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/backup"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	"github.com/aws/aws-sdk-go-v2/service/sqs"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
)

// cxOnly is the type's enricher reduced to the signal named name and those it
// needs, so a test of that signal is not decided by another signal's reads.
func cxOnly(t *testing.T, short, name string) awsclient.IssueEnricher {
	t.Helper()
	e, ok := awsclient.Wave2EnricherFor(short)
	if !ok {
		t.Fatalf("%s has no Wave 2 enricher", short)
	}
	decls := t7aSignalsOf(t, short)
	i := slices.IndexFunc(decls, func(s t7aSignalDecl) bool { return s.name == name })
	if i >= 0 {
		only := awsclient.IssueEnricher{Reads: e.Reads}
		for j, s := range decls {
			if j == i || slices.Contains(decls[i].needs, s.name) {
				only.Signals = append(only.Signals, e.Signals[j])
			}
		}
		return only
	}
	t.Fatalf("%s declares no signal %q", short, name)
	return awsclient.IssueEnricher{}
}

func cxRun(t *testing.T, e awsclient.IssueEnricher, clients *awsclient.ServiceClients, rows []resource.Resource, cache resource.ResourceCache) (awsclient.IssueEnricherResult, error) {
	t.Helper()
	return e.Run(context.Background(), clients, rows, cache, false, nil)
}

// cxAnswered reports whether the pass answered code for id: a row with no
// mark is answered whole, a marked one only for the codes Answered names.
func cxAnswered(res awsclient.IssueEnricherResult, id string, code domain.FindingCode) bool {
	codes, partial := res.Answered[id]
	return !partial || slices.Contains(codes, code)
}

func cxComplete(rows ...resource.Resource) resource.ResourceCacheEntry {
	if rows == nil {
		rows = []resource.Resource{}
	}
	return resource.ResourceCacheEntry{Resources: rows}
}

// cxFold is the row as the list shows it: the fetched row with the Wave 2
// result folded on by the call the enrichment handler makes.
func cxFold(t *testing.T, short string, r resource.Resource, res awsclient.IssueEnricherResult) resource.Resource {
	t.Helper()
	td := resource.FindResourceType(short)
	if td == nil {
		t.Fatalf("%s not registered", short)
	}
	r.Fields = maps.Clone(r.Fields)
	maps.Copy(r.Fields, res.FieldUpdates[r.ID])
	runtime.ApplyWave2ToRow(&r, *td, res.Findings, res.AttentionDetails)
	return r
}

// ── launch template images outside the owned list ───────────────────────

const (
	cxLTOwnedAMI      = "ami-0a1b2c3d4e5f60300"
	cxLTSharedOld     = "ami-0a1b2c3d4e5f60301"
	cxLTSharedCurrent = "ami-0a1b2c3d4e5f60302"
	cxLTSharedGone    = "ami-0a1b2c3d4e5f60303"
)

// cxImagesEC2 answers DescribeImages the way EC2 does for images the caller
// does not own: an image AWS deprecated is returned only when the request
// sets IncludeDeprecated, and an ID nobody shares with the account is not
// returned at all.
type cxImagesEC2 struct {
	awsclient.EC2API
	images map[string]ec2types.Image
	err    error

	mu    sync.Mutex
	calls int
}

func (f *cxImagesEC2) DescribeImages(_ context.Context, in *ec2.DescribeImagesInput, _ ...func(*ec2.Options)) (*ec2.DescribeImagesOutput, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	ids := slices.Clone(in.ImageIds)
	for _, flt := range in.Filters {
		if aws.ToString(flt.Name) == "image-id" {
			ids = append(ids, flt.Values...)
		}
	}
	out := &ec2.DescribeImagesOutput{}
	for _, id := range ids {
		img, ok := f.images[id]
		if !ok || (img.DeprecationTime != nil && !aws.ToBool(in.IncludeDeprecated)) {
			continue
		}
		out.Images = append(out.Images, img)
	}
	return out, nil
}

func cxSharedImage(id, deprecation string) ec2types.Image {
	img := ec2types.Image{
		ImageId:         aws.String(id),
		OwnerId:         aws.String("679593333241"),
		ImageOwnerAlias: aws.String("aws-marketplace"),
		Name:            aws.String("acme-hardened-al2023-" + id[len(id)-3:]),
		State:           ec2types.ImageStateAvailable,
		Public:          aws.Bool(true),
		ImdsSupport:     ec2types.ImdsSupportValuesV20,
		CreationDate:    aws.String("2025-01-14T09:12:44.000Z"),
	}
	if deprecation != "" {
		img.DeprecationTime = aws.String(deprecation)
	}
	return img
}

func cxLTRow(id, imageID string) resource.Resource {
	return resource.Resource{
		ID:   id,
		Name: "acme-" + id,
		Fields: map[string]string{
			"launch_template_id":   id,
			"launch_template_name": "acme-" + id,
			"default_version":      "1",
			"latest_version":       "1",
		},
		RawStruct: awsclient.LTRaw{
			Template: ec2types.LaunchTemplate{
				LaunchTemplateId:     aws.String(id),
				LaunchTemplateName:   aws.String("acme-" + id),
				DefaultVersionNumber: aws.Int64(1),
				LatestVersionNumber:  aws.Int64(1),
			},
			DefaultVersion: ec2types.LaunchTemplateVersion{
				LaunchTemplateId: aws.String(id),
				VersionNumber:    aws.Int64(1),
				DefaultVersion:   aws.Bool(true),
				LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{
					ImageId:         aws.String(imageID),
					InstanceType:    ec2types.InstanceTypeT3Medium,
					MetadataOptions: &ec2types.LaunchTemplateInstanceMetadataOptions{HttpTokens: ec2types.LaunchTemplateHttpTokensStateRequired},
				},
			},
		},
	}
}

func cxOwnedAMIList() resource.ResourceCache {
	owned := ec2types.Image{
		ImageId:      aws.String(cxLTOwnedAMI),
		OwnerId:      aws.String("123456789012"),
		Name:         aws.String("acme-base-2026-10"),
		State:        ec2types.ImageStateAvailable,
		CreationDate: aws.String("2026-10-02T08:00:00.000Z"),
	}
	return resource.ResourceCache{"ami": cxComplete(resource.Resource{
		ID: cxLTOwnedAMI, Name: "acme-base-2026-10",
		Fields:    map[string]string{"image_id": cxLTOwnedAMI, "name": "acme-base-2026-10"},
		RawStruct: owned,
	})}
}

// The ami list holds the images the account owns. A template on a shared or
// Marketplace image is judged on that image as EC2 describes it by ID: a
// deprecated one raises the finding, a current one answers clean, and one EC2
// does not return, or a refused describe, leaves the template not inspected.
func TestCX_LTSharedImageIsJudgedByID(t *testing.T) {
	fake := &cxImagesEC2{images: map[string]ec2types.Image{
		cxLTSharedOld:     cxSharedImage(cxLTSharedOld, "2026-03-01T00:00:00.000Z"),
		cxLTSharedCurrent: cxSharedImage(cxLTSharedCurrent, ""),
	}}
	rows := []resource.Resource{
		cxLTRow("lt-0a1b2c3d4e5f60301", cxLTSharedOld),
		cxLTRow("lt-0a1b2c3d4e5f60302", cxLTSharedCurrent),
		cxLTRow("lt-0a1b2c3d4e5f60303", cxLTSharedGone),
		cxLTRow("lt-0a1b2c3d4e5f60300", cxLTOwnedAMI),
	}
	code := domain.FindingCode("lt.warn.deprecated_ami")
	e, _ := awsclient.Wave2EnricherFor("lt")
	res, _ := cxRun(t, e, &awsclient.ServiceClients{EC2: fake, Region: "us-east-1"}, rows, cxOwnedAMIList()) //nolint:errcheck // judged by its rows

	if !t7aHas(res.Findings["lt-0a1b2c3d4e5f60301"], code) {
		t.Errorf("a template on deprecated shared image %s raised %v, want %s", cxLTSharedOld, res.Findings["lt-0a1b2c3d4e5f60301"], code)
	}
	if mark, ok := res.TruncatedIDs["lt-0a1b2c3d4e5f60301"]; ok {
		t.Errorf("the template on a deprecated image EC2 described is marked %q", mark)
	}
	for _, id := range []string{"lt-0a1b2c3d4e5f60302", "lt-0a1b2c3d4e5f60300"} {
		if t7aHas(res.Findings[id], code) {
			t.Errorf("%s is on a current image and raised %s", id, code)
		}
		if mark, ok := res.TruncatedIDs[id]; ok {
			t.Errorf("%s is on a described current image and is marked %q", id, mark)
		}
	}
	if mark := res.TruncatedIDs["lt-0a1b2c3d4e5f60303"]; mark == "" {
		t.Errorf("%s is on image %s, which EC2 does not return, and is not marked not inspected", "lt-0a1b2c3d4e5f60303", cxLTSharedGone)
	}
	if cxAnswered(res, "lt-0a1b2c3d4e5f60303", code) {
		t.Errorf("the template on an image EC2 does not return is reported answered for %s", code)
	}

	refused := &cxImagesEC2{images: fake.images, err: t576Denied("EC2", "DescribeImages")}
	res, err := cxRun(t, e, &awsclient.ServiceClients{EC2: refused, Region: "us-east-1"}, rows[:3], cxOwnedAMIList())
	if err == nil {
		t.Error("DescribeImages was refused and the pass returned no error")
	}
	for _, r := range rows[:3] {
		if mark := res.TruncatedIDs[r.ID]; !strings.Contains(mark, "DescribeImages") {
			t.Errorf("%s with its image describe refused reads %q, want the refused DescribeImages", r.ID, mark)
		}
		if t7aHas(res.Findings[r.ID], code) {
			t.Errorf("%s raised %s from a refused describe", r.ID, code)
		}
	}
}

// ── SNS subscription walk at its page limit ─────────────────────────────

const cxSNSTopic = "arn:aws:sns:us-east-1:123456789012:acme-order-events"

// cxSNSFake pages ListSubscriptionsByTopic 100 at a time without end, the
// fixed page size SNS uses; confirmedOn is the 1-based page holding the one
// confirmed subscriber, 0 for none.
type cxSNSFake struct {
	awsclient.SNSAPI
	confirmedOn int

	mu    sync.Mutex
	pages int
	attrs int
}

func (f *cxSNSFake) ListSubscriptionsByTopic(_ context.Context, in *sns.ListSubscriptionsByTopicInput, _ ...func(*sns.Options)) (*sns.ListSubscriptionsByTopicOutput, error) {
	f.mu.Lock()
	f.pages++
	page := f.pages
	f.mu.Unlock()
	out := &sns.ListSubscriptionsByTopicOutput{NextToken: aws.String(fmt.Sprintf("page-%d", page+1))}
	for i := range 100 {
		sub := snstypes.Subscription{
			TopicArn:        in.TopicArn,
			Protocol:        aws.String("email"),
			Endpoint:        aws.String(fmt.Sprintf("ops+%d-%d@example.com", page, i)),
			Owner:           aws.String("123456789012"),
			SubscriptionArn: aws.String("PendingConfirmation"),
		}
		if page == f.confirmedOn && i == 0 {
			sub.SubscriptionArn = aws.String(cxSNSTopic + ":6f1c2b3a-0000-4a5b-8c9d-000000000001")
		}
		out.Subscriptions = append(out.Subscriptions, sub)
	}
	return out, nil
}

func (f *cxSNSFake) GetTopicAttributes(_ context.Context, in *sns.GetTopicAttributesInput, _ ...func(*sns.Options)) (*sns.GetTopicAttributesOutput, error) {
	f.mu.Lock()
	f.attrs++
	f.mu.Unlock()
	return &sns.GetTopicAttributesOutput{Attributes: map[string]string{
		"TopicArn":       aws.ToString(in.TopicArn),
		"Owner":          "123456789012",
		"KmsMasterKeyId": "alias/aws/sns",
	}}, nil
}

// A walk that stops at the page limit before any confirmed subscriber cannot
// tell "all pending" from "confirmed on a page nobody read": the topic is not
// inspected for it and keeps its lower-bound count. A walk that met a
// confirmed subscriber on a page it read has decided the verdict.
func TestCX_SNSCappedWalkWithoutConfirmedSubscriberIsNotInspected(t *testing.T) {
	topic := resource.Resource{
		ID: cxSNSTopic, Name: "acme-order-events",
		Fields: map[string]string{"topic_arn": cxSNSTopic, "name": "acme-order-events"},
	}
	sig := cxOnly(t, "sns", "ListSubscriptionsByTopic")
	for _, tc := range []struct {
		name        string
		confirmedOn int
		marked      bool
	}{
		{"all read pages pending", 0, true},
		{"confirmed subscriber on page 3", 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &cxSNSFake{confirmedOn: tc.confirmedOn}
			res, _ := cxRun(t, sig, &awsclient.ServiceClients{SNS: fake, Region: "us-east-1"}, []resource.Resource{topic}, nil) //nolint:errcheck // judged by its row
			if got := res.FieldUpdates[cxSNSTopic]["subs_count"]; got != "1000+" {
				t.Errorf("subs_count = %q, want the lower bound %q", got, "1000+")
			}
			if t7aHas(res.Findings[cxSNSTopic], "sns.all-pending-confirmation") {
				t.Errorf("a capped walk raised sns.all-pending-confirmation")
			}
			mark := res.TruncatedIDs[cxSNSTopic]
			answered := cxAnswered(res, cxSNSTopic, "sns.all-pending-confirmation")
			if tc.marked {
				if mark != awsclient.CheckPageCap {
					t.Errorf("TruncatedIDs = %q, want %q: the pages read hold no confirmed subscriber", mark, awsclient.CheckPageCap)
				}
				if answered {
					t.Error("the capped walk is reported answered for sns.all-pending-confirmation, which clears an earlier finding")
				}
				return
			}
			if mark != "" {
				t.Errorf("TruncatedIDs = %q, want no mark: a confirmed subscriber on a read page rules out all-pending", mark)
			}
			if !answered {
				t.Error("the walk that saw a confirmed subscriber is not reported answered for sns.all-pending-confirmation")
			}
		})
	}
}

// ── ECS task termination ────────────────────────────────────────────────

const (
	cxECSCluster = "arn:aws:ecs:us-east-1:123456789012:cluster/acme-batch"
	cxECSTaskDef = "arn:aws:ecs:us-east-1:123456789012:task-definition/acme-nightly-export:3"

	cxTaskOneShot = "0a1b2c3d4e5f60718293a4b5c6d7e801"
	cxTaskNoStart = "0a1b2c3d4e5f60718293a4b5c6d7e802"
	cxTaskCrashed = "0a1b2c3d4e5f60718293a4b5c6d7e803"
	cxTaskRunning = "0a1b2c3d4e5f60718293a4b5c6d7e804"
)

func cxTaskARN(id string) string {
	return "arn:aws:ecs:us-east-1:123456789012:task/acme-batch/" + id
}

// cxECSFake is one cluster's tasks as ListTasks and DescribeTasks return them,
// and the one task definition they run, with every DescribeTaskDefinition
// counted per ARN.
type cxECSFake struct {
	awsclient.ECSAPI
	tasks map[string]ecstypes.Task

	mu      sync.Mutex
	defRead map[string]int
}

func (f *cxECSFake) ListClusters(context.Context, *ecs.ListClustersInput, ...func(*ecs.Options)) (*ecs.ListClustersOutput, error) {
	return &ecs.ListClustersOutput{ClusterArns: []string{cxECSCluster}}, nil
}

func (f *cxECSFake) ListTasks(_ context.Context, in *ecs.ListTasksInput, _ ...func(*ecs.Options)) (*ecs.ListTasksOutput, error) {
	want := cmp.Or(string(in.DesiredStatus), string(ecstypes.DesiredStatusRunning))
	out := &ecs.ListTasksOutput{}
	for _, task := range f.tasks {
		if aws.ToString(task.DesiredStatus) == want {
			out.TaskArns = append(out.TaskArns, aws.ToString(task.TaskArn))
		}
	}
	slices.Sort(out.TaskArns)
	return out, nil
}

func (f *cxECSFake) DescribeTasks(_ context.Context, in *ecs.DescribeTasksInput, _ ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error) {
	out := &ecs.DescribeTasksOutput{}
	for _, ref := range in.Tasks {
		id := ref[strings.LastIndex(ref, "/")+1:]
		task, ok := f.tasks[id]
		if !ok {
			out.Failures = append(out.Failures, ecstypes.Failure{Arn: aws.String(ref), Reason: aws.String("MISSING")})
			continue
		}
		out.Tasks = append(out.Tasks, task)
	}
	return out, nil
}

func (f *cxECSFake) DescribeTaskDefinition(_ context.Context, in *ecs.DescribeTaskDefinitionInput, _ ...func(*ecs.Options)) (*ecs.DescribeTaskDefinitionOutput, error) {
	arn := aws.ToString(in.TaskDefinition)
	f.mu.Lock()
	if f.defRead == nil {
		f.defRead = map[string]int{}
	}
	f.defRead[arn]++
	f.mu.Unlock()
	if arn != cxECSTaskDef {
		return nil, &ecstypes.ClientException{Message: aws.String("Unable to describe task definition.")}
	}
	return &ecs.DescribeTaskDefinitionOutput{TaskDefinition: &ecstypes.TaskDefinition{
		TaskDefinitionArn:       aws.String(cxECSTaskDef),
		Family:                  aws.String("acme-nightly-export"),
		Revision:                3,
		Status:                  ecstypes.TaskDefinitionStatusActive,
		NetworkMode:             ecstypes.NetworkModeAwsvpc,
		RequiresCompatibilities: []ecstypes.Compatibility{ecstypes.CompatibilityFargate},
		Cpu:                     aws.String("512"),
		Memory:                  aws.String("1024"),
		TaskRoleArn:             aws.String("arn:aws:iam::123456789012:role/acme-nightly-export-task"),
		ExecutionRoleArn:        aws.String("arn:aws:iam::123456789012:role/acme-ecs-execution"),
		ContainerDefinitions: []ecstypes.ContainerDefinition{{
			Name:                   aws.String("exporter"),
			Image:                  aws.String("123456789012.dkr.ecr.us-east-1.amazonaws.com/acme-exporter:2026.11.2"),
			Essential:              aws.Bool(true),
			ReadonlyRootFilesystem: aws.Bool(true),
			LogConfiguration: &ecstypes.LogConfiguration{
				LogDriver: ecstypes.LogDriverAwslogs,
				Options:   map[string]string{"awslogs-group": "/ecs/acme-nightly-export", "awslogs-region": "us-east-1", "awslogs-stream-prefix": "exporter"},
			},
		}},
	}}, nil
}

func (f *cxECSFake) definitionReads() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.defRead)
}

func cxTask(id, desired, last string, stop ecstypes.TaskStopCode, reason string, exit *int32) ecstypes.Task {
	created := time.Now().Add(-3 * time.Hour)
	c := ecstypes.Container{
		ContainerArn: aws.String("arn:aws:ecs:us-east-1:123456789012:container/acme-batch/" + id + "/5c1d2e3f-0000-4a5b-8c9d-0000000000aa"),
		TaskArn:      aws.String(cxTaskARN(id)),
		Name:         aws.String("exporter"),
		Image:        aws.String("123456789012.dkr.ecr.us-east-1.amazonaws.com/acme-exporter:2026.11.2"),
		LastStatus:   aws.String(last),
		ExitCode:     exit,
	}
	task := ecstypes.Task{
		TaskArn:           aws.String(cxTaskARN(id)),
		ClusterArn:        aws.String(cxECSCluster),
		TaskDefinitionArn: aws.String(cxECSTaskDef),
		DesiredStatus:     aws.String(desired),
		LastStatus:        aws.String(last),
		LaunchType:        ecstypes.LaunchTypeFargate,
		Cpu:               aws.String("512"),
		Memory:            aws.String("1024"),
		CreatedAt:         aws.Time(created),
		StartedBy:         aws.String("events-rule/acme-nightly-export"),
		Group:             aws.String("family:acme-nightly-export"),
		Containers:        []ecstypes.Container{c},
		StopCode:          stop,
	}
	if reason != "" {
		task.StoppedReason = aws.String(reason)
		task.StoppedAt = aws.Time(created.Add(20 * time.Minute))
	}
	return task
}

func cxECSTasks() map[string]ecstypes.Task {
	return map[string]ecstypes.Task{
		cxTaskOneShot: cxTask(cxTaskOneShot, "STOPPED", "STOPPED", ecstypes.TaskStopCodeEssentialContainerExited, "Essential container in task exited", aws.Int32(0)),
		cxTaskNoStart: cxTask(cxTaskNoStart, "STOPPED", "STOPPED", ecstypes.TaskStopCodeTaskFailedToStart,
			"CannotPullContainerError: pull image manifest has been retried 5 time(s): failed to resolve ref 123456789012.dkr.ecr.us-east-1.amazonaws.com/acme-exporter:2026.11.2: not found", nil),
		cxTaskCrashed: cxTask(cxTaskCrashed, "STOPPED", "STOPPED", ecstypes.TaskStopCodeEssentialContainerExited, "Essential container in task exited", aws.Int32(137)),
		cxTaskRunning: cxTask(cxTaskRunning, "RUNNING", "RUNNING", "", "", nil),
	}
}

type cxECSRun struct {
	fake    *cxECSFake
	fetched map[string]resource.Resource
	listed  map[string]resource.Resource
}

// cxECSFetchAndEnrich lists the cluster's tasks through the registered
// fetcher and runs the type's Wave 2 pass over them on the same clients, the
// way a session loads the list.
func cxECSFetchAndEnrich(t *testing.T) cxECSRun {
	t.Helper()
	fake := &cxECSFake{tasks: cxECSTasks()}
	clients := &awsclient.ServiceClients{ECS: fake, Region: "us-east-1"}
	fetch := resource.GetPaginatedFetcher("ecs-task")
	if fetch == nil {
		t.Fatal("ecs-task paginated fetcher not registered")
	}
	page, err := fetch(context.Background(), clients, "")
	if err != nil {
		t.Fatalf("ecs-task fetch: %v", err)
	}
	e, _ := awsclient.Wave2EnricherFor("ecs-task")
	res, _ := cxRun(t, e, clients, page.Resources, resource.ResourceCache{}) //nolint:errcheck // judged by its rows
	run := cxECSRun{fake: fake, fetched: map[string]resource.Resource{}, listed: map[string]resource.Resource{}}
	for _, r := range page.Resources {
		run.fetched[r.ID] = r
		run.listed[r.ID] = cxFold(t, "ecs-task", r, res)
	}
	return run
}

func cxBroken(fs []domain.Finding) []string {
	var out []string
	for _, f := range fs {
		if f.Severity == domain.SevBroken {
			out = append(out, string(f.Code))
		}
	}
	return out
}

// A task stops once its essential container exits, for any reason, so the
// stop code alone does not say the task failed: a one-shot task whose
// essential container exits 0 completed. A task that failed to start, or whose
// essential container exited non-zero, failed, and the row states it once.
func TestCX_ECSTaskTerminationHasOneVerdict(t *testing.T) {
	run := cxECSFetchAndEnrich(t)
	for _, tc := range []struct {
		id     string
		broken int
	}{
		{cxTaskOneShot, 0},
		{cxTaskNoStart, 1},
		{cxTaskCrashed, 1},
		{cxTaskRunning, 0},
	} {
		r, ok := run.listed[tc.id]
		if !ok {
			t.Fatalf("task %s is not listed (rows %v)", tc.id, slices.Collect(maps.Keys(run.listed)))
		}
		if got := cxBroken(r.Findings); len(got) != tc.broken {
			t.Errorf("task %s (stop code %q) carries broken findings %v, want %d", tc.id, r.Fields["stop_code"], got, tc.broken)
		}
	}
}

// A task definition revision is immutable: the list load reads each revision
// once, for the fetch's join and the Wave 2 posture together.
func TestCX_ECSTaskDefinitionReadOnceForFetchAndEnrichment(t *testing.T) {
	run := cxECSFetchAndEnrich(t)
	if _, ok := run.listed[cxTaskRunning]; !ok {
		t.Fatalf("the running task is not listed")
	}
	if got := run.fake.definitionReads(); got[cxECSTaskDef] != 1 || len(got) != 1 {
		t.Errorf("DescribeTaskDefinition calls per ARN = %v, want exactly 1 for %s", got, cxECSTaskDef)
	}
}

// ── keyed reads past the cap ────────────────────────────────────────────

// A keyed read costs one call per distinct key, so the inspection cap counts
// keys: rows past the cap on a key already read get its answer, not the cap
// mark, and add no call.
func TestCX_KeyedReadCapCountsDistinctKeys(t *testing.T) {
	byType, cache := buildVisibilityTypeCache(t)
	const copies = 60
	for _, tc := range []struct{ short, signal string }{
		{"dbi", "DescribeDBEngineVersions"},
		{"glue", "GetSecurityConfiguration"},
		{"transfer", "DescribeSecurityPolicy"},
		{"redshift", "DescribeClusterParameters"},
	} {
		t.Run(tc.short, func(t *testing.T) {
			sig := cxOnly(t, tc.short, tc.signal)
			codes := cxSignalCodes(t, tc.short, tc.signal)
			reads := t576ReadsOf(cache, sig.Reads)
			base := t7bRun(t, sig, byType[tc.short], reads, nil)
			var witness resource.Resource
			for _, r := range byType[tc.short] {
				if _, marked := base.res.Marks[r.ID][tc.signal]; !marked && cxAnswered(base.res, r.ID, domain.FindingCode(codes[0])) && t7bOpCalls(t7bRun(t, sig, []resource.Resource{r}, reads, nil).calls, tc.signal) > 0 {
					witness = r
					break
				}
			}
			if witness.ID == "" {
				t.Fatalf("no demo %s row is answered by a %s call", tc.short, tc.signal)
			}
			one := t7bRun(t, sig, []resource.Resource{witness}, reads, nil)
			rows := []resource.Resource{witness}
			for i := range copies {
				r := witness
				r.ID = fmt.Sprintf("%s-copy-%02d", witness.ID, i)
				r.Name = r.ID
				r.Fields = maps.Clone(witness.Fields)
				rows = append(rows, r)
			}
			got := t7bRun(t, sig, rows, reads, nil)
			if n, m := t7bOpCalls(got.calls, tc.signal), t7bOpCalls(one.calls, tc.signal); n != m {
				t.Errorf("%d %s calls for %d rows on one key, %d for the row alone", n, tc.signal, len(rows), m)
			}
			want := t7bVerdicts(got.res.Findings[witness.ID], codes)
			capped := 0
			for _, r := range rows {
				if cause, marked := got.res.Marks[r.ID][tc.signal]; marked {
					capped++
					if capped == 1 {
						t.Errorf("%s on an answered key is marked %q", r.ID, cause)
					}
					continue
				}
				if have := t7bVerdicts(got.res.Findings[r.ID], codes); !slices.Equal(have, want) {
					t.Errorf("%s on the key %s answered got %v, want %v", r.ID, witness.ID, have, want)
				}
			}
			if capped > 0 {
				t.Errorf("%d of %d rows on one answered key are marked", capped, len(rows))
			}
		})
	}
}

func cxSignalCodes(t *testing.T, short, name string) []string {
	t.Helper()
	for _, s := range t7aSignalsOf(t, short) {
		if s.name == name {
			if len(s.codes) == 0 {
				t.Fatalf("%s signal %q declares no codes", short, name)
			}
			return s.codes
		}
	}
	t.Fatalf("%s declares no signal %q", short, name)
	return nil
}

// ── backup jobs from a cut walk ─────────────────────────────────────────

const (
	cxBackupPlanFailing = "7c1d2e3f-0a1b-4c5d-8e9f-000000000801"
	cxBackupPlanPartial = "7c1d2e3f-0a1b-4c5d-8e9f-000000000802"
)

// cxBackupJobsFake pages ListBackupJobs; each page holds one failed and one
// partial job of the failing plan and one partial and one completed job of
// the other. pages is how many pages it has, 0 for more than a9s reads; a
// page at refuseAt is refused.
type cxBackupJobsFake struct {
	awsclient.BackupAPI
	pages    int
	refuseAt int

	mu   sync.Mutex
	read int
}

func cxBackupJob(planID string, state backuptypes.BackupJobState, n int) backuptypes.BackupJob {
	created := time.Now().Add(-time.Duration(n%20+1) * time.Hour)
	return backuptypes.BackupJob{
		BackupJobId:  aws.String(fmt.Sprintf("8d2e3f40-%04d-4a5b-8c9d-%012d", n, n)),
		State:        state,
		ResourceArn:  aws.String(fmt.Sprintf("arn:aws:ec2:us-east-1:123456789012:volume/vol-0a1b2c3d4e5f6%04d", n)),
		ResourceType: aws.String("EBS"),
		CreationDate: aws.Time(created),
		CreatedBy:    &backuptypes.RecoveryPointCreator{BackupPlanId: aws.String(planID), BackupRuleId: aws.String("acme-nightly-rule")},
		IamRoleArn:   aws.String("arn:aws:iam::123456789012:role/service-role/AWSBackupDefaultServiceRole"),
	}
}

func (f *cxBackupJobsFake) ListBackupJobs(_ context.Context, _ *backup.ListBackupJobsInput, _ ...func(*backup.Options)) (*backup.ListBackupJobsOutput, error) {
	f.mu.Lock()
	f.read++
	page := f.read
	f.mu.Unlock()
	if page == f.refuseAt {
		return nil, t576Denied("Backup", "ListBackupJobs")
	}
	out := &backup.ListBackupJobsOutput{BackupJobs: []backuptypes.BackupJob{
		cxBackupJob(cxBackupPlanFailing, backuptypes.BackupJobStateFailed, 4*page),
		cxBackupJob(cxBackupPlanFailing, backuptypes.BackupJobStatePartial, 4*page+1),
		cxBackupJob(cxBackupPlanPartial, backuptypes.BackupJobStatePartial, 4*page+2),
		cxBackupJob(cxBackupPlanPartial, backuptypes.BackupJobStateCompleted, 4*page+3),
	}}
	if f.pages == 0 || page < f.pages {
		out.NextToken = aws.String(fmt.Sprintf("token-%d", page+1))
	}
	return out, nil
}

func cxRowValue(res awsclient.IssueEnricherResult, id string, code domain.FindingCode, label string) string {
	for _, row := range res.AttentionDetails[id][code].Rows {
		if row.Label == label {
			return row.Value
		}
	}
	return ""
}

// The counts a walk cut short (at the page cap, or by a refused page) gives
// are of the jobs it read, so every one of them is a floor: the phrase, the
// Status cell and the supporting rows read "N+". A walk read to the end
// counts exactly.
func TestCX_BackupJobCountsFromACutWalkAreLowerBounds(t *testing.T) {
	plans := []resource.Resource{
		{ID: cxBackupPlanFailing, Name: "acme-nightly", Fields: map[string]string{"backup_plan_id": cxBackupPlanFailing, "name": "acme-nightly"}},
		{ID: cxBackupPlanPartial, Name: "acme-weekly", Fields: map[string]string{"backup_plan_id": cxBackupPlanPartial, "name": "acme-weekly"}},
	}
	e, _ := awsclient.Wave2EnricherFor("backup")
	for _, tc := range []struct {
		name                 string
		fake                 *cxBackupJobsFake
		failed, part, totalB string
	}{
		{"page cap", &cxBackupJobsFake{}, "50+", "50+", "100+"},
		{"refused second page", &cxBackupJobsFake{refuseAt: 2}, "1+", "1+", "2+"},
		{"whole walk", &cxBackupJobsFake{pages: 2}, "2", "2", "4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, _ := cxRun(t, e, &awsclient.ServiceClients{Backup: tc.fake, Region: "us-east-1"}, plans, nil) //nolint:errcheck // judged by its rows
			failing := res.Findings[cxBackupPlanFailing]
			if len(failing) != 1 || failing[0].Code != "backup.job-failed" {
				t.Fatalf("failing plan findings = %v, want one backup.job-failed", failing)
			}
			if !strings.HasPrefix(failing[0].Phrase, tc.failed+" job") {
				t.Errorf("failing plan phrase = %q, want it to count %q jobs", failing[0].Phrase, tc.failed)
			}
			if got := res.FieldUpdates[cxBackupPlanFailing]["status"]; got != failing[0].Phrase {
				t.Errorf("failing plan status = %q, want the phrase %q", got, failing[0].Phrase)
			}
			if got := cxRowValue(res, cxBackupPlanFailing, "backup.job-failed", "Partial jobs"); got != tc.part {
				t.Errorf("failing plan Partial jobs row = %q, want %q", got, tc.part)
			}
			partial := res.Findings[cxBackupPlanPartial]
			if len(partial) != 1 || partial[0].Code != "backup.job-partial" {
				t.Fatalf("partial plan findings = %v, want one backup.job-partial", partial)
			}
			if want := "partial: " + tc.part + " of " + tc.totalB + " "; !strings.HasPrefix(partial[0].Phrase, want) {
				t.Errorf("partial plan phrase = %q, want it to start %q", partial[0].Phrase, want)
			}
			if got := cxRowValue(res, cxBackupPlanPartial, "backup.job-partial", "Partial jobs"); got != tc.part {
				t.Errorf("partial plan Partial jobs row = %q, want %q", got, tc.part)
			}
		})
	}
}

// ── fan-out limits and the detail retry ─────────────────────────────────

const cxSGID = "sg-0a1b2c3d4e5f60901"

// cxVersionsEC2 answers DescribeLaunchTemplateVersions with two versions per
// template, neither naming the group under test; endless pages the answer
// without end. Every call is counted.
type cxVersionsEC2 struct {
	awsclient.EC2API
	endless bool

	mu    sync.Mutex
	calls int
}

func (f *cxVersionsEC2) DescribeLaunchTemplateVersions(_ context.Context, in *ec2.DescribeLaunchTemplateVersionsInput, _ ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplateVersionsOutput, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	id := aws.ToString(in.LaunchTemplateId)
	out := &ec2.DescribeLaunchTemplateVersionsOutput{}
	for v := int64(1); v <= 2; v++ {
		out.LaunchTemplateVersions = append(out.LaunchTemplateVersions, ec2types.LaunchTemplateVersion{
			LaunchTemplateId: aws.String(id),
			VersionNumber:    aws.Int64(v),
			DefaultVersion:   aws.Bool(v == 1),
			LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{
				ImageId:          aws.String(cxLTOwnedAMI),
				SecurityGroupIds: []string{"sg-0a1b2c3d4e5f60999"},
			},
		})
	}
	if f.endless {
		out.NextToken = aws.String("more-" + id)
	}
	return out, nil
}

func (f *cxVersionsEC2) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func cxMultiVersionTemplates(n int) []resource.Resource {
	var out []resource.Resource
	for i := range n {
		id := fmt.Sprintf("lt-0a1b2c3d4e5f6%04d", i)
		r := cxLTRow(id, cxLTOwnedAMI)
		raw := r.RawStruct.(awsclient.LTRaw)
		raw.Template.LatestVersionNumber = aws.Int64(2)
		raw.DefaultVersion.LaunchTemplateData.SecurityGroupIds = []string{"sg-0a1b2c3d4e5f60999"}
		r.RawStruct = raw
		out = append(out, r)
	}
	return out
}

func cxSGRow() resource.Resource {
	return resource.Resource{
		ID: cxSGID, Name: "acme-batch-workers",
		Fields: map[string]string{"group_id": cxSGID, "group_name": "acme-batch-workers", "vpc_id": "vpc-0a1b2c3d4e5f60900"},
		RawStruct: ec2types.SecurityGroup{
			GroupId: aws.String(cxSGID), GroupName: aws.String("acme-batch-workers"),
			VpcId: aws.String("vpc-0a1b2c3d4e5f60900"), OwnerId: aws.String("123456789012"),
			Description: aws.String("acme batch workers"),
		},
	}
}

// A fan-out stopped at its own cap, or one item's walk stopped at its page
// limit, keeps that cause, and opening the row's detail does not repeat a scan
// that reads the same items and stops at the same place. A fan-out read to the
// end decides the verdict.
func TestCX_FanOutLimitKeepsItsCauseAndIsNotRetried(t *testing.T) {
	sg := cxSGRow()
	sig := cxOnly(t, "sg", "usage")
	for _, tc := range []struct {
		name      string
		templates int
		endless   bool
		limited   bool
	}{
		{"fan-out cap", 51, false, true},
		{"page limit of one template", 1, true, true},
		{"whole fan-out", 10, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &cxVersionsEC2{endless: tc.endless}
			clients := &awsclient.ServiceClients{EC2: fake, Region: "us-east-1"}
			cache := resource.ResourceCache{
				"eni": cxComplete(), "sg": cxComplete(sg), "lt": cxComplete(cxMultiVersionTemplates(tc.templates)...),
			}
			res, _ := cxRun(t, sig, clients, []resource.Resource{sg}, cache) //nolint:errcheck // judged by its row
			mark, marked := res.Marks[cxSGID]["usage"]
			if !tc.limited {
				if marked || !t7aHas(res.Findings[cxSGID], "sg.unused") {
					t.Errorf("a fan-out read to the end left mark %q and findings %v, want sg.unused and no mark", mark, res.Findings[cxSGID])
				}
				return
			}
			if !marked || len(mark) == 0 || slices.Contains(mark, awsclient.CheckCap) {
				t.Errorf("usage mark = %q (marked %v), want the limit's own cause, not %q", mark, marked, awsclient.CheckCap)
			}
			before := fake.callCount()
			_, _ = sig.Run(context.Background(), clients, []resource.Resource{sg}, cache, true, res.Marks[cxSGID]) //nolint:errcheck // only the calls are under test
			if n := fake.callCount() - before; n != 0 {
				t.Errorf("opening the detail made %d DescribeLaunchTemplateVersions calls to repeat a scan bound by the same limit", n)
			}
		})
	}
}

const (
	cxQueueURL = "https://sqs.us-east-1.amazonaws.com/123456789012/acme-orders-dlq"
	cxQueueARN = "arn:aws:sqs:us-east-1:123456789012:acme-orders-dlq"
)

type cxQueueSQS struct{ awsclient.SQSAPI }

func (cxQueueSQS) GetQueueAttributes(_ context.Context, _ *sqs.GetQueueAttributesInput, _ ...func(*sqs.Options)) (*sqs.GetQueueAttributesOutput, error) {
	return &sqs.GetQueueAttributesOutput{Attributes: map[string]string{
		"QueueArn":             cxQueueARN,
		"VisibilityTimeout":    "30",
		"SqsManagedSseEnabled": "true",
	}}, nil
}

type cxSubAttrsSNS struct {
	awsclient.SNSAPI
	mu    sync.Mutex
	calls int
}

func (f *cxSubAttrsSNS) GetSubscriptionAttributes(_ context.Context, in *sns.GetSubscriptionAttributesInput, _ ...func(*sns.Options)) (*sns.GetSubscriptionAttributesOutput, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	return &sns.GetSubscriptionAttributesOutput{Attributes: map[string]string{
		"SubscriptionArn":     aws.ToString(in.SubscriptionArn),
		"Protocol":            "sqs",
		"PendingConfirmation": "false",
	}}, nil
}

func (f *cxSubAttrsSNS) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// The dead-letter source scan reads one subscription at a time up to the
// fan-out cap: a list longer than the cap leaves the queue not inspected with
// the fan-out's own cause, and opening its detail does not read the same
// first subscriptions again.
func TestCX_SQSDeadLetterFanOutLimitIsNotRetried(t *testing.T) {
	queue := resource.Resource{
		ID: cxQueueURL, Name: "acme-orders-dlq",
		Fields: map[string]string{"queue_url": cxQueueURL, "arn": cxQueueARN, "name": "acme-orders-dlq"},
	}
	var subs []resource.Resource
	for i := range 51 {
		arn := fmt.Sprintf("arn:aws:sns:us-east-1:123456789012:acme-order-events:9e8d7c6b-0000-4a5b-8c9d-%012d", i)
		subs = append(subs, resource.Resource{ID: arn, Name: arn, Fields: map[string]string{"subscription_arn": arn, "protocol": "sqs"}})
	}
	cache := resource.ResourceCache{
		"sqs": cxComplete(queue), "lambda": cxComplete(), "sns-sub": cxComplete(subs...), "eb-rule": cxComplete(),
	}
	snsFake := &cxSubAttrsSNS{}
	clients := &awsclient.ServiceClients{SQS: cxQueueSQS{}, SNS: snsFake, Region: "us-east-1"}
	sig := cxOnly(t, "sqs", "dead-letter sources")
	res, _ := cxRun(t, sig, clients, []resource.Resource{queue}, cache) //nolint:errcheck // judged by its row
	mark := res.Marks[cxQueueURL]["dead-letter sources"]
	if len(mark) == 0 || slices.Contains(mark, awsclient.CheckCap) {
		t.Errorf("dead-letter mark = %q, want the fan-out cap's own cause, not %q", mark, awsclient.CheckCap)
	}
	if t7aHas(res.Findings[cxQueueURL], "sqs.missing-dlq") {
		t.Error("a capped source scan raised sqs.missing-dlq")
	}
	before := snsFake.callCount()
	_, _ = sig.Run(context.Background(), clients, []resource.Resource{queue}, cache, true, res.Marks[cxQueueURL]) //nolint:errcheck // only the calls are under test
	if n := snsFake.callCount() - before; n != 0 {
		t.Errorf("opening the detail made %d GetSubscriptionAttributes calls to repeat a scan bound by the same cap", n)
	}
}

// ── the Region's instance metadata defaults ─────────────────────────────

// cxIMDSEC2 is the demo EC2 fake with the Region's instance metadata defaults
// set by the test, counting the defaults reads and the image describes.
type cxIMDSEC2 struct {
	awsclient.EC2API
	defaults *ec2types.InstanceMetadataDefaultsResponse

	mu       sync.Mutex
	defReads int
	images   int
}

func (f *cxIMDSEC2) GetInstanceMetadataDefaults(context.Context, *ec2.GetInstanceMetadataDefaultsInput, ...func(*ec2.Options)) (*ec2.GetInstanceMetadataDefaultsOutput, error) {
	f.mu.Lock()
	f.defReads++
	f.mu.Unlock()
	return &ec2.GetInstanceMetadataDefaultsOutput{AccountLevel: f.defaults}, nil
}

func (f *cxIMDSEC2) GetEbsEncryptionByDefault(ctx context.Context, in *ec2.GetEbsEncryptionByDefaultInput, opts ...func(*ec2.Options)) (*ec2.GetEbsEncryptionByDefaultOutput, error) {
	if api, ok := f.EC2API.(awsclient.EC2GetEbsEncryptionByDefaultAPI); ok {
		return api.GetEbsEncryptionByDefault(ctx, in, opts...)
	}
	return &ec2.GetEbsEncryptionByDefaultOutput{EbsEncryptionByDefault: aws.Bool(false)}, nil
}

func (f *cxIMDSEC2) DescribeImages(ctx context.Context, in *ec2.DescribeImagesInput, opts ...func(*ec2.Options)) (*ec2.DescribeImagesOutput, error) {
	f.mu.Lock()
	f.images++
	f.mu.Unlock()
	return f.EC2API.DescribeImages(ctx, in, opts...)
}

func (f *cxIMDSEC2) counts() (defaults, images int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.defReads, f.images
}

// The Region's instance metadata defaults are one fact for every launch spec
// of the session: launch templates and Auto Scaling groups read them once
// between them. An image's IMDS support is read only for a launch the
// defaults leave undecided; defaults that require tokens decide every launch.
func TestCX_IMDSDefaultsReadOnceAndImagesOnlyWhenUndecided(t *testing.T) {
	byType, cache := buildVisibilityTypeCache(t)
	run := func(defaults *ec2types.InstanceMetadataDefaultsResponse) *cxIMDSEC2 {
		clients := demo.NewServiceClients()
		fake := &cxIMDSEC2{EC2API: clients.EC2, defaults: defaults}
		clients.EC2 = fake
		for _, short := range []string{"lt", "asg"} {
			e, _ := awsclient.Wave2EnricherFor(short)
			_, _ = cxRun(t, e, clients, byType[short], t576ReadsOf(cache, e.Reads)) //nolint:errcheck // only the calls are under test
		}
		return fake
	}

	open := run(nil)
	defaults, images := open.counts()
	if images == 0 {
		t.Fatal("no demo launch template or group leaves HttpTokens to the image; the test has no witness")
	}
	if defaults != 1 {
		t.Errorf("GetInstanceMetadataDefaults was read %d times by the lt and asg passes of one session, want 1", defaults)
	}

	required := run(&ec2types.InstanceMetadataDefaultsResponse{HttpTokens: ec2types.HttpTokensStateRequired})
	if _, images := required.counts(); images != 0 {
		t.Errorf("DescribeImages was called %d times when the Region's defaults require tokens for every launch", images)
	}
	enforced := run(&ec2types.InstanceMetadataDefaultsResponse{HttpTokensEnforced: ec2types.HttpTokensEnforcedStateEnabled})
	if _, images := enforced.counts(); images != 0 {
		t.Errorf("DescribeImages was called %d times when the Region enforces IMDSv2", images)
	}
}

// ── one executable representation ───────────────────────────────────────

func cxProductionDecls(t *testing.T) map[string]token.Position {
	t.Helper()
	decls := map[string]token.Position{}
	fset := token.NewFileSet()
	for _, path := range t7bProductionFiles(t, filepath.Join("..", "..", "core", "aws")) {
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, d := range file.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil {
				decls[fd.Name.Name] = fset.Position(fd.Pos())
			}
		}
	}
	return decls
}

// A Wave 2 registration is its signals and nothing else: the enricher has no
// function field beside them, so dispatch has one path, and the shipped
// package declares no signal-free no-op enricher.
func TestCX_EnricherHasSignalsOnly(t *testing.T) {
	if f, ok := reflect.TypeFor[awsclient.IssueEnricher]().FieldByName("Fn"); ok {
		t.Errorf("IssueEnricher still has field Fn %s beside Signals", f.Type)
	}
	if pos, ok := cxProductionDecls(t)["InFetcherWave2Sentinel"]; ok {
		t.Errorf("%s declares InFetcherWave2Sentinel", pos)
	}
}

// ── ebs-snap cross-reference composition ────────────────────────────────

// The ebs-snap cross-reference is one of the pass's own signals, as for
// dbi-snap and dbc-snap: no signal of the type runs a second pass inside its
// read, and no answer is flattened into a scratch result and rebuilt. The
// AMI-to-snapshot membership has one computation the signals share.
func TestCX_EBSSnapCrossReferenceIsASignalOfThePass(t *testing.T) {
	path := filepath.Join("..", "..", "core", "aws", "ebs_snap_issue_enrichment.go")
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	ast.Inspect(file, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			switch name := t7bCallName(call); name {
			case "EnrichSnapshotCrossRef", "scratchVerdicts", "judgeScratchVerdict":
				t.Errorf("%s calls %s", fset.Position(call.Pos()), name)
			}
		}
		return true
	})

	membership := 0
	var sites []string
	for _, p := range t7bProductionFiles(t, filepath.Join("..", "..", "core", "aws")) {
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", p, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if n.Name.Name == "ebsSnapImageBacked" {
					return false
				}
			case *ast.Ident:
				if n.Name == "ebsSnapImageBacked" {
					membership++
					sites = append(sites, fset.Position(n.Pos()).String())
				}
			}
			return true
		})
	}
	if membership > 1 {
		t.Errorf("ebsSnapImageBacked is reached from %d sites, want one shared computation: %v", membership, sites)
	}

	names := map[string]bool{}
	for _, s := range t7aSignalsOf(t, "ebs-snap") {
		names[s.name] = true
	}
	for _, s := range t7aSignalsOf(t, "dbi-snap") {
		if s.name == "parent list" && !names[s.name] {
			t.Errorf("ebs-snap does not declare the cross-reference signal %q that dbi-snap declares; signals %v", s.name, slices.Sorted(maps.Keys(names)))
		}
	}
}

// ── one refusal rule for a read no finding needs ────────────────────────

// A read that decides no finding fills a column: refused, it is recorded as a
// failure and its column is blanked, and the row is not marked, since none of
// its checks went unrun. The rule follows from the signal declaring no codes,
// so the framework carries no per-signal flag for it.
func TestCX_FieldOnlyRefusalIsOneRule(t *testing.T) {
	if _, ok := reflect.TypeFor[awsclient.Signal[struct{}]]().FieldByName("RefusalUnmarked"); ok {
		t.Error("Signal still has the RefusalUnmarked flag")
	}

	byType, cache := buildVisibilityTypeCache(t)
	sig := cxOnly(t, "role", "GetRole")
	reads := t576ReadsOf(cache, sig.Reads)
	clean := t7bRun(t, sig, byType["role"], reads, nil)
	var witnesses []string
	for _, r := range byType["role"] {
		for _, c := range clean.calls {
			if c.Op == "GetRole" && t576Names(t576Leaves(c.In), r) && !slices.Contains(witnesses, r.ID) {
				witnesses = append(witnesses, r.ID)
			}
		}
	}
	if len(witnesses) == 0 {
		t.Fatal("the demo GetRole read that fills last_used is made for no role; the test has no witness")
	}
	refused := t7bRun(t, sig, byType["role"], reads, t576DenyOp("GetRole"))
	if refused.err == nil {
		t.Error("GetRole was refused for every role and the pass reports no error")
	}
	for _, id := range witnesses {
		if mark, ok := refused.res.Marks[id]["GetRole"]; ok {
			t.Errorf("%s is marked %q by a refused read that decides no finding", id, mark)
		}
		if got, ok := refused.res.FieldUpdates[id]["last_used"]; !ok || got != "" {
			t.Errorf("%s last_used = %q (written %v) after a refused GetRole, want written blank", id, got, ok)
		}
	}
}

// ── the demo bench as rendered ──────────────────────────────────────────

// On the demo bench of every type this batch touches, a row's Status cell
// shows its top finding's phrase in that finding's colour, no supporting row
// restates its finding's phrase, and no supporting value is a Go bool or an
// SDK enum spelling. A row carrying two findings is where the top-finding
// choice can go wrong, so the bench must hold one.
func TestCX_DemoBenchRendersEachTopFinding(t *testing.T) {
	byType, cache := buildVisibilityTypeCache(t)
	clients := demo.NewServiceClients()
	multi := 0
	for _, short := range []string{"ec2", "lambda", "eks", "ecs-task", "backup", "lt", "asg", "sns", "sqs", "sg", "iam-user", "iam-group", "ebs-snap", "dbi", "glue", "transfer", "redshift"} {
		t.Run(short, func(t *testing.T) {
			td := resource.FindResourceType(short)
			if td == nil {
				t.Fatalf("%s not registered", short)
			}
			rows := mergeWave2Findings(t, *td, byType[short], cache, clients)
			cells := listStatusCells(t, *td, rows)
			witnesses := 0
			for _, r := range rows {
				top, ok := domain.TopFinding(r.Findings)
				if !ok || (top.Severity != domain.SevBroken && top.Severity != domain.SevWarn) {
					continue
				}
				witnesses++
				if len(r.Findings) > 1 {
					multi++
				}
				if phrase, _, _ := strings.Cut(cells[r.ID], " (+"); phrase != top.Phrase {
					t.Errorf("%s Status cell = %q, want the top finding's phrase %q", r.ID, cells[r.ID], top.Phrase)
				}
				if got, want := td.ResolveColor(r), w5ColorOfSeverity(top.Severity); got != want {
					t.Errorf("%s colour %v, its top finding %s wants %v", r.ID, got, top.Code, want)
				}
				for _, f := range r.Findings {
					for _, row := range r.AttentionDetails[f.Code].Rows {
						value, _, _ := strings.Cut(row.Value, " (")
						switch {
						case row.Value == f.Phrase:
							t.Errorf("%s %s supporting row %q restates the phrase", r.ID, f.Code, row.Label)
						case value == "true" || value == "false":
							t.Errorf("%s %s supporting row %q is the Go bool %q", r.ID, f.Code, row.Label, row.Value)
						case cxSDKEnum(value):
							t.Errorf("%s %s supporting row %q is the SDK enum %q", r.ID, f.Code, row.Label, row.Value)
						}
					}
				}
			}
			if witnesses == 0 {
				t.Errorf("no demo %s row carries a finding the list shows", short)
			}
		})
	}
	if multi == 0 {
		t.Error("no demo row of these types carries two findings, so the top-finding choice is never exercised")
	}
}

// cxSDKEnum reports an SDK enum spelling: SCREAMING_SNAKE with at least one
// underscore, which no operator-facing value is written in.
func cxSDKEnum(v string) bool {
	if !strings.Contains(v, "_") {
		return false
	}
	for _, c := range v {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}
