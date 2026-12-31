// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// related_fetch.go reads the target lists related checkers count over, and
// holds relatedAnswer, the one rule that decides a related row's state.
package aws

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// DefaultPageSize is the number of resources fetched per paginated API call.
// It aliases resource.DefaultPageSize, the single source of truth.
const DefaultPageSize = resource.DefaultPageSize

// FetchRelatedTarget returns the target list for a pivot that matches on
// what a row's details say. It checks the ResourceCache first, then falls back
// to the registered paginated fetcher for the first page only.
//
// Returns (resources, gaps, error):
//   - cache hit: returns cached resources, no AWS call.
//   - cache entry that is not the list (CachedList): a miss.
//   - cache miss + registered fetcher: fetches the first page.
//   - cache miss + no fetcher: returns nil, nil, nil (graceful no-op).
//
// The gaps say why the rows are a subset (relatedRowsByID) or hold a row whose
// details could not be read: that row may be the one that matches.
//
// A nil list means nothing was read: callers MUST answer UnknownRelated, since
// a count from a list that was never fetched is a guess. A list that WAS read
// but came back with gaps is a different answer — whatever matched in it is
// real, and zero matches is a real zero so far, so callers carry the gaps
// through and the row renders "(N+)".
func FetchRelatedTarget(ctx context.Context, clients any, cache resource.ResourceCache, target string) ([]resource.Resource, gaps, error) {
	rows, open, detailErr, err := readList(ctx, clients, cache, target)
	if anyDegraded(rows) {
		open = append(open, gap{reason: gapUnreadable, err: detailErr})
	}
	return rows, open, err
}

// relatedRowsByID is FetchRelatedTarget for a pivot that matches a row by its
// ID or Name, which a row whose details could not be read still carries: it
// has gaps only when the list is a subset of the list AWS holds.
func relatedRowsByID(ctx context.Context, clients any, cache resource.ResourceCache, target string) ([]resource.Resource, gaps, error) {
	rows, open, _, err := readList(ctx, clients, cache, target)
	return rows, open, err
}

// readList is target's rows, from the cache or its first page: open says why
// they are a subset of the list, detailErr why the details of a row they hold
// were not read, err why there are none.
func readList(ctx context.Context, clients any, cache resource.ResourceCache, target string) (rows []resource.Resource, open gaps, detailErr, err error) {
	if held, short, ok := cachedRelatedList(cache, target); ok && !elsewhere(clients) {
		// A present entry is a complete answer even when it holds nothing:
		// the executor seeds it straight from a fetcher that found zero
		// resources, and nil there would be indistinguishable from "no entry".
		if held == nil {
			held = []resource.Resource{}
		}
		return held, short, nil, nil
	}
	if resource.GetPaginatedFetcher(target) == nil {
		return nil, nil, nil, nil
	}
	result, err := FirstPage(ctx, clients, target)
	rows = result.Resources
	switch {
	case err != nil && len(rows) == 0:
		return nil, nil, nil, err
	case rows == nil:
		rows = []resource.Resource{}
	}
	if FetchIsPartial(result, err) {
		return rows, gaps{{reason: gapShort, err: err, scans: target}}, nil, nil
	}
	return rows, nil, err, nil
}

// CachedList returns target's cache entry when it holds the type's list. An
// entry of rows restored from disk (FieldsOnly: no SDK struct, possibly
// stale) or added one by one for a detail (Partial) is not the list: every
// reader treats it as absent.
func CachedList(cache resource.ResourceCache, target string) (resource.ResourceCacheEntry, bool) {
	entry, ok := cache[target]
	return entry, ok && !entry.FieldsOnly && !entry.Partial
}

// cachedRelatedList reads target's list from the cache alone, for a pivot
// whose contract forbids a call: ok is false when the session holds no list
// of target, and open says the list held is a subset.
func cachedRelatedList(cache resource.ResourceCache, target string) (rows []resource.Resource, open gaps, ok bool) {
	entry, ok := CachedList(cache, target)
	if entry.IsTruncated {
		open = gaps{{reason: gapShort, scans: target}}
	}
	return entry.Resources, open, ok
}

