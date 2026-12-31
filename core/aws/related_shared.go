// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// related_shared.go contains helpers shared across the per-resource
// related-resource checker files (*_related.go) in this package.
package aws

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// relatedResourcesFor returns the resource list for target from cache or by
// fetching the first page via the registered paginated fetcher.
func relatedResourcesFor(ctx context.Context, clients any, cache resource.ResourceCache, target string) ([]resource.Resource, gaps, error) {
	return FetchRelatedTarget(ctx, clients, cache, target)
}

// relatedListIn is relatedResourcesFor for a target that lives in region
// rather than in the session's own: the list as read there, and the reference
// context its ARNs are to be read against.
func relatedListIn(ctx context.Context, clients any, cache resource.ResourceCache, target, region string) ([]resource.Resource, domain.RefContext, gaps, error) {
	clients = clientsIn(clients, region)
	list, truncated, err := relatedResourcesFor(ctx, clients, cache, target)
	rc := refContext(clients, cache, target)
	if elsewhere(clients) {
		rc.Targets = list
	}
	return list, rc, truncated, err
}

// clientsIn is the client set that reads region: the one place a related read
// picks another Region's clients. The session's cache holds what the
// session's Region answered and nothing of any other, so every list read
// through the returned set skips it (elsewhere).
func clientsIn(clients any, region string) any {
	if c, ok := clients.(*ServiceClients); ok && c != nil {
		return c.InRegion(region)
	}
	return clients
}

// readRegion is the Region clients read, "" for the session's.
func readRegion(clients any) string {
	if elsewhere(clients) {
		return clients.(*ServiceClients).Region
	}
	return ""
}

// elsewhere reports whether clients read a Region other than the session's.
func elsewhere(clients any) bool {
	c, ok := clients.(*ServiceClients)
	return ok && c != nil && c.parent != nil
}

// FirstPage reads target's first page through clients. A page of another
// Region is read once per session through the session's per-Region store, and
// none of its rows enter the session's own list of the type.
func FirstPage(ctx context.Context, clients any, target string) (resource.FetchResult, error) {
	pf := resource.GetPaginatedFetcher(target)
	if pf == nil {
		return resource.FetchResult{}, nil
	}
	if !elsewhere(clients) {
		return pf(ctx, clients, "")
	}
	c := clients.(*ServiceClients)
	return c.RegionLists().firstPage(ctx, c.Region+"/"+target, func(ctx context.Context) (resource.FetchResult, error) {
		return pf(ctx, c, "")
	})
}

// readListIn reads target's list in region and hands it to match, which
// reports what it found there. A list that could not be read is a place not
// read, and a failed read is its failure.
func readListIn(ctx context.Context, clients any, cache resource.ResourceCache, target, region string, match func(list []resource.Resource, rc domain.RefContext, truncated gaps) relatedRead) relatedRead {
	list, rc, truncated, err := relatedListIn(ctx, clients, cache, target, region)
	if list == nil {
		return unreadBy(err)
	}
	return match(list, rc, truncated)
}

// answerIn is regionalAnswer for a checker that read in one Region.
func answerIn(clients any, target, region string, r relatedRead) resource.RelatedCheckResult {
	return regionalAnswer(clients, target, map[string]relatedRead{region: r})
}

// regionalAnswer is relatedAnswer over what a checker read in each Region,
// keyed by Region ("" or the clients' own is theirs), and the one place a
// result is marked with the Region it was read in. A row drills into one
// Region: the answer is the first Region's, the clients' own first, that found
// anything, and what any other Region found or could not read makes it a
// lower bound. When no Region found anything the answer is every Region's
// read joined, drilled into the first that was not read whole.
func regionalAnswer(clients any, target string, reads map[string]relatedRead) resource.RelatedCheckResult {
	own := ""
	if c, ok := clients.(*ServiceClients); ok && c != nil {
		own = c.Region
	}
	merged := map[string]relatedRead{}
	for _, region := range slices.Sorted(maps.Keys(reads)) {
		r := reads[region]
		if region == own {
			region = ""
		}
		merged[region] = joinReads(merged[region], r)
	}
	regions := slices.Sorted(maps.Keys(merged))
	if len(regions) == 0 {
		return relatedAnswer(target, relatedRead{})
	}
	found := slices.IndexFunc(regions, func(region string) bool { return len(merged[region].ids) > 0 })
	if found < 0 {
		all := make([]relatedRead, len(regions))
		for i, region := range regions {
			all[i] = merged[region]
		}
		pick := regions[max(0, slices.IndexFunc(regions, func(region string) bool { return merged[region].gaps.Any() }))]
		joined := joinReads(all...)
		joined.unsettled = merged[pick].unsettled
		return inRegion(clients, pick, relatedAnswer(target, joined))
	}
	pick := regions[found]
	r := merged[pick]
	for _, region := range regions {
		other := merged[region]
		switch {
		case region == pick:
		case len(other.ids) > 0 || other.gaps.Any():
			r.gaps = append(r.gaps, gap{err: other.gaps.failure()})
		default:
			r.gaps = append(r.gaps, aside(other.gaps.failure())...)
		}
	}
	return inRegion(clients, pick, relatedAnswer(target, r))
}

