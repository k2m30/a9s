package unit_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2sdk "github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/cache"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/config"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

const (
	cxrProfile = "example-readonly"
	cxrRegion  = "us-east-1"
)

// cxrDemoCore is a Core in the session Region whose clients are the demo
// fakes, passed through wrap first.
func cxrDemoCore(t *testing.T, wrap func(*awsclient.ServiceClients)) (*runtime.Core, *app.Controller) {
	t.Helper()
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	core, ctrl := newLiveWebStyleController(t, cxrProfile, cxrRegion)
	clients := demo.NewServiceClients()
	if wrap != nil {
		wrap(clients)
	}
	core.Session().Clients = clients
	return core, ctrl
}

func cxrBenchRow(t *testing.T, shortName, id string) resource.Resource {
	t.Helper()
	_, rows, _ := t576Bench(t, shortName)
	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("%s: demo bench has no row %q", shortName, id)
	return resource.Resource{}
}

func cxrSweep(t *testing.T, core *runtime.Core, shortName string) messages.EnrichmentChecked {
	t.Helper()
	ev, err := core.ExecuteTask(context.Background(), runtime.TaskRequest{Key: runtime.TaskKey{Kind: runtime.TaskKindProbeEnrich, Scope: shortName}})
	if err != nil {
		t.Fatalf("%s sweep: %v", shortName, err)
	}
	got, ok := ev.(messages.EnrichmentChecked)
	if !ok {
		t.Fatalf("%s sweep returned %T, want messages.EnrichmentChecked", shortName, ev)
	}
	return got
}

func cxrStoredRow(t *testing.T, core *runtime.Core, shortName, id string) resource.Resource {
	t.Helper()
	rows, _ := core.ProbeResources(shortName)
	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("%s: the row store holds no row %q", shortName, id)
	return resource.Resource{}
}

func cxrHasCode(fs []domain.Finding, code domain.FindingCode) bool {
	return slices.ContainsFunc(fs, func(f domain.Finding) bool { return f.Code == code })
}

func cxrFlashes(intents []runtime.UIIntent) []runtime.FlashIntent {
	var out []runtime.FlashIntent
	for _, in := range intents {
		if f, ok := in.(runtime.FlashIntent); ok && f.IsError {
			out = append(out, f)
		}
	}
	return out
}

// The web lane drains background tasks on goroutines of their own, each one
// calling Handle; a list build runs off the controller lock. Two row checks
// landing at once on an open list must never have one goroutine read the
// findings or the marks while another writes them. Run with -race.
func TestCxr_ListBuildDoesNotShareTheMapsARowCheckWrites(t *testing.T) {
	ctrl, core := newTestControllerAndCore(t)
	ctrl.Apply(app.Action{Kind: app.ActionCommand, Arg: "s3"})
	ids := make([]string, 0, 40)
	for i := range 40 {
		ids = append(ids, fmt.Sprintf("acme-logs-%02d", i))
	}
	rows := rvRows("s3", ids...)
	core.ObserveRows("s3", rows, nil, session.OriginFetch, false)
	ctrl.ApplyResourcesLoaded("s3", rows, nil, false)
	def, ok := rvBrokenWave2(t, "s3")
	if !ok {
		t.Fatal("s3 declares no \"!\" Wave-2 code")
	}
	gen, typeGen := core.Session().EnrichmentGen, core.EnrichmentTypeGen("s3")

	var wg sync.WaitGroup
	for w := range 2 {
		wg.Go(func() {
			for i := range 150 {
				id := ids[(2*i+w)%len(ids)]
				msg := messages.RowEnriched{ResourceType: "s3", ResourceID: id, Gen: gen, TypeGen: typeGen}
				if i%2 == 0 {
					msg.Uninspected, msg.Check = true, awsclient.CheckCap
				} else {
					msg.Findings = map[string][]domain.Finding{id: {rvFinding(def)}}
				}
				ctrl.Handle(msg)
			}
		})
	}
	wg.Wait()
}