// typedRow pairs a cached Resource's ID with its RawStruct already asserted
// to T, so callers of cachedTypedRows never re-assert.
type typedRow[T any] struct {
	ID  string
	Raw T
}

// cachedTypedRows reads the shortName entry directly from cache — it never
// fetches. Tri-state contract: no list (CachedList) →
// (nil, nil, false) = unknown; a list none of whose rows asserts to T →
// (nil, nil, false) = unknown; a typed list → the asserting rows only, with a
// gap unless completeList finds the list whole. A row that carries no T
// — a row of another type, a row whose details could not be read — may be the
// one that matches, so dropping it makes the rows a subset.
func cachedTypedRows[T any](cache resource.ResourceCache, shortName string) (rows []typedRow[T], open gaps, ok bool) {
	if _, present := CachedList(cache, shortName); !present {
		return nil, nil, false
	}
	list, check := completeList(cache, shortName)
	if check != "" {
		open = gaps{{reason: gapShort, scans: shortName}}
	}
	if len(list) == 0 {
		return nil, open, true
	}
	dropped := false
	for _, r := range list {
		raw, asserted := assertStruct[T](r.RawStruct)
		if !asserted {
			dropped = true
			continue
		}
		rows = append(rows, typedRow[T]{ID: r.ID, Raw: raw})
	}
	if len(rows) == 0 {
		return nil, nil, false
	}
	return rows, append(open, unreadable(dropped)...), true
}

// FetchIsPartial reports whether a fetcher's answer is a subset of the list
// it was asked for: a page that ended with a continuation token, a page that
// failed, or an item the fetcher dropped. An item whose row the answer still
// holds lost its details, not its place in the list — the row says so itself
// (anyDegraded), for the pivots that read details.
func FetchIsPartial(result resource.FetchResult, err error) bool {
	return (result.Pagination != nil && result.Pagination.IsTruncated) || !RowsHeld(err, result.Resources)
}

// StoredPagination is the pagination a fetch result is stored under: its own,
// or, when FetchIsPartial finds the rows a subset its cursor does not report,
// a lower bound no cursor can resume.
func StoredPagination(result resource.FetchResult, err error) *resource.PaginationMeta {
	p := result.Pagination
	if (p != nil && p.IsTruncated) || !FetchIsPartial(result, err) {
		return p
	}
	meta := resource.PaginationMeta{TotalHint: -1}
	if p != nil {
		meta = *p
	}
	meta.IsTruncated, meta.LowerBoundOnly = true, true
	return &meta
}

// RowsHeld reports whether err, returned beside rows, is nothing but per-item
// failures on rows that rows still holds. Any other error may have cost a row.
func RowsHeld(err error, rows []resource.Resource) bool {
	switch e := err.(type) {
	case nil:
		return true
	case failuresErr:
		return !slices.ContainsFunc(e.failures, func(f Failure) bool {
			return f.Page > 0 || !slices.ContainsFunc(rows, func(r resource.Resource) bool { return r.ID == f.ID })
		})
	case interface{ Unwrap() []error }:
		for _, inner := range e.Unwrap() {
			if !RowsHeld(inner, rows) {
				return false
			}
		}
		return true
	}
	return false
}

// anyDegraded reports whether list holds a row whose details could not be
// read: such a row may be the one that matches, so a scan over list is a
// lower bound.
func anyDegraded(list []resource.Resource) bool {
	return slices.ContainsFunc(list, func(r resource.Resource) bool { return r.Fields[DegradedFindingField] != "" })
}

// gapReason is why a read is incomplete.
type gapReason int