// namedRef is a reference that names no row read so far. id is the target
// resolver's reading of it; byRow says only a row that carries ref (a name, an
// alias, an access point) tells the target's ID, and no row read so far does.
type namedRef struct {
	ref, id string
	byRow   bool
}

// matchRefs sorts refs by what rc.Targets shows of them: the IDs of the rows
// they name, the references no row answers yet, and whether one of them names
// no target this read can see at all — another account's or Region's, or one
// the resolver cannot read.
func matchRefs(target string, refs []string, rc domain.RefContext) (ids []string, left []namedRef, unreadable bool) {
	for _, ref := range refs {
		if ref == "" {
			continue
		}
		id, ok := resource.ResolveRef(target, ref, rc)
		switch {
		case id == "":
			unreadable = true
		case ok && slices.ContainsFunc(rc.Targets, func(r resource.Resource) bool { return r.ID == id }):
			ids = append(ids, id)
		default:
			left = append(left, namedRef{ref: ref, id: id, byRow: !ok})
		}
	}
	return ids, left, unreadable
}

// namedTargets is the one place a reference becomes an answer, whether a
// resource's configuration holds it or an AWS call answered with it: refs are
// the references to target, and a target counts when it has a row — in the
// list the session holds, else from the type's by-ID read, else, for a type
// without one, in the list's first page. A target without a row leaves the
// count when the read that would show it was whole and did not fail; anything
// else named makes the count a lower bound. A read that failed is reported
// even when every reference has its row. It reads where clients read
// (namedReads runs it per Region).
func namedTargets(ctx context.Context, clients any, cache resource.ResourceCache, target string, refs []string) relatedRead {
	return namedTargetsAs(ctx, clients, cache, target, refs, refContext(clients, cache, target))
}

// namedTargetsAs is namedTargets for references read as account rc.AccountID
// names them (policyRefContext).
func namedTargetsAs(ctx context.Context, clients any, cache resource.ResourceCache, target string, refs []string, rc domain.RefContext) relatedRead {
	if elsewhere(clients) {
		cache = nil
	}
	list, held := CachedList(cache, target)
	if !held && !list.Partial {
		list = resource.ResourceCacheEntry{}
	}
	var out relatedRead
	match := func(rows []resource.Resource, refs []string) []namedRef {
		rc.Targets = rows
		ids, left, foreign := matchRefs(target, refs, rc)
		out.ids = append(out.ids, ids...)
		out.gaps = append(out.gaps, unreadable(foreign)...)
		return left
	}
	left := match(list.Resources, refs)
	if len(left) == 0 {
		return out
	}
	missing := make([]string, len(left))
	for i, l := range left {
		missing[i] = l.ref
	}

	if byID := resource.GetFetchByIDs(target); byID != nil {
		rows, err := byID(ctx, clients, distinct(idsOf(left)))
		// A degraded row stands for a read that failed.
		rows = slices.DeleteFunc(slices.Clone(rows), func(r resource.Resource) bool { return r.Fields[DegradedFindingField] != "" })
		known := len(out.ids)
		left = match(rows, missing)
		for _, r := range rows {
			if slices.Contains(out.ids[known:], r.ID) {
				out.rows = append(out.rows, r)
			}
		}
		unread, failure := readFailure(err)
		unanswered := len(left)
		left = slices.DeleteFunc(left, func(l namedRef) bool { return !unread(l.id) })
		switch {
		case len(left) == 0:
			out.gaps = append(out.gaps, aside(failure)...)
		case len(left) == unanswered && len(out.ids) == 0:
			out.gaps = append(out.gaps, unreadBy(failure).gaps...)
		default:
			out.gaps = append(out.gaps, failedBeside(failure)...)
			out.unsettled = idsOf(left)
		}
		return out
	}

	rows, open, _ := cachedRelatedList(cache, target)
	if !held {
		var err error
		if rows, open, err = relatedRowsByID(ctx, clients, nil, target); rows == nil {
			return joinReads(out, unreadBy(err))
		}
		left = match(rows, missing)
	}
	return joinReads(out, leftUnread(left, rows, open))
}

// leftUnread is what the references no row of rows answers leave: nothing over
// a whole list, else the reasons the list has gaps and the IDs a further page
// may hold. Only a row carries what a byRow reference names, so for those an
// unread row may be the one, and a further page has to be scanned. A read that
// failed is reported whichever of these it leaves.
func leftUnread(left []namedRef, rows []resource.Resource, open gaps) relatedRead {
	byRow := slices.ContainsFunc(left, func(l namedRef) bool { return l.byRow })
	if len(left) > 0 && open.Any() {
		read := relatedRead{unsettled: idsOf(left)}
		for _, x := range open {
			if !byRow {
				x.scans = ""
			}
			read.gaps = append(read.gaps, x)
		}
		return read
	}
	return relatedRead{gaps: slices.Concat(aside(open.failure()), unreadable(byRow && anyDegraded(rows)))}
}

