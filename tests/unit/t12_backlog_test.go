// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit_test

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/smithy-go"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// ── ec2: a scheduled event's window ─────────────────────────────────────

type t12EC2StatusFake struct {
	awsclient.EC2API
	statuses []ec2types.InstanceStatus
}

func (f t12EC2StatusFake) DescribeInstanceStatus(context.Context, *ec2.DescribeInstanceStatusInput, ...func(*ec2.Options)) (*ec2.DescribeInstanceStatusOutput, error) {
	return &ec2.DescribeInstanceStatusOutput{InstanceStatuses: f.statuses}, nil
}

// t12ScheduledEventText runs the instance-status signal over one instance
// carrying ev and returns the scheduled-event finding's rows as one line of
// text, and whether the finding was raised.
func t12ScheduledEventText(t *testing.T, ev ec2types.InstanceStatusEvent) (string, bool) {
	t.Helper()
	const id = "i-0acme1111aaaa2222"
	ok := &ec2types.InstanceStatusSummary{Status: ec2types.SummaryStatusOk}
	fake := t12EC2StatusFake{statuses: []ec2types.InstanceStatus{{
		InstanceId:       aws.String(id),
		AvailabilityZone: aws.String("us-east-1a"),
		InstanceState:    &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning, Code: aws.Int32(16)},
		InstanceStatus:   ok,
		SystemStatus:     ok,
		Events:           []ec2types.InstanceStatusEvent{ev},
	}}}
	rows := []resource.Resource{{ID: id, Name: "acme-api-1", Type: "ec2", Fields: map[string]string{"instance_id": id, "state": "running"}}}
	res, err := awsclient.EnrichEC2InstanceStatus(context.Background(), &awsclient.ServiceClients{EC2: fake}, rows, nil)
	if err != nil {
		t.Fatalf("EnrichEC2InstanceStatus: %v", err)
	}
	if !slices.ContainsFunc(res.Findings[id], func(f domain.Finding) bool { return f.Code == "ec2.scheduled-event" }) {
		return "", false
	}
	var parts []string
	for _, r := range res.AttentionDetails[id]["ec2.scheduled-event"].Rows {
		parts = append(parts, r.Label+": "+r.Value)
	}
	return strings.Join(parts, " | "), true
}

func t12Days(n int) *time.Time {
	at := time.Now().Add(time.Duration(n) * 24 * time.Hour).Truncate(time.Minute)
	return &at
}

