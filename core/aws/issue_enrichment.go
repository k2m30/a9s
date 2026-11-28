// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// issue_enrichment.go owns Wave 2 issue-enrichment shared types and helpers:
// the IssueEnricher metadata struct, InFetcherWave2Sentinel, the result/func
// contracts, and truly-shared helpers used by more than one enricher file.
//
// Wave 2 enricher registrations live as the Wave2 field on each
// catalog.ResourceTypeDef literal in the catalog_<category>.go files. Read
// access goes through awsclient.Wave2EnricherFor / awsclient.AllWave2 in
// wave2.go.
package aws

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/aws/smithy-go"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// IssueEnricher carries a Wave 2 IssueEnricherFunc plus scheduling metadata.
// Priority controls Wave 2 dispatch order: lower values run first.
// The default priority is 100; batchable (cheap) enrichers use 10.
//
// Distinct from resource.DetailEnricher (core/resource/enricher.go) which
// is the on-demand detail-view enricher contract.
type IssueEnricher struct {
	Fn       IssueEnricherFunc
	Priority int // lower runs first; default 100
	// Reads names the resource types whose ResourceCache this enricher scans.
	// Dispatch (Core.probeEnrichmentRows) hands it those entries and no
	// others, so this is the one place a cross-cache read is declared.
	Reads []string
	// ReadsNonLive keeps the rows whose lifecycle class is tearing down,
	// ended or pending deletion in the rows the runner hands this enricher,
	// for a pass whose answer exists only once a resource has stopped.
	ReadsNonLive bool
	// Signals are the type's independent Wave 2 reads. A type that declares
	// them is run by runSignals, which answers and marks each (row, signal)
	// on its own, and its Fn runs the same signals. A type without them runs
	// Fn through legacyRun.
	Signals []signal
}

// Signal is one independent Wave 2 read and the verdict it gives a row. The
// framework (runSignals) runs it: it filters the rows through Applies before
// the cap, reads once per row, once per Key or once for the account, keeps a
// failing shared read's error for the whole pass, records each failure once,
// marks every (row, signal) it could not answer with the cause, writes every
// declared field of a judged row (empty when the judge gave no value), and
// tells the fold which codes the answer replaces.
//
// Exactly one of Read and Account is set. Codes lists every code the signal
// can raise and Fields every Fields key it can write; a judge that raises or
// writes anything else is a declaration error and panics.
type Signal[T any] struct {
	Name   string
	Codes  []domain.FindingCode
	Fields []string
	// Applies keeps the rows the signal can answer for; nil keeps every row.
	// A row it drops is judged answered with nothing, so the signal's codes
	// clear and its fields are written empty.
	Applies func(r resource.Resource) bool
	// Key names the shared read a row needs, for a read many rows answer
	// from: Read runs once per key, with the first row that names it. Nil
	// reads once per row.
	Key func(r resource.Resource) string
	// Account is the one read that answers every row of the pass. A row its
	// answer does not name is judged on the zero answer when the read
	// returned no error, and is marked with the error's cause when it did.
	Account func(ctx context.Context, p SignalPass) (map[string]T, error)
	Read    func(ctx context.Context, p SignalPass, r resource.Resource) (T, error)
	// Judge states the row's verdict into out under r.ID, through
	// setWave2Finding and out.FieldUpdates. A non-nil return marks the row
	// not inspected for this signal with the error's cause (notInspected for
	// a cause that is no failing call); what it raised still lands.
	Judge func(out *IssueEnricherResult, r resource.Resource, answer T) error
}

// SignalPass is what a signal's read is handed: the session's clients, the
// sibling lists the enricher declares in Reads, and the rows of the pass.
// OnDemand is set for the one-row check a detail open runs, where an account
// read asks about those rows alone.
type SignalPass struct {
	Clients  *ServiceClients
	Cache    resource.ResourceCache
	Rows     []resource.Resource
	OnDemand bool
}

// notInspected is what a read or a judge returns when a row could not be
// judged for a reason that is no failing call: an incomplete sibling list, a
// version AWS does not list. The cause is what the row records; nothing is
// recorded as a failure.
func notInspected(cause string) error { return checkErr(cause) }

type checkErr string

func (e checkErr) Error() string { return string(e) }

// InFetcherWave2Sentinel returns zero findings, zero issues, not truncated,
// and never fails.
//
// No catalog entry registers it: a type is Wave-2-covered when it declares
// a finding with Source "wave2". It is the benign Fn the enrichment-queue
// and refresh tests register when they need an enricher that is present and
// does nothing.
func InFetcherWave2Sentinel(_ context.Context, _ *ServiceClients, _ []resource.Resource, _ resource.ResourceCache) (IssueEnricherResult, error) {
	return IssueEnricherResult{
		Findings:         map[string][]domain.Finding{},
		AttentionDetails: map[string]map[domain.FindingCode]domain.AttentionDetail{},
		TruncatedIDs:     map[string]string{},
		FieldUpdates:     map[string]map[string]string{},
	}, nil
}

