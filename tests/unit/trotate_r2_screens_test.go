// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// A read belongs to one screen under one pair: a switch leaves no screen
// waiting for a read that never comes, and no read of the old pair opens a
// screen after it.
package unit

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/internal/tui"
)

const r2Settle = 10 * time.Second

// The old pair's read is still running when the switch re-reads the screen.
func TestRotationWeb_RereadIsNotDroppedForAReadOfTheOldPair(t *testing.T) {
	for _, tc := range []struct {
		name, cmd, a, b string
		noCache         bool
		read            func(r2Req) bool
	}{
		{"list", "ec2", r2InstAUse1, r2InstBUse1, false, r2IsEC2List},
		{"costs", "costs", rotLabelA, rotLabelB, false, r2IsCosts},
		{"list, no cache", "ec2", r2InstAUse1, r2InstBUse1, true, r2IsEC2List},
		{"costs, no cache", "costs", rotLabelA, rotLabelB, true, r2IsCosts},
	} {
		t.Run(tc.name, func(t *testing.T) {
			world := newR2World(t)
			w := newR2Web(t, rotProfileA, tc.noCache)
			w.action(app.ActionCommand, tc.cmd)
			if !w.waitBody(r2Settle, tc.a) {
				t.Fatalf("precondition: the screen on %s never showed %q:\n%s", rotProfileA, tc.a, r2Clip(w.body()))
			}
			ofA := func(q r2Req) bool { return tc.read(q) && q.key == r2KeyA }
			release := world.gate(ofA)
			w.action(app.ActionRefresh, "")
			if !r2Eventually(r2Settle, func() bool { return world.seen(&world.waiting, ofA) > 0 }) {
				t.Fatal("precondition: the refresh sent no read to AWS")
			}

			w.action(app.ActionSelectProfile, rotProfileB)
			if got := w.state().Header.Profile; got != rotProfileB {
				t.Fatalf("precondition: the session is on %q after the switch, want %q", got, rotProfileB)
			}
			shown := w.waitRead(3*time.Second, tc.b)
			release()
			if !shown && !w.waitRead(3*time.Second, tc.b) {
				t.Errorf("after the switch, and after the old read ended, the screen never showed %s's %q with its read finished:\n%s", rotProfileB, tc.b, r2Clip(w.body()))
			}
			if body := w.body(); strings.Contains(body, tc.a) {
				t.Errorf("after the switch the screen shows %s's %q:\n%s", rotProfileA, tc.a, r2Clip(body))
			}
		})
	}
}

// Two screens of one kind on the stack: each is read under the new pair.
func TestRotationWeb_BothScreensOfOneKindAreReread(t *testing.T) {
	for _, tc := range []struct{ name, cmd, a, b string }{
		{"list", "ec2", r2InstAUse1, r2InstBUse1},
		{"costs", "costs", rotLabelA, rotLabelB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newR2World(t)
			w := newR2Web(t, rotProfileA, true)
			for range 2 {
				w.action(app.ActionCommand, tc.cmd)
				if !w.waitBody(r2Settle, tc.a) {
					t.Fatalf("precondition: the screen on %s never showed %q", rotProfileA, tc.a)
				}
			}
			w.action(app.ActionSelectProfile, rotProfileB)
			if !w.waitRead(3*time.Second, tc.b) {
				t.Errorf("the upper screen never showed %s's %q with its read finished:\n%s", rotProfileB, tc.b, r2Clip(w.body()))
			}
			w.action(app.ActionBack, "")
			if vs := w.state(); vs.Body.List == nil && vs.Body.Costs == nil {
				t.Fatalf("precondition: Back from the upper screen shows %q, not a second screen of the kind", vs.Body.Kind)
			}
			if !w.waitRead(3*time.Second, tc.b) {
				t.Errorf("the lower screen never showed %s's %q with its read finished:\n%s", rotProfileB, tc.b, r2Clip(w.body()))
			}
		})
	}
}