// A sweep answers for the rows it was handed. A page appended while it ran
// was never in its input, so the sweep's silence about that page's rows is
// no answer: a row the session already flagged keeps its finding.
func TestCxr_SweepFoldsOnlyTheRowsItWasGiven(t *testing.T) {
	core, _ := cxrDemoCore(t, nil)
	pageOne := cxrBenchRow(t, "s3", fixtures.HealthyBucketName)
	core.ObserveRows("s3", []resource.Resource{pageOne}, &resource.PaginationMeta{IsTruncated: true, NextToken: "page-2"}, session.OriginFetch, false)
	sweep := cxrSweep(t, core, "s3")

	def, ok := rvBrokenWave2(t, "s3")
	if !ok {
		t.Fatal("s3 declares no \"!\" Wave-2 code")
	}
	pageTwo := cxrBenchRow(t, "s3", fixtures.S3BucketPublic)
	runtime.ApplyWave2ToRow(&pageTwo, *resource.FindResourceType("s3"), map[string][]domain.Finding{pageTwo.ID: {rvFinding(def)}}, nil)
	core.ObserveRows("s3", []resource.Resource{pageTwo}, &resource.PaginationMeta{}, session.OriginFetch, true)

	core.HandleEvent(sweep)

	if got := cxrStoredRow(t, core, "s3", pageTwo.ID); !cxrHasCode(got.Findings, def.Code) {
		t.Errorf("%s lost %s to a sweep that was never handed it; findings now %v", pageTwo.ID, def.Code, got.Findings)
	}
	if got := cxrStoredRow(t, core, "s3", pageOne.ID); cxrHasCode(got.Findings, def.Code) {
		t.Errorf("%s carries %s; the sweep answered it clean", pageOne.ID, def.Code)
	}
}

// A page appended to an open list is enriched like the first: the public
// bucket that arrives on page two is flagged once the work its append
// dispatches has run.
func TestCxr_AppendedPageIsEnriched(t *testing.T) {
	core, _ := cxrDemoCore(t, nil)
	pageOne := cxrBenchRow(t, "s3", fixtures.HealthyBucketName)
	pageTwo := cxrBenchRow(t, "s3", fixtures.S3BucketPublic)
	def, ok := rvBrokenWave2(t, "s3")
	if !ok {
		t.Fatal("s3 declares no \"!\" Wave-2 code")
	}
	core.ObserveRows("s3", []resource.Resource{pageOne}, &resource.PaginationMeta{IsTruncated: true, NextToken: "page-2"}, session.OriginFetch, false)
	core.HandleEvent(cxrSweep(t, core, "s3"))

	core.ObserveRows("s3", []resource.Resource{pageTwo}, &resource.PaginationMeta{}, session.OriginFetch, true)
	_, tasks := core.HandleEvent(messages.ResourcesLoaded{
		ResourceType: "s3",
		Resources:    []resource.Resource{pageTwo},
		Pagination:   &resource.PaginationMeta{},
		Append:       true,
		Provenance:   messages.FetchProvenanceCanonicalList,
	})
	for _, task := range tasks {
		if task.Key.Kind != runtime.TaskKindProbeEnrich && task.Key.Kind != runtime.KindEnrichRow {
			continue
		}
		ev, err := core.ExecuteTask(context.Background(), task)
		if err != nil {
			t.Fatalf("%s: %v", task.Key.Kind, err)
		}
		if ev != nil {
			core.HandleEvent(ev)
		}
	}

	if got := cxrStoredRow(t, core, "s3", pageTwo.ID); !cxrHasCode(got.Findings, def.Code) {
		t.Errorf("the public bucket on the appended page carries %v after the append's work ran, want %s", got.Findings, def.Code)
	}
	if got := cxrStoredRow(t, core, "s3", pageOne.ID); cxrHasCode(got.Findings, def.Code) {
		t.Errorf("%s carries %s", pageOne.ID, def.Code)
	}
}

