// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// coalesce.go wraps the AWS clients whose narrow related-checkers AND
// on-demand detail-enricher independently call the identical operation on
// the identical resource on every detail open: sfn's DescribeStateMachine
// (checkSFNRole + checkSFNKMS + checkSFNLambda + enrichSfn — up to 4x
// concurrently), sns's GetTopicAttributes (checkSNSKMS + checkSNSRole +
// enrichSns), s3's GetBucketPolicy (the s3→role related checker + enrichS3),
// lambda's GetFunction (checkLambdaECR + enrichLambda), and ecs's
// DescribeTaskDefinition (checkECSSvcECR + checkECSSvcSecrets +
// checkECSSvcLogs on one service, checkECSTaskLogs on one task).
// golang.org/x/sync/singleflight coalesces concurrent identical
// in-flight calls into one underlying call and shares its result across
// every caller waiting on that key. Layered on top, completedResultMemo
// (below) retains a completed operation-scoped call's result so a caller
// arriving AFTER the flight already finished — e.g. the web drain, which
// runs the related-checker batch to completion before dispatching
// enrichment, releasing the singleflight entry in between — reuses it
// instead of re-fetching: within one operation, a key is fetched at most
// once, ever, independent of whether callers happened to overlap in time.
// opID == 0 (no active DetailOperation) bypasses the memo entirely, so every
// non-operation caller re-fetches every time.
//
// Every decorator keys its singleflight group (and its completedResultMemo)
// as the active core/runtime.DetailOperation's ID (WithDetailOp) plus the
// existing per-call key: the enricher and its related checkers, opened
// together under one operation, share one in-flight call AND one memoized
// result per underlying API key; a refresh begins a brand-new operation — a
// new ID, a new namespace — so it is structurally unable to join whatever
// pre-refresh call is still in flight, or reuse whatever pre-refresh result
// is memoized, under the old ID. A related re-check that keeps the active
// operation's ID runs in a new pass of it (WithDetailPass), which keys a
// namespace of its own the same way. No Forget call is needed for this: the
// namespaces simply never collide.
//
// The memo lookup and the singleflight join/execute decision are folded into
// one shared helper, coalesceCall (below the four decorator types) — see its
// doc comment for why a caller can never observe "no memo, no in-flight
// entry" while a result for its key actually exists, without needing a
// second lock.
//
// Wired only at the live client bootstrap (CreateServiceClients, below in
// this package). Demo mode's fakes (core/demo/client.go) are instant,
// in-process, and deterministic — coalescing them would add complexity for
// zero benefit, so they stay undecorated (core/demo/client.go overwrites
// these fields with typed fakes immediately after calling
// CreateServiceClients, discarding whatever real client this file
// constructed).
//
// The constructors are exported (returning the widest interface, not the
// concrete decorator type) so both the live bootstrap and external tests
// (tests/unit, an exported-symbols-only package) can construct one — the
// decorator struct types themselves stay unexported implementation detail.
//
// Each decorator also records every call it makes (executed vs served from
// the memo) to two independent, off-by-default observers: an optional
// *CallLedger (call_ledger.go) a test opts into via the ...WithLedger
// constructor variant, and the process-wide core/trace stream (on only when
// trace.Enabled(), e.g. cmd/a9s's --trace flag). Neither adds a lock or an
// allocation on the live bootstrap's undecorated path.
package aws

import (
	"container/list"
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/aws/aws-sdk-go-v2/service/sns"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/trace"

	"golang.org/x/sync/singleflight"
)

// detailOpKey is the unexported context-key type for
// WithDetailOp/DetailOpFromContext — unexported so no other package can
// collide with or forge the marker.
type detailOpKey struct{}