// A scheduled event has a window: AWS may start it at NotBefore and must by
// NotBeforeDeadline. A row that names only the deadline under "at" tells the
// operator they have five days when AWS can start the reboot tomorrow.
func TestT12_EC2ScheduledEventShowsItsWindow(t *testing.T) {
	notBefore, deadline := t12Days(1), t12Days(5)

	t.Run("start and deadline", func(t *testing.T) {
		text, raised := t12ScheduledEventText(t, ec2types.InstanceStatusEvent{
			Code: ec2types.EventCodeSystemReboot, Description: aws.String("scheduled reboot"),
			InstanceEventId: aws.String("instance-event-0acme1111aaaa2222"),
			NotBefore:       notBefore, NotAfter: t12Days(6), NotBeforeDeadline: deadline,
		})
		if !raised {
			t.Fatal("an event starting tomorrow raised no scheduled-event finding")
		}
		if !strings.Contains(text, domain.FormatTime(*notBefore)) {
			t.Errorf("Scheduled Event reads %q, want the earliest start %s named", text, domain.FormatTime(*notBefore))
		}
		if !strings.Contains(text, domain.FormatTime(*deadline)) || !strings.Contains(strings.ToLower(text), "deadline") {
			t.Errorf("Scheduled Event reads %q, want the deadline %s labelled as the deadline", text, domain.FormatTime(*deadline))
		}
	})

	t.Run("deadline only", func(t *testing.T) {
		text, raised := t12ScheduledEventText(t, ec2types.InstanceStatusEvent{
			Code: ec2types.EventCodeInstanceRetirement, Description: aws.String("The instance is running on degraded hardware"),
			NotBeforeDeadline: deadline,
		})
		if !raised {
			t.Fatal("an event due in five days raised no scheduled-event finding")
		}
		if !strings.Contains(text, domain.FormatTime(*deadline)) || !strings.Contains(strings.ToLower(text), "deadline") {
			t.Errorf("Scheduled Event reads %q, want %s labelled as a deadline", text, domain.FormatTime(*deadline))
		}
	})

	t.Run("start only", func(t *testing.T) {
		start := t12Days(3)
		text, raised := t12ScheduledEventText(t, ec2types.InstanceStatusEvent{
			Code: ec2types.EventCodeSystemMaintenance, Description: aws.String("scheduled maintenance"),
			NotBefore: start, NotAfter: t12Days(4),
		})
		if !raised {
			t.Fatal("an event starting in three days raised no scheduled-event finding")
		}
		if !strings.Contains(text, domain.FormatTime(*start)) {
			t.Errorf("Scheduled Event reads %q, want the start %s", text, domain.FormatTime(*start))
		}
		if strings.Contains(strings.ToLower(text), "deadline") {
			t.Errorf("Scheduled Event reads %q: AWS gave no deadline for this event", text)
		}
	})

	t.Run("outside seven days", func(t *testing.T) {
		if text, raised := t12ScheduledEventText(t, ec2types.InstanceStatusEvent{
			Code: ec2types.EventCodeInstanceReboot, Description: aws.String("scheduled reboot"),
			NotBefore: t12Days(10), NotBeforeDeadline: t12Days(14),
		}); raised {
			t.Errorf("an event ten days out raised a finding (%q); the rule is seven days", text)
		}
	})

	// The detail sentence states what the row shows: a window, not a single
	// deadline the event is carried out at.
	if d := catalog.Detail("ec2.scheduled-event"); strings.Contains(d, "carry it out at the stated deadline") {
		t.Errorf("ec2.scheduled-event Detail still says %q", "carry it out at the stated deadline")
	}
}

// ── ecs_tasks and ecs-task: one verdict on both lanes ───────────────────

const (
	t12Cluster    = "arn:aws:ecs:us-east-1:123456789012:cluster/acme-cluster"
	t12Service    = "acme-api"
	t12DefRead    = "arn:aws:ecs:us-east-1:123456789012:task-definition/acme-api:7"
	t12DefRefused = "arn:aws:ecs:us-east-1:123456789012:task-definition/acme-api:8"
)

// t12ECSFake answers ListTasks with the stopped tasks only, DescribeTasks by
// ID or ARN, and refuses DescribeTaskDefinition for t12DefRefused the way the
// SDK hands a refusal back: an operation error naming the call.
type t12ECSFake struct {
	awsclient.ECSAPI
	tasks []ecstypes.Task
}

func (f t12ECSFake) ListClusters(context.Context, *ecs.ListClustersInput, ...func(*ecs.Options)) (*ecs.ListClustersOutput, error) {
	return &ecs.ListClustersOutput{ClusterArns: []string{t12Cluster}}, nil
}

func (f t12ECSFake) ListTasks(_ context.Context, in *ecs.ListTasksInput, _ ...func(*ecs.Options)) (*ecs.ListTasksOutput, error) {
	if in.DesiredStatus != ecstypes.DesiredStatusStopped {
		return &ecs.ListTasksOutput{}, nil
	}
	var arns []string
	for _, task := range f.tasks {
		arns = append(arns, aws.ToString(task.TaskArn))
	}
	return &ecs.ListTasksOutput{TaskArns: arns}, nil
}

func (f t12ECSFake) DescribeTasks(_ context.Context, in *ecs.DescribeTasksInput, _ ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error) {
	var out []ecstypes.Task
	for _, ref := range in.Tasks {
		for _, task := range f.tasks {
			if arn := aws.ToString(task.TaskArn); arn == ref || strings.HasSuffix(arn, "/"+ref) {
				out = append(out, task)
			}
		}
	}
	return &ecs.DescribeTasksOutput{Tasks: out}, nil
}