func TestRotation_BothCostsScreensReceiveTheNewPairsNumbers(t *testing.T) {
	r2EachHost(t, rotProfileA, true, func(t *testing.T, _ *r2World, h r2Host) {
		r2OpenCostsOnA(t, h)
		r2OpenCostsOnA(t, h)
		h.profile(rotProfileB)
		r2Shows(t, h, "on the upper costs screen", rotLabelB)
		h.back()
		r2Shows(t, h, "on the lower costs screen", rotLabelB)
		r2Hides(t, h, "on the lower costs screen", rotLabelA, "Loading", `"loading":true`)
	})
}

// r2Title is the frame's title line, which names the screen on top.
func r2Title(h r2Host) string {
	return stackSyncFirstNonEmptyContaining(h.screen(), "┌")
}

// A by-ID lookup of an old pair's resource returns after the switch.
func TestRotationTUI_OldPairLookupOpensAndPopsNothing(t *testing.T) {
	for _, connected := range []bool{false, true} {
		for _, found := range []bool{true, false} {
			t.Run(fmt.Sprintf("connected=%v found=%v", connected, found), func(t *testing.T) {
				world := newR2World(t)
				// The type's own list is refused, so the drill finds no row
				// of it in the session and looks the instance up.
				world.set(nil, func(q r2Req) bool { return r2IsEC2List(q) && (q.id == "" || !found) })
				h := newR2TUI(t, rotProfileA, true)
				h.list("ebs")
				h.late()
				h.send(messages.RelatedNavigate{
					TargetType: "ec2", TargetID: r2InstAUse1, SourceType: "ebs",
					SourceResource: resource.Resource{ID: "vol-0a0a0a0a0a0a0a0a1", Name: "vol-0a0a0a0a0a0a0a0a1", Type: "ebs"},
				})
				if len(h.lateMsg) == 0 {
					t.Fatal("precondition: the drill started no lookup")
				}
				lookup := h.lateMsg
				h.lateMsg = nil
				h.lating = false
				world.set(nil, nil)

				h.hold()
				h.profile(rotProfileB)
				if connected {
					h.connect()
				}
				before := r2Title(h)
				h.lateMsg = lookup
				h.deliver()

				r2Hides(t, h, "after the old lookup returned", r2InstAUse1)
				if got := r2Title(h); got != before {
					t.Errorf("the old lookup changed the screen from %q to %q", before, got)
				}
				assertStackInSync(t, h.m, "after the old lookup returned")
			})
		}
	}
}

// The lookup of a session that did not switch still opens its detail.
func TestRotationTUI_LookupWithoutASwitchStillOpens(t *testing.T) {
	newR2World(t).set(nil, func(q r2Req) bool { return r2IsEC2List(q) && q.id == "" })
	h := newR2TUI(t, rotProfileA, true)
	h.list("ebs")
	h.send(messages.RelatedNavigate{
		TargetType: "ec2", TargetID: r2InstAUse1, SourceType: "ebs",
		SourceResource: resource.Resource{ID: "vol-0a0a0a0a0a0a0a0a1", Name: "vol-0a0a0a0a0a0a0a0a1", Type: "ebs"},
	})
	r2Shows(t, h, "after a by-ID drill", r2InstAUse1)
}

func TestRotation_IdentityFailureBehindHelpIsShownOnReturn(t *testing.T) {
	r2EachHost(t, rotProfileA, false, func(t *testing.T, w *r2World, h r2Host) {
		h.identity()
		r2Shows(t, h, "precondition, on the first profile", r2ArnA)
		if tuiHost, ok := h.(*r2TUI); ok {
			tuiHost.send(messages.Navigate{Target: messages.TargetHelp})
		} else {
			h.help()
		}
		w.set(nil, func(q r2Req) bool { return q.op == "GetCallerIdentity" })
		h.profile(rotProfileB)
		h.back()
		r2Hides(t, h, "back on the identity screen", r2ArnA, "Loading", "loading", "Fetching", "fetching")
		r2Shows(t, h, "back on the identity screen", "InvalidClientTokenId")
	})
}