// EnrichmentCap is the maximum number of per-resource API calls for non-batchable enrichers.
const EnrichmentCap = 50

// EnrichmentParallelism bounds concurrent per-resource API calls in Wave-2
// enrichers that fan out via aws.ForEachParallel. Kept well under typical AWS
// service-side throttling limits (the SDK retryer still retries a throttled
// call as a second line of defense against bursts); 8 gives a meaningful wall-clock
// speedup over a sequential loop without materially increasing the odds of
// tripping per-second rate limits on accounts with default quotas.
const EnrichmentParallelism = 8

// PerParentPageCap limits per-parent pagination walks in enrichers to avoid
// runaway enumeration on huge tenants. When hit, the emitted count is marked
// with a "+" suffix (resource.FormatTruncated) and nothing else: the resource
// WAS inspected and the enricher's other checks on it stand, so the row must
// never be added to TruncatedIDs. That is the whole reason this bound is not
// EnrichmentCap's helper family — EnrichmentCap marks rows nobody looked at,
// this one marks a number that may be short. See docs/architecture.md,
// "A cap marks whichever fact it made uncertain".
const PerParentPageCap = 10

// isInstanceARN reports whether ref is an RDS DB instance ARN ("db:<id>"),
// not a cluster, snapshot, or other resource.
func isInstanceARN(ref string) bool {
	a, ok := ARNForService(ref, "rds")
	return ok && strings.HasPrefix(a.Resource, "db:")
}

// formatDate formats a *time.Time as "2006-01-02" or returns "" for nil.
func formatDate(t interface{ Format(string) string }) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02")
}

// Wave2EmissionObserver, when non-nil, receives every Finding setWave2Finding
// builds, before the same-code collapse below keeps only the first emission of
// a code. Nothing in the app installs one — it is the only seam from which the
// phrase/severity/detail a second emission of a (resourceID, code) carries is
// observable at all, since the collapse discards it.
//
// An observer must be safe for concurrent use: enrichers emit from
// ForEachParallel workers, and not all of them hold a lock across the call.
var Wave2EmissionObserver func(resourceID string, f domain.Finding)

// setWave2Finding writes a Wave-2 Finding + AttentionDetail pair into the
// IssueEnricherResult maps. Every enricher constructs its emission via this
// helper rather than re-implementing the glyph→Severity mapping and the
// AttentionDetail{Rows: …} packing in every file.
//
// The wording is the one the code's catalog.FindingDef declares; values fill
// its "<…>" slots left to right, so an enricher measuring a count passes the
// count and never a sentence. The detail sentence comes from the same
// declaration.
//
// rows MAY be nil; the helper omits the AttentionDetail entry when empty so a
// nil-row finding does not surface an empty Attention section.
//
// Append-style: calling this a second time for the same resourceID with a
// DIFFERENT code (an enricher with two independently-evaluated conditions on
// the same resource, e.g. opensearch's update-forced + encryption-off)
// appends the new Finding to r.Findings[resourceID] rather than overwriting
// it — every independently-evaluated condition survives as its own Finding,
// with its own Phrase/Detail/Code, never demoted into another finding's
// supporting row. ApplyWave2ToRow (core/runtime/helpers.go) folds the whole
// slice onto domain.Resource.Findings, and colorFromAnyFinding/
// buildAttentionEntries/domain.StatusPhrase already reads the whole slice for
// worst-severity color, one Attention entry per issue-severity finding, and
// the stacked "<top> (+N)" list phrase respectively.
//
// Calling it again with the SAME code is one condition found on a second item
// of the same resource — a second stage of one API, a second container of one
// task. The resource states that condition once, so the Finding is not
// repeated, and the new rows are appended to the (resourceID, code) entry, the
// way addWave1Rows appends. Assigning instead would leave the reader told
// about the last offending item with nothing to say the others were inspected.
//
// rows, when non-empty, accumulate on this (resourceID, code) pair's
// AttentionDetail entry — keyed by the Finding's own Code, so a second
// independently-evaluated condition on the same resourceID (its own Code)
// records its own rows without disturbing the first condition's entry.
// ApplyWave2ToRow looks up each appended Finding's AttentionDetail by
// (resourceID, Code), so every condition keeps its own supporting rows.
//
// The caller is responsible for initialising r.Findings and (when emitting
// rows) r.AttentionDetails before calling this helper. The IssueEnricherResult
// godoc requires both reference fields be non-nil on a successful return.
func setWave2Finding(
	r *IssueEnricherResult,
	resourceID string,
	code domain.FindingCode,
	rows []domain.DetailRow,
	values ...string,
) {
	addWave2Finding(r, resourceID, wave2Finding(code, values...), rows)
}