func (f t12ECSFake) DescribeTaskDefinition(_ context.Context, in *ecs.DescribeTaskDefinitionInput, _ ...func(*ecs.Options)) (*ecs.DescribeTaskDefinitionOutput, error) {
	if aws.ToString(in.TaskDefinition) == t12DefRefused {
		return nil, &smithy.OperationError{ServiceID: "ECS", OperationName: "DescribeTaskDefinition", Err: &smithy.GenericAPIError{
			Code:    "AccessDeniedException",
			Message: "User: arn:aws:sts::123456789012:assumed-role/example-readonly/session is not authorized to perform: ecs:DescribeTaskDefinition",
		}}
	}
	container := func(name string, essential bool) ecstypes.ContainerDefinition {
		return ecstypes.ContainerDefinition{
			Name: aws.String(name), Image: aws.String("123456789012.dkr.ecr.us-east-1.amazonaws.com/acme-" + name + ":1.4.2"),
			Essential: aws.Bool(essential), ReadonlyRootFilesystem: aws.Bool(true),
			LogConfiguration: &ecstypes.LogConfiguration{LogDriver: ecstypes.LogDriverAwslogs},
		}
	}
	return &ecs.DescribeTaskDefinitionOutput{TaskDefinition: &ecstypes.TaskDefinition{
		TaskDefinitionArn:    in.TaskDefinition,
		Family:               aws.String("acme-api"),
		ContainerDefinitions: []ecstypes.ContainerDefinition{container("app", true), container("sidecar", true)},
	}}, nil
}

func t12StoppedTask(id, def string, code ecstypes.TaskStopCode, appExit, sidecarExit int32) ecstypes.Task {
	stopped := time.Date(2026, 11, 29, 14, 2, 0, 0, time.UTC)
	return ecstypes.Task{
		TaskArn:           aws.String("arn:aws:ecs:us-east-1:123456789012:task/acme-cluster/" + id),
		ClusterArn:        aws.String(t12Cluster),
		TaskDefinitionArn: aws.String(def),
		Group:             aws.String("service:" + t12Service),
		LastStatus:        aws.String("STOPPED"),
		DesiredStatus:     aws.String("STOPPED"),
		LaunchType:        ecstypes.LaunchTypeFargate,
		StopCode:          code,
		StoppedReason:     aws.String("Essential container in task exited"),
		StartedAt:         aws.Time(stopped.Add(-3 * time.Hour)),
		StoppedAt:         aws.Time(stopped),
		Containers: []ecstypes.Container{
			{Name: aws.String("app"), ExitCode: aws.Int32(appExit), LastStatus: aws.String("STOPPED")},
			{Name: aws.String("sidecar"), ExitCode: aws.Int32(sidecarExit), LastStatus: aws.String("STOPPED")},
		},
	}
}

// t12Run executes the fetch and sweep tasks a controller dispatched, the way
// a host does, and returns the rows the fetches delivered.
func t12Run(t *testing.T, core *runtime.Core, c *app.Controller, tasks []runtime.TaskRequest) []resource.Resource {
	t.Helper()
	var rows []resource.Resource
	for i := 0; i < len(tasks) && i < 64; i++ {
		switch tasks[i].Key.Kind {
		case runtime.KindFetchResources, runtime.TaskKindFetchChildResources, runtime.TaskKindProbeEnrich:
		default:
			continue
		}
		ev, err := core.ExecuteTask(context.Background(), tasks[i])
		if err != nil || ev == nil {
			continue
		}
		if loaded, ok := ev.(messages.ResourcesLoaded); ok {
			rows = append(rows, loaded.Resources...)
		}
		_, more := c.Handle(ev)
		tasks = append(tasks, more...)
	}
	return rows
}

type t12Verdict struct {
	cell, color string
	attention   []string
}

// t12Read reads row id as the operator sees it on the list on top of c and
// in its detail.
func t12Read(t *testing.T, c *app.Controller, shortName string, rows []resource.Resource, id string) t12Verdict {
	t.Helper()
	body := c.Snapshot().Body.List
	if body == nil {
		t.Fatalf("%s: no list on top", shortName)
	}
	var v t12Verdict
	v.cell = statusCellFor(t, *body, id)
	for _, r := range body.Rows {
		if r.ResourceID == id {
			v.color = r.Color
		}
	}
	i := slices.IndexFunc(rows, func(r resource.Resource) bool { return r.ID == id })
	if i < 0 {
		t.Fatalf("%s: row %s was not delivered", shortName, id)
	}
	c.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{
		ID:      runtime.ScreenDetail,
		Context: runtime.ScreenContext{ResourceType: shortName, ResourceID: id},
	}})
	c.EnsureDetailState(rows[i], shortName)
	v.attention = topAttentionEntries(t, c)
	c.Apply(app.Action{Kind: app.ActionBack})
	return v
}

