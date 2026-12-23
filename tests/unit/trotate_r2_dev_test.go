// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// The interval between a switch and its connect, a connect that fails, and
// two reads of one screen, beyond the cases of trotate_r2_window_test.go and
// trotate_r2_screens_test.go.
package unit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
)

// r2SeedCache gives profile a cache of its own: a copy of profile A's, with
// the instance renamed to id.
func r2SeedCache(t *testing.T, profile, id string) {
	t.Helper()
	h := newR2Headless(t, rotProfileA, false)
	r2OpenEC2OnA(t, h)
	h.close()
	root := filepath.Join(os.Getenv("A9S_CONFIG_FOLDER"), "cache")
	from, to := filepath.Join(root, rotProfileA+"--"+rotRegion1), filepath.Join(root, profile+"--"+rotRegion1)
	files, err := os.ReadDir(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(to, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(filepath.Join(from, f.Name())) //nolint:gosec // the test's own temporary home
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(to, f.Name()), []byte(strings.ReplaceAll(string(raw), r2InstAUse1, id)), 0o600); err != nil { //nolint:gosec // the test's own temporary home
			t.Fatal(err)
		}
	}
}

// The menu refreshed while a switch connects shows the new pair's cached rows.
// When the connect fails the session is on the old pair again, and nothing of
// the failed one stays on screen or reaches the old pair's cache.
func TestRotationWindow_RollbackKeepsNothingOfTheFailedPair(t *testing.T) {
	const idBroken = "i-0c0c0c0c0c0c0c0c1"
	for _, detail := range []bool{false, true} {
		name := "list"
		if detail {
			name = "detail"
		}
		t.Run(name, func(t *testing.T) {
			for _, host := range r2Hosts {
				t.Run(host.name, func(t *testing.T) {
					w := newR2World(t)
					r2SeedCache(t, r2ProfileBroken, idBroken)
					w.set(nil, r2IsEC2List)
					h := host.open(t, rotProfileA, false)
					h.hold()
					h.profile(r2ProfileBroken)
					h.refresh()
					h.list("ec2")
					r2Shows(t, h, "precondition: the failed pair's cached list", idBroken)
					if detail {
						res := &resource.Resource{ID: idBroken, Name: idBroken, Type: "ec2"}
						if tuiHost, ok := h.(*r2TUI); ok {
							tuiHost.send(messages.Navigate{Target: messages.TargetDetail, ResourceType: "ec2", Resource: res})
						} else {
							h.(*r2Headless).apply(app.Action{Kind: app.ActionOpenDetail})
						}
					}
					h.connect()
					r2Hides(t, h, "after the rollback", idBroken)
					h.list("ec2")
					r2Hides(t, h, "on the list opened after the rollback", idBroken)
					if tuiHost, ok := h.(*r2TUI); ok {
						assertStackInSync(t, tuiHost.m, "after the rollback")
					}
					h.close()
					if got := r2FilesHolding(t, rotProfileA+"--", idBroken); len(got) > 0 {
						t.Errorf("%s's cache holds the failed pair's rows: %v", rotProfileA, got)
					}
				})
			}
		})
	}
}

func TestRotation_IdentityAfterAFailedConnectWithNoPairToRestore(t *testing.T) {
	for _, noCache := range []bool{false, true} {
		r2EachHost(t, r2ProfileBroken, noCache, func(t *testing.T, _ *r2World, h r2Host) {
			h.identity()
			h.profile(r2ProfileBroken2)
			r2Hides(t, h, "after the failed connect", "Fetching", "fetching", `"loading":true`)
			r2Shows(t, h, "after the failed connect", "assume role")
		})
	}
}

// With --no-cache the connect does not read the identity for the header, so
// the screen's own re-read is what shows the new caller.
func TestRotationWindow_IdentityIsReadAgainWithoutCache(t *testing.T) {
	r2EachHost(t, rotProfileA, true, func(t *testing.T, _ *r2World, h r2Host) {
		h.hold()
		h.profile(rotProfileB)
		h.identity()
		r2Hides(t, h, "before the new profile connected", r2ArnA)
		h.connect()
		r2Shows(t, h, "after the new profile connected", r2ArnB)
	})
}