// addWave2Finding is setWave2Finding for a Finding a shared predicate already
// built with wave2Finding — the one the row colorer also runs — so the
// condition is written once.
func addWave2Finding(r *IssueEnricherResult, resourceID string, f domain.Finding, rows []domain.DetailRow) {
	code := f.Code
	if Wave2EmissionObserver != nil {
		Wave2EmissionObserver(resourceID, f)
	}
	if !slices.ContainsFunc(r.Findings[resourceID], func(g domain.Finding) bool { return g.Code == code }) {
		r.Findings[resourceID] = append(r.Findings[resourceID], f)
	}

	if len(rows) > 0 {
		if r.AttentionDetails == nil {
			r.AttentionDetails = make(map[string]map[domain.FindingCode]domain.AttentionDetail)
		}
		if r.AttentionDetails[resourceID] == nil {
			r.AttentionDetails[resourceID] = make(map[domain.FindingCode]domain.AttentionDetail, 1)
		}
		ad := r.AttentionDetails[resourceID][code]
		ad.Rows = capRows(ad.Rows, rows)
		r.AttentionDetails[resourceID][code] = ad
	}
}

// wave2Finding builds a Wave-2 Finding carrying the phrase and detail its
// code declares. It is the Wave-2 counterpart of wave1Finding: the two are the
// only places a domain.Finding is constructed, so a wording, a sentence and a
// Source string each have one owner.
//
// Source is the bare provenance class. The type-qualified form the readers
// test for ("wave2:<short>") is stamped by runtime.ApplyWave2ToRow, which
// holds the registry entry the result is being merged under and is therefore
// the only thing that knows which type's enricher ran. values fill the
// declared phrase's "<…>" slots left to right, and the severity is the code's.
func wave2Finding(code domain.FindingCode, values ...string) domain.Finding {
	return domain.Finding{
		Code:     code,
		Phrase:   fillPhrase(catalog.Phrase(code), values...),
		Detail:   catalog.Detail(code),
		Severity: catalog.Severity(code),
		Source:   "wave2",
	}
}

// MarkSkipped records one item from a failed batch call: it sets
// result.TruncatedIDs[id] so the row renders "?" instead of vanishing, and
// records the failure for AggregateFailures to fold into the caller's
// composite error. Every Wave 2 enricher that iterates batched AWS calls
// (DescribeTasks, DescribeServices, …) MUST call this once per item in a
// failed batch: the mark is the only record that the row was not inspected,
// which the list view, the scan status and the issue badge's lower bound all
// read.
//
// A resource that went away between the list call and this one is the
// exception, and it is decided here rather than at each of the call sites:
// the row is still uninspected — a9s learned nothing about it — but nothing
// failed, so it is not a failure the operator has to account for. That is
// IsNotFoundErr's contract, and putting it at one site is what keeps every
// enricher's aggregate honest without each of them remembering the rule.
//
// Two more errors name no refused call, and are decided here for the same
// reason. errPageCap is a9s's own bound: the row reads CheckPageCap and
// nothing failed. An UnusableAnswerErr is an answer that came back short, recorded
// through MarkUnusable so the row names the call and the missing field.
func MarkSkipped(result *IssueEnricherResult, id string, failures *[]Failure, err error) {
	cause, failure, failed := skipCause(id, err)
	markUninspected(result, id, cause)
	if failed {
		*failures = append(*failures, failure)
	}
}

// skipCause is the one classification of an error a row could not be
// inspected through: the cause the row records, and the failure to aggregate
// when the error is one (failed false for a9s's own bounds, a notInspected
// cause and a resource that went away).
func skipCause(id string, err error) (cause string, failure Failure, failed bool) {
	if c, ok := errors.AsType[checkErr](err); ok {
		return string(c), Failure{}, false
	}
	if unusable, ok := errors.AsType[UnusableAnswerErr](err); ok {
		return unusable.Error(), UnusableAnswer(id, unusable.Error()), true
	}
	if fault, ok := errors.AsType[signalFault](err); ok {
		return fault.Error(), UnusableAnswer(id, fault.Error()), true
	}
	if IsNotFoundErr(err) {
		return checkOf(err), Failure{}, false
	}
	return checkOf(err), FailedCall(id, err), true
}