// WithDetailOp marks ctx with id, the active core/runtime.DetailOperation's
// ID, so every coalescing decorator below can key its singleflight group
// per-operation via DetailOpFromContext. Every AWS call made on behalf of
// one operation — its detail enricher and every one of its related
// checkers — should be wrapped with the SAME id, so they coalesce with each
// other; a call made under a later operation (a fresh detail open, or an
// explicit Ctrl+R refresh, both of which mint a new ID via
// core/runtime.Core.BeginDetailOperation) can never join it.
func WithDetailOp(ctx context.Context, id domain.Gen) context.Context {
	return context.WithValue(ctx, detailOpKey{}, id)
}

type detailPassKey struct{}

// WithDetailPass marks ctx with the pass of its operation a call belongs to:
// a related re-check under a still-active operation is a later pass of it
// (core/runtime.DetailOperation.Pass), and its calls coalesce only with
// calls of the same pass, so none of them is answered from a memo an earlier
// pass of the operation filled.
func WithDetailPass(ctx context.Context, pass uint64) context.Context {
	return context.WithValue(ctx, detailPassKey{}, pass)
}

// DetailOpFromContext returns the operation ID WithDetailOp attached to ctx,
// or 0 when none was attached (no operation — coalesces only against other
// same-key calls that also carry no operation).
func DetailOpFromContext(ctx context.Context) domain.Gen {
	id, _ := ctx.Value(detailOpKey{}).(domain.Gen)
	return id
}

// coalesceKey renders the ctx's operation ID (DetailOpFromContext), its pass
// (WithDetailPass) and the caller's own per-call key into the one singleflight
// key every decorator below uses, so two calls only coalesce when the
// operation, its pass AND the underlying resource identifier all match.
func coalesceKey(ctx context.Context, key string) string {
	return strconv.FormatUint(uint64(DetailOpFromContext(ctx)), 10) + "." + strconv.FormatUint(detailPassFromContext(ctx), 10) + "/" + key
}

func detailPassFromContext(ctx context.Context) uint64 {
	pass, _ := ctx.Value(detailPassKey{}).(uint64)
	return pass
}

// coalescingGroup is a singleflight.Group whose callers also learn that the
// flight they joined is waiting for the request quota.
type coalescingGroup struct {
	singleflight.Group
	works sync.Map // the flight's *sharedWork by key
}

func (g *coalescingGroup) work(key string) *sharedWork {
	work, _ := g.works.LoadOrStore(key, newSharedWork())
	return work.(*sharedWork)
}

// maxCompletedResultMemoEntries bounds each decorator's completedResultMemo.
// 128 comfortably covers every key a realistic session touches concurrently
// (a handful of open/refreshed detail operations, one key each); an
// abandoned operation's entries age out under normal LRU eviction pressure
// from newer operations rather than via any explicit per-operation cleanup.
const maxCompletedResultMemoEntries = 128

// coalescedFlightTimeout bounds one coalesced call, which runs detached from
// every caller's own deadline. It outlasts any one caller's bound (a related
// checker gets 10s), so a joiner is never cut short by the flight before its
// own deadline.
const coalescedFlightTimeout = 30 * time.Second

// completedResultMemo is a small, thread-safe, bounded LRU that retains one
// AWS call's result (value AND error — see coalescedResult) per coalesceKey
// (opID + underlying resource key) after its singleflight flight completes.
//
// singleflight.Group alone only coalesces CONCURRENT calls sharing a key —
// once the in-flight call finishes, the group forgets it, so a call arriving
// AFTER completion always re-executes. The web drain runs sequentially (it
// drains the related-checker batch to completion before dispatching
// enrichment, releasing the singleflight entry in between), so sfn/sns/s3's
// related checker and its detail enricher — both wanting the identical AWS
// call for the identical operation — fetch it twice, possibly observing two
// different snapshots of the same resource. This memo closes that gap:
// within one operation a key is fetched at most once, EVER, not merely while
// concurrent callers happen to overlap — coalesceCall's inner recheck
// (below) is what makes that guarantee hold even when a caller's OWN check
// races a flight's completion, not just when it races a flight's start.
//
// Per-decorator (one instance alongside each decorator's own
// singleflight.Group) rather than shared across sfn/sns/s3: the underlying
// per-call keys (StateMachineArn, TopicArn, Bucket) are arbitrary strings
// with no type tag, so a shared memo could theoretically collide two
// different resource kinds' identically-spelled keys under the same
// operation. One memo per decorator, exactly mirroring its own `g` field,
// makes that collision structurally impossible instead of merely unlikely.
//
// opID == 0 (no active DetailOperation — a caller outside any detail
// open/refresh) is NEVER memoized: only a real operation's calls are
// deduplicated across its own lifetime, so every non-operation flow
// re-fetches every time. A failed fetch is
// also never memoized unless the caller's shouldMemoize predicate says
// otherwise (S3's benign NoSuchBucketPolicy, an ECS refusal AWS returned) —
// any other AWS error is
// retryable on the next call within the same operation, not permanently
// pinned to a transient failure for the operation's remaining lifetime.
type completedResultMemo struct {
	mu    sync.Mutex
	index map[string]*list.Element
	order *list.List
}