// cxrRegionScenario opens a lambda list read in listRegion ("" for the
// session's) holding two functions whose names the session Region also
// holds, then lands a session sweep that flags one and could not inspect the
// other.
func cxrRegionScenario(t *testing.T, listRegion string) (*app.Controller, catalog.FindingDef) {
	t.Helper()
	ctrl, core := newTestControllerAndCore(t)
	def, ok := rvBrokenWave2(t, "lambda")
	if !ok {
		t.Fatal("lambda declares no \"!\" Wave-2 code")
	}
	ctrl.Apply(app.Action{Kind: app.ActionCommand, Arg: "lambda"})
	if listRegion != "" {
		ctrl.SetListRegion(listRegion)
	}
	ctrl.ApplyResourcesLoaded("lambda", rvRows("lambda", "process", "ingest"), nil, false)
	core.ObserveRows("lambda", rvRows("lambda", "process", "ingest"), &resource.PaginationMeta{}, session.OriginFetch, false)
	ctrl.Handle(messages.EnrichmentChecked{
		ResourceType: "lambda",
		Findings:     map[string][]domain.Finding{"process": {rvFinding(def)}},
		TruncatedIDs: map[string]string{"ingest": "GetFunctionConfiguration"},
		Gen:          core.Session().EnrichmentGen,
		TypeGen:      core.EnrichmentTypeGen("lambda"),
	})
	return ctrl, def
}

func cxrOpenDetail(t *testing.T, ctrl *app.Controller, id string) []string {
	t.Helper()
	body := ctrl.Snapshot().Body.List
	if body == nil {
		t.Fatal("no list body")
	}
	idx := slices.IndexFunc(body.Rows, func(r app.ListRow) bool { return r.ResourceID == id })
	if idx < 0 {
		t.Fatalf("the list shows no row %q", id)
	}
	for range idx {
		ctrl.Apply(app.Action{Kind: app.ActionMoveDown})
	}
	ctrl.Apply(app.Action{Kind: app.ActionSelect})
	return topAttentionEntries(t, ctrl)
}

// The sweep and its marks speak for the session Region. A function of the
// same name listed in another Region is a different resource: its row, its
// title badge and its detail take nothing from the session's answer.
func TestCxr_FindingsAndMarksAreLookedUpByRegion(t *testing.T) {
	for _, tc := range []struct {
		name, region string
		inherits     bool
	}{
		{"session Region", "", true},
		{"another Region", "us-west-2", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl, def := cxrRegionScenario(t, tc.region)
			cells := map[string]string{}
			body := ctrl.Snapshot().Body.List
			if body == nil || body.StatusCol < 0 {
				t.Fatal("no list body with a Status column")
			}
			for _, r := range body.Rows {
				cells[r.ResourceID] = r.Cells[body.StatusCol]
			}
			if got := cells["process"] == def.Phrase; got != tc.inherits {
				t.Errorf("process Status cell = %q; shows the session's %q: %v, want %v", cells["process"], def.Phrase, got, tc.inherits)
			}
			if got := cells["ingest"] == domain.NotInspectedPhrase; got != tc.inherits {
				t.Errorf("ingest Status cell = %q; shows the session's mark: %v, want %v", cells["ingest"], got, tc.inherits)
			}
			title := ctrl.ListFrameTitle()
			if got := strings.Contains(title, " !"); got != tc.inherits {
				t.Errorf("list title %q carries an issue badge: %v, want %v", title, got, tc.inherits)
			}
			entries := strings.Join(cxrOpenDetail(t, ctrl, "ingest"), " | ")
			if got := strings.Contains(strings.ToLower(entries), domain.NotInspectedPhrase); got != tc.inherits {
				t.Errorf("ingest detail Attention %q shows the session's mark: %v, want %v", entries, got, tc.inherits)
			}
		})
	}
}

// cxrECSServices answers ListClusters with two clusters, refuses
// ListServices on the first and lists 60 services on the second.
type cxrECSServices struct{}

