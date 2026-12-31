// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// detail_enrich_engine.go is the single generic engine behind every
// on-demand detail enricher (resource.DetailEnricher). Each enrichX function
// in this package only declares, in a detailEnrichSpec, how its resource is
// identified and which reads its detail makes, and calls enrichDetail.
package aws

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/jsonyaml"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/trace"
)

// ErrDetailEnrichSkipped is the exact error enrichDetail returns (never
// wrapped, so errors.Is matches it directly) when it skips a disk-cache-seeded
// row with no live RawStruct yet — see the res.RawStruct == nil branch below.
// Distinguishes "there was nothing to do yet, this is not a failure" from a
// genuine fetch/cache error so core/runtime.HandleEnrichDetailResult can skip
// the user-facing flash AND — the reason this needs to be distinguishable at
// all — leave any pending sticky-refresh demand (session.PendingDetailRefresh)
// recorded rather than clearing it: an operation that fetched nothing must
// not be reported as having satisfied the refresh that demanded it, or a
// later refresh landing after live data finally arrives silently no-ops
// forever instead of retrying enrichment.
var ErrDetailEnrichSkipped = errors.New("detail enrichment skipped: resource has no live data yet")

// detailEnrichSpec declares one type's on-demand detail. E is what the detail
// shows: the SDK struct the list returned, or a struct that embeds it as its
// first field and adds the members the reads fill. E is resource.Resource for
// a type whose reads fill Fields and Findings instead of struct members.
type detailEnrichSpec[E any] struct {
	// id is the identifier the reads ask by, or the error that says the row
	// has none.
	id func(item E, res resource.Resource) (string, error)

	// reads are the AWS reads of the detail. They run in parallel under the
	// operation's one limit, and one that fails leaves the others shown.
	reads []detailRead[E]

	// row, when set, is res with the fields and findings its list derives from
	// what the reads read again. A read that failed or answered in part leaves
	// the listed ones.
	row func(item E, res resource.Resource) resource.Resource
}

// detailRead is one read of a detail and the members of E it fills.
type detailRead[E any] struct {
	// op is the AWS operation.
	op string

	// members are the members of E the read fills. Only they are taken from
	// its answer, and they read "not read: <cause>" when it failed and the
	// list returned no value for them.
	members []string

	// omittedBy adds the members the list call of that type leaves out (its
	// catalog entry's ListOmits) to members.
	omittedBy string

	// absent are the codes AWS answers for a member that is not configured.
	absent []string

	// after makes the read wait for the reads before it, for one that asks by
	// a member they filled.
	after bool

	// cacheKey, when set, keeps the answer in the session's DetailDocs. nil
	// reads AWS on every open.
	cacheKey func(id string, item E) string

	// read asks AWS and fills item, a copy of its own. A PartialDetailErr
	// means what it filled is shown with the error.
	read func(ctx context.Context, c *ServiceClients, id string, item *E) error
}

// readWith is a detailRead.read through the client pick returns, which must
// support A.
func readWith[A, E any](pick func(*ServiceClients) any, read func(ctx context.Context, api A, id string, item *E) error) func(context.Context, *ServiceClients, string, *E) error {
	return func(ctx context.Context, c *ServiceClients, id string, item *E) error {
		api, ok := pick(c).(A)
		if !ok {
			return errClientMissing
		}
		return read(ctx, api, id, item)
	}
}

// detailWalk is a PageAll walk as a detailRead's answer: the items read are
// shown beside what the walk left open.
func detailWalk[T any](items []T, complete bool, err error) ([]T, error) {
	if err = walkErr(complete, err); err != nil && len(items) > 0 {
		err = domain.PartialDetailErr{Err: err}
	}
	return items, err
}

// firstID is the first of ids that is set, or an error with the words missing.
func firstID(missing string, ids ...*string) (string, error) {
	for _, id := range ids {
		if id != nil && *id != "" {
			return *id, nil
		}
	}
	return "", errors.New(missing)
}

// detailShape is a detailEnrichSpec of any E. A type whose list holds more
// than one SDK struct declares one spec for each.
type detailShape interface {
	holds(res resource.Resource) bool
	enrich(ctx context.Context, dctx *DetailEnrichmentCtx, res resource.Resource) (resource.Resource, error)
}

func (detailEnrichSpec[E]) holds(res resource.Resource) bool {
	_, ok := detailItem[E](res)
	return ok
}