// t12ServiceTaskRow opens acme-api's task list from the service list and
// reads task id on it.
func t12ServiceTaskRow(t *testing.T, fake t12ECSFake, id string) t12Verdict {
	t.Helper()
	c, core := newTestControllerAndCore(t)
	core.Session().Clients = &awsclient.ServiceClients{ECS: fake}
	c.Apply(app.Action{Kind: app.ActionCommand, Arg: "ecs-svc"})
	svc := ridSvcRow("arn:aws:ecs:us-east-1:123456789012:service/acme-cluster/"+t12Service, t12Service, t12Cluster)
	handlePage(c, messages.ResourcesLoaded{
		ResourceType: "ecs-svc",
		Provenance:   messages.FetchProvenanceCanonicalList,
		Pagination:   &resource.PaginationMeta{PageSize: 1, TotalHint: 1},
		Resources:    []resource.Resource{svc},
	})
	_, tasks := c.Apply(app.Action{Kind: app.ActionChildView, Arg: "enter"})
	rows := t12Run(t, core, c, tasks)
	return t12Read(t, c, "ecs_tasks", rows, id)
}

// t12TaskListRow opens the ecs-task list, runs the type's Wave 2 sweep the
// way the availability sweep dispatches it, and reads task id on the list.
func t12TaskListRow(t *testing.T, fake t12ECSFake, id string) t12Verdict {
	t.Helper()
	c, core := newTestControllerAndCore(t)
	core.Session().Clients = &awsclient.ServiceClients{ECS: fake}
	_, tasks := c.Apply(app.Action{Kind: app.ActionCommand, Arg: "ecs-task"})
	rows := t12Run(t, core, c, append(tasks, runtime.TaskRequest{Key: runtime.TaskKey{Kind: runtime.TaskKindProbeEnrich, Scope: "ecs-task"}}))
	return t12Read(t, c, "ecs-task", rows, id)
}

// verdict is what a lane says about the task's termination: failed, not
// inspected with its cause, or nothing.
func (v t12Verdict) verdict() string {
	joined := strings.ToLower(strings.Join(v.attention, " "))
	switch {
	case strings.Contains(joined, strings.ToLower(domain.NotInspectedPhrase+": ecs:DescribeTaskDefinition denied")):
		return "not inspected: ecs:DescribeTaskDefinition denied"
	case v.color == "broken":
		return "failed"
	}
	return "nothing"
}

// A stopped task has one termination verdict whichever list shows it. A task
// whose verdict needs the definition AWS refused is not inspected on both,
// with that cause; it is not a routine stop on the service's task list.
func TestT12_StoppedTaskVerdictReadsTheSameOnBothLists(t *testing.T) {
	const (
		undecided = "4f0c2b9e7d1a4c3b8e6f5a2d1c0b9a87"
		failed    = "5a1d3c0f8e2b4d4c9f7a6b3e2d1c0b98"
		clean     = "6b2e4d1a9f3c4e5d8a7b6c4f3e2d1c09"
	)
	fake := t12ECSFake{tasks: []ecstypes.Task{
		t12StoppedTask(undecided, t12DefRefused, ecstypes.TaskStopCodeEssentialContainerExited, 1, 0),
		t12StoppedTask(failed, t12DefRead, ecstypes.TaskStopCodeEssentialContainerExited, 1, 0),
		t12StoppedTask(clean, t12DefRead, ecstypes.TaskStopCodeUserInitiated, 137, 137),
	}}
	want := map[string]string{undecided: "not inspected: ecs:DescribeTaskDefinition denied", failed: "failed", clean: "nothing"}

	for _, id := range []string{undecided, failed, clean} {
		t.Run(want[id], func(t *testing.T) {
			task := t12TaskListRow(t, fake, id)
			child := t12ServiceTaskRow(t, fake, id)
			if got := task.verdict(); got != want[id] {
				t.Errorf("ecs-task row reads %q (cell %q, attention %v), want %q", got, task.cell, task.attention, want[id])
			}
			if got := child.verdict(); got != want[id] {
				t.Errorf("ecs_tasks row reads %q (cell %q, attention %v), want %q — the ecs-task row of the same task reads %q",
					got, child.cell, child.attention, want[id], task.verdict())
			}
			if want[id] == "not inspected: DescribeTaskDefinition" && child.cell != task.cell {
				t.Errorf("ecs_tasks Status cell = %q, want what the ecs-task row of the same task reads, %q", child.cell, task.cell)
			}
		})
	}
}