// A second refresh of a list whose first is still out replaces it, and ends
// with the read finished.
func TestRotationWeb_SecondRefreshOfAListEnds(t *testing.T) {
	world := newR2World(t)
	w := newR2Web(t, rotProfileA, true)
	w.action(app.ActionCommand, "ec2")
	if !w.waitRead(r2Settle, r2InstAUse1) {
		t.Fatal("precondition: the list never loaded")
	}
	release := world.gate(r2IsEC2List)
	w.action(app.ActionRefresh, "")
	if !r2Eventually(r2Settle, func() bool { return world.seen(&world.waiting, r2IsEC2List) > 0 }) {
		t.Fatal("precondition: the refresh sent no read")
	}
	w.action(app.ActionRefresh, "")
	release()
	if !r2Eventually(r2Settle, func() bool {
		l := w.state().Body.List
		return l != nil && !l.Loading && !l.Refreshing && len(l.Rows) == 1
	}) {
		t.Errorf("after two refreshes the list still waits for a read: %+v", w.state().Body.List)
	}
}

// The sweep of a switch runs on after the screens are read: a refresh of the
// costs screen meanwhile sends its read.
func TestRotationWeb_RefreshDuringTheSweepIsRead(t *testing.T) {
	world := newR2World(t)
	w := newR2Web(t, rotProfileA, false)
	w.action(app.ActionCommand, "costs")
	if !w.waitRead(r2Settle, rotLabelA) {
		t.Fatal("precondition: the costs screen never loaded")
	}
	slow := func(q r2Req) bool { return q.key == r2KeyB && q.op == "DescribeVolumes" }
	release := world.gate(slow)
	defer release()
	w.action(app.ActionSelectProfile, rotProfileB)
	if !w.waitRead(r2Settle, rotLabelB) || !r2Eventually(r2Settle, func() bool { return world.seen(&world.waiting, slow) > 0 }) {
		t.Fatal("precondition: the costs screen was not read, or the sweep never probed the slow type")
	}
	ofB := func(q r2Req) bool { return r2IsCosts(q) && q.key == r2KeyB }
	before := world.seen(&world.log, ofB)
	w.action(app.ActionRefresh, "")
	if !r2Eventually(3*time.Second, func() bool { return world.seen(&world.log, ofB) > before }) {
		t.Error("a refresh of the costs screen while the sweep runs sent no read")
	}
	if !w.waitRead(3*time.Second, rotLabelB) {
		t.Errorf("the costs screen still waits for its refresh:\n%s", r2Clip(w.body()))
	}
}

// A second refresh of the menu replaces the sweep of the first.
func TestRotationWeb_SecondMenuRefreshFillsTheMenu(t *testing.T) {
	world := newR2World(t)
	w := newR2Web(t, rotProfileA, false)
	done := func() bool {
		m := w.state().Body.Menu
		if m == nil || m.Refreshing {
			return false
		}
		for _, e := range m.Entries {
			if e.ShortName == "ec2" {
				return e.Origin == runtime.OriginVerified && e.Availability == 1
			}
		}
		return false
	}
	if !r2Eventually(60*time.Second, done) {
		t.Fatal("precondition: the first sweep never ended")
	}
	slow := func(q r2Req) bool { return q.op == "DescribeVolumes" }
	release := world.gate(slow)
	w.action(app.ActionRefresh, "")
	if !r2Eventually(r2Settle, func() bool { return world.seen(&world.waiting, slow) > 0 }) {
		t.Fatal("precondition: the sweep never probed the slow type")
	}
	w.action(app.ActionRefresh, "")
	release()
	if !r2Eventually(60*time.Second, done) {
		t.Error("the menu never filled in after a second refresh")
	}
}

