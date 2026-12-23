// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Between a profile or Region switch and its connect the session names the
// new pair and has no clients for it. No read started then may show the old
// pair's data under the new pair's name, or store it as the new pair's, on
// screen or on disk; the screen is read once the pair connects. The web host
// answers a switch with the connect inline, so an operator reaches this
// interval in the terminal; the headless controller drives the same path.
package unit

import (
	"fmt"
	"strings"
	"testing"
)

func r2EachHost(t *testing.T, profile string, noCache bool, run func(t *testing.T, w *r2World, h r2Host)) {
	t.Helper()
	for _, host := range r2Hosts {
		t.Run(host.name, func(t *testing.T) {
			w := newR2World(t)
			run(t, w, host.open(t, profile, noCache))
		})
	}
}

func r2OpenEC2OnA(t *testing.T, h r2Host) {
	t.Helper()
	h.list("ec2")
	if !strings.Contains(h.screen(), r2InstAUse1) {
		t.Fatalf("precondition: the ec2 list on %s does not show %s:\n%s", rotProfileA, r2InstAUse1, r2Clip(h.screen()))
	}
}

func r2OpenCostsOnA(t *testing.T, h r2Host) {
	t.Helper()
	h.costs()
	if !strings.Contains(h.screen(), rotLabelA) {
		t.Fatalf("precondition: the costs screen on %s does not show %q:\n%s", rotProfileA, rotLabelA, r2Clip(h.screen()))
	}
}

func TestRotationWindow_ListReadShowsNoOldPairRows(t *testing.T) {
	for _, tc := range []struct {
		name string
		read func(h r2Host)
		open bool
	}{
		{"refresh of the emptied list", func(h r2Host) { h.refresh() }, true},
		{"list opened from the menu", func(h r2Host) { h.list("ec2") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r2EachHost(t, rotProfileA, false, func(t *testing.T, _ *r2World, h r2Host) {
				if tc.open {
					r2OpenEC2OnA(t, h)
				}
				h.hold()
				h.profile(rotProfileB)
				tc.read(h)
				r2Hides(t, h, "before the new profile connected", r2InstAUse1)

				h.connect()
				r2Hides(t, h, "after the new profile connected", r2InstAUse1)
				r2Shows(t, h, "after the new profile connected", r2InstBUse1)
				h.close()
				if got := r2FilesHolding(t, rotProfileB, r2InstAUse1); len(got) > 0 {
					t.Errorf("%s's cache holds %s's rows: %v", rotProfileB, rotProfileA, got)
				}
			})
		})
	}
}

// The new Region refuses the read (an opt-in Region that is not enabled, a
// policy with aws:RequestedRegion), so nothing overwrites what the interval
// stored under it.
func TestRotationWindow_RegionReadIsNotStoredAsTheNewRegions(t *testing.T) {
	r2EachHost(t, rotProfileA, false, func(t *testing.T, w *r2World, h r2Host) {
		r2OpenEC2OnA(t, h)
		w.set(nil, func(q r2Req) bool { return r2IsEC2List(q) && q.region == rotRegion2 })
		h.hold()
		h.region(rotRegion2)
		h.refresh()
		r2Hides(t, h, "before the new Region connected", r2InstAUse1)
		h.connect()
		r2Hides(t, h, "after the new Region connected and refused the read", r2InstAUse1)
		h.close()
		if got := r2FilesHolding(t, rotRegion2, r2InstAUse1); len(got) > 0 {
			t.Errorf("the cache of %s holds %s's rows, which the next start shows as %s's: %v", rotRegion2, rotRegion1, rotRegion2, got)
		}
	})
}

// The list that asked was left before its read landed. When the new pair
// refuses the type, nothing replaces what that read put in the session.
func TestRotationWindow_LateListReadIsNotShownOrStored(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(fmt.Sprintf("newPairRefuses=%v", refused), func(t *testing.T) {
			r2EachHost(t, rotProfileA, false, func(t *testing.T, w *r2World, h r2Host) {
				if refused {
					w.set(nil, func(q r2Req) bool { return r2IsEC2List(q) && q.key == r2KeyB })
				}
				h.hold()
				h.profile(rotProfileB)
				h.late()
				h.list("ec2")
				h.back()
				h.connect()
				h.deliver()
				h.list("ec2")
				r2Hides(t, h, "after a read of the interval landed late", r2InstAUse1)
				if !refused {
					r2Shows(t, h, "after a read of the interval landed late", r2InstBUse1)
				}
				h.close()
				if got := r2FilesHolding(t, rotProfileB, r2InstAUse1); len(got) > 0 {
					t.Errorf("%s's cache holds %s's rows: %v", rotProfileB, rotProfileA, got)
				}
			})
		})
	}
}

func TestRotationWindow_IdentityShowsNoOldPairCaller(t *testing.T) {
	r2EachHost(t, rotProfileA, false, func(t *testing.T, _ *r2World, h r2Host) {
		h.identity()
		r2Shows(t, h, "precondition, on the first profile", r2ArnA)
		h.back()

		h.hold()
		h.profile(rotProfileB)
		h.identity()
		r2Hides(t, h, "before the new profile connected", r2ArnA)

		h.connect()
		r2Hides(t, h, "after the new profile connected", r2ArnA)
		r2Shows(t, h, "after the new profile connected", r2ArnB)
	})
}