// idsOf is the ID each ref reads as.
func idsOf(refs []namedRef) []string {
	ids := make([]string, len(refs))
	for i, r := range refs {
		ids[i] = r.id
	}
	return ids
}

// heldTargets is namedTargets for a pivot whose contract forbids a call: the
// session's list alone answers, and without one nothing was read.
func heldTargets(clients any, cache resource.ResourceCache, target string, refs []string) relatedRead {
	if _, _, held := cachedRelatedList(cache, target); !held || elsewhere(clients) {
		return notRead()
	}
	return namedTargets(context.Background(), nil, cache, target, refs)
}

// namedRelated is the answer of a checker whose relation is refs and nothing
// else.
func namedRelated(ctx context.Context, clients any, cache resource.ResourceCache, target string, refs []string) resource.RelatedCheckResult {
	return relatedAnswer(target, namedTargets(ctx, clients, cache, target, refs))
}

// namedReads is namedTargets for references of several Regions, keyed by
// Region: each is looked up where it is, and regionalAnswer takes the reads.
func namedReads(ctx context.Context, clients any, cache resource.ResourceCache, target string, byRegion map[string][]string) map[string]relatedRead {
	// The clients' own Region under its name and under "" is one read.
	grouped := map[string][]string{}
	for region, refs := range byRegion {
		if clientsIn(clients, region) == clients {
			region = ""
		}
		grouped[region] = append(grouped[region], refs...)
	}
	return readRegions(ctx, grouped, func(ctx context.Context, region string, refs []string) relatedRead {
		return namedTargets(ctx, clientsIn(clients, region), cache, target, refs)
	})
}

// namedByRegion is namedRelated for references that may name several Regions:
// an ARN is looked up in the Region it names, a bare name in the clients' own.
func namedByRegion(ctx context.Context, clients any, cache resource.ResourceCache, target string, refs []string) resource.RelatedCheckResult {
	return regionalAnswer(clients, target, namedReads(ctx, clients, cache, target, refsByRegion(refs, "")))
}

// subnetVPCs is the vpc answer of a resource that names its subnets and no
// VPC: the VPC of each, read off its row in the subnet list. A subnet the list
// may hold on a page nobody read is a VPC unread.
func subnetVPCs(ctx context.Context, clients any, cache resource.ResourceCache, subnets []string) resource.RelatedCheckResult {
	list, truncated, err := relatedResourcesFor(ctx, clients, cache, "subnet")
	if err != nil {
		return ReadFailed("vpc", err)
	}
	if list == nil {
		return NotRead("vpc")
	}
	var vpcs []string
	var unread gaps
	open := aside(truncated.failure())
	for _, want := range subnets {
		i := slices.IndexFunc(list, func(r resource.Resource) bool { return r.ID == want })
		switch {
		case i < 0:
			open = truncated.place().gaps
		case list[i].Fields["vpc_id"] == "":
			unread = notRead().gaps
		default:
			vpcs = append(vpcs, list[i].Fields["vpc_id"])
		}
	}
	return relatedAnswer("vpc", joinReads(namedTargets(ctx, clients, cache, "vpc", vpcs), relatedRead{gaps: slices.Concat(open, unread)}))
}

// ownedTargets is namedTargets for IDs AWS answers with beside the account that
// owns each, by ID: one of another account may be shared with this one and have
// a row, and without a row it exists all the same, which makes the count a
// lower bound.
func ownedTargets(ctx context.Context, clients any, cache resource.ResourceCache, target string, owners map[string]string) relatedRead {
	rc := refContext(clients, cache, target)
	read := namedTargets(ctx, clients, cache, target, slices.Sorted(maps.Keys(owners)))
	for id, owner := range owners {
		row, _ := resource.ResolveRef(target, id, rc)
		if owner != "" && owner != rc.AccountID && !slices.Contains(read.ids, row) {
			read.gaps = append(read.gaps, unreadable(true)...)
			break
		}
	}
	return read
}

// refsByRegion groups references by the Region their ARN names, bare for a
// bare name.
func refsByRegion(refs []string, bare string) map[string][]string {
	byRegion := map[string][]string{}
	for _, ref := range refs {
		region := cmp.Or(resource.RefRegion(ref), bare)
		byRegion[region] = append(byRegion[region], ref)
	}
	return byRegion
}

// inRegion marks a result with the region it was read in, when that is not
// the region the session's own clients answer for. A drill into the row reads
// the same region, or it lists another one and finds none of what the count
// names. InRegion decides what counts as elsewhere, so a checker and its drill
// cannot disagree about it.
func inRegion(clients any, region string, r resource.RelatedCheckResult) resource.RelatedCheckResult {
	if c, ok := clients.(*ServiceClients); ok && c != nil && c.InRegion(region) != c {
		return r.WithRegion(region)
	}
	return r
}

// arnRegionOf returns the region an ARN of service names. A bare name, another
// service's ARN and a global ARN name none, which reads as the session's own.
func arnRegionOf(ref, service string) string {
	if _, ok := ARNForService(ref, service); !ok {
		return ""
	}
	return resource.RefRegion(ref)
}