type completedResultMemoItem struct {
	key   string
	value any
}

func newCompletedResultMemo() *completedResultMemo {
	return &completedResultMemo{
		index: make(map[string]*list.Element),
		order: list.New(),
	}
}

// get retrieves the memoized value for key, promoting it to
// most-recently-used. ok is false on a miss.
func (m *completedResultMemo) get(key string) (v any, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	el, ok := m.index[key]
	if !ok {
		return nil, false
	}
	m.order.MoveToFront(el)
	return el.Value.(*completedResultMemoItem).value, true
}

// set stores value for key, evicting the least-recently-used entry if the
// insert would exceed maxCompletedResultMemoEntries.
func (m *completedResultMemo) set(key string, value any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if el, ok := m.index[key]; ok {
		m.order.MoveToFront(el)
		el.Value.(*completedResultMemoItem).value = value
		return
	}
	el := m.order.PushFront(&completedResultMemoItem{key: key, value: value})
	m.index[key] = el
	if m.order.Len() > maxCompletedResultMemoEntries {
		back := m.order.Back()
		if back != nil {
			m.order.Remove(back)
			delete(m.index, back.Value.(*completedResultMemoItem).key)
		}
	}
}

// coalescingSFN wraps SFNAPI, coalescing concurrent identical
// DescribeStateMachine calls (same operation, same StateMachineArn) into one
// underlying call. SFNAPI (sfn_interfaces.go) is already the complete
// aggregate of every SFN operation asserted anywhere in core/aws, so
// embedding it alone is sufficient — no narrower interface elsewhere needs a
// separate pass-through.
//
// Callers must treat the shared *sfn.DescribeStateMachineOutput as
// read-only: every current consumer (the four listed above) only reads
// from it, never mutates it, so sharing one pointer across concurrent
// callers is safe.
//
// This does not violate "transport carries no session state" (this
// package's own convention, e.g. client.go's header comment): singleflight.Group
// retains nothing once its in-flight call completes, and memo (below) is
// keyed by operation ID and pass, so a superseded operation's entries are
// never looked up again by any caller — a related re-check that keeps an
// operation's ID runs in a new pass (WithDetailPass) — and simply age out under normal LRU eviction pressure
// from newer entries (completedResultMemo, bounded). A call made with no
// active operation (opID == 0), or under any operation other than the one
// that produced the memoized entry, always re-executes; this is targeted,
// bounded, per-operation memoization, not a general-purpose cache.
type coalescingSFN struct {
	SFNAPI
	g      coalescingGroup
	memo   *completedResultMemo
	ledger *CallLedger
}

// NewCoalescingSFN wraps api with in-flight DescribeStateMachine call
// coalescing. Exported for construction at the live client bootstrap
// (client.go) and from external tests; the concrete decorator type stays
// unexported.
func NewCoalescingSFN(api SFNAPI) SFNAPI {
	return NewCoalescingSFNWithLedger(api, nil)
}

