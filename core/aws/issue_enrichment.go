// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// issue_enrichment.go owns Wave 2 issue-enrichment shared types and helpers:
// the IssueEnricher metadata struct, the result contract, and truly-shared helpers used by more than one enricher file.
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
	"time"

	"github.com/aws/smithy-go"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// IssueEnricher is a type's Wave 2 signals plus scheduling metadata.
// Priority controls Wave 2 dispatch order: lower values run first.
// The default priority is 100; batchable (cheap) enrichers use 10.
//
// Distinct from resource.DetailEnricher (core/resource/enricher.go) which
// is the on-demand detail-view enricher contract.
type IssueEnricher struct {
	Priority int // lower runs first; default 100
	// Reads names the resource types whose ResourceCache this enricher scans.
	// Dispatch (Core.probeEnrichmentRows) hands it those entries and no
	// others, so this is the one place a cross-cache read is declared.
	Reads []string
	// ReadsNonLive keeps the rows whose lifecycle class is tearing down,
	// ended or pending deletion in the rows the runner hands this enricher,
	// for a pass whose answer exists only once a resource has stopped.
	ReadsNonLive bool
	// Signals are the type's independent Wave 2 reads; runSignals answers
	// and marks each (row, signal) on its own, and Run runs them.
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
// writes anything else is a declaration error and panics. A signal that
// declares no codes decides no finding, so it never marks a row, since none
// of its checks can go unrun: a row past the cap or the deadline, or whose
// call did not answer for any other reason than a refusal, keeps the value an
// earlier answer wrote; a refusal is recorded as a failure and blanks the
// fields.
type Signal[T any] struct {
	Name   string
	Codes  []domain.FindingCode
	Fields []string
	// Applies keeps the rows the signal can answer for; nil keeps every row.
	// A row it drops is judged answered with nothing, so the signal's codes
	// clear and its fields are written empty. It runs before the cap, so the
	// cap is spent only on rows it keeps.
	Applies func(p SignalPass, r resource.Resource) bool
	// Free reports a kept row that Read answers without a call (from the
	// cache, or by returning notInspected): the cap counts only the others.
	Free func(p SignalPass, r resource.Resource) bool
	// Key names the shared read a row needs, for a read many rows answer
	// from: Read runs once per key, with the first row that names it. Nil
	// reads once per row. With Batch it groups the rows one call can name.
	Key func(r resource.Resource) string
	// Account is the one read that answers every row of the pass. A row its
	// answer does not name is judged on the zero answer when the read
	// returned no error, and is marked with the error's cause when it did.
	Account func(ctx context.Context, p SignalPass) (map[string]T, error)
	// Batch makes Account one call per Batch rows of a Key, for an API that
	// names its items in the request: the rows are capped like a per-row
	// read, and each failing call marks and records every row it named.
	Batch int
	// Needs names the signals, declared before this one, whose answers this
	// one's read takes through needed: a read starts when theirs of its rows
	// have ended, and no read waits for another without the declaration.
	Needs []string
	// Proves says Read can report the row's resource gone or out of reach
	// (unreachable). A row's proving reads go first, in declaration order, its
	// other per-row and keyed reads wait for them, and a row one of them
	// reports gone has none of those made or judged. Read must not report it
	// undeclared.
	Proves bool
	Read   func(ctx context.Context, p SignalPass, r resource.Resource) (T, error)
	// Judge states the row's verdict into out under r.ID, through
	// setWave2Finding and out.FieldUpdates. A non-nil return marks the row
	// not inspected for this signal with the error's cause (notInspected for
	// a cause that is no failing call); what it raised still lands.
	Judge func(out *IssueEnricherResult, r resource.Resource, answer T) error
}

// SignalPass is what a signal's read is handed: the session's clients, the
// sibling lists the enricher declares in Reads, and the rows the read is for:
// an Account read's eligible rows, a Batch call's rows. all is every row of
// the pass, whichever signal asks. OnDemand is set for the one-row check a
// detail open runs, where an account read asks about those rows alone.
type SignalPass struct {
	Clients  *ServiceClients
	Cache    resource.ResourceCache
	Rows     []resource.Resource
	OnDemand bool
	all      []resource.Resource
	reads    *passReads
	needed   func(signal, id string) (answer any, err error)
}

// passReads is the reads of one pass that more than one signal or row asks
// for, each made once.
type passReads struct {
	mu    sync.Mutex
	reads map[string]*passRead
}

type passRead struct {
	done   chan struct{}
	answer any
	err    error
}

// passOnce is the pass's one read under key: the first caller makes it and
// every other waits for its answer, or for its own ctx to end. A failing read's error reaches every
// caller as the same *sharedErr, which the runner records once however many
// rows and signals it marks. Whichever caller comes first, the answer must be
// the same: a read for one row names the row in key, and a read for the pass
// ranges over p.all, never over the caller's p.Rows. A key read with two
// answer types is a declaration error and panics.
func passOnce[T any](ctx context.Context, p SignalPass, key string, read func(ctx context.Context) (T, error)) (T, error) {
	if p.reads == nil {
		return read(ctx)
	}
	p.reads.mu.Lock()
	r := p.reads.reads[key]
	first := r == nil
	if first {
		r = &passRead{done: make(chan struct{})}
		p.reads.reads[key] = r
	}
	p.reads.mu.Unlock()
	if first {
		func() {
			defer close(r.done)
			answer, err := guarded(key, func() (any, error) { return read(ctx) })
			r.answer = answer
			if err != nil {
				r.err = &sharedErr{err}
			}
		}()
	}
	if err := await(ctx, r.done); err != nil {
		var none T
		return none, err
	}
	answer, ok := r.answer.(T)
	if !ok && r.answer != nil {
		panic(fmt.Sprintf("pass read %q answers %T, asked for %T", key, r.answer, answer))
	}
	return answer, r.err
}

// passFact is passOnce for a fact computed from what the pass already holds:
// no call, so neither a wait worth a deadline nor an error.
func passFact[T any](p SignalPass, key string, compute func() T) T {
	fact, _ := passOnce(context.Background(), p, key, func(context.Context) (T, error) { return compute(), nil }) //nolint:errcheck // compute returns none and the context does not end
	return fact
}

// needed is the answer signal, one the reading signal Needs, has for row id.
// When it has none, the error carries its causes and no failure of its own:
// signal records those.
func needed[T any](p SignalPass, signal, id string) (answer T, err error) {
	got, err := p.needed(signal, id)
	if err != nil {
		var causes []error
		for _, e := range leafErrors(err) {
			cause, _, _ := skipCause(id, e)
			causes = append(causes, notInspected(cmp.Or(cause, signal)))
		}
		return answer, errors.Join(causes...)
	}
	answer, ok := got.(T)
	if !ok {
		panic(fmt.Sprintf("signal %q answers %T, asked for %T", signal, got, answer))
	}
	return answer, nil
}

// sharedErr is a passOnce read's error, one value for every caller.
type sharedErr struct{ err error }

func (e *sharedErr) Error() string { return e.err.Error() }
func (e *sharedErr) Unwrap() error { return e.err }

// unreachable is what a Proves read returns when its error says the row's
// resource cannot be read at all in this pass (gone since the list call, or
// in a Region the client does not serve): err is the cause the row records,
// and the row's later reads are not made, each marked with the same cause and
// no failure of its own. Judges run after every read, so only a read can
// report it.
func unreachable(err error) error { return unreachableErr{err} }

// goneIfNotFound is unreachable for a read whose not-found answer can only
// mean the row's own resource went away.
func goneIfNotFound(err error) error {
	if IsNotFoundErr(err) {
		return unreachable(err)
	}
	return err
}

type unreachableErr struct{ err error }

func (e unreachableErr) Error() string { return e.err.Error() }
func (e unreachableErr) Unwrap() error { return e.err }

// notInspected is what a read or a judge returns when a row could not be
// judged for a reason that is no failing call: an incomplete sibling list, a
// version AWS does not list. The cause is what the row records; nothing is
// recorded as a failure.
func notInspected(cause string) error { return checkErr(cause) }

type checkErr string

func (e checkErr) Error() string { return string(e) }

// EnrichmentCap is the maximum number of per-resource API calls for non-batchable enrichers.
const EnrichmentCap = 50

// EnrichmentParallelism bounds concurrent per-resource API calls in Wave-2
// enrichers that fan out via aws.ForEachParallel. It bounds how many calls are
// out at once, not how many leave in a second: that is quotaLimiter's.
const EnrichmentParallelism = 8

// PerParentPageCap limits per-parent pagination walks in enrichers to avoid
// runaway enumeration on huge tenants. When hit, a count from the walk is
// marked with a "+" suffix (resource.FormatTruncated); a verdict the pages
// read already decide stands, and one they leave open marks the signal with
// errPageCap. See docs/architecture.md, "A cap marks whichever fact it made
// uncertain".
const PerParentPageCap = 10

// isInstanceARN reports whether ref is an RDS DB instance ARN ("db:<id>"),
// not a cluster, snapshot, or other resource.
func isInstanceARN(ref string) bool {
	a, ok := ARNForService(ref, "rds")
	return ok && strings.HasPrefix(a.Resource, "db:")
}

// formatDate renders a *time.Time in the one time layout, "" for nil.
func formatDate(t *time.Time) string {
	if t == nil {
		return ""
	}
	return domain.FormatTime(*t)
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

// skipCause is the one classification of an error a row could not be
// inspected through: the cause the row records, and the failure to aggregate
// when the error is one (failed false for a9s's own bounds, a notInspected
// cause and a resource that went away).
//
// A resource that went away between the list call and this one is still
// uninspected — a9s learned nothing about it — but nothing failed, so it is
// not a failure the operator has to account for (IsNotFoundErr's contract).
// An UnusableAnswerErr is an answer that came back short, so the row names
// the call and the missing field.
func skipCause(id string, err error) (cause string, failure Failure, failed bool) {
	if scoped, ok := errors.AsType[wafScopeErr](err); ok {
		cause, failure, failed = skipCause(id, scoped.err)
		return scoped.cause(cause), failure, failed
	}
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
	if IsAccessDenied(err) {
		if action, ok := deniedAction(MessageOf(err)); ok {
			return action + deniedSuffix, FailedCall(id, err), true
		}
		if op := checkOf(err); op != "" {
			return op + deniedSuffix, FailedCall(id, err), true
		}
	}
	return checkOf(err), FailedCall(id, err), true
}

// deniedSuffix ends the cause of a call AWS refused the browsing role: the
// cause names the permission, and asking again gets the same refusal.
const deniedSuffix = " denied"

func isDenied(cause string) bool { return strings.HasSuffix(cause, deniedSuffix) }

// causeSep joins the causes of a row into the text the operator reads. Every
// decision on a cause is made on the list (IssueEnricherResult.Marks).
const causeSep = ", "

// CausesOf is the causes of a row's mark (TruncatedIDs), the one form of them
// the type file keeps across a restart.
func CausesOf(mark string) []string { return strings.Split(mark, causeSep) }

// addCauses appends each of more that causes does not hold yet.
func addCauses(causes []string, more ...string) []string {
	for _, cause := range more {
		if cause != "" && !slices.Contains(causes, cause) {
			causes = append(causes, cause)
		}
	}
	return causes
}

// errPageCap is what a walk returns when it stopped at its page bound before
// the page that decides its check, and a rerun would walk the same pages:
// a9s's own bound, which skipCause records as CheckPageCap and never as a
// failed call.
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
// setWave2Finding and a field update can be called on it without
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
// nothing refused it, and the row reads the way the runner marks one it never
// started. So does a call whose place in the request quota came after it.
func checkOf(err error) string {
	if isQuotaRefusal(err) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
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

// CheckPageCap is what a row records when the walk its check reads stopped at
// its page limit before the page that decides the check: the row's own walk
// (PerParentPageCap), or an account walk no filter narrows to the row.
// Nothing refused, and the on-demand check would walk the same pages again,
// so it is not run for it.
const CheckPageCap = "stopped at the page limit"

// CheckFanOutCap is what a row records when a finding that needs "nothing
// refers to this row" read the referring items one at a time and stopped at
// relatedFanOutCap of them. Nothing refused, and the on-demand check would
// read the same items again, so it is not run for it.
const CheckFanOutCap = "stopped at the fan-out limit"

// CheckDeadline is what a row records when the Wave 2 deadline stopped the
// loop before the row's check was sent: nothing refused, and nothing looked.
const CheckDeadline = "stopped at the time limit"

// checkListIncomplete names the check a row did not get because the sibling
// list its rule joins against is not loaded, or not loaded in full: the rule
// cannot tell "absent" from "on a page nobody read", so it did not run.
func checkListIncomplete(shortName string) string { return shortName + " list incomplete" }

// causeSentences is the one sentence of each cause a row can record, read
// under a headline that already names the cause: what was not read, and the
// next step AWS or a9s accepts.
var causeSentences = map[string]string{
	CheckCap:                           "a9s stopped short of this row to keep the sweep within its bound, and nothing refused. Opening this row's detail reads it now, and the answer replaces this entry.",
	CheckPageCap:                       "a9s read the list this check needs up to its page limit and the answer may be on a page after it, so its posture is unknown rather than clean. Opening the detail does not read further.",
	CheckFanOutCap:                     "The check needs to know that nothing refers to this row, and a9s read only the first referring items, one at a time. Opening the detail reads the same items again, so it does not decide it.",
	CheckDeadline:                      "The pass ran out of time before it reached this row, so nothing looked at it. Ctrl+R on the list runs the pass again.",
	CheckOwnAccountUnknown:             "The policy names an account, and neither STS GetCallerIdentity nor this resource's ARN said which account owns it, so a9s cannot tell a foreign grant from your own. Read the principals in the detail view and judge by hand which accounts are yours.",
	CheckPolicyUnreadable:              "a9s cannot say whom the policy grants. Read the document in the detail view and judge its grants by hand.",
	CheckPolicyMissing:                 "AWS answered the policy read without a document, so a9s cannot say whom the policy grants. Ctrl+R on the list reads it again.",
	checkPolicyScopeUnresolved:         "The escalation verdict depends on the value a policy variable takes in a resource ARN, which is known only when a call is made. Read the statement in the detail view and judge its scope by hand.",
	checkAPIGWMethodGrantUnknown:       "The resource policy decides whether an open method can be called, and the method ARN it is matched against names the session's Region and account, which a9s has not read. Read the policy in the detail view and judge the open methods by hand.",
	checkAPIGWDeployedRoutesUnreadable: "This WebSocket stage serves a deployment, and no AWS read returns a deployment's routes, so a9s cannot say which routes the stage serves or whether they need authorization. Compare the stage's deployment with the API's routes in the console.",
	checkBackupOptInType:               "a9s cannot tell which AWS Backup service opt-in covers this resource, so a plan that selects it by tag, by service or by selecting everything may or may not back it up. Check the Region's AWS Backup service opt-in for this resource's type by hand.",
	checkInspectionEndpointRoute:       "The subnet sends its default route to a firewall or Gateway Load Balancer endpoint, whose rules decide what reaches the instance and which no security group or route table states. Read the appliance's rules to judge the exposure.",
	elbCheckPolicyUnknown:              "A listener names a TLS policy AWS did not describe, so a9s cannot read which protocols and ciphers it allows. Look the policy up in the Elastic Load Balancing documentation.",
	imdsCheckNoClient:                  "This session holds no client for EC2, so the account and AMI defaults the launch spec leaves to EC2 were not read. Reconnect with a profile and Region that reach EC2.",
	imdsCheckAMINotFound:               "AWS did not return the image the launch spec names, so its metadata-service default was not read; it may be deregistered or not shared with this account. Check the image ID in the launch spec.",
	imdsCheckAMIAtLaunch:               "The launch spec leaves its image to be resolved when an instance starts, so the metadata-service default the image sets is not known here. Read the metadata options of an instance it launched.",
	checkOwnerBlockUnknown:             "Another account owns this bucket, and it is public unless that account's public access block closes it, which this session cannot read. Read the block public access settings from inside the owning account.",
	checkVersionUnlisted:               "The versions AWS lists for this service do not include the one this resource runs, so a9s cannot say whether it is still supported. Check the service's version support page.",
	checkLambdaURLModelUndetermined:    "The function's policy grants one of the two actions a URL call may need, and the URL's creation date does not say whether the second is needed. Read the policy in the detail view and judge the URL's access by hand.",
	checkEBNotDeployed:                 "AWS returned only the settings of a change that is being applied or that failed, or of no running environment, so a9s cannot say which settings this environment runs with. Wait for the environment update to finish, then press Ctrl+R on the list.",
	checkECRImageNotScanned:            "AWS answered, and the repository's newest image has never been scanned, so its vulnerabilities are not known. Scan the image, or turn on scan on push for the repository.",
}

type causeFamily struct {
	is       func(cause string) bool
	sentence string
}

// causeFamilies is the one sentence of each cause a function builds, each
// recognised by the producer's own form.
var causeFamilies = []causeFamily{
	{isListIncomplete, "The rule joins this row against a list a9s has not loaded in full or whose rows were not all read, so a row missing from it may be on a page nobody read. Open that list and load every page, then press Ctrl+R on this row's list."},
	{isECRImageScan, "AWS answered, and the newest scan of the repository's newest image holds no findings to read. Scan the image again, or wait for a scan in progress to finish, then press Ctrl+R on the list."},
	{isUnusableAnswer, "AWS answered without the field this check reads, so the row's posture is unknown rather than clean. Ctrl+R on the list reads it again."},
	{isSignalFault, "a9s failed while judging this row, a fault in a9s and not in the account, so the row's posture is unknown rather than clean. Report it with the line above."},
}

// isOperationName reports whether cause is an API operation's name, which
// checkOf reads off an SDK error.
func isOperationName(cause string) bool {
	if cause == "" || cause[0] < 'A' || cause[0] > 'Z' {
		return false
	}
	return !strings.ContainsFunc(cause, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	})
}

// notAnsweredSentence is the sentence of a row whose mark names no cause.
const notAnsweredSentence = "A check for this row did not answer, so its posture is unknown rather than clean. Ctrl+R on the list runs it again."

// callOf is the operation or permission of a cause, without the part it was
// asked for.
func callOf(cause string) string {
	call, _, _ := strings.Cut(cause, causeForSep)
	return call
}

// NotInspectedSentence is the Attention sentence under a not-inspected
// headline naming check, the causes projectMarks joins: each declared
// cause's own sentence, each cause family's, one for the permissions AWS
// refused, then one for the operation names. checkOf returns an operation
// name for any other error of that call, so that sentence claims no refusal.
func NotInspectedSentence(check string) string {
	if check == "" {
		return notAnsweredSentence
	}
	var sentences, denied, calls []string
	add := func(s string) {
		if !slices.Contains(sentences, s) {
			sentences = append(sentences, s)
		}
	}
	for _, cause := range addCauses(nil, CausesOf(check)...) {
		if s, declared := causeSentences[cause]; declared {
			add(s)
			continue
		}
		family := slices.IndexFunc(causeFamilies, func(f causeFamily) bool { return f.is(cause) })
		switch {
		case family >= 0:
			add(causeFamilies[family].sentence)
		case isDenied(cause):
			denied = append(denied, strings.TrimSuffix(cause, deniedSuffix))
		case isOperationName(callOf(cause)):
			calls = append(calls, cause)
		default:
			add(notAnsweredSentence)
		}
	}
	if len(denied) > 0 {
		var grants []string
		for _, d := range denied {
			grants = addCauses(grants, callOf(d))
		}
		permissions := strings.Join(grants, " and ")
		add("AWS refused " + strings.Join(denied, " and ") + " to the role a9s browses with, so this row's posture is unknown rather than clean. Grant " + permissions + " to that role, then press Ctrl+R on the list.")
	}
	if len(calls) > 0 {
		add("a9s got no usable answer from " + strings.Join(calls, " or ") + " for this row, so its posture is unknown rather than clean. Ctrl+R on the list reads it again.")
	}
	return strings.Join(sentences, " ")
}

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
	rows, open, ok := cachedRelatedList(cache, shortName)
	if !ok || open.Any() {
		return rows, checkListIncomplete(shortName)
	}
	return rows, ""
}

// fanOutRefs calls read once per item, up to relatedFanOutCap, and gathers
// the references the answers name, for a finding that needs "nothing refers
// to this row" from a relation AWS offers no reverse read of. check is op
// when the session has no client for it (connected false) or a read failed,
// CheckDeadline when the deadline stopped one, CheckFanOutCap when the cap left
// items unread and CheckPageCap when an item's walk stopped at its page limit: a rerun reads the same items and
// pages, so neither is the row cap; the failures come back under op, each
// named by idOf.
func fanOutRefs[T any](ctx context.Context, items []T, op string, connected bool, idOf func(T) string, read func(context.Context, T) ([]string, error)) (refs []string, check string, err error) {
	if len(items) == 0 {
		return nil, "", nil
	}
	if !connected {
		return nil, op, nil
	}
	items, capped := fanOut(items)
	if capped.Any() {
		check = CheckFanOutCap
	}
	var failures []Failure
	for _, got := range readEach(ctx, items, read) {
		refs = append(refs, got.answer...)
		switch {
		case got.err == nil || IsNotFoundErr(got.err):
		case errors.Is(got.err, errPageCap):
			check = cmp.Or(check, CheckPageCap)
		default:
			if checkOf(got.err) == CheckDeadline {
				check = cmp.Or(check, CheckDeadline)
			} else {
				check = op
			}
			failures = append(failures, FailedCall(idOf(got.item), got.err))
		}
	}
	return refs, check, AggregateFailures(op, failures, len(items))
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
// through skipCause, so the row names the call that came back short.
type UnusableAnswerErr struct {
	// Call is the API operation that answered without the field.
	Call string
	// Field names what was missing, in the words the operator reads.
	Field string
}

// unusableAnswerSep joins an unusable answer's call and field in its cause;
// isUnusableAnswer recognises the cause by it.
const unusableAnswerSep = " returned no "

func (e UnusableAnswerErr) Error() string { return e.Call + unusableAnswerSep + e.Field }

func isUnusableAnswer(cause string) bool { return strings.Contains(cause, unusableAnswerSep) }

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
	Marks map[string]map[string][]string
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
	hiddenKept, kept := storedOverflow(kept)
	hiddenIncoming, incoming := storedOverflow(incoming)
	hidden := hiddenKept + hiddenIncoming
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

// storedOverflow splits a closing row capRows wrote off rows and returns the
// count it stores: rows an earlier cap already holds come back capped, from
// the same result or from a row result merged into a shared one. A closing
// row is the unlabelled last row of FindingRowCap+1, the only shape capRows
// writes one in; a labelled row that reads the same is a supporting row.
func storedOverflow(rows []domain.DetailRow) (int, []domain.DetailRow) {
	n := len(rows)
	if n != FindingRowCap+1 || rows[n-1].Label != "" {
		return 0, rows
	}
	// Only a value capRows itself wrote is a stored count. Sscanf stops at
	// the last verb and ignores whatever follows, so "… +3 more replicas"
	// would parse as 3 and swallow the row it belongs to; rendering the
	// parse back and requiring the whole value to match rejects that, and
	// requiring a positive count rejects "… +0 more" and "… +-2 more",
	// which round-trip but which no closing row is ever written for.
	var k int
	if _, err := fmt.Sscanf(rows[n-1].Value, overflowRowFormat, &k); err == nil &&
		k > 0 && fmt.Sprintf(overflowRowFormat, k) == rows[n-1].Value {
		return k, rows[:n-1]
	}
	return 0, rows
}