// Ctrl+R on the menu starts a new scan: a finding of the previous scan is not
// shown as an answer of the new one.
func TestMenuRefresh_ClearsThePreviousScansMarks(t *testing.T) {
	t.Run("headless", func(t *testing.T) {
		ctrl := glyphContinuityPair(t, rotProfileA, rotRegion1)
		row := []resource.Resource{{ID: "i-sharedid", Name: "i-sharedid", Type: "ec2"}}
		ctrl.Apply(app.Action{Kind: app.ActionCommand, Arg: "ec2"})
		ctrl.ApplyResourcesLoaded("ec2", row, nil, false)
		ctrl.ApplyEnrichmentState("ec2", 1, false, map[string][]domain.Finding{
			"i-sharedid": {{Code: "ec2.impaired", Phrase: "system check failed", Severity: domain.SevBroken, Source: "wave2:ec2"}},
		}, nil)
		if !hasStorePhraseForID(ctrl, "i-sharedid", "system check failed") {
			t.Fatal("precondition: the finding is not on the row before the refresh")
		}
		ctrl.Apply(app.Action{Kind: app.ActionBack})
		ctrl.Apply(app.Action{Kind: app.ActionRefresh})

		ctrl.Apply(app.Action{Kind: app.ActionCommand, Arg: "ec2"})
		ctrl.ApplyResourcesLoaded("ec2", row, nil, false)
		if hasStorePhraseForID(ctrl, "i-sharedid", "system check failed") {
			t.Error("after Ctrl+R on the menu the list still shows the previous scan's finding")
		}
	})
	t.Run("tui", func(t *testing.T) {
		withTuiVersion(t, "test")
		m := newRootSizedModel(t)
		load := func() {
			m = navigateToEC2List(m)
			m, _ = rootApplyMsg(m, messages.ResourcesLoaded{ResourceType: "ec2", Resources: rerunEC2Resources(), Provenance: messages.FetchProvenanceCanonicalList})
		}
		load()
		m, _ = rootApplyMsg(m, enrichmentCheckedWithFindings(0, 0))
		if !strings.Contains(stripANSI(rootViewContent(m)), "system status impaired") {
			t.Fatal("precondition: the finding is not on the row before the refresh")
		}
		m, _ = rootApplyMsg(m, rootSpecialKey(27))
		m, _ = rootApplyMsg(m, ctrlRKeyMsg())
		load()
		if strings.Contains(stripANSI(rootViewContent(m)), "system status impaired") {
			t.Error("after Ctrl+R on the menu the list still shows the previous scan's finding")
		}
	})
}

// r2OnlyEC2Exists makes every type but ec2 list as empty and removes the
// second-wave checks, so no failure of a background read replaces the message
// under test. ec2 is read from the world.
func r2OnlyEC2Exists(t *testing.T) {
	t.Helper()
	for _, td := range catalog.All() {
		rt := td.ShortName
		awsclient.DeleteWave2EnricherForTest(t, rt)
		if rt != "ec2" && resource.GetPaginatedFetcher(rt) != nil {
			t.Cleanup(func() {
				resource.CleanupPaginatedForTest(rt)
				resource.CleanupAvailabilityFetcherForTest(rt)
			})
			empty := resource.FetchResult{Pagination: &resource.PaginationMeta{}}
			resource.SetPaginatedForTest(rt, func(context.Context, any, string) (resource.FetchResult, error) { return empty, nil })
			resource.SetAvailabilityFetcherForTest(rt, func(context.Context, any, string) (resource.FetchResult, error) { return empty, nil })
		}
	}
}