// NewCoalescingSFNWithLedger is NewCoalescingSFN plus an explicit
// *CallLedger (nil behaves identically to NewCoalescingSFN) — the test
// harness's opt-in to per-call recording, additive over the production
// constructor above.
func NewCoalescingSFNWithLedger(api SFNAPI, ledger *CallLedger) SFNAPI {
	return &coalescingSFN{SFNAPI: api, memo: newCompletedResultMemo(), ledger: ledger}
}

func (c *coalescingSFN) DescribeStateMachine(ctx context.Context, params *sfn.DescribeStateMachineInput, optFns ...func(*sfn.Options)) (*sfn.DescribeStateMachineOutput, error) {
	return coalesceCall(ctx, &c.g, c.memo, c.ledger, "sfn.DescribeStateMachine", aws.ToString(params.StateMachineArn),
		func(flightCtx context.Context) (*sfn.DescribeStateMachineOutput, error) {
			return c.SFNAPI.DescribeStateMachine(flightCtx, params, optFns...)
		},
		alwaysMemoizeSuccess[*sfn.DescribeStateMachineOutput],
	)
}

// SNSFullAPI widens SNSAPI with the two SNS operations used only via a
// narrow type-assertion elsewhere in core/aws (catalog_messaging.go's sns
// and sns_subscriptions fetchers: SNSListTopicsAPI, SNSListSubscriptionsAPI)
// — SNSAPI itself does not embed them (sns_interfaces.go documents why: they
// are paginated, fetcher-only operations). Without this widening,
// coalescingSNS embedding only SNSAPI would satisfy SNSAPI but FAIL both of
// those assertions, breaking the sns and sns_subscriptions fetchers through
// the decorator. Exported alongside NewCoalescingSNS because it appears in
// that constructor's exported signature.
type SNSFullAPI interface {
	SNSAPI
	SNSListTopicsAPI
	SNSListSubscriptionsAPI
}

// coalescingSNS wraps SNSFullAPI, coalescing concurrent identical
// GetTopicAttributes calls (same operation, same TopicArn) into one
// underlying call — checkSNSKMS, checkSNSRole, and enrichSns each call it
// independently on every sns detail open.
//
// Callers must treat the shared *sns.GetTopicAttributesOutput as read-only:
// every current consumer only reads from it.
//
// Does not violate "transport carries no session state" — see
// coalescingSFN's doc comment; the same reasoning applies verbatim.
type coalescingSNS struct {
	SNSFullAPI
	g      coalescingGroup
	memo   *completedResultMemo
	ledger *CallLedger
}

// NewCoalescingSNS wraps api with in-flight GetTopicAttributes call
// coalescing. Exported for construction at the live client bootstrap
// (client.go) and from external tests; the concrete decorator type stays
// unexported.
func NewCoalescingSNS(api SNSFullAPI) SNSFullAPI {
	return NewCoalescingSNSWithLedger(api, nil)
}

// NewCoalescingSNSWithLedger is NewCoalescingSNS plus an explicit
// *CallLedger (nil behaves identically to NewCoalescingSNS) — the test
// harness's opt-in to per-call recording, additive over the production
// constructor above.
func NewCoalescingSNSWithLedger(api SNSFullAPI, ledger *CallLedger) SNSFullAPI {
	return &coalescingSNS{SNSFullAPI: api, memo: newCompletedResultMemo(), ledger: ledger}
}

func (c *coalescingSNS) GetTopicAttributes(ctx context.Context, params *sns.GetTopicAttributesInput, optFns ...func(*sns.Options)) (*sns.GetTopicAttributesOutput, error) {
	return coalesceCall(ctx, &c.g, c.memo, c.ledger, "sns.GetTopicAttributes", aws.ToString(params.TopicArn),
		func(flightCtx context.Context) (*sns.GetTopicAttributesOutput, error) {
			return c.SNSFullAPI.GetTopicAttributes(flightCtx, params, optFns...)
		},
		alwaysMemoizeSuccess[*sns.GetTopicAttributesOutput],
	)
}