const (
	cxrClusterDenied = "arn:aws:ecs:us-east-1:123456789012:cluster/acme-batch"
	cxrClusterOK     = "arn:aws:ecs:us-east-1:123456789012:cluster/acme-web"
)

func (cxrECSServices) ListClusters(context.Context, *ecs.ListClustersInput, ...func(*ecs.Options)) (*ecs.ListClustersOutput, error) {
	return &ecs.ListClustersOutput{ClusterArns: []string{cxrClusterDenied, cxrClusterOK}}, nil
}

func (cxrECSServices) ListServices(_ context.Context, in *ecs.ListServicesInput, _ ...func(*ecs.Options)) (*ecs.ListServicesOutput, error) {
	if aws.ToString(in.Cluster) == cxrClusterDenied {
		return nil, t576Denied("ECS", "ListServices")
	}
	arns := make([]string, 0, 60)
	for i := range 60 {
		arns = append(arns, fmt.Sprintf("arn:aws:ecs:us-east-1:123456789012:service/acme-web/acme-svc-%02d", i))
	}
	return &ecs.ListServicesOutput{ServiceArns: arns}, nil
}

func (cxrECSServices) DescribeServices(_ context.Context, in *ecs.DescribeServicesInput, _ ...func(*ecs.Options)) (*ecs.DescribeServicesOutput, error) {
	out := &ecs.DescribeServicesOutput{}
	for _, arn := range in.Services {
		name := arn[strings.LastIndex(arn, "/")+1:]
		out.Services = append(out.Services, ecstypes.Service{
			ServiceArn:   aws.String(arn),
			ServiceName:  aws.String(name),
			ClusterArn:   in.Cluster,
			Status:       aws.String("ACTIVE"),
			DesiredCount: 2,
			RunningCount: 2,
			LaunchType:   ecstypes.LaunchTypeFargate,
		})
	}
	return out, nil
}

func cxrECSPages(t *testing.T) (resource.FetchResult, error, resource.FetchResult, error) {
	t.Helper()
	api := cxrECSServices{}
	one, err1 := awsclient.FetchECSServicesPage(context.Background(), api, api, api, "")
	if one.Pagination == nil || !one.Pagination.IsTruncated || len(one.Resources) != resource.DefaultPageSize {
		t.Fatalf("precondition: page one holds %d rows with pagination %+v, want a full truncated page", len(one.Resources), one.Pagination)
	}
	two, err2 := awsclient.FetchECSServicesPage(context.Background(), api, api, api, one.Pagination.NextToken)
	if two.Pagination == nil || two.Pagination.IsTruncated || len(two.Resources) != 10 {
		t.Fatalf("precondition: page two holds %d rows with pagination %+v, want the last 10", len(two.Resources), two.Pagination)
	}
	return one, err1, two, err2
}

// A cluster whose services could not be listed leaves its rows out of every
// page the walk returns, the page that stopped mid-cluster included.
func TestCxr_ChildWalkReportsTheSkippedParentAtTheResumeExit(t *testing.T) {
	one, err1, _, _ := cxrECSPages(t)
	if err1 == nil {
		t.Error("page one returned no error for the refused ListServices")
	}
	if !one.Pagination.RowsMissing {
		t.Errorf("page one stopped inside acme-web after acme-batch refused ListServices, and reports RowsMissing=false")
	}
}

// The operator pages through the whole list; the skipped cluster's services
// were on no page, so the count keeps its "+".
func TestCxr_ListTitleKeepsThePlusAfterTheLastPage(t *testing.T) {
	ctrl := newVisibilityListController(t, "ecs-svc")
	one, _, two, _ := cxrECSPages(t)
	ctrl.ApplyResourcesLoaded("ecs-svc", one.Resources, one.Pagination, false)
	ctrl.ApplyResourcesLoaded("ecs-svc", two.Resources, two.Pagination, true)
	if title := ctrl.ListFrameTitle(); !strings.Contains(title, "(60+)") {
		t.Errorf("after the last page the title is %q, want the count 60+", title)
	}
}