// The rollback reads the restored pair again, screens and menu counts; their
// success is not an answer to the switch that failed.
func TestRotation_FailedSwitchMessageOutlivesTheReread(t *testing.T) {
	const want = "connect: "
	for _, noCache := range []bool{false, true} {
		for _, beneath := range []bool{true, false} {
			t.Run(fmt.Sprintf("noCache=%v beneathHelp=%v", noCache, beneath), func(t *testing.T) {
				for _, host := range r2Hosts {
					t.Run(host.name, func(t *testing.T) {
						newR2World(t)
						r2OnlyEC2Exists(t)
						h := host.open(t, rotProfileA, noCache)
						r2OpenEC2OnA(t, h)
						if beneath {
							h.help()
						}
						h.profile(r2ProfileBroken)
						r2Shows(t, h, "after the rollback read everything again", want)
					})
				}
				t.Run("web", func(t *testing.T) {
					r3FlashDurations(t, 2*time.Second, 30*time.Second)
					newR2World(t)
					r2OnlyEC2Exists(t)
					w := newR2Web(t, rotProfileA, noCache)
					w.action(app.ActionCommand, "ec2")
					if !w.waitBody(r2Settle, r2InstAUse1) {
						t.Fatal("precondition: the ec2 list never loaded")
					}
					if beneath {
						w.action(app.ActionOpenHelp, "")
					}
					w.action(app.ActionSelectProfile, r2ProfileBroken)
					lost := r2Eventually(1500*time.Millisecond, func() bool {
						f := w.state().Header.Flash
						return !f.IsError || !strings.HasPrefix(f.Text, want)
					})
					if lost {
						t.Errorf("the message after the failed switch is %+v, want the connect error", w.state().Header.Flash)
					}
				})
			})
		}
	}
}

// One type's probe hangs; the page answers, and the menu fills in as the
// probes answer.
func TestRotationWeb_SweepDoesNotHoldThePage(t *testing.T) {
	slow := func(key string) func(r2Req) bool {
		return func(q r2Req) bool { return q.key == key && q.op == "DescribeVolumes" }
	}
	ec2Count := func(w *r2Web) string {
		vs := w.state()
		if vs.Body.Menu == nil {
			return "no menu"
		}
		for _, e := range vs.Body.Menu.Entries {
			if e.ShortName == "ec2" {
				return fmt.Sprintf("%d %v %s", e.Availability, e.AvailKnown, e.Origin)
			}
		}
		return "no ec2 entry"
	}
	for _, tc := range []struct {
		name    string
		noCache bool
		key     string
		act     app.ActionKind
		arg     string
	}{
		{"profile switch", false, r2KeyB, app.ActionSelectProfile, rotProfileB},
		{"region switch", false, r2KeyA, app.ActionSelectRegion, rotRegion2},
		{"menu refresh", false, r2KeyA, app.ActionRefresh, ""},
		{"profile switch, no cache", true, r2KeyB, app.ActionSelectProfile, rotProfileB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			world := newR2World(t)
			w := newR2Web(t, rotProfileA, tc.noCache)
			if !r2Eventually(60*time.Second, func() bool {
				vs := w.state()
				return ec2Count(w) == "1 true verified" && vs.Body.Menu != nil && !vs.Body.Menu.Refreshing
			}) {
				t.Fatalf("precondition: the first sweep never ended (ec2 %s)", ec2Count(w))
			}
			release := world.gate(slow(tc.key))
			done := make(chan string, 1)
			go func() {
				raw, _ := json.Marshal(app.Action{Kind: tc.act, Arg: tc.arg})
				req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, w.base+"/action", strings.NewReader(string(raw)))
				req.Header.Set("X-A9S-Token", w.token)
				req.Header.Set("Content-Type", "application/json")
				resp, err := w.client.Do(req)
				if err != nil {
					done <- err.Error()
					return
				}
				_ = resp.Body.Close()
				done <- resp.Status
			}()
			if !r2Eventually(r2Settle, func() bool { return world.seen(&world.waiting, slow(tc.key)) > 0 }) {
				t.Fatal("precondition: the sweep never probed the slow type")
			}
			var status string
			select {
			case status = <-done:
				release()
			case <-time.After(3 * time.Second):
				t.Error("the response is held while a type's probe is still running")
				release()
				status = <-done
			}
			if status != "200 OK" {
				t.Errorf("the action answered %q, want 200 OK", status)
			}
			if !r2Eventually(30*time.Second, func() bool { return ec2Count(w) == "1 true verified" }) {
				t.Errorf("the menu never filled in after the probes answered: ec2 is %s", ec2Count(w))
			}
		})
	}
}

