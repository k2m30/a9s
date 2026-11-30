package unit_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	cbtypes "github.com/aws/aws-sdk-go-v2/service/codebuild/types"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/tests/unit"
)

// A list fetch writes none of the cells a Wave-2 answer owns, and a partial
// fetch dispatches no new answer, so the row keeps the cell the last answer
// wrote.
func TestT1bDev3_ListFetchKeepsTheCellAWave2AnswerWrote(t *testing.T) {
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	resource.SetPaginatedForTest("glue", func(context.Context, any, string) (resource.FetchResult, error) {
		return resource.FetchResult{}, nil
	})
	t.Cleanup(func() { resource.CleanupPaginatedForTest("glue") })
	ctrl := newBlessedController(t, runtime.Bootstrap("example-readonly", "us-east-1", resource.AllResourceTypes()))
	ctrl.SetUIMode("web")
	ctrl.Apply(app.Action{Kind: app.ActionCommand, Arg: "glue"})
	job := func() resource.Resource {
		return resource.Resource{ID: fixtures.GlueInFlightNewest, Name: fixtures.GlueInFlightNewest, Type: "glue", Fields: map[string]string{"job_name": fixtures.GlueInFlightNewest}}
	}
	page := messages.ResourcesLoaded{ResourceType: "glue", Resources: []resource.Resource{job()}, Pagination: &resource.PaginationMeta{}, Provenance: messages.FetchProvenanceCanonicalList}
	handlePage(ctrl, page)
	ctrl.ApplyListFieldUpdates("glue", map[string]map[string]string{fixtures.GlueInFlightNewest: {"last_run": "running"}})
	for _, err := range []error{nil, errors.New("BatchGetJobs returned no answer for 1 of 2 jobs")} {
		page.Resources, page.Err = []resource.Resource{job()}, err
		vs, _ := handlePage(ctrl, page)
		i := slices.IndexFunc(vs.Body.List.Rows, func(r app.ListRow) bool { return r.ResourceID == fixtures.GlueInFlightNewest })
		if i < 0 || !slices.Contains(vs.Body.List.Rows[i].Cells, "running") {
			t.Errorf("after a list fetch (err %v): rows %v, want the job's Last Run cell to keep running", err, vs.Body.List.Rows)
		}
	}
}

type t1bDev3Parent struct {
	short, cell, child string
	keep               func(resource.Resource) bool
	values             []string
	with               func(c *awsclient.ServiceClients, v string)
}

func t1bDev3Parents() []t1bDev3Parent {
	return []t1bDev3Parent{
		{"glue", "last_run", "glue_runs", func(r resource.Resource) bool { return r.ID == fixtures.GlueInFlightNewest },
			t1aEnum[gluetypes.JobRunState]().values,
			func(c *awsclient.ServiceClients, v string) {
				c.Glue = t1bGlue{GlueAPI: c.Glue, state: gluetypes.JobRunState(v)}
			}},
		{"sfn", "last_run", "sfn_executions", func(r resource.Resource) bool { return r.ID == fixtures.SFNInFlightNewest },
			t1aEnum[sfntypes.ExecutionStatus]().values,
			func(c *awsclient.ServiceClients, v string) {
				c.SFN = t1bSFN{SFNAPI: c.SFN, status: sfntypes.ExecutionStatus(v)}
			}},
		{"cb", "last_build", "cb_builds", func(r resource.Resource) bool { return r.ID == "acme-api-build" },
			t1aEnum[cbtypes.StatusType]().values,
			func(c *awsclient.ServiceClients, v string) {
				c.CodeBuild = t1bCodeBuild{CodeBuildAPI: c.CodeBuild, status: cbtypes.StatusType(v)}
			}},
	}
}

// A parent row that shows its newest item reads that item's Status phrase in
// the cell that shows it, for every value AWS reports and for one it does
// not. Only a failed item is a fault of the parent and turns it red; a cb
// project's Status cell then carries the failed finding's words around the
// phrase, and is blank for any other item.
func TestT1bDev4_ParentCellReadsItsNewestItem(t *testing.T) {
	for _, p := range t1bDev3Parents() {
		parent := t1bDemoParent(t, p.short, p.keep)
		parentTD := t1bType(t, p.short)
		childTD := t1bType(t, p.child)
		for _, v := range append(slices.Clone(p.values), t1bUnknown) {
			clients := demo.NewServiceClients()
			p.with(clients, v)
			child := t1bOneChild(t, clients, p.short, parent, p.child)
			res := unit.ProbeWave2(t, p.short, clients, []resource.Resource{parent})
			row := parent
			row.Fields = maps.Clone(parent.Fields)
			maps.Copy(row.Fields, res.FieldUpdates[parent.ID])
			row.Findings = append(slices.Clone(parent.Findings), res.Findings[parent.ID]...)

			want := t1bStatusCell(t, p.child, child)
			got := app.ExtractCellValue(app.ColumnDef{Key: p.cell, Title: p.cell}, parentTD, row)
			failed := childTD.Color(child) == domain.ColorBroken
			// A parent's Status cell shows a finding phrase or nothing, and only
			// a failed item raises one on the parent.
			if p.cell == parentTD.StatusKey() && !failed {
				want = ""
			}
			if (!failed && got != want) || (failed && !strings.Contains(got, want)) {
				t.Errorf("%s newest %s %q: parent %s cell = %q, want it to read the item's %q", p.short, p.child, v, p.cell, got, want)
			}
			wantColour := parentTD.Color(parent)
			if failed {
				wantColour = domain.ColorBroken
			}
			if gc := parentTD.Color(row); gc != wantColour {
				t.Errorf("%s newest %s %q: parent row colour %v, want %v", p.short, p.child, v, gc, wantColour)
			}
		}
	}
}