// The timer of an earlier message does not end the message of the failed
// switch, also after a refresh in between.
func TestRotationTUI_EarlierTimerLeavesTheFailedSwitchMessage(t *testing.T) {
	newR2World(t)
	r2OnlyEC2Exists(t)
	h := newR2TUI(t, rotProfileA, true)
	h.list("ec2")
	h.hold()
	h.profile(r2ProfileBroken)
	switching := h.m.FlashGen()
	h.refresh()
	h.connect()
	r2Shows(t, h, "after the failed switch", "connect: ")
	h.send(messages.ClearFlash{Gen: switching})
	r2Shows(t, h, "after the timer of the switch's own message", "connect: ")
	h.send(messages.ClearFlash{Gen: h.m.FlashGen()})
	if first, _, _ := strings.Cut(h.screen(), "\n"); strings.Contains(first, "connect: ") {
		t.Error("the message outlived its own timer")
	}
}

// A refresh of a list scoped to some resources does not make its answer the
// type's population: the type's own list, opened after it while AWS refuses the
// type, does not present that answer as the whole type.
func TestListRefresh_ScopedListLeavesTheTypesRows(t *testing.T) {
	for _, host := range r2Hosts {
		t.Run(host.name, func(t *testing.T) {
			newR2World(t)
			h := host.open(t, rotProfileA, true)
			answer := []resource.Resource{{ID: "i-population-1", Name: "i-population-1", Type: "ec2"}, {ID: "i-population-2", Name: "i-population-2", Type: "ec2"}}
			var refused error
			t.Cleanup(func() { resource.CleanupPaginatedForTest("ec2") })
			resource.SetPaginatedForTest("ec2", func(context.Context, any, string) (resource.FetchResult, error) {
				return resource.FetchResult{Resources: answer, Pagination: &resource.PaginationMeta{}}, refused
			})
			h.list("ec2")
			r2Shows(t, h, "precondition: the type's list", "i-population-2")
			r3Drill(h, "ec2", "i-population-1", "i-0a0a0a0a0a0a0a0a9")
			answer = []resource.Resource{{ID: "i-population-1", Name: "i-population-1", Type: "ec2"}}
			h.refresh()
			r2Shows(t, h, "precondition: the refreshed drill", "i-population-1")
			answer, refused = nil, errors.New("refused")
			h.list("ec2")
			if s := h.screen(); strings.Contains(s, "i-population-1") && !strings.Contains(s, "i-population-2") {
				t.Errorf("the type's list opened after the drill's refresh presents the drill's answer as the type:\n%s", r2Clip(s))
			}
			h.back()
			h.back()
			r2Shows(t, h, "on the type's list beneath the drill", "i-population-2")
		})
	}
}

// No fetcher answers a read of the interval with a panic: the session has no
// clients then.
func TestRotationWindow_EveryReadWithoutClientsIsAnError(t *testing.T) {
	var none *awsclient.ServiceClients
	types := append(append([]resource.ResourceTypeDef{}, catalog.All()...), catalog.AllChildren()...)
	core := runtime.Bootstrap(rotProfileA, rotRegion1, resource.AllResourceTypes())
	for _, td := range types {
		rt := td.ShortName
		t.Run(rt, func(t *testing.T) {
			if resource.GetPaginatedFetcher(rt) != nil {
				if _, err := core.FetchResources(t.Context(), none, rt); err == nil {
					t.Error("the list read without clients reports no error")
				}
			}
			if fn := resource.GetFetchByIDs(rt); fn != nil {
				if rows, err := fn(t.Context(), none, []string{"example-id"}); err == nil && len(rows) > 0 {
					t.Errorf("the lookup without clients returned %d rows", len(rows))
				}
			}
			if resource.HasRevealFetcher(rt) {
				if _, err := core.FetchRevealValue(t.Context(), none, rt, "example-id"); err == nil {
					t.Error("the reveal without clients reports no error")
				}
			}
		})
	}
}