// ── one sentence per cause ──────────────────────────────────────────────

// t12CauseName matches a cause constant's name: checkX, CheckX, or a
// type-prefixed typeCheckX; a finding code named ...HealthCheck is not one.
var t12CauseName = regexp.MustCompile(`^([a-z][a-zA-Z0-9]*)?[cC]heck[A-Z]`)

// t12DeclaredCauses is every cause core/aws declares: the string constants
// named for a check, and the incomplete-list cause.
func t12DeclaredCauses(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("../../core/aws/*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	seen := map[string]bool{}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, name := range vs.Names {
					if !t12CauseName.MatchString(name.Name) || i >= len(vs.Values) {
						continue
					}
					lit, ok := vs.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					if v, err := strconv.Unquote(lit.Value); err == nil {
						seen[v] = true
					}
				}
			}
		}
	}
	if len(seen) < 10 {
		t.Fatalf("found %d cause constants in core/aws; the scan is not reading the package", len(seen))
	}
	seen["sg list incomplete"] = true
	return slices.Sorted(maps.Keys(seen))
}

// t12NotInspectedSentence renders an ec2 row marked with cause and returns
// its Attention entry: the headline and the sentence under it.
func t12NotInspectedSentence(t *testing.T, cause string) (string, string) {
	t.Helper()
	c, core := newTestControllerAndCore(t)
	c.Apply(app.Action{Kind: app.ActionCommand, Arg: "ec2"})
	rows := uninspectedEC2Rows()
	c.ApplyResourcesLoaded("ec2", rows, nil, false)
	core.ObserveRows("ec2", rows, &resource.PaginationMeta{}, session.OriginFetch, false)
	intents, _ := core.HandleEvent(messages.EnrichmentChecked{
		ResourceType: "ec2",
		TruncatedIDs: map[string]string{rows[0].ID: cause},
	})
	c.ApplyIntents(intents)
	entries := attentionEntries(t, c, rows[0])
	if len(entries) == 0 {
		t.Fatalf("a row marked %q has no Attention entry", cause)
	}
	var sentence []string
	for _, e := range entries[1:] {
		_, line, _ := strings.Cut(e, "=")
		sentence = append(sentence, line)
	}
	_, headline, _ := strings.Cut(entries[0], "=")
	return headline, strings.Join(strings.Fields(strings.Join(sentence, " ")), " ")
}

// A not-inspected row's sentence says what was not read and the next step;
// it does not repeat the cause its headline already names. Each cause has
// its own sentence; an operation name has the one generic sentence, which
// names the call and claims no refusal, since checkOf names the operation
// for any error of that call.
func TestT12_EveryCauseHasItsOwnSentence(t *testing.T) {
	_, generic := t12NotInspectedSentence(t, "DescribeInstanceStatus")
	if !strings.Contains(generic, "DescribeInstanceStatus") || !strings.Contains(generic, "Ctrl+R") {
		t.Errorf("an operation-name sentence reads %q, want the call named and Ctrl+R as the way to read it again", generic)
	}
	for _, claim := range []string{"refused", "denied", "not authorized", "not allowed"} {
		if strings.Contains(strings.ToLower(generic), claim) {
			t.Errorf("an operation-name sentence reads %q: it claims %q for a call that may have failed any way", generic, claim)
		}
	}

	for _, cause := range t12DeclaredCauses(t) {
		headline, sentence := t12NotInspectedSentence(t, cause)
		if !strings.Contains(headline, cause) {
			t.Errorf("cause %q: headline %q does not name it", cause, headline)
		}
		if sentence == "" {
			t.Errorf("cause %q: no sentence under the headline", cause)
			continue
		}
		if strings.Contains(sentence, cause) {
			t.Errorf("cause %q: sentence repeats its headline: %q", cause, sentence)
		}
		if sentence == generic {
			t.Errorf("cause %q: reads the operation-name sentence %q, want its own", cause, sentence)
		}
	}

	if _, s := t12NotInspectedSentence(t, awsclient.CheckCap); !strings.Contains(strings.ToLower(s), "detail") {
		t.Errorf("CheckCap sentence %q does not say that opening the detail reads the row now", s)
	}
	if _, s := t12NotInspectedSentence(t, awsclient.CheckPolicyUnreadable); !strings.Contains(s, "detail view") || !strings.Contains(s, "by hand") {
		t.Errorf("CheckPolicyUnreadable sentence %q does not send the operator to read the policy in the detail view and judge its grants by hand", s)
	}
}