// errPageCap is what a per-row walk returns when it stopped at
// PerParentPageCap before the page that decides its check: a9s's own bound,
// which MarkSkipped records as CheckPageCap and never as a failed call.
var errPageCap = notInspected(CheckPageCap)

// errWalkCap is what an account walk returns when it stopped at
// EnrichmentCap pages: the rows it never named read CheckCap, and the
// on-demand check asks about each of them alone.
var errWalkCap = notInspected(CheckCap)

// mergeRowResult folds one row's result and its failures into the shared ones
// under mu. A parallel enricher evaluates each row into a result of its own
// with the lock released, and holds it for this merge alone.
//
// A code already raised on an ID is not raised again and supporting rows go
// through capRows, so two rows carrying the same ID — one resource listed
// twice — merge exactly as setWave2Finding collapses them inside a single
// result: the condition is stated once and every listing's rows are kept.
func mergeRowResult(mu *sync.Mutex, shared *IssueEnricherResult, sharedFailures *[]Failure, row IssueEnricherResult, rowFailures []Failure) {
	mu.Lock()
	defer mu.Unlock()

	for id, findings := range row.Findings {
		for _, f := range findings {
			if slices.ContainsFunc(shared.Findings[id], func(g domain.Finding) bool { return g.Code == f.Code }) {
				continue
			}
			shared.Findings[id] = append(shared.Findings[id], f)
		}
	}
	for id, check := range row.TruncatedIDs {
		markUninspected(shared, id, check)
	}
	for id := range row.Unreached {
		markUnreached(shared, id)
	}
	if len(row.FieldUpdates) > 0 && shared.FieldUpdates == nil {
		shared.FieldUpdates = make(map[string]map[string]string)
	}
	for id, fields := range row.FieldUpdates {
		if shared.FieldUpdates[id] == nil {
			shared.FieldUpdates[id] = make(map[string]string, len(fields))
		}
		maps.Copy(shared.FieldUpdates[id], fields)
	}
	if len(row.AttentionDetails) > 0 && shared.AttentionDetails == nil {
		shared.AttentionDetails = make(map[string]map[domain.FindingCode]domain.AttentionDetail)
	}
	for id, byCode := range row.AttentionDetails {
		if shared.AttentionDetails[id] == nil {
			shared.AttentionDetails[id] = make(map[domain.FindingCode]domain.AttentionDetail, len(byCode))
		}
		for code, detail := range byCode {
			kept := shared.AttentionDetails[id][code]
			kept.Rows = capRows(kept.Rows, detail.Rows)
			shared.AttentionDetails[id][code] = kept
		}
	}
	*sharedFailures = append(*sharedFailures, rowFailures...)
}

// newRowResult is the per-row result a worker fills before mergeRowResult
// folds it in. Every map the Wave-2 helpers write to is present, so
// setWave2Finding, MarkSkipped and a field update can be called on it without
// each worker remembering which maps they need.
func newRowResult() IssueEnricherResult {
	return IssueEnricherResult{
		Findings:     make(map[string][]domain.Finding),
		TruncatedIDs: make(map[string]string),
		FieldUpdates: make(map[string]map[string]string),
	}
}

// checkOf names the check an error came from: the SDK writes the operation
// into the error's own fields, so the call that refused is read off the error
// rather than repeated at each of the seventy-odd mark sites. Returns "" when
// the error names no operation — a row whose check has no name is still
// uninspected, and every surface says so without the ": <check>" half.
//
// A call the Wave 2 deadline cut off names the deadline, not the operation:
// nothing refused it, and the row reads the way ForEachRow marks one it never
// started.
func checkOf(err error) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return CheckDeadline
	}
	if opErr, ok := errors.AsType[*smithy.OperationError](err); ok {
		return opErr.OperationName
	}
	return ""
}

// CheckCap is what a row records when nothing refused: a9s stopped at one of
// its own bounds before reaching the row, so the row was never looked at and
// there is no failing call to name. It is the one mark the runtime acts on:
// opening such a row's detail runs its checks on demand (KindEnrichRow),
// since nothing but a9s's own bound stood between the row and an answer.
const CheckCap = "stopped at the inspection cap"

// CheckPageCap is what a row records when its own walk stopped at
// PerParentPageCap pages before the page that decides the check. Nothing
// refused, and the on-demand check would walk the same pages again, so it is
// not run for it.
const CheckPageCap = "stopped at the page limit for one resource"

// CheckDeadline is what a row records when the Wave 2 deadline stopped the
// loop before the row's check was sent: nothing refused, and nothing looked.
const CheckDeadline = "stopped at the Wave 2 deadline"