// S3FullAPI widens S3API with the S3 operations used only via a narrow
// type-assertion elsewhere in core/aws, which S3API itself does not embed.
// Without this widening, coalescingS3 embedding only S3API would satisfy
// S3API but fail those assertions on the live client, and the check behind
// each one would silently never run. Exported alongside NewCoalescingS3
// because it appears in that constructor's exported signature.
type S3FullAPI interface {
	S3API
	S3GetBucketPolicyAPI
	S3GetBucketCorsAPI
	S3GetBucketLifecycleAPI
	S3GetBucketTaggingAPI
	S3GetBucketEncryptionAPI
	S3GetBucketLoggingAPI
	S3GetBucketLocationAPI
	S3HeadBucketAPI
}

// coalescingS3 wraps S3FullAPI, coalescing concurrent identical
// GetBucketPolicy calls (same operation, same Bucket) into one underlying
// call — the s3→role related checker (s3_related.go) and enrichS3
// (s3_detail_enrichment.go) each call it independently on every s3 detail
// open.
//
// Callers must treat the shared *s3.GetBucketPolicyOutput as read-only:
// every current consumer only reads from it.
//
// Does not violate "transport carries no session state" — see
// coalescingSFN's doc comment; the same reasoning applies verbatim.
type coalescingS3 struct {
	S3FullAPI
	g      coalescingGroup
	memo   *completedResultMemo
	ledger *CallLedger
}

// NewCoalescingS3 wraps api with in-flight GetBucketPolicy call coalescing.
// Exported for construction at the live client bootstrap (client.go) and
// from external tests; the concrete decorator type stays unexported.
func NewCoalescingS3(api S3FullAPI) S3FullAPI {
	return NewCoalescingS3WithLedger(api, nil)
}

// NewCoalescingS3WithLedger is NewCoalescingS3 plus an explicit *CallLedger
// (nil behaves identically to NewCoalescingS3) — the test harness's opt-in
// to per-call recording, additive over the production constructor above.
func NewCoalescingS3WithLedger(api S3FullAPI, ledger *CallLedger) S3FullAPI {
	return &coalescingS3{S3FullAPI: api, memo: newCompletedResultMemo(), ledger: ledger}
}

func (c *coalescingS3) GetBucketPolicy(ctx context.Context, params *s3.GetBucketPolicyInput, optFns ...func(*s3.Options)) (*s3.GetBucketPolicyOutput, error) {
	return coalesceCall(ctx, &c.g, c.memo, c.ledger, "s3.GetBucketPolicy", aws.ToString(params.Bucket),
		func(flightCtx context.Context) (*s3.GetBucketPolicyOutput, error) {
			return c.S3FullAPI.GetBucketPolicy(flightCtx, params, optFns...)
		},
		// A benign NoSuchBucketPolicy (most buckets have no policy) is a
		// definitive, memoizable answer for the rest of the operation, not a
		// transient failure.
		func(_ *s3.GetBucketPolicyOutput, err error) bool {
			return err == nil || s3BenignAbsenceErr(err, "NoSuchBucketPolicy")
		},
	)
}

// coalescingECS wraps ECSAPI, coalescing identical DescribeTaskDefinition
// calls (same operation, same task definition) into one underlying call —
// the ecr, secrets and logs rows of one ecs-svc detail open, and the logs
// row of an ecs-task's, each ask for the same definition independently.
//
// Callers must treat the shared *ecs.DescribeTaskDefinitionOutput as
// read-only: every current consumer only reads from it.
//
// Does not violate "transport carries no session state" — see
// coalescingSFN's doc comment; the same reasoning applies verbatim.
type coalescingECS struct {
	ECSAPI
	g    coalescingGroup
	memo *completedResultMemo
}

// NewCoalescingECS wraps api with DescribeTaskDefinition call coalescing.
// Exported for construction at the live client bootstrap (client.go) and
// from external tests; the concrete decorator types stay unexported.
func NewCoalescingECS(api ECSAPI) ECSAPI {
	return &coalescingECS{ECSAPI: api, memo: newCompletedResultMemo()}
}