// The row store holds the population every page it was given describes: a
// page that missed rows keeps the store's total a lower bound until a
// complete, non-appended load replaces it.
func TestCxr_RowStoreAccumulatesMissingRowsAcrossPages(t *testing.T) {
	store := session.New().RowStore
	rows := rvRows("ecs-svc", "acme-web/acme-svc-00", "acme-web/acme-svc-01")
	store.Observe("ecs-svc", rows[:1], &resource.PaginationMeta{IsTruncated: true, NextToken: "walk", RowsMissing: true}, session.OriginFetch, false)
	store.Observe("ecs-svc", rows[1:], &resource.PaginationMeta{}, session.OriginFetch, true)
	if p := store.Snapshot("ecs-svc").Pagination; p == nil || !p.RowsMissing || !p.LowerBound() {
		t.Errorf("after the last page the stored pagination is %+v, want RowsMissing and a lower bound", p)
	}
	store.Observe("ecs-svc", rows, &resource.PaginationMeta{}, session.OriginFetch, false)
	if p := store.Snapshot("ecs-svc").Pagination; p == nil || p.RowsMissing || p.LowerBound() {
		t.Errorf("after a complete reload the stored pagination is %+v, want exact", p)
	}
}

// cxrS3Denied sweeps the demo's private, unflagged bucket with op refused,
// lands the answer, saves it and boots a second session from the disk.
func cxrS3Denied(t *testing.T, op string) (live runtime.PatchMenu, mark string, onDisk, afterRestart bool) {
	t.Helper()
	core, ctrl := cxrDemoCore(t, func(c *awsclient.ServiceClients) { t576WrapClients(c, &t576Injector{fail: t576DenyOp(op)}) })
	seedFromDisk(ctrl, cxrProfile, cxrRegion)
	row := cxrBenchRow(t, "s3", fixtures.HealthyBucketName)
	core.ObserveRows("s3", []resource.Resource{row}, &resource.PaginationMeta{}, session.OriginFetch, false)
	ev := cxrSweep(t, core, "s3")
	mark = ev.TruncatedIDs[row.ID]
	intents, tasks := core.HandleEvent(ev)
	ctrl.ApplyIntents(intents)
	for _, in := range intents {
		if pm, ok := in.(runtime.PatchMenu); ok && pm.ResourceType == "s3" {
			live = pm
		}
	}
	for _, task := range tasks {
		if task.Key.Kind == runtime.TaskKindSaveCache {
			if _, err := core.ExecuteTask(context.Background(), task); err != nil {
				t.Fatalf("save: %v", err)
			}
		}
	}
	tf, ok := cache.LoadDirForTest(cxrProfile, cxrRegion).Type("s3")
	if !ok {
		t.Fatal("no s3 type file on disk after the sweep")
	}
	_, ctrl2 := newLiveWebStyleController(t, cxrProfile, cxrRegion)
	seedFromDisk(ctrl2, cxrProfile, cxrRegion)
	return live, mark, tf.IssuesTruncated, ctrl2.GetMenuIssueTruncated()["s3"]
}

// A refused GetBucketLogging can hide only the access-logging warning, which
// the badge does not count: the badge stays an exact zero, in this session
// and in the next one. A refused GetBucketPolicyStatus can hide a public
// bucket, so there the zero is a lower bound.
func TestCxr_BadgeLowerBoundFollowsTheMarkedSignalsCodes(t *testing.T) {
	for _, tc := range []struct {
		op    string
		lower bool
	}{
		{"GetBucketLogging", false},
		{"GetBucketPolicyStatus", true},
	} {
		t.Run(tc.op, func(t *testing.T) {
			live, mark, onDisk, restarted := cxrS3Denied(t, tc.op)
			if mark == "" {
				t.Fatalf("precondition: the bucket is not marked after %s was refused", tc.op)
			}
			if live.Issues != 0 || live.Truncated != tc.lower {
				t.Errorf("live badge = (%d, lower bound %v), want (0, %v)", live.Issues, live.Truncated, tc.lower)
			}
			if onDisk != tc.lower {
				t.Errorf("type file IssuesTruncated = %v, want %v", onDisk, tc.lower)
			}
			if restarted != tc.lower {
				t.Errorf("after a restart the menu badge lower bound = %v, want %v", restarted, tc.lower)
			}
		})
	}
}