const (
	// gapShort: a list or a walk ended before its last page.
	gapShort gapReason = iota
	// gapUnreadable: a reference to another account, or a row or setting that
	// says too little to tell.
	gapUnreadable
	// gapFailed: a read failed beside ones that answered.
	gapFailed
	// gapElsewhere: another Region holds rows, or was not read whole, and the
	// row opens one Region.
	gapElsewhere
	// gapPlace: a place the relation can live in was not read at all.
	gapPlace
	// gapCall: gapPlace for a place whose one call failed: with nothing found
	// the row is that error.
	gapCall
	// gapClient: gapPlace because the session has no client for it, so no call
	// was made; what the other places found is not the answer a connected
	// session gives, and the row reads unknown.
	gapClient
)

// gap is one reason a read is incomplete.
type gap struct {
	reason gapReason
	// err is the read that failed, when one did; it reaches the flash.
	err error
	// scans is the type whose list was scanned and has rows not read, which a
	// further page may match.
	scans string
}

// gaps are the reasons a read is incomplete; none means it was whole.
type gaps []gap

// Any reports whether the read is incomplete.
func (g gaps) Any() bool { return len(g) > 0 }

func (g gaps) has(reasons ...gapReason) bool {
	return slices.ContainsFunc(g, func(x gap) bool { return slices.Contains(reasons, x.reason) })
}

// place is the read of a place that could not be read for the reasons g: the
// list that would have led there.
func (g gaps) place() relatedRead {
	return relatedRead{gaps: gaps{{reason: gapPlace, err: g.failure()}}}
}

// failure is the failed reads among the reasons, nil when none failed.
func (g gaps) failure() error {
	var errs []error
	for _, x := range g {
		if x.err != nil {
			errs = append(errs, x.err)
		}
	}
	return errors.Join(errs...)
}

// shortWalk is the gap of a walk that did not reach its last page.
func shortWalk(complete bool) gaps {
	if complete {
		return nil
	}
	return gaps{{reason: gapShort}}
}

// walkGaps is the gap of a walk beside the items it returned: a page that
// failed, or its cap.
func walkGaps(complete bool, err error) gaps {
	if err != nil {
		return failedBeside(err)
	}
	return shortWalk(complete)
}

// unreadable is the gap left when some reference, row or setting could not be
// told apart from a match.
func unreadable(some bool) gaps {
	if !some {
		return nil
	}
	return gaps{{reason: gapUnreadable}}
}

// failedBeside is the gap of a read that failed beside ones that answered. A
// read never made (noCallMade) leaves the gap and nothing to report.
func failedBeside(err error) gaps {
	switch {
	case err == nil:
		return nil
	case noCallMade(err):
		return unreadable(true)
	}
	return gaps{{reason: gapFailed, err: err}}
}

// itemGaps is the gap total reads, one per item, leave when failures of them
// failed: all is the reason when none answered.
func itemGaps(op string, failures []Failure, total int, all gapReason) gaps {
	switch {
	case len(failures) == 0:
		return nil
	case len(failures) == total:
		return gaps{{reason: all, err: AggregateFailures(op, failures, total)}}
	}
	return gaps{{reason: gapFailed, err: AggregateFailures(op, failures, total)}}
}

// relatedRead is what a checker read of the places its relation can live in.
// relatedAnswer is the one rule that turns it into the row's state: checkers
// report, they never build a count, a lower bound or a proven zero themselves.
type relatedRead struct {
	ids []string
	// rows are the rows of ids a by-ID read returned, which the session's
	// list may not hold (namedTargets).
	rows []resource.Resource
	// unsettled are the IDs of named targets no page read so far shows
	// (namedTargets).
	unsettled []string
	// gaps are why more rows may exist.
	gaps gaps
	// atMostOne: the relation holds at most one target row, so one found is
	// the whole answer however much else was left unread.
	atMostOne bool
	// heuristic: the ids are candidates matched by a shared property, not
	// rows AWS names as related (heuristicResult).
	heuristic bool
}

// notRead is the read of a place that was not read, and no call failed.
func notRead() relatedRead { return relatedRead{gaps: gaps{{reason: gapPlace}}} }