// ListContainerInstances, DescribeContainerInstances and
// DescribeCapacityProviders sit outside ECSAPI (ecs_interfaces.go) and the
// pivots that call them assert them on the client, so the decorator answers
// them, forwarded, not coalesced: one pivot calls each once. A wrapped client
// without the operation is a client that cannot make the call.
func (c *coalescingECS) ListContainerInstances(ctx context.Context, params *ecs.ListContainerInstancesInput, optFns ...func(*ecs.Options)) (*ecs.ListContainerInstancesOutput, error) {
	api, ok := c.ECSAPI.(ECSListContainerInstancesAPI)
	if !ok {
		return nil, errClientMissing
	}
	return api.ListContainerInstances(ctx, params, optFns...)
}

func (c *coalescingECS) DescribeContainerInstances(ctx context.Context, params *ecs.DescribeContainerInstancesInput, optFns ...func(*ecs.Options)) (*ecs.DescribeContainerInstancesOutput, error) {
	api, ok := c.ECSAPI.(ECSDescribeContainerInstancesAPI)
	if !ok {
		return nil, errClientMissing
	}
	return api.DescribeContainerInstances(ctx, params, optFns...)
}

func (c *coalescingECS) DescribeCapacityProviders(ctx context.Context, params *ecs.DescribeCapacityProvidersInput, optFns ...func(*ecs.Options)) (*ecs.DescribeCapacityProvidersOutput, error) {
	api, ok := c.ECSAPI.(ECSDescribeCapacityProvidersAPI)
	if !ok {
		return nil, errClientMissing
	}
	return api.DescribeCapacityProviders(ctx, params, optFns...)
}

func (c *coalescingECS) DescribeTaskDefinition(ctx context.Context, params *ecs.DescribeTaskDefinitionInput, optFns ...func(*ecs.Options)) (*ecs.DescribeTaskDefinitionOutput, error) {
	return coalesceCall(ctx, &c.g, c.memo, nil, "ecs.DescribeTaskDefinition", aws.ToString(params.TaskDefinition),
		func(flightCtx context.Context) (*ecs.DescribeTaskDefinitionOutput, error) {
			return c.ECSAPI.DescribeTaskDefinition(flightCtx, params, optFns...)
		},
		// A task definition revision is immutable, so the definition, or
		// AWS refusing to hand it over, is that open's answer, and asking
		// again inside the open buys nothing; three rows of one screen read
		// this one definition, and a refusal the second row re-ran could leave
		// two rows disagreeing about what the workload runs. A throttle, a
		// server fault or a lapsed deadline is no answer about the definition,
		// so the next row asks again. A refresh mints a new operation id, so
		// it always reads afresh.
		func(_ *ecs.DescribeTaskDefinitionOutput, err error) bool { return err == nil || isAWSRefusal(err) },
	)
}

// LambdaFullAPI widens LambdaAPI with the posture reads EnrichLambdaPosture
// asserts on the client (LambdaPostureAPI), which LambdaAPI does not embed.
// Exported alongside NewCoalescingLambda because it appears in that
// constructor's exported signature.
type LambdaFullAPI interface {
	LambdaAPI
	LambdaPostureAPI
}

// coalescingLambda wraps LambdaFullAPI, coalescing concurrent identical
// GetFunction calls (same operation, same FunctionName) into one underlying
// call — checkLambdaECR (lambda_related.go) and enrichLambda
// (lambda_detail_enrichment.go) each call it independently on every Image-
// package-type Lambda detail open. It embeds LambdaFullAPI, not LambdaAPI,
// so the posture reads asserted off the live client pass through.
//
// Callers must treat the shared *lambda.GetFunctionOutput as read-only:
// every current consumer only reads from it.
//
// Does not violate "transport carries no session state" — see
// coalescingSFN's doc comment; the same reasoning applies verbatim.
// GetFunction errors are never memoized, exactly like SFN/SNS: a Lambda
// function disappearing out from under an open detail view is a genuine
// anomaly, not a common, expected state the way an S3 bucket having no
// policy is (contrast coalescingS3).
type coalescingLambda struct {
	LambdaFullAPI
	g      coalescingGroup
	memo   *completedResultMemo
	ledger *CallLedger
}