// ── lambda: the dead-letter verdict after the on-demand check ───────────

// t12LambdaFleet is 80 functions; 51 to 80 have no dead-letter queue and no
// on-failure destination.
func t12LambdaFleet() []lambdatypes.FunctionConfiguration {
	fns := make([]lambdatypes.FunctionConfiguration, 80)
	for i := range fns {
		fns[i] = t561Fn(fmt.Sprintf("acme-worker-%02d", i+1), lambdatypes.RuntimePython312)
		if i >= 50 {
			fns[i].DeadLetterConfig = nil
		}
	}
	return fns
}

// The dead-letter verdict reads the state GetFunction writes. When the sweep
// capped GetFunction, the verdict is undecided for GetFunction's cause, and
// the row check that reruns GetFunction judges it on the state it read.
func TestT12_LambdaDeadLetterVerdictFollowsTheStateRead(t *testing.T) {
	const id = "acme-worker-60"
	fake := &t561LambdaFake{fns: t12LambdaFleet(), reads: map[string]int{}}
	page, err := awsclient.FetchLambdaFunctionsPage(context.Background(), fake, "")
	if err != nil {
		t.Fatalf("FetchLambdaFunctionsPage: %v", err)
	}
	enricher, ok := awsclient.Wave2EnricherFor("lambda")
	if !ok {
		t.Fatal("lambda has no Wave 2 enricher")
	}
	clients := &awsclient.ServiceClients{Lambda: fake}
	sweep, _ := enricher.Run(context.Background(), clients, page.Resources, nil, false, nil) //nolint:errcheck // the capped rows are the scenario
	marks := sweep.Marks[id]
	if !slices.Equal(marks["GetFunction"], []string{awsclient.CheckCap}) {
		t.Fatalf("precondition: %s marks %v, want GetFunction at the cap", id, marks)
	}
	if got := marks["ListFunctionEventInvokeConfigs"]; !slices.Equal(got, []string{awsclient.CheckCap}) {
		t.Errorf("the sweep marks the dead-letter verdict %q, want GetFunction's cause %q", got, awsclient.CheckCap)
	}

	row := page.Resources[slices.IndexFunc(page.Resources, func(r resource.Resource) bool { return r.ID == id })]
	check, _ := enricher.Run(context.Background(), clients, []resource.Resource{row}, nil, true, marks) //nolint:errcheck // asserted through the result
	for name, cause := range check.Marks[id] {
		t.Errorf("after the row check %s still marks %s %q", id, name, cause)
	}
	if mark, still := check.TruncatedIDs[id]; still {
		t.Errorf("after the row check %s still reads not inspected: %q", id, mark)
	}
	if got := check.FieldUpdates[id]["state"]; got != string(lambdatypes.StateActive) {
		t.Errorf("the row check wrote state %q, want %q", got, lambdatypes.StateActive)
	}
	if !slices.ContainsFunc(check.Findings[id], func(f domain.Finding) bool { return f.Code == awsclient.CodeLambdaNoDLQ }) {
		t.Errorf("after the row check %s carries %v, want no dead-letter queue", id, check.Findings[id])
	}

	const healthy = "acme-worker-05"
	for _, f := range sweep.Findings[healthy] {
		t.Errorf("%s has a dead-letter queue and was read in the sweep, but carries %s", healthy, f.Code)
	}
}
