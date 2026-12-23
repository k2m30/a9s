// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// What a read or a message may say about a pair, a grid and a screen that are
// not its own.
package unit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/k2m30/a9s/v3/core/app"
	"github.com/k2m30/a9s/v3/core/costs"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// A cache load resolves its profile's default Region and then finds the
// session on another profile, whose own Region the connect resolves.
func TestResolvePair_RegionOfAnotherProfileIsNotTaken(t *testing.T) {
	s := session.New()
	s.SetProfileRegion(rotProfileB, "")
	s.ResolvePair(rotProfileA, rotRegion2)
	if p, r := s.CurrentPair(); p != rotProfileB || r != "" {
		t.Errorf("the session is on %q %q, want %q with no Region yet", p, r, rotProfileB)
	}
	s.ResolvePair(rotProfileB, rotRegion1)
	if p, r := s.CurrentPair(); p != rotProfileB || r != rotRegion1 {
		t.Errorf("the session is on %q %q, want %q %q", p, r, rotProfileB, rotRegion1)
	}
}

// r3CostsTask applies a and returns the one Cost Explorer read it started,
// not run.
func r3CostsTask(t *testing.T, ctrl *app.Controller, a app.Action) runtime.TaskRequest {
	t.Helper()
	_, tasks := ctrl.Apply(a)
	for _, task := range tasks {
		if task.Key.Kind == runtime.KindFetchCosts {
			return task
		}
	}
	t.Fatalf("%s started no Cost Explorer read", a.Kind)
	return runtime.TaskRequest{}
}

// The anomaly read and the grid read of one screen are separate requests: the
// answer of the first is no answer of the second.
func TestCosts_AnomalyOnlyResultSaysNothingAboutTheGrid(t *testing.T) {
	for _, gridFailsFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("gridFailsFirst=%v", gridFailsFirst), func(t *testing.T) {
			newR2World(t)
			h := newR2Headless(t, rotProfileA, false)
			r2OpenCostsOnA(t, h)
			task := r3CostsTask(t, h.ctrl, app.Action{Kind: app.ActionRefresh})
			p := task.Payload.(runtime.FetchCostsPayload)
			anomalies := func() {
				h.ctrl.Handle(messages.CostsLoaded{Query: p.Query, Window: p.Window, Anomalies: []costs.AnomalyMark{},
					Gen: h.core.ConnectGen(), ScreenID: task.ScreenID})
			}
			gridFails := func() {
				h.ctrl.Handle(messages.CostsLoaded{Query: p.Query, Window: p.Window, Err: errors.New("grid refused"),
					Grid: costs.GridResult{Fetched: true}, Gen: h.core.ConnectGen(), ScreenID: task.ScreenID})
			}
			if gridFailsFirst {
				gridFails()
				anomalies()
			} else {
				anomalies()
				if !h.ctrl.Snapshot().Body.Costs.Loading {
					t.Error("the anomaly result ended the grid's loading state")
				}
				gridFails()
			}
			if got := h.ctrl.Snapshot().Body.Costs.ErrorMsg; !strings.Contains(got, "grid refused") {
				t.Errorf("after the grid's refresh failed the screen's error is %q", got)
			}
		})
	}
}