func TestRotationWindow_CostsReadShowsAndStoresNoOldPairSpend(t *testing.T) {
	for _, tc := range []struct {
		name string
		read func(h r2Host)
	}{
		{"refresh", func(h r2Host) { h.refresh() }},
		{"pivot to usage type", func(h r2Host) { h.pivot(4) }},
	} {
		for _, late := range []bool{false, true} {
			name := tc.name + ", read lands before the connect"
			if late {
				name = tc.name + ", read lands after the connect"
			}
			t.Run(name, func(t *testing.T) {
				r2EachHost(t, rotProfileA, false, func(t *testing.T, _ *r2World, h r2Host) {
					r2OpenCostsOnA(t, h)
					h.hold()
					h.profile(rotProfileB)
					if late {
						h.late()
					}
					tc.read(h)
					r2Hides(t, h, "before the new profile connected", rotLabelA)
					h.connect()
					h.deliver()
					r2Hides(t, h, "after the new profile connected", rotLabelA)
					r2Shows(t, h, "after the new profile connected", rotLabelB)
					h.close()
					if got := r2FilesHolding(t, rotProfileB, rotServiceA); len(got) > 0 {
						t.Errorf("%s's cost cache holds %s's spend: %v", rotProfileB, rotProfileA, got)
					}
				})
			})
		}
	}
}

// A switch to a third profile before the second connected still rolls back to
// the first, the last pair that connected, and its clients answer again.
func TestRotationWindow_RapidSwitchRollsBackToTheConnectedPair(t *testing.T) {
	r2EachHost(t, rotProfileA, false, func(t *testing.T, w *r2World, h r2Host) {
		r2OpenEC2OnA(t, h)
		h.hold()
		h.profile(rotProfileB)
		h.refresh()
		h.profile(r2ProfileBroken)
		h.refresh()
		r2Hides(t, h, "before the last switch was answered", r2InstAUse1)
		h.connect()
		r2Shows(t, h, "after the last switch failed", r2InstAUse1)
		r2Hides(t, h, "after the last switch failed", r2InstBUse1)
		before := w.seen(&w.log, func(q r2Req) bool { return r2IsEC2List(q) && q.key == r2KeyA })
		h.refresh()
		r2Shows(t, h, "after a refresh on the restored pair", r2InstAUse1)
		if after := w.seen(&w.log, func(q r2Req) bool { return r2IsEC2List(q) && q.key == r2KeyA }); after <= before {
			t.Errorf("a refresh after the rollback sent no read as %s", rotProfileA)
		}
	})
}

// No pair ever connected, so there is none to restore: the screen says that
// the connect failed and does not claim a read is running.
func TestRotationWindow_FailedConnectWithNoPairToRestoreShowsTheError(t *testing.T) {
	// The words of the failed connect: the profile's role_arn cannot be
	// assumed through a source_profile that does not exist.
	const cause = "assume role"
	for _, sc := range []struct {
		name string
		open func(h r2Host)
	}{
		{"list", func(h r2Host) { h.list("ec2") }},
		{"costs", func(h r2Host) { h.costs() }},
	} {
		for _, beneath := range []bool{false, true} {
			name := sc.name
			if beneath {
				name += " beneath help"
			}
			t.Run(name, func(t *testing.T) {
				r2EachHost(t, r2ProfileBroken, false, func(t *testing.T, _ *r2World, h r2Host) {
					sc.open(h)
					if beneath {
						h.help()
					}
					h.profile(r2ProfileBroken2)
					if beneath {
						h.back()
					}
					if hl, ok := h.(*r2Headless); ok {
						vs := hl.ctrl.Snapshot()
						switch {
						case vs.Body.List != nil:
							if vs.Body.List.Loading || vs.Body.List.Refreshing || !strings.Contains(vs.Body.List.LastFetchError, cause) {
								t.Errorf("after the failed connect the list has loading=%v refreshing=%v error=%q, want the connect error and no read in progress", vs.Body.List.Loading, vs.Body.List.Refreshing, vs.Body.List.LastFetchError)
							}
						case vs.Body.Costs != nil:
							if vs.Body.Costs.Loading || !strings.Contains(vs.Body.Costs.ErrorMsg, cause) {
								t.Errorf("after the failed connect the costs screen has loading=%v error=%q, want the connect error and no read in progress", vs.Body.Costs.Loading, vs.Body.Costs.ErrorMsg)
							}
						default:
							t.Fatalf("top screen is %q, want the %s", vs.Body.Kind, sc.name)
						}
						return
					}
					r2Hides(t, h, "after the failed connect", "Loading", "loading")
					// The first line is the header, whose message times out.
					if _, frame, _ := strings.Cut(h.screen(), "\n"); !strings.Contains(frame, cause) {
						t.Errorf("after the failed connect the screen itself shows no connect error:\n%s", r2Clip(frame))
					}
				})
			})
		}
	}
}
