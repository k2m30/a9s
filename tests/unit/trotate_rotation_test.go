// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// A profile or region switch changes which AWS account and Region every
// later read answers for: the session's clients are rebuilt for the new pair
// (core/aws.NewAWSSessionContext loads the named profile's credentials and
// Region). Data a screen read under the old pair is therefore not data of the
// new one, and the operator must not see it, on any screen on the stack,
// after the switch.
//
// Cost Explorer is the exception on Region only: its one endpoint
// (https://ce.us-east-1.amazonaws.com, AWS Billing and Cost Management API
// reference, "Welcome") serves the whole account whatever Region the session
// is in, so a Region switch may serve the same profile's cost data again; a
// profile switch may not.
//
// These tests drive the headless controller (the lane the web host runs):
// Apply(ActionSelectProfile/ActionSelectRegion), then the new pair's
// ClientsReady, with every follow-up task drained against the session's own
// clients. The connect task itself is not executed (it would load the real
// shared config); the test answers it with the new pair's clients.
package unit

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
	cetypes "github.com/aws/aws-sdk-go-v2/service/costexplorer/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/costs"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
)

const (
	rotProfileA = "example-readonly"
	rotProfileB = "example-readonly-b"
	rotRegion1  = "us-east-1"
	rotRegion2  = "eu-west-1"

	// Cost Explorer SERVICE values (the grid strips the "Amazon " prefix).
	rotServiceA = "Amazon Lightsail"
	rotServiceB = "Amazon Kendra"
	rotLabelA   = "Lightsail"
	rotLabelB   = "Kendra"

	rotInstanceB    = "i-0b0b0b0b0b0b0b0b1"
	rotInstanceEUW1 = "i-0c0c0c0c0c0c0c0c1"
)

// rotCE answers Cost Explorer for one account: one group per period of the
// requested TimePeriod at the requested granularity, keyed by the requested
// GroupBy dimension, with every requested metric filled. GetCostAndUsage
// returns ResultsByTime per period and Groups per GroupBy key
// (GetCostAndUsage API reference).
type rotCE struct {
	service string
	mu      sync.Mutex
	calls   int
}

func (f *rotCE) results(tp *cetypes.DateInterval, gran cetypes.Granularity, groupBy []cetypes.GroupDefinition, metrics []string) []cetypes.ResultByTime {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	start, err1 := time.Parse("2006-01-02", aws.ToString(tp.Start))
	end, err2 := time.Parse("2006-01-02", aws.ToString(tp.End))
	if err1 != nil || err2 != nil {
		return nil
	}
	keys := make([]string, 0, len(groupBy))
	for _, g := range groupBy {
		switch aws.ToString(g.Key) {
		case "SERVICE":
			keys = append(keys, f.service)
		case "REGION":
			keys = append(keys, rotRegion1)
		default:
			keys = append(keys, f.service+"-"+aws.ToString(g.Key))
		}
	}
	var out []cetypes.ResultByTime
	for p := start; p.Before(end); {
		next := p.AddDate(0, 0, 1)
		if gran == cetypes.GranularityMonthly {
			next = p.AddDate(0, 1, 0)
		}
		ms := make(map[string]cetypes.MetricValue, len(metrics))
		for _, m := range metrics {
			ms[m] = cetypes.MetricValue{Amount: aws.String("321.5"), Unit: aws.String("USD")}
		}
		out = append(out, cetypes.ResultByTime{
			TimePeriod: &cetypes.DateInterval{Start: aws.String(p.Format("2006-01-02")), End: aws.String(next.Format("2006-01-02"))},
			Groups:     []cetypes.Group{{Keys: keys, Metrics: ms}},
			Total:      map[string]cetypes.MetricValue{},
		})
		p = next
	}
	return out
}

func (f *rotCE) GetCostAndUsage(_ context.Context, in *costexplorer.GetCostAndUsageInput, _ ...func(*costexplorer.Options)) (*costexplorer.GetCostAndUsageOutput, error) {
	return &costexplorer.GetCostAndUsageOutput{ResultsByTime: f.results(in.TimePeriod, in.Granularity, in.GroupBy, in.Metrics)}, nil
}