// readOf is what answer r says was read, so a checker whose relation lives
// in several places folds each place's answer into one relatedAnswer.
func readOf(r resource.RelatedCheckResult) relatedRead {
	switch {
	case r.State() == domain.RelatedError:
		return relatedRead{gaps: gaps{{reason: gapCall, err: r.Err()}}}
	case r.State() != domain.RelatedResolved:
		return relatedRead{gaps: gaps{{reason: gapPlace, err: r.Failure()}}}
	}
	read := relatedRead{ids: r.ResourceIDs(), rows: r.Rows(), unsettled: r.Unsettled(), heuristic: r.Coverage() == resource.CoverageHeuristic}
	if r.Truncated() {
		x := gap{reason: gapShort, err: r.Failure()}
		if r.Scans() {
			x.scans = r.TargetType()
		}
		read.gaps = gaps{x}
	}
	return read
}

// unreadBy is the read of a place a failed read left unread: err reaches the
// flash, except a read never made (noCallMade).
func unreadBy(err error) relatedRead {
	switch {
	case errors.Is(err, errClientMissing):
		return relatedRead{gaps: gaps{{reason: gapClient}}}
	case err == nil || noCallMade(err):
		return notRead()
	}
	return relatedRead{gaps: gaps{{reason: gapCall, err: err}}}
}

// pagedRead is what a PageAll walk says beside the items it returned: short
// when it stopped at its cap, unread with the failure when a page failed, so
// the items of the pages before it stay a lower bound.
func pagedRead(complete bool, err error) relatedRead {
	if err != nil {
		return unreadBy(err)
	}
	return relatedRead{gaps: shortWalk(complete)}
}

// joinReads is the read of a relation that lives in several places: every id
// any place found, and every reason any place was left incomplete.
func joinReads(reads ...relatedRead) relatedRead {
	var out relatedRead
	for _, r := range reads {
		out.ids = append(out.ids, r.ids...)
		out.rows = append(out.rows, r.rows...)
		out.unsettled = append(out.unsettled, r.unsettled...)
		out.gaps = append(out.gaps, r.gaps...)
		out.heuristic = out.heuristic || r.heuristic
	}
	return out
}

// relatedAnswer is the rule: exact when every place was read whole; a lower
// bound when a place was read only in part, or not read beside rows found
// elsewhere; unknown when a place was not read and nothing was found, that
// place's error when its one call failed; a proven 0 only when everything was
// read and held nothing. The failed reads are reported with any of them but an
// exact answer.
func relatedAnswer(target string, r relatedRead) resource.RelatedCheckResult {
	res := relatedState(target, r).WithRows(r.rows)
	failure := r.gaps.failure()
	switch {
	case res.Truncated():
		return res.WithFailure(failure).WithDrill(distinct(r.unsettled), slices.ContainsFunc(r.gaps, func(x gap) bool { return x.scans == target }))
	case res.State() == domain.RelatedResolved:
		return res
	case r.gaps.has(gapCall):
		return ReadFailed(target, failure)
	}
	return res.WithFailure(failure)
}

func relatedState(target string, r relatedRead) resource.RelatedCheckResult {
	ids := distinct(r.ids)
	slices.Sort(ids)
	switch {
	case r.atMostOne && len(ids) == 1:
		return resource.KnownRelated(target, ids, false)
	case r.gaps.has(gapClient) || len(ids) == 0 && r.gaps.has(gapPlace, gapCall):
		return resource.UnknownRelated(target)
	case r.heuristic && (len(ids) > 0 || r.gaps.Any()):
		h := resource.HeuristicRelated(target, ids)
		if r.gaps.Any() {
			return h.PartialScan()
		}
		return h
	case r.gaps.Any():
		return resource.KnownRelated(target, ids, true)
	case len(ids) == 0:
		return resource.ProvenZero(target, "every place the relation lives")
	}
	return resource.KnownRelated(target, ids, false)
}