// enrichDetail runs the shared on-demand detail-enrichment flow: assert the
// session's *DetailEnrichmentCtx, take the listed item from the resource,
// make the reads of the spec whose struct the row carries, and attach what they answered. A failed read is reported
// in a PartialDetailErr and named in the resource's NotRead.
func enrichDetail(ctx context.Context, clients any, res resource.Resource, shapes ...detailShape) (resource.Resource, error) {
	dctx, ok := clients.(*DetailEnrichmentCtx)
	if !ok || dctx == nil {
		return res, ErrDetailContext
	}

	// A disk-cache-seeded row carries Fields only (cache.Row has no
	// RawStruct field) until the live refetch lands. That's a documented
	// transient state, not a user-facing error: ErrDetailEnrichSkipped beats
	// flashing "enrich failed" at the operator over something that self-heals
	// within seconds (the first open after live rows land, or Ctrl+R,
	// re-enriches normally) — but it must still be a non-nil, distinguishable
	// error rather than nil, so the caller (core/runtime.HandleEnrichDetailResult)
	// can tell "nothing happened yet" apart from "this genuinely succeeded"
	// and leave any pending sticky-refresh demand recorded instead of
	// consuming it for an operation that fetched nothing. A wrapper derived
	// from res.ID alone would embed a zero SDK struct and render misleading
	// empty fields on the YAML/JSON views instead of just deferring.
	// This must be checked before requiring dctx.Clients below:
	// session caches (and so a valid dctx) are constructed before the AWS
	// clients are, so a pre-connect open of a disk-seeded row has a non-nil
	// dctx with a nil Clients — it must hit this skip, not the Clients error
	// below.
	if res.RawStruct == nil {
		return res, ErrDetailEnrichSkipped
	}

	if dctx.Clients == nil {
		return res, ErrDetailContext
	}

	i := slices.IndexFunc(shapes, func(s detailShape) bool { return s.holds(res) })
	if i < 0 {
		return res, fmt.Errorf("unexpected RawStruct type: %T", res.RawStruct)
	}
	return shapes[i].enrich(ctx, dctx, res)
}

func (spec detailEnrichSpec[E]) enrich(ctx context.Context, dctx *DetailEnrichmentCtx, res resource.Resource) (resource.Resource, error) {
	item, _ := detailItem[E](res)
	id, err := spec.id(item, res)
	if err != nil {
		return res, err
	}

	fetchCtx := context.WithValue(WithDetailOp(ctx, dctx.OpID), detailPolicyDocsKey{}, dctx.PolicyDocs)
	notRead := map[string]string{}
	var readInPart []string
	var errs []error
	for reads := spec.reads; len(reads) > 0; {
		n := len(reads)
		if i := slices.IndexFunc(reads[1:], func(r detailRead[E]) bool { return r.after }); i >= 0 {
			n = i + 1
		}
		for _, got := range readEach(fetchCtx, reads[:n], func(ctx context.Context, r detailRead[E]) (E, error) {
			return r.answer(ctx, dctx, id, item)
		}) {
			r, err := got.item, got.err
			members := r.members
			if td := catalog.FindAny(r.omittedBy); td != nil {
				members = slices.Concat(members, td.ListOmits)
			}
			switch _, partial := errors.AsType[domain.PartialDetailErr](err); {
			case noCallMade(err):
				return res, fmt.Errorf("client does not support %s: %w", r.op, err)
			case errors.Is(err, ErrDetailContext):
				return res, err
			case ErrCodeIs(err, r.absent...):
				continue
			case err == nil || partial:
				item = takeMembers(item, got.answer, members)
				if partial {
					cause := CauseInRegion(err, dctx.Clients.Region)
					if _, named := errors.AsType[failuresErr](err); !named && !strings.Contains(cause, r.op) {
						cause = r.op + ": " + cause
					}
					readInPart = append(readInPart, cause)
				}
			default:
				for _, name := range members {
					if reflect.ValueOf(item).FieldByName(name).IsZero() {
						notRead[name] = CauseInRegion(err, dctx.Clients.Region)
					}
				}
			}
			// A bucket of another Region is the account's topology, told on
			// its rows and not in the error log.
			if err != nil && !isS3CrossRegionErr(err) {
				errs = append(errs, err)
			}
		}
		reads = reads[n:]
	}

	if whole, ok := any(item).(resource.Resource); ok {
		res = whole
	} else {
		res.RawStruct = item
	}
	if spec.row != nil && len(errs) == 0 {
		res = spec.row(item, res)
	}
	res.NotRead, res.ReadInPart = notRead, readInPart
	switch len(errs) {
	case 0:
		return res, nil
	case 1:
		return res, domain.PartialDetailErr{Err: errs[0]}
	}
	// The error log is one line and reads one cause off an error, so several
	// failures are phrased here, each cause once.
	var causes []string
	for _, err := range errs {
		causes = append(causes, CauseInRegion(err, dctx.Clients.Region))
	}
	return res, domain.PartialDetailErr{Err: errors.New(strings.Join(distinct(causes), "; "))}
}