func (f *rotCE) GetCostAndUsageWithResources(_ context.Context, in *costexplorer.GetCostAndUsageWithResourcesInput, _ ...func(*costexplorer.Options)) (*costexplorer.GetCostAndUsageWithResourcesOutput, error) {
	return &costexplorer.GetCostAndUsageWithResourcesOutput{ResultsByTime: f.results(in.TimePeriod, in.Granularity, in.GroupBy, in.Metrics)}, nil
}

func (f *rotCE) GetAnomalies(context.Context, *costexplorer.GetAnomaliesInput, ...func(*costexplorer.Options)) (*costexplorer.GetAnomaliesOutput, error) {
	return &costexplorer.GetAnomaliesOutput{}, nil
}

func (f *rotCE) GetDimensionValues(context.Context, *costexplorer.GetDimensionValuesInput, ...func(*costexplorer.Options)) (*costexplorer.GetDimensionValuesOutput, error) {
	return &costexplorer.GetDimensionValuesOutput{}, nil
}

// rotEC2 is another account's (or Region's) EC2: DescribeInstances returns
// only its own instance, honouring InstanceIds; every other call is the demo
// fake's.
type rotEC2 struct {
	awsclient.EC2API
	id, name string
}

func (f *rotEC2) DescribeInstances(_ context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	if len(in.InstanceIds) > 0 && !slices.Contains(in.InstanceIds, f.id) {
		return &ec2.DescribeInstancesOutput{}, nil
	}
	return &ec2.DescribeInstancesOutput{Reservations: []ec2types.Reservation{{
		ReservationId: aws.String("r-0b0b0b0b0b0b0b0b1"),
		OwnerId:       aws.String("123456789012"),
		Instances: []ec2types.Instance{{
			InstanceId:   aws.String(f.id),
			InstanceType: ec2types.InstanceTypeT3Micro,
			State:        &ec2types.InstanceState{Code: aws.Int32(16), Name: ec2types.InstanceStateNameRunning},
			Tags:         []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String(f.name)}},
		}},
	}}}, nil
}

// rotClientsA is the starting pair: the demo account, with Cost Explorer
// answering rotServiceA.
func rotClientsA() *awsclient.ServiceClients {
	c := demo.NewServiceClients()
	c.CostExplorer = &rotCE{service: rotServiceA}
	return c
}

// rotClientsOther is a different pair: its own EC2 instance and, for another
// profile, its own Cost Explorer account.
func rotClientsOther(ceService, instanceID, instanceName string) *awsclient.ServiceClients {
	c := demo.NewServiceClients()
	c.CostExplorer = &rotCE{service: ceService}
	c.EC2 = &rotEC2{EC2API: c.EC2, id: instanceID, name: instanceName}
	return c
}

// rotHeadless boots a headless controller on (profile, region) connected
// with clients, the way the web host does.
func rotHeadless(t *testing.T, profile, region string, clients *awsclient.ServiceClients, noCache bool) (*runtime.Core, *app.Controller) {
	t.Helper()
	core := runtime.Bootstrap(profile, region, resource.AllResourceTypes())
	core.SetNoCache(noCache)
	ctrl := newBlessedController(t, core)
	ctrl.SetUIMode("web")
	_, tasks := ctrl.Handle(messages.ClientsReady{Clients: clients, Region: region, Gen: core.ConnectGen()})
	rotDrain(ctrl, tasks)
	return core, ctrl
}

// rotDrain runs tasks to completion; a connect task is answered by the test,
// never executed.
func rotDrain(ctrl *app.Controller, tasks []runtime.TaskRequest) {
	tasks = slices.DeleteFunc(slices.Clone(tasks), func(tr runtime.TaskRequest) bool {
		return tr.Key.Kind == runtime.TaskKindConnect
	})
	app.DrainSync(ctrl, tasks)
}

func rotApply(ctrl *app.Controller, a app.Action) {
	_, tasks := ctrl.Apply(a)
	rotDrain(ctrl, tasks)
}

// rotSwitchProfile selects profile and lets it connect with clients.
func rotSwitchProfile(t *testing.T, core *runtime.Core, ctrl *app.Controller, profile string, clients *awsclient.ServiceClients) {
	t.Helper()
	_, tasks := ctrl.Apply(app.Action{Kind: app.ActionSelectProfile, Arg: profile})
	if !slices.ContainsFunc(tasks, func(tr runtime.TaskRequest) bool { return tr.Key.Kind == runtime.TaskKindConnect }) {
		t.Fatalf("precondition: selecting profile %q dispatched no connect task", profile)
	}
	rotDrain(ctrl, tasks)
	_, tasks = ctrl.Handle(messages.ClientsReady{Clients: clients, Region: rotRegion1, Gen: core.ConnectGen()})
	rotDrain(ctrl, tasks)
}