// rowReads tallies a reverse scan's per-row reads: the rows read, and the
// rows that could not be, with the errors that say why.
type rowReads struct {
	read, unread int
	failed       []failedRead
}

// failedRead is one row's read that failed, and why.
type failedRead struct {
	id  string
	err error
}

// readPlaces is readEach for reads whose answer is a relatedRead: a place the
// deadline stopped is one not read.
func readPlaces[T any](ctx context.Context, places []T, read func(ctx context.Context, place T) relatedRead) []itemRead[T, relatedRead] {
	reads := readEach(ctx, places, func(ctx context.Context, place T) (relatedRead, error) { return read(ctx, place), nil })
	for i, got := range reads {
		if got.err != nil {
			reads[i].answer = unreadBy(got.err)
		}
	}
	return reads
}

// readRegions is readPlaces for references each Region holds some of, keyed by
// Region: the reads regionalAnswer takes.
func readRegions(ctx context.Context, byRegion map[string][]string, read func(ctx context.Context, region string, refs []string) relatedRead) map[string]relatedRead {
	reads := make(map[string]relatedRead, len(byRegion))
	for _, got := range readPlaces(ctx, slices.Sorted(maps.Keys(byRegion)), func(ctx context.Context, region string) relatedRead {
		return read(ctx, region, byRegion[region])
	}) {
		reads[got.item] = got.answer
	}
	return reads
}

// missed records a row that could not be read without a call being made.
func (s *rowReads) missed() { s.unread++ }

// fail records a row whose read failed with err. A missing client or a row
// without the key its call takes made no call, so it is no failure to report.
func (s *rowReads) fail(id string, err error) {
	s.unread++
	if !noCallMade(err) {
		s.failed = append(s.failed, failedRead{id, err})
	}
}

// answer reports the scan: the ids found over a list read with gaps open. A row not read makes the count a lower bound, no row read makes
// it unknown, and the failures under op reach the flash.
func (s rowReads) answer(target, op string, ids []string, open gaps) resource.RelatedCheckResult {
	failures := make([]Failure, len(s.failed))
	for i, f := range s.failed {
		failures[i] = FailedCall(f.id, f.err)
	}
	if s.unread > 0 {
		reason := gapFailed
		if s.read == 0 {
			reason = gapPlace
		}
		open = append(slices.Clone(open), gap{reason: reason, err: AggregateFailures(op, failures, s.read+s.unread)})
	}
	return relatedAnswer(target, relatedRead{ids: ids, gaps: open})
}

// relatedResultTrunc is the answer of a checker that searched: ids found, and
// why the search stopped short.
func relatedResultTrunc(target string, ids []string, open gaps) resource.RelatedCheckResult {
	return relatedAnswer(target, relatedRead{ids: ids, gaps: open})
}

// foundNone is the answer of a checker that read place, the one place its
// relation lives, and found it empty.
func foundNone(target, place string) resource.RelatedCheckResult {
	_ = place
	return relatedAnswer(target, relatedRead{})
}

// keyMissing is the answer of a checker whose source row lacks key, the id,
// ARN or name it would ask AWS with: nothing was read, so the answer is
// unknown, never a proven 0.
func keyMissing(target, key string) resource.RelatedCheckResult {
	_ = key
	return NotRead(target)
}

// NotRead is the answer of a checker that could not read where its relation
// lives and found nothing: unknown.
func NotRead(target string) resource.RelatedCheckResult {
	return relatedAnswer(target, notRead())
}

// ReadFailed is the answer of a checker whose read failed before it found
// anything: the row carries err. A read that fails after rows were found
// reports them partial through relatedAnswer instead. A read never made — no
// client for it, or a row whose details are not read yet — is unknown, not
// failed.
func ReadFailed(target string, err error) resource.RelatedCheckResult {
	if noCallMade(err) {
		return NotRead(target)
	}
	return resource.ErrorRelated(target, err)
}

