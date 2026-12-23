// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Edge cases of the pair-rotation step beyond the rows QA pinned: a switch
// whose connect fails rolls the session back to the old pair, and the screens
// the switch emptied must show that pair's data again; a list scoped to one
// resource of the old pair is dropped while a top-level list beneath it is
// kept; the TUI renderer stack mirrors the controller's after the step.
package unit

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/k2m30/a9s/v3/core/app"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
)

// rotFailSwitch selects profile and answers its connect with a failure.
func rotFailSwitch(t *testing.T, core *runtime.Core, ctrl *app.Controller, profile string) {
	t.Helper()
	_, tasks := ctrl.Apply(app.Action{Kind: app.ActionSelectProfile, Arg: profile})
	rotDrain(ctrl, tasks)
	_, tasks = ctrl.Handle(messages.ClientsReady{Err: errors.New("no such profile"), Gen: core.ConnectGen()})
	rotDrain(ctrl, tasks)
}

func TestTrotateProbe_FailedSwitchRereadsOldPair(t *testing.T) {
	t.Run("costs", func(t *testing.T) {
		t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
		core, ctrl := rotHeadless(t, rotProfileA, rotRegion1, rotClientsA(), false)
		rotOpenCostsAndDrill(t, ctrl)

		rotFailSwitch(t, core, ctrl, rotProfileB)

		if got := core.Profile(); got != rotProfileA {
			t.Fatalf("precondition: after the failed connect the session is on %q, want the rollback to %q", got, rotProfileA)
		}
		vs := ctrl.Snapshot()
		if labels := rotCostLabels(vs); !rotHasLabel(labels, rotLabelA) {
			t.Errorf("after the rollback the costs grid rows are %v, want %s's %q again", labels, rotProfileA, rotLabelA)
		}
		if vs.Body.Costs != nil && vs.Body.Costs.Loading {
			t.Error("after the rollback the costs screen is still loading")
		}
		if cacheB := rotReadCache(t, rotProfileB); cacheB != "" {
			t.Errorf("a switch that never connected wrote %s's costs cache: %q", rotProfileB, cacheB)
		}
	})

	t.Run("list beneath help", func(t *testing.T) {
		t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
		core, ctrl := rotHeadless(t, rotProfileA, rotRegion1, rotClientsA(), true)
		oldIDs := rotOpenEC2List(t, ctrl)
		rotApply(ctrl, app.Action{Kind: app.ActionOpenHelp})

		rotFailSwitch(t, core, ctrl, rotProfileB)
		rotApply(ctrl, app.Action{Kind: app.ActionBack})

		got := rotListIDs(t, ctrl)
		if !slices.Equal(got, oldIDs) {
			t.Errorf("after the rollback the ec2 list holds %d rows, want the old pair's %d re-read", len(got), len(oldIDs))
		}
	})
}

func TestTrotateProbe_ScopedListDroppedTopLevelKept(t *testing.T) {
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	core, ctrl := rotHeadless(t, rotProfileA, rotRegion1, rotClientsA(), true)
	rotOpenEC2List(t, ctrl)
	ctrl.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{ID: runtime.ScreenResourceList, Context: runtime.ScreenContext{ResourceType: "s3"}}})
	ctrl.EnsureListState()
	ctrl.PatchListEscPops(true)
	ctrl.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{ID: runtime.ScreenHelp}})

	rotSwitchProfile(t, core, ctrl, rotProfileB, rotClientsOther(rotServiceB, rotInstanceB, "rot-b-web"))

	want := []runtime.ScreenID{runtime.ScreenMenu, runtime.ScreenResourceList, runtime.ScreenHelp}
	if got := ctrl.ScreenIDs(); !slices.Equal(got, want) {
		t.Fatalf("after the switch the stack is %v, want %v (the drill scoped to an old-pair resource dropped, the ec2 list kept)", got, want)
	}
	rotApply(ctrl, app.Action{Kind: app.ActionBack})
	rotAssertListRows(t, ctrl, []string{rotInstanceB}, nil)
}

func TestTrotateProbe_TUIStackMirrorsControllerAfterSwitch(t *testing.T) {
	m := newRootSizedModel(t)
	m, _ = rootApplyMsg(m, messages.Navigate{Target: messages.TargetResourceList, ResourceType: "ec2"})
	res := &resource.Resource{ID: "i-trotateprobe1", Name: "trotate-probe", Type: "ec2", Fields: map[string]string{"instance_id": "i-trotateprobe1"}}
	m, _ = rootApplyMsg(m, messages.Navigate{Target: messages.TargetDetail, Resource: res, ResourceType: "ec2"})
	m, _ = rootApplyMsg(m, messages.Navigate{Target: messages.TargetYAML, Resource: res, ResourceType: "ec2"})
	m, _ = rootApplyMsg(m, messages.Navigate{Target: messages.TargetHelp})
	assertStackInSync(t, m, "before the switch")

	m, _ = rootApplyMsg(m, messages.ProfileSelected{Profile: "other-profile"})
	assertStackInSync(t, m, "after the switch")

	m, _ = rootApplyMsg(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	assertStackInSync(t, m, "after Esc from help")
	plain := stripANSI(rootViewContent(m))
	if strings.Contains(plain, "i-trotateprobe1") || strings.Contains(plain, "trotate-probe") {
		t.Errorf("after the switch, Esc from help shows the old pair's resource:\n%s", plain)
	}
	if !strings.Contains(stackSyncFirstNonEmptyContaining(plain, "┌"), "ec2") {
		t.Errorf("after the switch, Esc from help lands on %q, want the ec2 list", stackSyncFirstNonEmptyContaining(plain, "┌"))
	}
}