// rotSwitchRegion selects region and lets it connect with clients.
func rotSwitchRegion(t *testing.T, core *runtime.Core, ctrl *app.Controller, region string, clients *awsclient.ServiceClients) {
	t.Helper()
	_, tasks := ctrl.Apply(app.Action{Kind: app.ActionSelectRegion, Arg: region})
	if !slices.ContainsFunc(tasks, func(tr runtime.TaskRequest) bool { return tr.Key.Kind == runtime.TaskKindConnect }) {
		t.Fatalf("precondition: selecting region %q dispatched no connect task", region)
	}
	rotDrain(ctrl, tasks)
	_, tasks = ctrl.Handle(messages.ClientsReady{Clients: clients, Region: region, Gen: core.ConnectGen()})
	rotDrain(ctrl, tasks)
}

func rotCostLabels(vs app.ViewState) []string {
	if vs.Body.Costs == nil {
		return nil
	}
	var out []string
	for _, r := range vs.Body.Costs.Rows {
		out = append(out, r.Label)
	}
	return out
}

func rotHasLabel(labels []string, want string) bool {
	return slices.ContainsFunc(labels, func(l string) bool { return strings.Contains(l, want) })
}

// rotOpenCostsAndDrill opens Cost Explorer on the starting pair, checks it
// shows the starting account's service, and drills the newest SERVICE cell
// one level down, so a switch finds the screen off its root frame.
func rotOpenCostsAndDrill(t *testing.T, ctrl *app.Controller) {
	t.Helper()
	rotApply(ctrl, app.Action{Kind: app.ActionCommand, Arg: "costs"})
	vs := ctrl.Snapshot()
	if vs.Body.Costs == nil {
		t.Fatalf("precondition: :costs opened %q, not the Cost Explorer screen", vs.Body.Kind)
	}
	if labels := rotCostLabels(vs); !rotHasLabel(labels, rotLabelA) {
		t.Fatalf("precondition: the costs grid on %s shows rows %v, want %q", rotProfileA, labels, rotLabelA)
	}
	m2MoveHeadlessCursorToNewestColumn(ctrl)
	rotApply(ctrl, app.Action{Kind: app.ActionSelect})
	if got := len(ctrl.GetCostsDrillStack()); got != 2 {
		t.Fatalf("precondition: drilling the newest SERVICE cell left %d drill frames, want 2", got)
	}
}

// rotAssertCostsOnB checks the costs screen on top shows profile B's numbers
// at the root drill frame and nothing of profile A's.
func rotAssertCostsOnB(t *testing.T, ctrl *app.Controller) {
	t.Helper()
	vs := ctrl.Snapshot()
	if vs.Body.Costs == nil {
		t.Fatalf("after the switch the top screen is %q (stack %v), want the Cost Explorer screen", vs.Body.Kind, ctrl.ScreenIDs())
	}
	labels := rotCostLabels(vs)
	if rotHasLabel(labels, rotLabelA) {
		t.Errorf("after switching to %s the costs grid still shows %s's row %q (rows %v): the screen kept the old profile's numbers",
			rotProfileB, rotProfileA, rotLabelA, labels)
	}
	if !rotHasLabel(labels, rotLabelB) {
		t.Errorf("after switching to %s the costs grid rows are %v, want %s's row %q", rotProfileB, labels, rotProfileB, rotLabelB)
	}
	if got := len(ctrl.GetCostsDrillStack()); got != 1 {
		t.Errorf("after the switch the costs screen has %d drill frames, want 1 (the root frame)", got)
	}
	if len(vs.Body.Costs.Breadcrumb) != 0 {
		t.Errorf("after the switch the costs breadcrumb is %v, want none (the root frame)", vs.Body.Costs.Breadcrumb)
	}
}