// detailItem is the listed row res in E, with the members the reads add empty.
// The registration hands every enricher a listed row (bindTypes).
func detailItem[E any](res resource.Resource) (item E, ok bool) {
	if whole, is := any(res).(E); is {
		return whole, true
	}
	dst := reflect.ValueOf(&item).Elem()
	if !dst.Type().Field(0).Anonymous {
		item, ok = res.RawStruct.(E)
		return item, ok
	}
	raw := reflect.ValueOf(res.RawStruct)
	if raw.Type() != dst.Field(0).Type() {
		return item, false
	}
	dst.Field(0).Set(raw)
	return item, true
}

// answer is item with r's members filled, from the session's DetailDocs when
// r is cached there. A failed read is never stored.
func (r detailRead[E]) answer(ctx context.Context, dctx *DetailEnrichmentCtx, id string, item E) (E, error) {
	if r.cacheKey == nil {
		err := r.read(ctx, dctx.Clients, id, &item)
		return item, err
	}
	if dctx.DetailDocs == nil {
		return item, ErrDetailContext
	}
	key := r.cacheKey(id, item)
	emit := func(outcome, reason string) {
		if trace.Enabled() {
			trace.Emit(trace.Event{Kind: trace.KindCache, OperationID: uint64(dctx.OpID), Cache: "detail", Key: key, CacheOutcome: outcome, Reason: reason})
		}
	}
	// dctx.SkipCache (set for an explicit refresh) bypasses only the read of
	// the cache: the fresh answer is still written under key, so a later
	// non-refresh open benefits from it.
	missed := "refresh-skip"
	if !dctx.SkipCache {
		if cached, hit := dctx.DetailDocs.Get(key).(E); hit {
			emit("hit", "")
			return cached, nil
		}
		missed = ""
	}
	emit("miss", missed)
	if err := r.read(ctx, dctx.Clients, id, &item); err != nil {
		return item, err
	}
	// An operation older than the one that wrote the entry is refused: it
	// must not replace what a newer open or refresh read. OpID is 0 for a
	// caller with no active DetailOperation, which writes unconditionally.
	wrote := "accepted"
	if !dctx.DetailDocs.SetIfNewer(key, item, dctx.OpID) {
		wrote = "refused-stale-writer"
	}
	emit("write", wrote)
	return item, nil
}

func answerKey(listType, id string) string { return "answer:" + listType + ":" + id }

type detailPolicyDocsKey struct{}

// detailPolicyDocs is the session's policy document cache the detail
// enrichment context delivers, for a read that takes documents through it.
func detailPolicyDocs(ctx context.Context) (*PolicyDocumentCache, error) {
	docs, _ := ctx.Value(detailPolicyDocsKey{}).(*PolicyDocumentCache)
	if docs == nil {
		return nil, ErrDetailContext
	}
	return docs, nil
}

// parseJSONOrRaw attempts to json.Unmarshal s into a generic value, falling
// back to the raw string when it doesn't parse as JSON — the shared idiom
// behind sfn definitions, cfn templates, sns attribute values, and s3
// policies: all prefer structured YAML/JSON rendering but must still
// degrade to something copyable when the payload isn't JSON (e.g. a CFN
// template authored as YAML).
func parseJSONOrRaw(s string) any {
	parsed, ok := jsonyaml.ParseStrict(s)
	if !ok {
		return s
	}
	return parsed
}

// takeMembers is item with the named members taken from got.
func takeMembers[E any](item, got E, names []string) E {
	dst, src := reflect.ValueOf(&item).Elem(), reflect.ValueOf(got)
	for _, name := range names {
		dst.FieldByName(name).Set(src.FieldByName(name))
	}
	return item
}