// cxrEC2ViewConfig is the built-in views with two user columns on ec2, each
// under a key of its own: a nested path and a top-level one, both shown in
// the detail as well.
func cxrEC2ViewConfig() *config.ViewsConfig {
	vc := config.DefaultConfig()
	v := vc.Views["ec2"]
	v.List = append(slices.Clone(v.List),
		config.ListColumn{Title: "Tenancy", Key: "billing_tenancy", Path: "Placement.Tenancy", Width: 10},
		config.ListColumn{Title: "HV", Key: "hv_kind", Path: "Hypervisor", Width: 6},
	)
	v.Detail = append(slices.Clone(v.Detail), config.DetailField{Path: "Placement.Tenancy"}, config.DetailField{Path: "Hypervisor"})
	vc.Views["ec2"] = v
	return vc
}

func cxrDetailValue(t *testing.T, ctrl *app.Controller, row resource.Resource, path string) string {
	t.Helper()
	ctrl.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{
		ID:      runtime.ScreenDetail,
		Context: runtime.ScreenContext{ResourceType: "ec2", ResourceID: row.ID},
	}})
	ctrl.EnsureDetailState(row, "ec2")
	detail := ctrl.Snapshot().Body.Detail
	if detail == nil {
		t.Fatal("no detail body")
	}
	for _, f := range detail.Fields {
		if f.Path == path && f.Key == path {
			return f.Value
		}
	}
	return "<no row>"
}

// A value the screen showed under a user column is saved under that
// column's key, and the detail of the replayed row reads it back from there.
func TestCxr_UserColumnDetailValueSurvivesCacheReplay(t *testing.T) {
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	vc := cxrEC2ViewConfig()
	live := resource.Resource{
		ID:   "i-0acme0000000000a1",
		Name: "acme-billing-01",
		Type: "ec2",
		Fields: map[string]string{
			"instance_id": "i-0acme0000000000a1", "name": "acme-billing-01", "state": "running", "type": "m5.large",
		},
		RawStruct: ec2types.Instance{
			InstanceId:   aws.String("i-0acme0000000000a1"),
			InstanceType: ec2types.InstanceTypeM5Large,
			State:        &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning},
			Placement:    &ec2types.Placement{AvailabilityZone: aws.String("us-east-1a"), Tenancy: ec2types.TenancyDedicated},
			Hypervisor:   ec2types.HypervisorTypeXen,
			Tags:         []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String("acme-billing-01")}},
		},
	}

	core, ctrl := newLiveWebStyleController(t, cxrProfile, cxrRegion)
	ctrl.SetViewConfig(vc)
	if got := cxrDetailValue(t, ctrl, live, "Placement.Tenancy"); got != "dedicated" {
		t.Fatalf("precondition: the live detail shows Placement.Tenancy = %q", got)
	}
	if err := core.SaveTypeRows(
		runtime.SaveTarget{Pair: core.Pair(), Type: "ec2", ExactPopulation: true},
		runtime.SaveContent{Resources: []resource.Resource{live}, Count: 1},
	); err != nil {
		t.Fatalf("save: %v", err)
	}

	core2, ctrl2 := newLiveWebStyleController(t, cxrProfile, cxrRegion)
	ctrl2.SetViewConfig(vc)
	seedFromDisk(ctrl2, cxrProfile, cxrRegion)
	replayed := cxrStoredRow(t, core2, "ec2", live.ID)
	if replayed.RawStruct != nil {
		t.Fatal("precondition: the replayed row carries an SDK struct")
	}
	if replayed.Fields["billing_tenancy"] != "dedicated" || replayed.Fields["hv_kind"] != "xen" {
		t.Fatalf("precondition: the saved row holds billing_tenancy=%q hv_kind=%q", replayed.Fields["billing_tenancy"], replayed.Fields["hv_kind"])
	}
	for path, want := range map[string]string{"Placement.Tenancy": "dedicated", "Hypervisor": "xen"} {
		if got := cxrDetailValue(t, ctrl2, replayed, path); got != want {
			t.Errorf("the replayed detail shows %s = %q, want %q", path, got, want)
		}
	}
}