// GetJobRuns ("in chronological order, with the newest jobs returned first"),
// ListExecutions ("sorted by time, with the most recent execution first.
// Running executions are sorted by their startDate ..., and other executions
// are sorted by their stopDate"), ListBuildsForProject (descending by build
// number by default) and DescribeScalingActivities ("sorted by start time.
// Activities still in progress are described first") each answer in an order
// the demo lists keep, and the demo glue job's newest run is in flight.
func TestT1bDev3_DemoItemListsAreInAWSOrder(t *testing.T) {
	for job, runs := range fixtures.NewGlueFixtures().JobRuns {
		if !slices.IsSortedFunc(runs, func(a, b gluetypes.JobRun) int { return b.StartedOn.Compare(*a.StartedOn) }) {
			t.Errorf("glue %s runs are not newest first", job)
		}
	}
	for arn, execs := range fixtures.NewSFNFixtures().Executions {
		key := func(e sfntypes.ExecutionListItem) time.Time {
			if e.Status == sfntypes.ExecutionStatusRunning || e.StopDate == nil {
				return *e.StartDate
			}
			return *e.StopDate
		}
		if !slices.IsSortedFunc(execs, func(a, b sfntypes.ExecutionListItem) int { return key(b).Compare(key(a)) }) {
			t.Errorf("sfn %s executions are not most recent first", arn)
		}
	}
	for project, builds := range fixtures.NewCodeBuildFixtures().Builds {
		if !slices.IsSortedFunc(builds, func(a, b cbtypes.Build) int { return int(*b.BuildNumber - *a.BuildNumber) }) {
			t.Errorf("cb %s builds are not in descending build number", project)
		}
	}
	for group, acts := range fixtures.NewASGFixtures().Activities {
		inProgress := func(a asgtypes.Activity) bool { return a.StatusCode == asgtypes.ScalingActivityStatusCodeInProgress }
		if !slices.IsSortedFunc(acts, func(a, b asgtypes.Activity) int {
			if inProgress(a) != inProgress(b) {
				if inProgress(a) {
					return -1
				}
				return 1
			}
			return b.StartTime.Compare(*a.StartTime)
		}) {
			t.Errorf("asg %s activities are not in progress first, then by start time", group)
		}
	}
	res := unit.ProbeWave2(t, "glue", demo.NewServiceClients(), []resource.Resource{t1bDemoParent(t, "glue", func(r resource.Resource) bool { return r.ID == fixtures.GlueInFlightNewest })})
	if got := res.FieldUpdates[fixtures.GlueInFlightNewest]["last_run"]; got != "running" {
		t.Errorf("%s Last Run = %q, want running", fixtures.GlueInFlightNewest, got)
	}
}

func TestT1bDev3_SFNDemoNewestExecutionInFlight(t *testing.T) {
	parent := t1bDemoParent(t, "sfn", func(r resource.Resource) bool { return r.ID == fixtures.SFNInFlightNewest })
	res := unit.ProbeWave2(t, "sfn", demo.NewServiceClients(), []resource.Resource{parent})
	if got := res.FieldUpdates[parent.ID]["last_run"]; got != "running" {
		t.Errorf("%s Last Run = %q, want running", parent.ID, got)
	}
	if t1aHas(res.Findings[parent.ID], "sfn.latest-execution-failed") {
		t.Errorf("%s findings %v, want no latest-execution-failed for a running execution", parent.ID, d1Codes(res.Findings[parent.ID]))
	}
}

func TestT1bDev3_TGDemoUnhealthyAndUnhealthyDrainingTargets(t *testing.T) {
	parent := t1bDemoParent(t, "tg", func(r resource.Resource) bool { return r.Name == "acme-grpc-tg" || r.ID == "acme-grpc-tg" })
	rows, _ := t1bChildRows(t, demo.NewServiceClients(), "tg", parent, nil, "tg_health")
	childTD := t1bType(t, "tg_health")
	seen := map[string]bool{}
	for _, r := range rows {
		state := r.Fields[childTD.StatusKey()]
		if state != string(elbv2types.TargetHealthStateEnumUnhealthy) && state != string(elbv2types.TargetHealthStateEnumUnhealthyDraining) {
			continue
		}
		seen[state] = true
		if c := childTD.Color(r); c != domain.ColorBroken {
			t.Errorf("%s target %s (%s): colour %v, want broken", parent.ID, r.ID, state, c)
		}
	}
	if !seen[string(elbv2types.TargetHealthStateEnumUnhealthy)] || !seen[string(elbv2types.TargetHealthStateEnumUnhealthyDraining)] {
		t.Errorf("%s targets cover %v, want unhealthy and unhealthy.draining", parent.ID, seen)
	}
	td := t1bType(t, "tg")
	all, _ := unit.DrainFixtures(t, *td, demo.NewServiceClients())
	res := unit.ProbeWave2(t, "tg", demo.NewServiceClients(), all)
	if got := res.FieldUpdates["acme-api-tg"]["health_summary"]; got != "1/5 healthy" {
		t.Errorf("acme-api-tg health_summary = %q, want 1/5 healthy", got)
	}
}