type r2Fetch struct {
	lane, rt, args string
}

type r2Recorder struct {
	mu  sync.Mutex
	got []r2Fetch
}

func (r *r2Recorder) add(lane, rt string, args map[string]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	keys := slices.Sorted(maps.Keys(args))
	var sb strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&sb, "%s=%s ", k, args[k])
	}
	r.got = append(r.got, r2Fetch{lane, rt, sb.String()})
}

func (r *r2Recorder) take() []r2Fetch {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.got
	r.got = nil
	return out
}

// Ctrl+R reads a list again with the request it was opened by, and the
// terminal and the web page send the same one.
func TestListRefresh_BothLanesIssueTheSameFetch(t *testing.T) {
	rec := &r2Recorder{}
	one := func(id, rt string) resource.FetchResult {
		return resource.FetchResult{Resources: []resource.Resource{{ID: id, Name: id, Type: rt, Fields: map[string]string{"name": id, "bucket_name": id}}},
			Pagination: &resource.PaginationMeta{PageSize: 1, TotalHint: 1}}
	}
	t.Cleanup(func() {
		resource.CleanupPaginatedForTest("s3")
		resource.CleanupPaginatedChildForTest("s3_objects")
		resource.CleanupFilteredPaginatedForTest("ct-events")
	})
	resource.SetPaginatedForTest("s3", func(_ context.Context, _ any, token string) (resource.FetchResult, error) {
		rec.add("plain", "s3", map[string]string{"token": token})
		return one("bucket-one", "s3"), nil
	})
	resource.SetPaginatedChildForTest("s3_objects", func(_ context.Context, _ any, p resource.ParentContext, token string) (resource.FetchResult, error) {
		args := map[string]string{"token": token}
		maps.Copy(args, p)
		rec.add("child", "s3_objects", args)
		return one("object-one", "s3_objects"), nil
	})
	resource.SetFilteredPaginatedForTest("ct-events", func(_ context.Context, _ any, f map[string]string, token string) (resource.FetchResult, error) {
		args := map[string]string{"token": token}
		maps.Copy(args, f)
		rec.add("filtered", "ct-events", args)
		return one("event-one", "ct-events"), nil
	})

	open := func(t *testing.T, kind string) (tuiHost *r2TUI, headless *r2Headless) {
		t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
		clients := demo.NewServiceClients()
		tuiHost = &r2TUI{t: t, m: newBlessedModel(t, demo.DemoProfile, demo.DemoRegion, tui.WithClients(clients), tui.WithIsDemo(true), tui.WithNoCache(true))}
		tuiHost.send(messages.ClientsReady{Clients: clients, Region: demo.DemoRegion, Gen: 1})
		core, ctrl := rotHeadless(t, demo.DemoProfile, demo.DemoRegion, clients, true)
		headless = &r2Headless{t: t, core: core, ctrl: ctrl}
		tuiHost.list("s3")
		headless.list("s3")
		switch kind {
		case "child":
			tuiHost.send(rootSpecialKey(13))
			headless.apply(app.Action{Kind: app.ActionChildView, Arg: "enter"})
		case "filtered":
			tuiHost.send(rootKeyPress("t"))
			headless.apply(app.Action{Kind: app.ActionCloudTrail})
		case "drill":
			// A related row scoped in the client: the type's own read, whose
			// answer belongs to the drill's screen.
			rec.take()
			for _, h := range []r2Host{tuiHost, headless} {
				r3Drill(h, "s3", "bucket-one", "bucket-two")
				h.refresh()
				r2Shows(t, h, "on the refreshed drill", "bucket-one")
				r2Hides(t, h, "on the refreshed drill", "refreshing", `"refreshing":true`)
			}
		}
		return tuiHost, headless
	}
	for _, kind := range []string{"plain", "child", "filtered", "drill"} {
		t.Run(kind, func(t *testing.T) {
			tuiHost, headless := open(t, kind)
			opened := rec.take()
			lane := kind
			if kind == "drill" {
				lane = "plain"
			}
			if !slices.ContainsFunc(opened, func(f r2Fetch) bool { return f.lane == lane }) {
				t.Fatalf("precondition: opening the %s list sent %v", kind, opened)
			}
			want := opened[len(opened)-1]
			tuiHost.refresh()
			gotTUI := rec.take()
			headless.refresh()
			gotHeadless := rec.take()
			if !reflect.DeepEqual(gotTUI, gotHeadless) {
				t.Errorf("Ctrl+R sent %v in the terminal and %v on the web page", gotTUI, gotHeadless)
			}
			if len(gotTUI) != 1 || gotTUI[0] != want {
				t.Errorf("Ctrl+R in the terminal sent %v, want the read the list was opened by, once: %v", gotTUI, want)
			}
			if len(gotHeadless) != 1 || gotHeadless[0] != want {
				t.Errorf("Ctrl+R on the web page sent %v, want the read the list was opened by, once: %v", gotHeadless, want)
			}
		})
	}
}