// The first costs screen was left before its read ended. The read was billed;
// the open screen has its numbers without another one.
func TestCosts_ResultOfALeftScreenIsKeptWithoutCache(t *testing.T) {
	newR2World(t)
	h := newR2Headless(t, rotProfileA, true)
	open := app.Action{Kind: app.ActionCommand, Arg: "costs"}
	first := r3CostsTask(t, h.ctrl, open)
	h.ctrl.Apply(app.Action{Kind: app.ActionBack})
	r3CostsTask(t, h.ctrl, open)
	if _, _, err := h.ctrl.ExecuteOne(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	if !h.ctrl.Snapshot().Body.Costs.Loading {
		t.Error("the other screen's result ended this screen's loading state")
	}
	h.ctrl.Apply(app.Action{Kind: app.ActionCostPivot, N: 4})
	_, tasks := h.ctrl.Apply(app.Action{Kind: app.ActionCostPivot, N: 1})
	for _, task := range tasks {
		if p, ok := task.Payload.(runtime.FetchCostsPayload); ok && !p.SkipGrid {
			t.Error("the numbers of the first read are read again")
		}
	}

	h = newR2Headless(t, rotProfileA, true)
	first = r3CostsTask(t, h.ctrl, open)
	h.ctrl.Apply(app.Action{Kind: app.ActionBack})
	if _, _, err := h.ctrl.ExecuteOne(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	r3CostsTask(t, h.ctrl, open)
}

func TestRotation_FailedSwitchReadsTheIdentityOnce(t *testing.T) {
	for _, noCache := range []bool{false, true} {
		t.Run(fmt.Sprintf("noCache=%v", noCache), func(t *testing.T) {
			r2EachHost(t, rotProfileA, noCache, func(t *testing.T, w *r2World, h r2Host) {
				// The checks of the other types ask for the account ID with the
				// same call.
				r2OnlyEC2Exists(t)
				h.identity()
				ofA := func(q r2Req) bool { return q.op == "GetCallerIdentity" && q.key == r2KeyA }
				before := w.seen(&w.log, ofA)
				h.profile(r2ProfileBroken)
				if got := w.seen(&w.log, ofA) - before; got != 1 {
					t.Errorf("the failed switch read the caller identity %d times, want once", got)
				}
				r2Shows(t, h, "after the rollback", r2ArnA)
			})
		})
	}
}

// The page has the terminal's rule for a message: it ends when its own time
// is over, and the timer of an earlier message does not end a later one.
func TestWeb_FailedSwitchMessageEndsByItsOwnTimer(t *testing.T) {
	r3FlashDurations(t, 50*time.Millisecond, 1500*time.Millisecond)
	newR2World(t)
	r2OnlyEC2Exists(t)
	w := newR2Web(t, rotProfileA, true)
	shown := func() bool { return strings.HasPrefix(w.state().Header.Flash.Text, "connect: ") }

	w.action(app.ActionSelectProfile, r2ProfileBroken)
	if !shown() {
		t.Fatalf("precondition: the message after the failed switch is %+v", w.state().Header.Flash)
	}
	if r2Eventually(700*time.Millisecond, func() bool { return !shown() }) {
		t.Error("the message ended before its time")
	}
	if !r2Eventually(3*time.Second, func() bool { return !shown() }) {
		t.Error("the message outlived its own timer")
	}
	if body := w.body(); !strings.Contains(body, "! for errors") {
		t.Error("the page does not point to the error log after the message ended")
	}

	w.action(app.ActionSelectProfile, r2ProfileBroken)
	time.Sleep(time.Second)
	w.action(app.ActionSelectProfile, r2ProfileBroken2)
	if r2Eventually(time.Second, func() bool { return !shown() }) {
		t.Error("the timer of the first failed switch ended the message of the second")
	}
}

// r3Drill opens a list of rt scoped to two resources, as a related row does.
func r3Drill(h r2Host, rt string, ids ...string) {
	switch h := h.(type) {
	case *r2TUI:
		h.send(tea.WindowSizeMsg{Width: 200, Height: 120})
		h.send(messages.RelatedNavigate{TargetType: rt, RelatedIDs: ids, SourceType: "ebs",
			SourceResource: resource.Resource{ID: "vol-0a0a0a0a0a0a0a0a1", Type: "ebs"}})
	case *r2Headless:
		h.ctrl.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{ID: runtime.ScreenResourceList, Context: runtime.ScreenContext{ResourceType: rt}}})
		h.ctrl.EnsureListState()
		h.ctrl.PatchListEscPops(true)
		h.ctrl.PatchListRelatedIDSet(ids)
	}
}

// r3FlashDurations gives messages real windows for one test; the package runs
// with 1 ms ones (TestMain).
func r3FlashDurations(t *testing.T, status, apiError time.Duration) {
	t.Helper()
	runtime.SetFlashDurationsForTest(status, apiError)
	t.Cleanup(func() { runtime.SetFlashDurationsForTest(time.Millisecond, time.Millisecond) })
}
