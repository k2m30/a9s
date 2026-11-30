package unit

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/smithy-go"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
)

// cxDev2StoppedFake lists its tasks as the stopped ones only, the way
// ListTasks answers a DesiredStatus of STOPPED.
type cxDev2StoppedFake struct{ *pw1ECSTaskFake }

func (f cxDev2StoppedFake) ListTasks(ctx context.Context, in *ecs.ListTasksInput, opts ...func(*ecs.Options)) (*ecs.ListTasksOutput, error) {
	if in.DesiredStatus != ecstypes.DesiredStatusStopped {
		return &ecs.ListTasksOutput{}, nil
	}
	return f.pw1ECSTaskFake.ListTasks(ctx, in, opts...)
}

const (
	cxDev2DefSidecar  = "arn:aws:ecs:us-east-1:123456789012:task-definition/acme-sidecar:3"
	cxDev2DefDenied   = "arn:aws:ecs:us-east-1:123456789012:task-definition/acme-denied:5"
	cxDev2DefThrottle = "arn:aws:ecs:us-east-1:123456789012:task-definition/acme-throttled:2"
)

func cxDev2Stopped(id, defARN string, code ecstypes.TaskStopCode, exits map[string]int32) ecstypes.Task {
	task := pw1Task(id, defARN)
	task.LastStatus, task.DesiredStatus, task.StopCode = aws.String("STOPPED"), aws.String("STOPPED"), code
	for _, name := range slices.Sorted(maps.Keys(exits)) {
		task.Containers = append(task.Containers, ecstypes.Container{Name: aws.String(name), ExitCode: aws.Int32(exits[name]), LastStatus: aws.String("STOPPED")})
	}
	return task
}

func cxDev2SidecarDefinition() ecstypes.TaskDefinition {
	app, sidecar := pw1HealthyContainer("app"), pw1HealthyContainer("sidecar")
	sidecar.Essential = aws.Bool(false)
	return ecstypes.TaskDefinition{TaskDefinitionArn: aws.String(cxDev2DefSidecar), ContainerDefinitions: []ecstypes.ContainerDefinition{app, sidecar}}
}

// The service task list and the ecs-task list give one stopped task one
// verdict: the definition decides which containers are essential, a routine
// stop is no failure whatever the exit code, an unreadable definition leaves
// undecided only the task whose essential containers it would name, and any
// other stop code that is not routine is a failure.
func TestCXDev2_StoppedTaskVerdictIsOneRule(t *testing.T) {
	const (
		sidecarExit = "0aaaa1111bbbb2222cccc3333dddd5001"
		mixedDenied = "0aaaa1111bbbb2222cccc3333dddd5002"
		allDenied   = "0aaaa1111bbbb2222cccc3333dddd5003"
		userStop    = "0aaaa1111bbbb2222cccc3333dddd5004"
		otherCode   = "0aaaa1111bbbb2222cccc3333dddd5005"
		cleanDenied = "0aaaa1111bbbb2222cccc3333dddd5006"
	)
	tasks := map[string]ecstypes.Task{
		sidecarExit: cxDev2Stopped(sidecarExit, cxDev2DefSidecar, ecstypes.TaskStopCodeEssentialContainerExited, map[string]int32{"app": 0, "sidecar": 1}),
		mixedDenied: cxDev2Stopped(mixedDenied, cxDev2DefDenied, ecstypes.TaskStopCodeEssentialContainerExited, map[string]int32{"app": 0, "sidecar": 1}),
		allDenied:   cxDev2Stopped(allDenied, cxDev2DefDenied, ecstypes.TaskStopCodeEssentialContainerExited, map[string]int32{"app": 2, "sidecar": 1}),
		cleanDenied: cxDev2Stopped(cleanDenied, cxDev2DefDenied, ecstypes.TaskStopCodeEssentialContainerExited, map[string]int32{"app": 0, "sidecar": 0}),
		userStop:    cxDev2Stopped(userStop, cxDev2DefSidecar, ecstypes.TaskStopCodeUserInitiated, map[string]int32{"app": 137, "sidecar": 137}),
		otherCode:   cxDev2Stopped(otherCode, cxDev2DefSidecar, ecstypes.TaskStopCode("PlatformRetired"), map[string]int32{"app": 0}),
	}
	failed := map[string]bool{allDenied: true, otherCode: true}
	newFake := func() *pw1ECSTaskFake {
		return &pw1ECSTaskFake{
			tasks:  tasks,
			defs:   map[string]ecstypes.TaskDefinition{cxDev2DefSidecar: cxDev2SidecarDefinition()},
			defErr: map[string]error{cxDev2DefDenied: &smithy.GenericAPIError{Code: "AccessDeniedException", Message: "not authorized"}},
		}
	}

	t.Run("ecs_tasks", func(t *testing.T) {
		td := catalog.FindAny("ecs_tasks")
		page, err := td.ChildFetcher(context.Background(), &awsclient.ServiceClients{ECS: cxDev2StoppedFake{newFake()}},
			resource.ParentContext{"cluster": "arn:aws:ecs:us-east-1:123456789012:cluster/acme-cluster", "service_name": "acme-web"}, "")
		if err == nil || !strings.Contains(err.Error(), "DescribeTaskDefinition") {
			t.Errorf("fetch error = %v, want the refused DescribeTaskDefinition that left a verdict undecided", err)
		}
		for _, r := range page.Resources {
			_, got := pw1FindFinding(r.Findings, awsclient.CodeECSTaskStopCodeFailed)
			if got != failed[r.ID] {
				t.Errorf("%s stop-code finding = %v, want %v (findings %v)", r.ID, got, failed[r.ID], r.Findings)
			}
		}
		if len(page.Resources) != len(tasks) {
			t.Errorf("listed %d tasks, want %d", len(page.Resources), len(tasks))
		}
	})

	t.Run("ecs-task", func(t *testing.T) {
		clients := &awsclient.ServiceClients{ECS: newFake()}
		td := catalog.FindAny("ecs-task")
		page, _ := td.Fetcher(context.Background(), clients, "")
		res, err := awsclient.EnrichECSTasks(context.Background(), clients, page.Resources, nil)
		if err == nil {
			t.Error("the refused DescribeTaskDefinition that left a verdict undecided was not reported")
		}
		for id := range tasks {
			_, got := pw1FindFinding(res.Findings[id], pw1ECSTaskCodeTaskFailed)
			if got != failed[id] {
				t.Errorf("%s task-failed = %v, want %v (findings %v)", id, got, failed[id], res.Findings[id])
			}
		}
		if _, marked := res.Marks[mixedDenied]["DescribeTasks"]; !marked {
			t.Errorf("%s DescribeTasks unmarked, want it not inspected: its unreadable definition decides the verdict", mixedDenied)
		}
		for _, id := range []string{allDenied, cleanDenied, sidecarExit, userStop} {
			if mark, ok := res.Marks[id]["DescribeTasks"]; ok {
				t.Errorf("%s marked %q, want its verdict decided", id, mark)
			}
		}
		rows := res.AttentionDetails[otherCode][pw1ECSTaskCodeTaskFailed].Rows
		if !slices.Contains(rows, domain.DetailRow{Label: "Stop Code", Value: "PlatformRetired", Tier: "!"}) {
			t.Errorf("%s task-failed rows = %v, want the stop code", otherCode, rows)
		}
	})
}