// A switch and the "0" key both return the costs screen to its opening view.
func TestCostsRoot_SwitchAndZeroKeyLandOnTheSameView(t *testing.T) {
	newR2World(t)
	h := newR2Headless(t, rotProfileA, true)
	view := func() app.CostsBody {
		vs := h.ctrl.Snapshot()
		if vs.Body.Costs == nil {
			t.Fatalf("top screen is %q, want the costs screen", vs.Body.Kind)
		}
		b := *vs.Body.Costs
		b.APICalls, b.APICostUSD, b.Rows, b.Totals, b.FooterNote = 0, "", nil, nil, ""
		return b
	}
	h.costs()
	opened := view()
	away := func() {
		h.pivot(4)
		h.apply(app.Action{Kind: app.ActionCostZoomIn})
		h.apply(app.Action{Kind: app.ActionCostMetric})
		if reflect.DeepEqual(view(), opened) {
			t.Fatal("precondition: pivot, zoom and metric left the opening view unchanged")
		}
	}
	away()
	h.pivot(0)
	if got := view(); !reflect.DeepEqual(got, opened) {
		t.Errorf("after 0 the view is %+v, want the opening view %+v", got, opened)
	}
	away()
	h.profile(rotProfileB)
	if got := view(); !reflect.DeepEqual(got, opened) {
		t.Errorf("after a switch the view is %+v, want the opening view %+v", got, opened)
	}
}

// A list drilled into another Region is scoped to the resource it was drilled
// from, whichever way the related row scopes it.
func TestRotationTUI_CrossRegionDrillIsDropped(t *testing.T) {
	for name, nav := range map[string]messages.RelatedNavigate{
		"ids":       {RelatedIDs: []string{r2InstAEuw1, "i-0a0a0a0a0a0a0a0a9"}},
		"one id":    {RelatedIDs: []string{r2InstAEuw1}},
		"truncated": {RelatedIDs: []string{r2InstAEuw1}, Truncated: true},
		"no scope":  {},
	} {
		for _, axis := range []string{"profile", "region"} {
			t.Run(name+"/"+axis, func(t *testing.T) {
				world := newR2World(t)
				h := newR2TUI(t, rotProfileA, true)
				h.list("ebs")
				nav.TargetType, nav.SourceType, nav.Region = "ec2", "ebs", rotRegion2
				nav.SourceResource = resource.Resource{ID: "vol-0a0a0a0a0a0a0a0a1", Name: "vol-0a0a0a0a0a0a0a0a1", Type: "ebs"}
				h.send(nav)
				if strings.Contains(r2Title(h), "ebs") {
					t.Fatalf("precondition: the drill opened no screen: %q", r2Title(h))
				}
				inDrillRegion := func(q r2Req) bool { return q.region == rotRegion2 && r2IsEC2List(q) }
				sent := world.seen(&world.log, inDrillRegion)
				if axis == "profile" {
					h.profile(rotProfileB)
				} else {
					h.region("eu-central-1")
				}
				if got := r2Title(h); !strings.Contains(got, "ebs") {
					t.Errorf("after the switch the screen is %q, want the ebs list the drill was opened from", got)
				}
				if got := world.seen(&world.log, inDrillRegion); got != sent {
					t.Errorf("after the switch %d reads were sent to the drill's own Region", got-sent)
				}
			})
		}
	}
}