// NewCoalescingLambda wraps api with in-flight GetFunction call coalescing.
// Exported for construction at the live client bootstrap (client.go) and
// from external tests; the concrete decorator type stays unexported.
func NewCoalescingLambda(api LambdaFullAPI) LambdaFullAPI {
	return NewCoalescingLambdaWithLedger(api, nil)
}

// NewCoalescingLambdaWithLedger is NewCoalescingLambda plus an explicit
// *CallLedger (nil behaves identically to NewCoalescingLambda) — the test
// harness's opt-in to per-call recording, additive over the production
// constructor above.
func NewCoalescingLambdaWithLedger(api LambdaFullAPI, ledger *CallLedger) LambdaFullAPI {
	return &coalescingLambda{LambdaFullAPI: api, memo: newCompletedResultMemo(), ledger: ledger}
}

func (c *coalescingLambda) GetFunction(ctx context.Context, params *lambda.GetFunctionInput, optFns ...func(*lambda.Options)) (*lambda.GetFunctionOutput, error) {
	return coalesceCall(ctx, &c.g, c.memo, c.ledger, "lambda.GetFunction", aws.ToString(params.FunctionName),
		func(flightCtx context.Context) (*lambda.GetFunctionOutput, error) {
			return c.LambdaFullAPI.GetFunction(flightCtx, params, optFns...)
		},
		alwaysMemoizeSuccess[*lambda.GetFunctionOutput],
	)
}

// ListFunctionEventInvokeConfigs passes through to the wrapped client, which
// *lambda.Client serves; a wrapped client that cannot answers errClientMissing,
// a read never made.
func (c *coalescingLambda) ListFunctionEventInvokeConfigs(ctx context.Context, params *lambda.ListFunctionEventInvokeConfigsInput, optFns ...func(*lambda.Options)) (*lambda.ListFunctionEventInvokeConfigsOutput, error) {
	api, ok := c.LambdaFullAPI.(LambdaListFunctionEventInvokeConfigsAPI)
	if !ok {
		return nil, errClientMissing
	}
	return api.ListFunctionEventInvokeConfigs(ctx, params, optFns...)
}

// alwaysMemoizeSuccess is the shouldMemoize predicate of the decorators
// that keep no error: memoize exactly when the call succeeded.
func alwaysMemoizeSuccess[T any](_ T, err error) bool {
	return err == nil
}

// coalescedResult is the (value, error) pair completedResultMemo retains per
// coalesceCall instantiation — carrying both halves lets a definitive,
// memoizable error (S3's benign NoSuchBucketPolicy) be stored exactly like a
// successful value, without each decorator inventing its own error-carrying
// wrapper type.
type coalescedResult[T any] struct {
	out T
	err error
}

// recordCoalesceCall records one call outcome to the ledger (nil-receiver
// safe, a no-op when the caller opted out) and, when enabled, to the
// process-wide trace stream.
func recordCoalesceCall(ledger *CallLedger, opID domain.Gen, pass uint64, api, argKey string, executed bool) {
	outcome, outcomeStr := CallServed, "served"
	if executed {
		outcome, outcomeStr = CallExecuted, "executed"
	}
	ledger.record(opID, pass, api, argKey, outcome)
	if trace.Enabled() {
		trace.Emit(trace.Event{Kind: trace.KindAWSCall, OperationID: uint64(opID), API: api, Args: argKey, Outcome: outcomeStr})
	}
}