func rotReadCache(t *testing.T, profile string) string {
	t.Helper()
	path := costs.CachePath(profile)
	if path == "" {
		t.Fatalf("costs.CachePath(%q) is empty: A9S_CONFIG_FOLDER not set", profile)
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(raw)
}

// Row 1, headless/web lane: the owner's reported bug.
func TestRotation_Row1_CostsShowsNewProfileAtRoot_Headless(t *testing.T) {
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	core, ctrl := rotHeadless(t, rotProfileA, rotRegion1, rotClientsA(), false)
	rotOpenCostsAndDrill(t, ctrl)
	if cacheA := rotReadCache(t, rotProfileA); !strings.Contains(cacheA, rotServiceA) {
		t.Fatalf("precondition: %s's costs cache does not hold its own fetch (%q)", rotProfileA, rotServiceA)
	}

	rotSwitchProfile(t, core, ctrl, rotProfileB, rotClientsOther(rotServiceB, rotInstanceB, "rot-b-web"))

	rotAssertCostsOnB(t, ctrl)

	cacheB := rotReadCache(t, rotProfileB)
	if strings.Contains(cacheB, rotServiceA) {
		t.Errorf("%s's costs cache file holds %s's service %q: the old profile's store was written to the new profile's cache",
			rotProfileB, rotProfileA, rotServiceA)
	}
	if !strings.Contains(cacheB, rotServiceB) {
		t.Errorf("%s's costs cache file does not hold its own fetch (%q): the new profile's numbers were merged into another profile's store",
			rotProfileB, rotServiceB)
	}
	if cacheA := rotReadCache(t, rotProfileA); strings.Contains(cacheA, rotServiceB) {
		t.Errorf("%s's costs cache file holds %s's service %q: the new profile's fetch was saved under the old profile",
			rotProfileA, rotProfileB, rotServiceB)
	}
}

// Row 2, headless/web lane: the costs screen sits beneath an overlay at the
// switch. The overlay is kept; returning to the costs screen shows B's.
func TestRotation_Row2_CostsBeneathOverlay_Headless(t *testing.T) {
	for _, overlay := range []struct {
		name   string
		action app.ActionKind
		id     runtime.ScreenID
	}{
		{"help", app.ActionOpenHelp, runtime.ScreenHelp},
		{"identity", app.ActionOpenIdentity, runtime.ScreenIdentity},
	} {
		t.Run(overlay.name, func(t *testing.T) {
			t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
			core, ctrl := rotHeadless(t, rotProfileA, rotRegion1, rotClientsA(), false)
			rotOpenCostsAndDrill(t, ctrl)
			rotApply(ctrl, app.Action{Kind: overlay.action})
			if ids := ctrl.ScreenIDs(); ids[len(ids)-1] != overlay.id {
				t.Fatalf("precondition: stack %v, want %s on top", ids, overlay.id)
			}

			rotSwitchProfile(t, core, ctrl, rotProfileB, rotClientsOther(rotServiceB, rotInstanceB, "rot-b-web"))

			ids := ctrl.ScreenIDs()
			if ids[len(ids)-1] != overlay.id {
				t.Fatalf("after the switch the stack is %v, want the %s overlay still on top (it holds no pair data)", ids, overlay.id)
			}
			rotApply(ctrl, app.Action{Kind: app.ActionBack})
			rotAssertCostsOnB(t, ctrl)
		})
	}
}

// rotListIDs is the resource list on top: its type and every row's ID.
func rotListIDs(t *testing.T, ctrl *app.Controller) []string {
	t.Helper()
	var ids []string
	for _, r := range ctrl.GetListAllResources() {
		ids = append(ids, r.ID)
	}
	return ids
}

func rotOpenEC2List(t *testing.T, ctrl *app.Controller) []string {
	t.Helper()
	rotApply(ctrl, app.Action{Kind: app.ActionCommand, Arg: "ec2"})
	ids := rotListIDs(t, ctrl)
	if len(ids) == 0 || slices.Contains(ids, rotInstanceB) {
		t.Fatalf("precondition: the ec2 list on the starting pair holds %v, want the demo instances", ids)
	}
	return ids
}

// rotAssertListRows checks the top screen is a resource list whose rows are
// exactly want, and none of old.
func rotAssertListRows(t *testing.T, ctrl *app.Controller, want []string, old []string) {
	t.Helper()
	ids := ctrl.ScreenIDs()
	if top := ids[len(ids)-1]; top != runtime.ScreenResourceList {
		t.Fatalf("top screen is %s (stack %v), want the resource list", top, ids)
	}
	got := rotListIDs(t, ctrl)
	for _, id := range got {
		if slices.Contains(old, id) {
			t.Errorf("the ec2 list after the switch shows %s, a row read under the old pair (rows %v)", id, got)
			break
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("the ec2 list after the switch holds %v, want %v (re-read under the new pair)", got, want)
	}
}

// Row 3, headless/web lane: a resource list beneath another screen at the
// switch is re-read under the new pair by the time the operator is back on it.
func TestRotation_Row3_ListBeneathTopRereads_Headless(t *testing.T) {
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	core, ctrl := rotHeadless(t, rotProfileA, rotRegion1, rotClientsA(), true)
	oldIDs := rotOpenEC2List(t, ctrl)
	rotApply(ctrl, app.Action{Kind: app.ActionOpenHelp})

	rotSwitchProfile(t, core, ctrl, rotProfileB, rotClientsOther(rotServiceB, rotInstanceB, "rot-b-web"))
	rotApply(ctrl, app.Action{Kind: app.ActionBack})

	rotAssertListRows(t, ctrl, []string{rotInstanceB}, oldIDs)
}

// rotDroppedKinds are the screens that show one resource read under a pair.
var rotDroppedKinds = []runtime.ScreenID{
	runtime.ScreenDetail, runtime.ScreenYAML, runtime.ScreenJSON, runtime.ScreenChildList, runtime.ScreenReveal,
}

func rotAssertNoResourceScreens(t *testing.T, ctrl *app.Controller) {
	t.Helper()
	ids := ctrl.ScreenIDs()
	for _, id := range ids {
		if slices.Contains(rotDroppedKinds, id) {
			t.Errorf("after the switch the stack is %v: a %s screen of a resource read under the old pair is still on it", ids, id)
		}
	}
}

// Row 4, headless/web lane: detail, YAML, JSON, child list and reveal screens
// of a resource read under the old pair are dropped; the operator lands on the
// nearest screen that re-reads.
func TestRotation_Row4_ResourceScreensDropped_Headless(t *testing.T) {
	ec2Cases := []struct {
		name  string
		steps []app.Action
		want  runtime.ScreenID
	}{
		{"detail", []app.Action{{Kind: app.ActionOpenDetail}}, runtime.ScreenDetail},
		{"yaml from detail", []app.Action{{Kind: app.ActionOpenDetail}, {Kind: app.ActionOpenYAML}}, runtime.ScreenYAML},
		{"json from list", []app.Action{{Kind: app.ActionOpenJSON}}, runtime.ScreenJSON},
	}
	for _, tc := range ec2Cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
			core, ctrl := rotHeadless(t, rotProfileA, rotRegion1, rotClientsA(), true)
			oldIDs := rotOpenEC2List(t, ctrl)
			for _, a := range tc.steps {
				rotApply(ctrl, a)
			}
			if ids := ctrl.ScreenIDs(); ids[len(ids)-1] != tc.want {
				t.Fatalf("precondition: stack %v, want %s on top", ids, tc.want)
			}

			rotSwitchProfile(t, core, ctrl, rotProfileB, rotClientsOther(rotServiceB, rotInstanceB, "rot-b-web"))

			rotAssertNoResourceScreens(t, ctrl)
			rotAssertListRows(t, ctrl, []string{rotInstanceB}, oldIDs)
		})
	}

	t.Run("child list", func(t *testing.T) {
		t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
		core, ctrl := rotHeadless(t, rotProfileA, rotRegion1, rotClientsA(), true)
		rotApply(ctrl, app.Action{Kind: app.ActionCommand, Arg: "s3"})
		rotApply(ctrl, app.Action{Kind: app.ActionChildView, Arg: "enter"})
		if ids := ctrl.ScreenIDs(); ids[len(ids)-1] != runtime.ScreenChildList {
			t.Fatalf("precondition: stack %v, want the bucket's object listing on top", ids)
		}

		rotSwitchProfile(t, core, ctrl, rotProfileB, rotClientsOther(rotServiceB, rotInstanceB, "rot-b-web"))

		rotAssertNoResourceScreens(t, ctrl)
		if ids := ctrl.ScreenIDs(); !slices.Equal(ids, []runtime.ScreenID{runtime.ScreenMenu, runtime.ScreenResourceList}) {
			t.Errorf("after the switch the stack is %v, want [menu resource-list] (the bucket list, re-read)", ids)
		}
	})

	t.Run("reveal", func(t *testing.T) {
		t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
		core, ctrl := rotHeadless(t, rotProfileA, rotRegion1, rotClientsA(), true)
		rotApply(ctrl, app.Action{Kind: app.ActionCommand, Arg: "secrets"})
		rotApply(ctrl, app.Action{Kind: app.ActionReveal})
		if ids := ctrl.ScreenIDs(); ids[len(ids)-1] != runtime.ScreenReveal {
			t.Fatalf("precondition: stack %v, want the revealed secret on top", ids)
		}

		rotSwitchProfile(t, core, ctrl, rotProfileB, rotClientsOther(rotServiceB, rotInstanceB, "rot-b-web"))

		rotAssertNoResourceScreens(t, ctrl)
		if ids := ctrl.ScreenIDs(); !slices.Equal(ids, []runtime.ScreenID{runtime.ScreenMenu, runtime.ScreenResourceList}) {
			t.Errorf("after the switch the stack is %v, want [menu resource-list] (the secrets list, re-read)", ids)
		}
	})
}