// Every resource type's top-level list beneath an overlay is read again under
// the new pair.
func TestRotation_EveryTypesListIsReread(t *testing.T) {
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	clientsA, clientsB := demo.NewServiceClients(), demo.NewServiceClients()
	drain := func(ctrl *app.Controller, tasks []runtime.TaskRequest) {
		for _, tr := range tasks {
			if tr.Key.Kind == runtime.KindFetchResources {
				if _, _, err := ctrl.ExecuteOne(context.Background(), tr); err != nil {
					t.Errorf("fetching %s: %v", tr.Key.Scope, err)
				}
			}
		}
	}
	for _, axis := range []struct {
		name          string
		action        app.ActionKind
		arg, regionTo string
	}{
		{"profile", app.ActionSelectProfile, rotProfileB, rotRegion1},
		{"region", app.ActionSelectRegion, rotRegion2, rotRegion2},
	} {
		for _, td := range catalog.All() {
			rt := td.ShortName
			if resource.GetPaginatedFetcher(rt) == nil {
				t.Errorf("%s has no list fetcher to re-read it by", rt)
				continue
			}
			t.Run(axis.name+"/"+rt, func(t *testing.T) {
				t.Cleanup(func() { resource.CleanupPaginatedForTest(rt) })
				resource.SetPaginatedForTest(rt, func(_ context.Context, clients any, _ string) (resource.FetchResult, error) {
					id := "old-pair-" + rt
					if c, _ := clients.(*awsclient.ServiceClients); c == clientsB {
						id = "new-pair-" + rt
					}
					return resource.FetchResult{Resources: []resource.Resource{{ID: id, Name: id, Type: rt, Fields: map[string]string{}}},
						Pagination: &resource.PaginationMeta{PageSize: 1, TotalHint: 1}}, nil
				})
				core := runtime.Bootstrap(rotProfileA, rotRegion1, resource.AllResourceTypes())
				core.SetNoCache(true)
				ctrl := newBlessedController(t, core)
				ctrl.Handle(messages.ClientsReady{Clients: clientsA, Region: rotRegion1, Gen: core.ConnectGen()})
				_, tasks := ctrl.Apply(app.Action{Kind: app.ActionCommand, Arg: rt})
				drain(ctrl, tasks)
				if got := rotListIDs(t, ctrl); !slices.Equal(got, []string{"old-pair-" + rt}) {
					t.Fatalf("precondition: the %s list holds %v", rt, got)
				}
				ctrl.Apply(app.Action{Kind: app.ActionOpenHelp})
				ctrl.Apply(app.Action{Kind: axis.action, Arg: axis.arg})
				_, tasks = ctrl.Handle(messages.ClientsReady{Clients: clientsB, Region: axis.regionTo, Gen: core.ConnectGen()})
				drain(ctrl, tasks)
				ctrl.Apply(app.Action{Kind: app.ActionBack})
				if got := rotListIDs(t, ctrl); !slices.Equal(got, []string{"new-pair-" + rt}) {
					t.Errorf("after the %s switch the %s list holds %v, want the new pair's row alone", axis.name, rt, got)
				}
			})
		}
	}
}