// coalesceCall is the single "check memo → join-or-become-leader →
// re-check memo → execute at most once" sequence every coalescing
// decorator's method reduces to: call is the underlying AWS invocation,
// shouldMemoize decides whether a (value, err) pair is a safe permanent
// answer for the rest of the operation to reuse.
//
// The race this closes: with completedResultMemo.get and singleflight.Group.Do
// as two independent steps, a caller could miss the memo and then, before it
// reached Do, observe an entirely
// different goroutine's flight for the SAME key run to completion (execute
// the real call, record it, populate the memo, return from its closure, and
// have singleflight delete its now-finished in-flight entry) inside that
// gap. Arriving at Do afterward, the caller finds neither a memo hit nor an
// in-flight entry to join, so Do hands it a brand-new leadership — and,
// without a recheck, it blindly re-executes the identical call singleflight
// and the memo both exist to prevent, even though the answer was already
// sitting in the memo the entire time. Each primitive is individually
// correctly locked, so -race never flags this; it is a logic-level
// check-then-act race between two synchronization primitives that do not
// share a critical section.
//
// The recheck adds no second lock. Do already guarantees at most one
// closure runs per key at any moment, and every OTHER concurrent caller for
// that key is either blocked waiting to share this closure's result or has
// not reached Do yet at all — so re-checking the memo as the very first
// thing INSIDE the closure (i.e. only once Do has made this goroutine the
// sole, serialized leader for the key) observes every prior leader's
// memo.set with a real happens-before edge, via the memo's own mutex. A
// per-key mutex (guarding the outer check and Do as one critical section)
// would achieve the same serialization but requires its own lifecycle
// (creating, sharing, and eventually discarding one mutex per key) for a
// guarantee Do already provides for free.
//
// A caller that joins a flight waiting for its turn in the request quota
// waits for that turn too, and gives way like the flight's own caller.
func coalesceCall[T any](
	ctx context.Context,
	g *coalescingGroup,
	memo *completedResultMemo,
	ledger *CallLedger,
	api string,
	argKey string,
	call func(context.Context) (T, error),
	shouldMemoize func(T, error) bool,
) (T, error) {
	opID, pass := DetailOpFromContext(ctx), detailPassFromContext(ctx)
	key := coalesceKey(ctx, argKey)

	memoHit := func() (coalescedResult[T], bool) {
		if opID == 0 {
			return coalescedResult[T]{}, false
		}
		v, ok := memo.get(key)
		if !ok {
			return coalescedResult[T]{}, false
		}
		return v.(coalescedResult[T]), true
	}

	if r, ok := memoHit(); ok {
		recordCoalesceCall(ledger, opID, pass, api, argKey, false)
		return r.out, r.err
	}

	var executed bool
	work := g.work(key)
	flight := g.DoChan(key, func() (any, error) {
		defer g.works.CompareAndDelete(key, work)
		// See coalesceCall's doc comment: this recheck, not the one above,
		// is what closes the race — it runs only once Do has granted this
		// goroutine sole leadership for key.
		if r, ok := memoHit(); ok {
			recordCoalesceCall(ledger, opID, pass, api, argKey, false)
			return r, r.err
		}
		executed = true
		// The flight answers every caller that joins it, so it runs on a
		// context none of them can cancel, bounded on its own.
		flightCtx, cancel := context.WithTimeout(work.lead(context.WithoutCancel(ctx)), coalescedFlightTimeout)
		defer cancel()
		out, callErr := call(flightCtx)
		recordCoalesceCall(ledger, opID, pass, api, argKey, true)
		r := coalescedResult[T]{out: out, err: callErr}
		if opID != 0 && shouldMemoize(out, callErr) {
			memo.set(key, r)
		}
		return r, callErr
	})
	var res singleflight.Result
	waiting := work.waiting
	for answered := false; !answered; {
		select {
		case res = <-flight:
			answered = true
		case <-waiting:
			giveWay(ctx)
			waiting = nil
		case <-ctx.Done():
			var zero T
			return zero, ctx.Err()
		}
	}
	if res.Shared && !executed {
		// Joined another goroutine's already-in-flight identical call: no
		// second AWS request, so this caller's ask is recorded too, as
		// served — the ledger must be able to see BOTH askers to prove
		// dedup happened, not just infer it from a single executed entry.
		recordCoalesceCall(ledger, opID, pass, api, argKey, false)
	}
	r := res.Val.(coalescedResult[T])
	return r.out, r.err
}