// Row 5, headless/web lane: rows 1-4 for a Region switch. Cost Explorer is
// account-wide, so the same profile's numbers are correct after it; the screen
// still returns to its root frame.
func TestRotation_Row5_RegionSwitch_Headless(t *testing.T) {
	euw1 := func() *awsclient.ServiceClients { return rotClientsOther(rotServiceA, rotInstanceEUW1, "rot-a-euw1") }

	t.Run("costs", func(t *testing.T) {
		t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
		core, ctrl := rotHeadless(t, rotProfileA, rotRegion1, rotClientsA(), false)
		rotOpenCostsAndDrill(t, ctrl)

		rotSwitchRegion(t, core, ctrl, rotRegion2, euw1())

		vs := ctrl.Snapshot()
		if vs.Body.Costs == nil {
			t.Fatalf("after the Region switch the top screen is %q (stack %v), want the Cost Explorer screen", vs.Body.Kind, ctrl.ScreenIDs())
		}
		if got := len(ctrl.GetCostsDrillStack()); got != 1 {
			t.Errorf("after the Region switch the costs screen has %d drill frames, want 1 (the root frame)", got)
		}
		if labels := rotCostLabels(vs); !rotHasLabel(labels, rotLabelA) {
			t.Errorf("after the Region switch the costs grid rows are %v, want the same account's %q (Cost Explorer is account-wide)", labels, rotLabelA)
		}
	})

	t.Run("list beneath help", func(t *testing.T) {
		t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
		core, ctrl := rotHeadless(t, rotProfileA, rotRegion1, rotClientsA(), true)
		oldIDs := rotOpenEC2List(t, ctrl)
		rotApply(ctrl, app.Action{Kind: app.ActionOpenHelp})

		rotSwitchRegion(t, core, ctrl, rotRegion2, euw1())
		rotApply(ctrl, app.Action{Kind: app.ActionBack})

		rotAssertListRows(t, ctrl, []string{rotInstanceEUW1}, oldIDs)
	})

	t.Run("detail", func(t *testing.T) {
		t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
		core, ctrl := rotHeadless(t, rotProfileA, rotRegion1, rotClientsA(), true)
		oldIDs := rotOpenEC2List(t, ctrl)
		rotApply(ctrl, app.Action{Kind: app.ActionOpenDetail})

		rotSwitchRegion(t, core, ctrl, rotRegion2, euw1())

		rotAssertNoResourceScreens(t, ctrl)
		rotAssertListRows(t, ctrl, []string{rotInstanceEUW1}, oldIDs)
	})
}