// checkListIncomplete names the check a row did not get because the sibling
// list its rule joins against is not loaded, or not loaded in full: the rule
// cannot tell "absent" from "on a page nobody read", so it did not run.
func checkListIncomplete(shortName string) string { return shortName + " list incomplete" }

// completeList is the one reader of another type's cached list for a finding
// and for a pivot that matches on what a row's details say. It returns the
// rows the session holds of shortName, and check empty only when they are the
// whole list (CachedList, not truncated) and every row's details were read
// (anyDegraded): a row whose describe failed may be the one that refers to
// this row. With check set the rows still say what they hold, but nothing
// absent from them is known to be absent: a finding that needs "none of
// shortName refers to this row" marks the row not inspected under check
// instead.
func completeList(cache resource.ResourceCache, shortName string) (rows []resource.Resource, check string) {
	rows, check = completeIDList(cache, shortName)
	if check == "" && anyDegraded(rows) {
		check = checkListIncomplete(shortName)
	}
	return rows, check
}

// completeIDList is completeList for a finding that matches a row of
// shortName by its ID or name, which a row whose details could not be read
// still carries: the rows are whole when the list is.
func completeIDList(cache resource.ResourceCache, shortName string) (rows []resource.Resource, check string) {
	rows, truncated, ok := cachedRelatedList(cache, shortName)
	if !ok || truncated {
		return rows, checkListIncomplete(shortName)
	}
	return rows, ""
}

// fanOutRefs calls read once per item, up to relatedFanOutCap, and gathers
// the references the answers name, for a finding that needs "nothing refers
// to this row" from a relation AWS offers no reverse read of. check is op
// when the session has no client for it (connected false) or a read failed,
// and CheckCap when the cap or a page cap left items unread; the failures
// come back under op, each named by idOf.
func fanOutRefs[T any](ctx context.Context, items []T, op string, connected bool, idOf func(T) string, read func(context.Context, T) ([]string, error)) (refs []string, check string, err error) {
	if len(items) == 0 {
		return nil, "", nil
	}
	if !connected {
		return nil, op, nil
	}
	items, capped := fanOut(items)
	if capped {
		check = CheckCap
	}
	var mu sync.Mutex
	var failures []Failure
	loopErr := ForEachParallel(ctx, len(items), EnrichmentParallelism, func(i int) {
		found, err := read(ctx, items[i])
		mu.Lock()
		defer mu.Unlock()
		refs = append(refs, found...)
		switch {
		case err == nil || IsNotFoundErr(err):
		case errors.Is(err, errPageCap):
			check = cmp.Or(check, CheckCap)
		default:
			check = op
			failures = append(failures, FailedCall(idOf(items[i]), err))
		}
	})
	if loopErr != nil {
		check = cmp.Or(check, CheckDeadline)
	}
	return refs, check, errors.Join(loopErr, AggregateFailures(op, failures, len(items)))
}

// CheckOwnAccountUnknown is what a row records when its policy names an
// account-shaped principal and neither the session nor the resource's ARN
// names the owning account: whether the grant is foreign cannot be told, so
// the cross-account check did not run.
const CheckOwnAccountUnknown = "own account unknown"

// markUninspected is the one writer of result.TruncatedIDs. check names what
// did not answer for this row — the failing API call, or CheckCap when a9s's
// own bound is what stopped short. Every other recorder in this file routes
// through it, and no enricher writes the set itself: a direct write reaches
// the session with the row and without the check, which is the shape the
// operator cannot act on.
//
// A row already carrying a named check keeps it: the first check to refuse is
// the one the operator chases, and a later cap on the same row would otherwise
// overwrite a real denial with a bound. The one exception is an incomplete
// sibling list: it names no call, and a call that refused on the same row is
// what the operator can act on.
func markUninspected(result *IssueEnricherResult, id, check string) {
	if id == "" {
		return
	}
	markUnreached(result, id)
	if prev, ok := result.TruncatedIDs[id]; ok && prev != "" && !isListIncomplete(prev) {
		return
	}
	result.TruncatedIDs[id] = check
}

// isListIncomplete reports whether cause is a checkListIncomplete cause: it
// names no call, so a cause that does is the one the operator acts on.
func isListIncomplete(cause string) bool { return strings.HasSuffix(cause, checkListIncomplete("")) }

// markUnreached is the one writer of result.Unreached: the enricher gave no
// answer for this row. markUninspected calls it for every marked row; a pass
// that fills a column and decides no finding calls it alone, since none of
// the row's checks went unrun and "not inspected" would be false.
func markUnreached(result *IssueEnricherResult, id string) {
	if id == "" {
		return
	}
	if result.Unreached == nil {
		result.Unreached = make(map[string]struct{})
	}
	result.Unreached[id] = struct{}{}
}

