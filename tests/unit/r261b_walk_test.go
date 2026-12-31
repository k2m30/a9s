package unit_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// r261bAttested are the pivots whose AWS answer is itself the proof that the
// target exists, whatever its list shows (attestedIDs gives the sentence for
// each), so the walk does not take the target away under them.
var r261bAttested = map[string]string{
	"role":      "policy",
	"iam-user":  "iam-group policy",
	"iam-group": "iam-user policy",
	"policy":    "role iam-user iam-group",
	"sqs":       "eb-rule",
	"sfn":       "eb-rule",
	"ecs-svc":   "eb-rule",
	"pipeline":  "eb-rule",
	"elb":       "waf",
	"waf":       "cf",
}

// r261bForget makes the account's session a new one: what an earlier read left
// in it would answer for a read that is refused or gone now.
func r261bForget(clients *awsclient.ServiceClients) {
	clients.SetIAMPolicies(session.NewPolicyStore())
	clients.SetRuleSets(session.NewRuleSetStore())
	clients.SetExposureSettings(awsclient.NewExposureSettingsStore())
}

// Every pivot of every catalog type counts the rows Enter opens and nothing
// else. Over a list that lacks a target, whether AWS answered it whole or
// stopped after one page, no ID of that target is counted; and the count is
// the same whether or not the session had opened the list.
func TestR261bWalk_CountIsTheRowsEnterOpens(t *testing.T) {
	byType, whole := buildDemoTypeCache(t)
	walked, named := 0, 0
	// One account serves the walk: building the demo's costs more than all the
	// pivots do. missing are the targets it is without now.
	var missing map[string]bool
	account := trefAccount(t, func(id string) bool { return missing[id] })
	open := func(src resource.Resource, def resource.RelatedDef, cache resource.ResourceCache) resource.RelatedCheckResult {
		r261bForget(account)
		return trefRun(account, "", src, def, cache).Result
	}
	for _, td := range append(catalog.All(), catalog.AllChildren()...) {
		if td.ShortName == "ct-events" { // its pivots read nothing at open
			continue
		}
		for _, def := range td.Related {
			if def.TargetType == "ct-events" { // a search AWS runs by filter names no target
				continue
			}
			walked++
			var sources []resource.Resource
			var base []resource.RelatedCheckResult
			targets := map[string]bool{}
			missing = nil
			for _, src := range byType[td.ShortName] {
				src.Type = td.ShortName
				got := open(src, def, whole)
				if got.Region() != "" || len(got.ResourceIDs()) == 0 {
					continue
				}
				for _, id := range got.ResourceIDs() {
					targets[id] = !strings.HasPrefix(id, "inline/") // part of the group that holds it
				}
				sources, base = append(sources, src), append(base, got)
			}
			if len(sources) == 0 {
				continue
			}
			t.Run(td.ShortName+" → "+def.TargetType+" ("+def.DisplayName+")", func(t *testing.T) {
				gone := func(id string) bool { return targets[id] }
				all := byType[def.TargetType]
				lacking := slices.DeleteFunc(slices.Clone(all), func(r resource.Resource) bool { return gone(r.ID) })
				byID := resource.GetFetchByIDs(def.TargetType) != nil
				attested := slices.Contains(strings.Fields(r261bAttested[td.ShortName]), def.TargetType)

				var page []resource.Resource
				var cut bool
				reads := 0
				meta := func() *resource.PaginationMeta {
					if cut {
						return &resource.PaginationMeta{IsTruncated: true, NextToken: "page-2", PageSize: len(page), TotalHint: -1}
					}
					return &resource.PaginationMeta{PageSize: len(page), TotalHint: len(page)}
				}
				resource.SetPaginatedForTest(def.TargetType, func(context.Context, any, string) (resource.FetchResult, error) {
					reads++
					return resource.FetchResult{Resources: page, Pagination: meta()}, nil
				})
				defer resource.CleanupPaginatedForTest(def.TargetType)
				cache := func(loaded bool) resource.ResourceCache {
					c := maps.Clone(whole)
					delete(c, def.TargetType)
					if loaded {
						c[def.TargetType] = resource.ResourceCacheEntry{Resources: page, IsTruncated: cut, Pagination: meta()}
					}
					return c
				}

				page = all
				for i, src := range sources {
					named++
					reads = 0
					got := open(src, def, cache(false))
					if got.EffectiveState() == domain.RelatedUnknown && reads == 0 {
						continue // the pivot's contract leaves it no call for the list
					}
					if a, b := trefBadge(got), trefBadge(base[i]); a != b {
						t.Errorf("%s: row reads %q with the %s list not loaded and %q with it loaded, want one answer", src.ID, a, def.TargetType, b)
					}
				}
				if attested {
					return
				}
				page = lacking
				counts := func(world string) {
					missing = targets
					if cut {
						missing = nil
					}
					for _, src := range sources {
						for _, loaded := range []bool{false, true} {
							got := open(src, def, cache(loaded))
							if ids := slices.DeleteFunc(slices.Clone(got.ResourceIDs()), func(id string) bool { return !gone(id) }); len(ids) > 0 {
								t.Errorf("%s: row reads %q and names %v, which %s; %s list loaded %v", src.ID, trefBadge(got), ids, world, def.TargetType, loaded)
							}
						}
					}
				}
				counts("have no row")
				if !byID {
					cut = true
					counts("no page read so far shows")
				}
			})
		}
	}
	if walked < 500 || named < walked {
		t.Fatalf("walked %d pivots over %d rows that name a target; the walk has stopped reaching the catalog", walked, named)
	}
}

// r261bCandidates are the refused reads the row answers with candidates
// instead of a count.
var r261bCandidates = map[string]string{
	"secrets → logs GetFunction": "the row offers the function's default log group as a candidate",
}