// noCallMade reports whether err says a read was never sent: the session has
// no client for it, or the row it would read from carries no details yet. It
// is the one test of that; every mapping of a read's error goes through it.
func noCallMade(err error) bool {
	return errors.Is(err, errClientMissing) || errors.Is(err, errRawStructMissing)
}

// alsoRead is r once a second place the checker read is folded in: a partial
// place makes a count a lower bound, an unread one a lower bound or, with
// nothing found, unknown or its error, and its failure reaches the flash. The
// place is read where r was, so r's Region stays the answer's.
func alsoRead(r resource.RelatedCheckResult, place relatedRead) resource.RelatedCheckResult {
	if !place.gaps.Any() {
		return r
	}
	return relatedAnswer(r.TargetType(), joinReads(readOf(r), place)).WithRegion(r.Region())
}

// relatedFanOutCap bounds the calls a checker makes one per target row, for
// a relation AWS offers no reverse read of (docs/related-resources.md rule 7).
const relatedFanOutCap = EnrichmentCap

// fanOut is the part of rows a checker reads one call each for, and the gap
// the cap left when it stopped the walk.
func fanOut[T any](rows []T) ([]T, gaps) {
	if len(rows) > relatedFanOutCap {
		return rows[:relatedFanOutCap], shortWalk(false)
	}
	return rows, nil
}

// heuristicResult is the answer of a pivot that matches by a property every
// related resource must share with the source but unrelated ones may share
// too: the matches are candidates, and a complete scan that found none is a
// proven zero.
func heuristicResult(target string, ids []string, open gaps) resource.RelatedCheckResult {
	return relatedAnswer(target, relatedRead{ids: ids, gaps: open, heuristic: true})
}

// candidatesResult is heuristicResult for a property a related resource may
// lack: its matches are candidates, and a complete scan that found none has
// not read where the relation lives, so it is no answer.
func candidatesResult(target string, ids []string, open gaps) resource.RelatedCheckResult {
	if len(ids) == 0 && !open.Any() {
		return NotRead(target)
	}
	return heuristicResult(target, ids, open)
}

// unreadZero is what a checker owes when it found nothing and could not read
// its source row. A disk-cache replay carries no RawStruct, so a zero there is
// a claim about a row nobody looked at — the checker had no filter to scan
// with, and "none" and "we have not looked" are not the same answer.
//
// Everything else passes through untouched: anything the checker did find, an
// error, an already-unknown, and a truncated zero — a truncated result means a
// real list was read with whatever filter the row's Fields could supply, and
// that lower bound is honest whether or not the RawStruct was there.
func unreadZero(res resource.Resource, r resource.RelatedCheckResult) resource.RelatedCheckResult {
	if res.RawStruct != nil {
		return r
	}
	return zeroUnknown(r)
}

func zeroUnknown(r resource.RelatedCheckResult) resource.RelatedCheckResult {
	if r.State() != domain.RelatedResolved || r.Count() != 0 || r.Truncated() {
		return r
	}
	return NotRead(r.TargetType()).WithRegion(r.Region())
}

// DegradedRowAnswer answers a zero unknown on a degraded row: its Fields hold
// the listed identity and nothing the describe would have filled, so the zero
// is a claim about a resource nobody read.
func DegradedRowAnswer(res resource.Resource, r resource.RelatedCheckResult) resource.RelatedCheckResult {
	if res.Fields[DegradedFindingField] == "" {
		return r
	}
	return zeroUnknown(r)
}

// unreadZeroScanned is unreadZero for a checker that did read the target list.
// A zero over a population of none is proven whatever the source row could or
// could not say — no row existed for it to match — so only a zero over rows
// that were really there is a claim the source row has to back.
func unreadZeroScanned(res resource.Resource, scanned int, r resource.RelatedCheckResult) resource.RelatedCheckResult {
	if scanned == 0 {
		return r
	}
	return unreadZero(res, r)
}

// TargetClientMissing is resource.ClientMissing for the target type.
func TargetClientMissing(clients any, target string) error {
	return resource.ClientMissing(resource.TypeDef(target), clients)
}