// UnusableAnswerErr is what a helper returns when the service answered and the
// answer carries no field to read. Returning a nil error there says "read it,
// there is nothing" — the one thing a call that answered nothing must not
// claim — and returning a bare error says a call refused, which is a different
// fact with a different cause. Callers recognise it with errors.As and record
// through MarkUnusable, so the row names the call that came back short.
type UnusableAnswerErr struct {
	// Call is the API operation that answered without the field.
	Call string
	// Field names what was missing, in the words the operator reads.
	Field string
}

func (e UnusableAnswerErr) Error() string { return e.Call + " returned no " + e.Field }

// MarkUnusable records an item the service answered for without the field the
// enricher needs — a summary the response omitted, a name the batch did not
// come back with. There is no error to classify, so a9s states the cause
// itself; the row is uninspected either way.
func MarkUnusable(result *IssueEnricherResult, id string, failures *[]Failure, cause string) {
	markUninspected(result, id, cause)
	*failures = append(*failures, UnusableAnswer(id, cause))
}

// resourceIDsOf is capAtEnrichmentCap's idsOf for the common case: a work list
// of resources, where inspecting one item decides exactly its own row.
func resourceIDsOf(r resource.Resource) []string { return []string{r.ID} }

// resourceIDs is ForEachRow's ids for a work list of resources.
func resourceIDs(resources []resource.Resource) []string {
	ids := make([]string, len(resources))
	for i, r := range resources {
		ids[i] = r.ID
	}
	return ids
}

// capAtEnrichmentCap keeps the items the check applies to, trims them to
// EnrichmentCap and records every row the dropped eligible items would have
// answered for as uninspected. A cap is a limit on what a9s looked at, so the
// rows past it are "?" and never clean. Filtering comes first so the cap is
// spent on rows the check can answer for; an ineligible item has no answer to
// give and is neither returned nor marked. A nil eligible keeps every item.
//
// idsOf maps one work item to the resource IDs its inspection decides, which is
// the item's own ID for a list of resources and every task on a definition for
// a list grouped by a shared key.
func capAtEnrichmentCap[T any](result *IssueEnricherResult, items []T, eligible func(T) bool, idsOf func(T) []string) []T {
	if eligible != nil {
		kept := make([]T, 0, len(items))
		for _, item := range items {
			if eligible(item) {
				kept = append(kept, item)
			}
		}
		items = kept
	}
	if len(items) <= EnrichmentCap {
		return items
	}
	for _, item := range items[EnrichmentCap:] {
		for _, id := range idsOf(item) {
			markUninspected(result, id, CheckCap)
		}
	}
	return items[:EnrichmentCap]
}

// fieldOnlyCap bounds a pass that fills a list column and decides no finding.
// The rows past the cap are not marked — none of their checks went unrun — and
// are recorded unreached, so their column keeps what an earlier answer wrote.
func fieldOnlyCap[T any](result *IssueEnricherResult, items []T, idsOf func(T) []string) []T {
	if len(items) <= EnrichmentCap {
		return items
	}
	for _, item := range items[EnrichmentCap:] {
		for _, id := range idsOf(item) {
			markUnreached(result, id)
		}
	}
	return items[:EnrichmentCap]
}