// cxDev2ThrottleOnceFake throttles the first DescribeTaskDefinition of
// cxDev2DefThrottle and answers every later one.
type cxDev2ThrottleOnceFake struct {
	*pw1ECSTaskFake
	throttled bool
}

func (f *cxDev2ThrottleOnceFake) DescribeTaskDefinition(ctx context.Context, in *ecs.DescribeTaskDefinitionInput, opts ...func(*ecs.Options)) (*ecs.DescribeTaskDefinitionOutput, error) {
	if aws.ToString(in.TaskDefinition) == cxDev2DefThrottle && !f.throttled {
		f.throttled = true
		return nil, &smithy.GenericAPIError{Code: "ThrottlingException", Message: "Rate exceeded"}
	}
	return f.pw1ECSTaskFake.DescribeTaskDefinition(ctx, in, opts...)
}

// A throttled definition read says nothing about the definition, so the next
// list load of the session reads it again; a refused one is the session's
// answer and is not asked again.
func TestCXDev2_ThrottledDefinitionIsReadAgain(t *testing.T) {
	const throttled, denied = "0aaaa1111bbbb2222cccc3333dddd5101", "0aaaa1111bbbb2222cccc3333dddd5102"
	def := pw1BadDefinition()
	def.TaskDefinitionArn = aws.String(cxDev2DefThrottle)
	inner := &pw1ECSTaskFake{
		tasks:  map[string]ecstypes.Task{throttled: pw1Task(throttled, cxDev2DefThrottle), denied: pw1Task(denied, cxDev2DefDenied)},
		defs:   map[string]ecstypes.TaskDefinition{cxDev2DefThrottle: def},
		defErr: map[string]error{cxDev2DefDenied: &smithy.GenericAPIError{Code: "AccessDeniedException", Message: "not authorized"}},
	}
	clients := &awsclient.ServiceClients{ECS: &cxDev2ThrottleOnceFake{pw1ECSTaskFake: inner}}
	td := catalog.FindAny("ecs-task")
	for load, want := range []map[string]string{{throttled: "true", denied: "true"}, {throttled: "", denied: "true"}} {
		page, _ := td.Fetcher(context.Background(), clients, "")
		for id, joinErr := range want {
			if got := pw1ResourceByID(t, page.Resources, id).Fields["task_def_join_error"]; got != joinErr {
				t.Errorf("load %d: %s task_def_join_error = %q, want %q", load+1, id, got, joinErr)
			}
		}
	}
	if n := slices.IndexFunc(inner.defRequests, func(arn string) bool { return arn == cxDev2DefDenied }); n < 0 || slices.Contains(inner.defRequests[n+1:], cxDev2DefDenied) {
		t.Errorf("DescribeTaskDefinition requests %v, want the refused revision asked once", inner.defRequests)
	}
}

// A cluster list loaded the way the app loads it, its Wave 2 answer folded
// in, shows the support finding and the Support column on the cluster whose
// Kubernetes minor is past standard support.
func TestCXDev2_EKSListLoadShowsTheSupportFinding(t *testing.T) {
	clients := demo.NewServiceClients()
	td := catalog.FindAny("eks")
	page, _ := td.Fetcher(context.Background(), clients, "")
	res := Wave2Result(t, "eks", clients, page.Resources)
	row := pw1ResourceByID(t, page.Resources, fixtures.EKSVersionUnsupported)
	runtime.ApplyWave2ToRow(&row, *td, res.Findings, res.AttentionDetails)
	if _, ok := pw1FindFinding(row.Findings, awsclient.CodeEKSVersionUnsupported); !ok {
		t.Errorf("%s findings %v, want %s", row.ID, row.Findings, awsclient.CodeEKSVersionUnsupported)
	}
	if got := res.FieldUpdates[row.ID]["version_support"]; got == "" {
		t.Errorf("%s version_support = %q, want the support state", row.ID, got)
	}
}