// r261bNamesRefusal reports whether err is the refusal of op, raw or in the
// words a9s gives its cause.
func r261bNamesRefusal(err error, op string) bool {
	return err != nil && strings.Contains(err.Error(), "not authorized to perform") && strings.Contains(err.Error(), op)
}

// Every read a pivot makes tells the operator when AWS refuses it, whatever the
// row says: a count, a lower bound, candidates or nothing.
func TestR261bWalk_RefusedReadIsReported(t *testing.T) {
	refused := 0
	r261bRefuseEach(t, func(def resource.RelatedDef, whole resource.ResourceCache) resource.ResourceCache {
		return whole
	}, func(name, op string, src resource.Resource, _, got messages.RelatedCheckResult) {
		refused++
		if r261bCandidates[name+" "+op] != "" {
			return
		}
		if err := trefReported(got); !r261bNamesRefusal(err, op) {
			t.Errorf("%s: %s refused %s, the row reads %q (state %v) and reports %v; want the refusal", name, src.ID, op, trefBadge(got.Result), got.Result.EffectiveState(), err)
		}
	})
	if refused < 150 {
		t.Fatalf("%d reads were refused; the walk has stopped reaching the pivots' calls", refused)
	}
}

// DescribeKey answers for every key a row names while ListAliases, which only
// tells their aliases, is refused: the count is the keys' and exact, and the
// refusal is reported beside it.
func TestR261bWalk_RefusedAliasReadKeepsTheExactKeyCount(t *testing.T) {
	refused := 0
	r261bRefuseEach(t, func(def resource.RelatedDef, whole resource.ResourceCache) resource.ResourceCache {
		if def.TargetType != "kms" {
			return nil
		}
		cold := maps.Clone(whole)
		delete(cold, "kms")
		return cold
	}, func(name, op string, src resource.Resource, base, got messages.RelatedCheckResult) {
		if op != "ListAliases" || base.Result.Count() == 0 || base.Result.Truncated() {
			return
		}
		refused++
		if a, b := trefBadge(got.Result), trefBadge(base.Result); a != b {
			t.Errorf("%s: %s reads %q with ListAliases refused, want %q", name, src.ID, a, b)
		}
		if err := trefReported(got); !r261bNamesRefusal(err, op) {
			t.Errorf("%s: %s reads %q and reports %v, want the refused ListAliases", name, src.ID, trefBadge(got.Result), err)
		}
	})
	if refused < 25 {
		t.Fatalf("ListAliases was refused beside an exact count on %d pivots; the walk has stopped reaching them", refused)
	}
}

// r261bRefuseEach opens the demo rows of every pivot over the lists cacheOf
// gives it (nil skips the pivot), and opens again the first row that makes each
// AWS call, with that call refused.
func r261bRefuseEach(t *testing.T, cacheOf func(def resource.RelatedDef, whole resource.ResourceCache) resource.ResourceCache,
	check func(name, op string, src resource.Resource, base, refused messages.RelatedCheckResult)) {
	t.Helper()
	byType, whole := buildDemoTypeCache(t)
	account, inj := refClients(), &t576Injector{}
	t576WrapClients(account, inj)
	open := func(src resource.Resource, def resource.RelatedDef, cache resource.ResourceCache, refused string) (messages.RelatedCheckResult, []t576Call) {
		r261bForget(account)
		inj.calls, inj.fail = nil, t576DenyOp(refused)
		return trefRun(account, "", src, def, cache), inj.calls
	}
	for _, td := range append(catalog.All(), catalog.AllChildren()...) {
		for _, def := range td.Related {
			if td.ShortName == "ct-events" || def.TargetType == "ct-events" {
				continue
			}
			cache := cacheOf(def, whole)
			if cache == nil {
				continue
			}
			asked := map[string]bool{}
			for _, src := range byType[td.ShortName] {
				src.Type = td.ShortName
				base, calls := open(src, def, cache, "")
				for _, call := range calls {
					if asked[call.Op] {
						continue
					}
					asked[call.Op] = true
					got, _ := open(src, def, cache, call.Op)
					check(td.ShortName+" → "+def.TargetType, call.Op, src, base, got)
				}
			}
		}
	}
}

// A list that lacks rows AWS could not list says no more about what it does not
// show than a list that stopped after a page: every pivot of the catalog reads
// the two alike.
func TestR261bWalk_ListWithRowsMissingIsALowerBound(t *testing.T) {
	byType, whole := buildDemoTypeCache(t)
	marked := func(cut bool, meta resource.PaginationMeta) resource.ResourceCache {
		c := resource.ResourceCache{}
		for name, e := range whole {
			e.IsTruncated, e.Pagination = cut, &meta
			c[name] = e
		}
		return c
	}
	short := marked(true, resource.PaginationMeta{IsTruncated: true, LowerBoundOnly: true, TotalHint: -1})
	missing := marked(false, resource.PaginationMeta{RowsMissing: true})
	clients := refClients()
	bounds := 0
	for _, td := range append(catalog.All(), catalog.AllChildren()...) {
		for _, def := range td.Related {
			if def.TargetType == "ct-events" {
				continue
			}
			for _, src := range byType[td.ShortName] {
				src.Type = td.ShortName
				want := trefBadge(trefRun(clients, "", src, def, short).Result)
				if strings.HasSuffix(want, "+)") {
					bounds++
				}
				if got := trefBadge(trefRun(clients, "", src, def, missing).Result); got != want {
					t.Errorf("%s → %s: %s reads %q over lists with rows missing, want %q", td.ShortName, def.TargetType, src.ID, got, want)
					break
				}
			}
		}
	}
	if bounds == 0 {
		t.Fatal("no pivot reads a lower bound over a list that stopped short")
	}
}