// IssueEnricherResult is the typed return value of a Wave 2 issue enricher.
//
//   - TruncatedIDs: per-resource truncation. Key = Resource.ID that could not be
//     fully inspected (API error on that resource, page cap hit during a
//     per-parent paginated walk, etc.). The UI renders "?" on just that row
//     instead of a global banner. An ID appearing here MUST NOT also appear in
//     Findings unless the partial data was still usable. A cut that leaves a
//     row unanswered marks the row: the marks, read against the catalog's
//     severities (runtime issueLowerBound), are the only record that the
//     issue count may be short and that the scan was partial.
//
//   - Unreached: the rows the enricher gave no answer for, written by
//     markUnreached alone — through every mark, and through the field-only
//     cap and loop, which mark nothing. FieldUpdates for an answered row need
//     carry only the values it has: the runner writes every
//     IssueEnricherFieldKeys key it left out as empty on every handed row not
//     in Unreached, so a value an earlier answer wrote does not outlive the
//     answer, and a row nobody reached keeps it.
//
//   - Findings: map from Resource.ID → []domain.Finding. The enricher emits
//     one entry per independently-evaluated Wave-2 condition for the
//     resource (a single-condition enricher always emits a one-element
//     slice). May contain entries for resources NOT in the input slice
//     (account-wide enrichers). Enrichers that receive API identifiers in a
//     different form (e.g., ARNs) MUST normalize to Resource.ID before
//     writing to Findings.
//
//   - AttentionDetails: per-resource, per-Code supporting rows for the Wave-2
//     Finding(s), keyed by Resource.ID then by the owning Finding's Code.
//     Only entries with non-empty rows are emitted. Keying by Code (rather
//     than Resource.ID alone) lets each independently-evaluated condition on
//     the same resource carry its own supporting rows without one condition's
//     rows crowding out another's.
//
//   - FieldUpdates: map from Resource.ID → (fieldKey → value). Same normalization
//     rule applies.
//
// MAY have empty maps but MUST NOT be nil for any reference field on
// success — initialize each with `make(...)` before returning.
type IssueEnricherResult struct {
	TruncatedIDs map[string]string
	Unreached    map[string]struct{}
	// Marks is the per-(row, signal) record TruncatedIDs projects: row ID to
	// signal name to the cause that signal could not answer through. Only a
	// type that declares Signals has it.
	Marks map[string]map[string]string
	// Answered names, for a row the result speaks for only in part, the codes
	// of every signal that did answer it. The fold replaces those codes and
	// keeps the row's others. A row with no entry is folded whole, or, when
	// it is in TruncatedIDs, by the codes the result carries for it.
	Answered map[string][]domain.FindingCode
	Findings map[string][]domain.Finding
	// AttentionDetails carries per-resource, per-Code supporting rows for the
	// Wave-2 Finding(s) emitted in Findings. Keyed by Resource.ID then by the
	// owning Finding's Code — the target shape domain.Resource.AttentionDetails
	// already uses one layer down, threaded up through this result so every
	// independently-evaluated condition on a resource keeps its own rows.
	// Enrichers MAY omit an entry when no rows accompany a given finding.
	AttentionDetails map[string]map[domain.FindingCode]domain.AttentionDetail
	// FieldUpdates carries per-resource Fields[] mutations the enricher wants
	// merged into the cached row. Keyed by resource ID, then by field key.
	// Used by list columns and Color funcs that need access to Wave-2-derived
	// data without subscribing to the Findings stream separately.
	// MUST NOT be nil if the enricher writes any updates; use
	// make(map[string]map[string]string).
	FieldUpdates map[string]map[string]string
}

// IssueEnricherFunc is a pluggable function that makes additional API calls
// for a resource type and returns a typed IssueEnricherResult. The resources
// slice contains retained first-page resources from Wave 1 probes. The cache
// parameter provides sibling-type ResourceCache entries for cross-ref enrichers
// (e.g. dbi-snap reads cache["dbi"] to detect orphan/past-retention signals).
// Non-cross-ref enrichers ignore the cache via `_ resource.ResourceCache`.
// This is the Wave 2 issue-enrichment contract; distinct from on-demand DetailEnricher
// (core/resource/enricher.go) which enriches a single resource for detail views.
//
// Cache invariant — read-only shallow snapshot:
// The TUI dispatcher (internal/tui/probe_adapter.go probeEnrichment tea.Cmd wrapper)
// invokes (*Core).ProbeEnrichment, which builds the cache once at dispatch time via
// (*Core).BuildResourceCacheSnapshot in core/runtime/probes.go and passes the
// entries its IssueEnricher.Reads names, in a fresh map, by value. The map
// and its ResourceCacheEntry structs are freshly allocated, but the .Resources slice header is COPIED — its backing
// array is shared with the live m.resourceCache / m.probeResources / m.lazyResourceCache
// state. Enrichers MUST treat the cache as read-only:
//   - DO NOT append to cache[k].Resources (would mutate the shared backing array
//     when len < cap, surfacing as phantom rows in the live view).
//   - DO NOT mutate fields on cache[k].Resources[i] or cache[k].Resources[i].RawStruct
//     (those are pointers / interface values shared with the running app).
//   - DO read field values, lengths, and IsTruncated freely.
//
// To derive a mutable view, append([]Resource{}, slice...) into a local
// slice first.
type IssueEnricherFunc func(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error)

// FindingRowCap bounds the supporting rows one finding shows in the detail
// Attention section. A target group can report hundreds of unhealthy targets
// and a node group dozens of health issues; without a bound one noisy
// condition pushes the rest of the resource's posture off the section.
const FindingRowCap = 10

// overflowRowFormat renders the count of rows a capped finding did not show.
const overflowRowFormat = "… +%d more"