// rotRule is what a pair rotation does to one screen kind.
type rotRule string

const (
	rotKeep   rotRule = "keep"   // holds no pair data
	rotDrop   rotRule = "drop"   // shows one resource read under the old pair
	rotReread rotRule = "reread" // re-reads under the new pair
)

// rotRules is the expected rotation rule of every runtime.ScreenID.
var rotRules = map[runtime.ScreenID]rotRule{
	runtime.ScreenMenu:            rotKeep,
	runtime.ScreenHelp:            rotKeep,
	runtime.ScreenTheme:           rotKeep,
	runtime.ScreenRegion:          rotKeep,
	runtime.ScreenProfileSelector: rotKeep,
	runtime.ScreenErrorLog:        rotKeep,
	runtime.ScreenIdentity:        rotKeep,
	runtime.ScreenDetail:          rotDrop,
	runtime.ScreenYAML:            rotDrop,
	runtime.ScreenJSON:            rotDrop,
	runtime.ScreenChildList:       rotDrop,
	runtime.ScreenReveal:          rotDrop,
	runtime.ScreenResourceList:    rotReread,
	runtime.ScreenCosts:           rotReread,
}

// rotDeclaredScreenIDs reads every constant of type ScreenID declared in
// core/runtime, so a screen kind added later is in the guard without an edit
// here.
func rotDeclaredScreenIDs(t *testing.T) map[string]string {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, "../../core/runtime", func(fi os.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatalf("parsing core/runtime: %v", err)
	}
	out := map[string]string{}
	for _, pkg := range pkgs {
		for _, f := range pkg.Files {
			for _, decl := range f.Decls {
				gd, ok := decl.(*ast.GenDecl)
				if !ok || gd.Tok != token.CONST {
					continue
				}
				for _, spec := range gd.Specs {
					vs := spec.(*ast.ValueSpec)
					if id, ok := vs.Type.(*ast.Ident); !ok || id.Name != "ScreenID" {
						continue
					}
					for i, name := range vs.Names {
						lit, ok := vs.Values[i].(*ast.BasicLit)
						if !ok {
							t.Fatalf("ScreenID %s is not a string literal", name.Name)
						}
						out[name.Name] = strings.Trim(lit.Value, `"`)
					}
				}
			}
		}
	}
	if len(out) == 0 {
		t.Fatal("found no ScreenID constants in core/runtime")
	}
	return out
}