// An on-demand check whose AWS call was refused tells the operator why, even
// when the row comes back marked. A check that answered says nothing.
func TestCxr_FailedOnDemandCheckShowsItsAWSError(t *testing.T) {
	for _, tc := range []struct {
		name  string
		deny  string
		flash bool
	}{
		{"refused", "GetBucketPolicyStatus", true},
		{"answered", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			core, _ := cxrDemoCore(t, func(c *awsclient.ServiceClients) {
				t576WrapClients(c, &t576Injector{fail: t576DenyOp(tc.deny)})
			})
			row := cxrBenchRow(t, "s3", fixtures.HealthyBucketName)
			core.ObserveRows("s3", []resource.Resource{row}, &resource.PaginationMeta{}, session.OriginFetch, false)
			ev, err := core.ExecuteTask(context.Background(), runtime.TaskRequest{
				Key: runtime.TaskKey{Kind: runtime.KindEnrichRow, Scope: "s3/" + row.ID},
				Payload: runtime.EnrichRowPayload{
					Op:      runtime.DetailOperation{ResourceType: "s3", Resource: row, Clients: core.Session().Clients},
					Gen:     core.Session().EnrichmentGen,
					TypeGen: core.EnrichmentTypeGen("s3"),
				},
			})
			if err != nil {
				t.Fatalf("row check: %v", err)
			}
			msg, ok := ev.(messages.RowEnriched)
			if !ok {
				t.Fatalf("row check returned %T", ev)
			}
			if tc.flash && (msg.Err == nil || !msg.Uninspected) {
				t.Fatalf("precondition: the refused check came back with Err=%v Uninspected=%v", msg.Err, msg.Uninspected)
			}
			intents, _ := core.HandleEvent(msg)
			flashes := cxrFlashes(intents)
			shown := slices.ContainsFunc(flashes, func(f runtime.FlashIntent) bool {
				return strings.Contains(f.Text, "not authorized to perform GetBucketPolicyStatus")
			})
			if shown != tc.flash {
				t.Errorf("error flashes %+v name the refused call: %v, want %v", flashes, shown, tc.flash)
			}
			if !tc.flash && len(flashes) != 0 {
				t.Errorf("an answered check flashed %+v", flashes)
			}
		})
	}
}

const (
	cxrSGInUse  = "sg-0acme00000000in1"
	cxrSGOther  = "sg-0acme0000000oth1"
	cxrLTGood   = "lt-0acme00000000good"
	cxrLTDenied = "lt-0acme0000000denied"
)

// cxrLTEC2 holds no network interface and two launch templates, the second
// of which refuses DescribeLaunchTemplateVersions.
type cxrLTEC2 struct {
	awsclient.EC2API
}

func (cxrLTEC2) DescribeNetworkInterfaces(context.Context, *ec2sdk.DescribeNetworkInterfacesInput, ...func(*ec2sdk.Options)) (*ec2sdk.DescribeNetworkInterfacesOutput, error) {
	return &ec2sdk.DescribeNetworkInterfacesOutput{}, nil
}