// capRows appends incoming to the rows a finding already carries, holding the
// result at FindingRowCap rows of content plus one closing "… +K more" row. It
// is the one place the bound is applied: both sinks call it and no builder
// caps on its own.
//
// The closing row carries no label. It is not a supporting row but the
// statement that there are more of them, and under the label above it — the
// backup detail's "State", the target group's "Unhealthy target" — it reads
// as one more member of the list, a job whose state is that text. It keeps
// the last kept row's tier, so it is coloured with the list it closes.
//
// A second call for the same (resource, code) — a second pipeline stage, a
// second container of one task — reads K back out of the closing row, which
// is where the count already lives, so the cap holds over the combined rows
// and K keeps counting everything not shown.
func capRows(kept, incoming []domain.DetailRow) []domain.DetailRow {
	hidden := 0
	if n := len(kept); n > 0 {
		// Only a value capRows itself wrote is a stored count. Sscanf stops at
		// the last verb and ignores whatever follows, so "… +3 more replicas"
		// would parse as 3 and swallow the row it belongs to; rendering the
		// parse back and requiring the whole value to match rejects that, and
		// requiring a positive count rejects "… +0 more" and "… +-2 more",
		// which round-trip but which no closing row is ever written for.
		var k int
		if _, err := fmt.Sscanf(kept[n-1].Value, overflowRowFormat, &k); err == nil &&
			k > 0 && fmt.Sprintf(overflowRowFormat, k) == kept[n-1].Value {
			hidden, kept = k, kept[:n-1]
		}
	}
	for _, row := range incoming {
		if len(kept) < FindingRowCap {
			kept = append(kept, row)
			continue
		}
		hidden++
	}
	if hidden == 0 {
		return kept
	}
	return append(kept, domain.DetailRow{
		Value: fmt.Sprintf(overflowRowFormat, hidden),
		Tier:  kept[len(kept)-1].Tier,
	})
}

// sightingRule says what it means for a walked page to have named a row —
// the one fact walkAccountPages cannot read off the items it is handed.
type sightingRule bool

const (
	// oneItemPerRow: the service returns at most one item per row (a volume
	// status, a pending-actions entry, a membership of a filtered set), so a
	// row a walked page named is answered even when the walk is later cut.
	oneItemPerRow sightingRule = true
	// manyItemsPerRow: a row's items are spread over the walk (a plan's jobs),
	// so until the last page is read no row has its whole answer and a cut
	// walk leaves every one of them uninspected.
	manyItemsPerRow sightingRule = false
)

// walkAccountPages runs an account-wide paginated walk, through PageAll, bounded at
// EnrichmentCap pages and returns everything the walked pages carried.
//
// next reads one page for the given token and returns that page's items and
// the token of the page after it; a nil or empty token ends the walk, as does
// a page that fails. Between them they are the whole loop, because the bound
// is only half the rule and an enricher that writes the bound out itself
// writes the visible half only.
//
// The other half is the rows the walk never answered for. A cap limits what
// a9s looked at, not what exists, so when the walk ends early every resource
// the walked pages did not answer for is recorded as uninspected: its answer
// sat on a page nobody read, and such a row must not render as
// inspected-and-healthy. idOf maps one item to the resource ID it answers
// for, and returns "" for an item that answers for no row of this type.
//
// rule says what a sighting is worth, and it is the caller's fact rather than
// the walker's: a service that returns at most one item per row answers that
// row the moment a page names it, while a service that spreads a row's items
// across pages answers nothing until the walk reaches the end. Getting this
// wrong is silent: a backup plan seen once on page 1 reads as inspected while
// its failed job sits past the cap.
func walkAccountPages[T any](
	ctx context.Context,
	result *IssueEnricherResult,
	resources []resource.Resource,
	rule sightingRule,
	idOf func(T) string,
	next func(token *string) ([]T, *string, error),
) (items []T, pages int, err error) {
	items, complete, err := PageAll(ctx, EnrichmentCap, func(_ context.Context, token *string) ([]T, *string, error) {
		page, following, pageErr := next(token)
		if pageErr == nil {
			pages++
		}
		return page, following, pageErr
	})
	if err != nil {
		pages++
	}
	if complete {
		return items, pages, nil
	}
	seen := make(map[string]bool, len(resources))
	for _, item := range items {
		if id := idOf(item); id != "" {
			seen[id] = true
		}
	}
	// A walk a refused page ended names that call; only a walk that ran out
	// of page budget stopped at a9s's own bound.
	check := CheckCap
	if err != nil {
		check = checkOf(err)
	}
	for _, r := range resources {
		if rule == manyItemsPerRow || !seen[r.ID] {
			markUninspected(result, r.ID, check)
		}
	}
	return items, pages, err
}