// TestRotation_EveryScreenKindHasARule is the guard: every runtime.ScreenID
// has a rotation rule, and a profile switch applies it to a screen of that
// kind sitting beneath the top of the stack.
func TestRotation_EveryScreenKindHasARule(t *testing.T) {
	declared := rotDeclaredScreenIDs(t)
	for name, value := range declared {
		id := runtime.ScreenID(value)
		rule, ok := rotRules[id]
		if !ok {
			t.Errorf("runtime.%s (%q) has no rotation rule: decide keep, drop or re-read for it on a profile/region switch", name, value)
			continue
		}
		t.Run(value, func(t *testing.T) {
			t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
			core, ctrl := rotHeadless(t, rotProfileA, rotRegion1, rotClientsA(), true)
			if id != runtime.ScreenMenu {
				ctrl.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{ID: id, Context: runtime.ScreenContext{ResourceType: "ec2", ResourceID: "i-0a0a0a0a0a0a0a0a1"}}})
			}
			if id != runtime.ScreenHelp {
				ctrl.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{ID: runtime.ScreenHelp}})
			}
			if got := ctrl.ScreenIDs(); !slices.Contains(got, id) {
				t.Fatalf("precondition: stack %v does not hold %s", got, id)
			}

			rotSwitchProfile(t, core, ctrl, rotProfileB, rotClientsOther(rotServiceB, rotInstanceB, "rot-b-web"))

			got := ctrl.ScreenIDs()
			present := slices.Contains(got, id)
			switch rule {
			case rotKeep, rotReread:
				if !present {
					t.Errorf("after the switch the stack is %v: the %s screen (rule %s) was removed", got, id, rule)
				}
			case rotDrop:
				if present {
					t.Errorf("after the switch the stack is %v: the %s screen (rule drop) shows a resource read under the old pair and is still on it", got, id)
				}
			}
			if got[0] != runtime.ScreenMenu {
				t.Errorf("after the switch the stack is %v, want the menu at its root", got)
			}
		})
	}
	for id := range rotRules {
		found := false
		for _, v := range declared {
			if runtime.ScreenID(v) == id {
				found = true
			}
		}
		if !found {
			t.Errorf("rotRules names %q, which is no longer a declared ScreenID", id)
		}
	}
}