func (cxrLTEC2) DescribeLaunchTemplates(context.Context, *ec2sdk.DescribeLaunchTemplatesInput, ...func(*ec2sdk.Options)) (*ec2sdk.DescribeLaunchTemplatesOutput, error) {
	tpl := func(id, name string) ec2types.LaunchTemplate {
		return ec2types.LaunchTemplate{LaunchTemplateId: aws.String(id), LaunchTemplateName: aws.String(name), DefaultVersionNumber: aws.Int64(1), LatestVersionNumber: aws.Int64(1)}
	}
	return &ec2sdk.DescribeLaunchTemplatesOutput{LaunchTemplates: []ec2types.LaunchTemplate{tpl(cxrLTGood, "acme-web-lt"), tpl(cxrLTDenied, "acme-batch-lt")}}, nil
}

func (cxrLTEC2) DescribeLaunchTemplateVersions(_ context.Context, in *ec2sdk.DescribeLaunchTemplateVersionsInput, _ ...func(*ec2sdk.Options)) (*ec2sdk.DescribeLaunchTemplateVersionsOutput, error) {
	if aws.ToString(in.LaunchTemplateId) == cxrLTDenied {
		return nil, t576Denied("EC2", "DescribeLaunchTemplateVersions")
	}
	return &ec2sdk.DescribeLaunchTemplateVersionsOutput{LaunchTemplateVersions: []ec2types.LaunchTemplateVersion{{
		LaunchTemplateId: aws.String(cxrLTGood),
		VersionNumber:    aws.Int64(1),
		DefaultVersion:   aws.Bool(true),
		LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{
			ImageId:          aws.String("ami-0acme000000000001"),
			InstanceType:     ec2types.InstanceTypeM5Large,
			SecurityGroupIds: []string{cxrSGInUse},
		},
	}}}, nil
}

func cxrSGRow(id, name string) resource.Resource {
	return resource.Resource{
		ID:   id,
		Name: name,
		Type: "sg",
		Fields: map[string]string{
			"group_id": id, "group_name": name, "vpc_id": "vpc-0acme00000000001", "description": name,
		},
		RawStruct: ec2types.SecurityGroup{
			GroupId:     aws.String(id),
			GroupName:   aws.String(name),
			VpcId:       aws.String("vpc-0acme00000000001"),
			Description: aws.String(name),
			OwnerId:     aws.String("123456789012"),
		},
	}
}

// The SG usage check reads the launch-template list this session never
// opened. One template's default version is refused: the template that was
// described still proves its security group in use, the group nothing
// references stays marked, and the refusal reaches the result's error.
func TestCxr_DeclaredReadPrefetchKeepsPartialRowsAndTheError(t *testing.T) {
	s := session.New()
	s.Profile, s.Region = cxrProfile, cxrRegion
	core := runtime.New(s, nil)
	clients := demo.NewServiceClients()
	clients.EC2 = cxrLTEC2{EC2API: clients.EC2}
	core.ObserveRows("sg", []resource.Resource{cxrSGRow(cxrSGInUse, "acme-web"), cxrSGRow(cxrSGOther, "acme-orphan")}, &resource.PaginationMeta{}, session.OriginFetch, false)

	r := core.ProbeEnrichment(context.Background(), clients, "sg")

	if check, marked := r.TruncatedIDs[cxrSGInUse]; marked {
		t.Errorf("%s is marked %q; acme-web-lt's default version names it", cxrSGInUse, check)
	}
	if _, marked := r.TruncatedIDs[cxrSGOther]; !marked {
		t.Errorf("%s is not marked; the refused template may reference it", cxrSGOther)
	}
	for _, id := range []string{cxrSGInUse, cxrSGOther} {
		if len(r.Findings[id]) != 0 {
			t.Errorf("%s carries %v", id, r.Findings[id])
		}
	}
	if r.Err == nil || !strings.Contains(r.Err.Error(), "DescribeLaunchTemplateVersions") {
		t.Errorf("result Err = %v, want the refused DescribeLaunchTemplateVersions", r.Err)
	}
}
