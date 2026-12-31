// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package aws — partial_errors.go
//
// AggregateFailures and AggregateMissing implement the canonical composite
// error format for partial-batch AWS operations. Every fetcher, checker, and
// enricher that iterates and describes per-item MUST use one of these helpers
// to surface per-item failures while preserving partial success. One helper
// gives a single format tests can pin on.
package aws

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/aws/smithy-go"
)

// IsNotFoundErr reports whether err is the canonical "resource no longer
// exists" response for a per-ID describe call. This is the classification
// contract every fetcher, checker, and enricher in this package must use for
// that case: a resource that existed at list time but was deleted before the
// per-ID describe call landed is an operational race, not a failure —
// callers mark the ID truncated (data incomplete), emit no finding, and keep
// it out of the failure aggregate. It is never surfaced as a hard error or a
// false-positive finding (e.g. "no encryption configured" on a bucket that
// no longer exists).
//
// Reads the code through the one classifier, so both a typed SDK error (e.g.
// route53 types.NoSuchHostedZone) and the generic API error shape are covered
// by the same match — classification is code-based, never a message substring scan.
// "NotFound" also covers S3's empty-body-404 synthesis from HTTP status
// text, which carries no modeled error shape of its own.
//
// What it deliberately does NOT cover: the codes a service answers when an
// optional sub-configuration is unset — NoSuchBucketPolicy, NoSuchTagSet,
// NoSuchLifecycleConfiguration, ObjectLockConfigurationNotFoundError,
// RepositoryPolicyNotFoundException, EFS's PolicyNotFound, Lambda's
// ResourceNotFoundException for an absent function policy. Those are answers
// ABOUT a live resource ("this bucket has no policy"), and the sites that
// read them say so in their own words. Folding them in here would mark a
// healthy row data-incomplete.
func IsNotFoundErr(err error) bool {
	code, message := ClassifyAWSError(err)
	shapes, known := notFoundCodes[code]
	if !known {
		return false
	}
	if len(shapes) == 0 {
		return true
	}
	return slices.ContainsFunc(shapes, func(shape string) bool {
		return strings.Contains(message, shape)
	})
}

// notFoundCodes is the one table: each code a9s reads as "the resource is
// gone", and — for a code whose service ALSO uses it for a request it could
// not parse — the shapes of the sentence that service writes when the resource
// really is gone.
//
// Nearly every entry has no shape, and that is deliberate: a code that means
// one thing carries the whole fact, and demanding a message from it would make
// classification depend on wording AWS is free to change under us.
//
// Three do not mean one thing. autoscaling and cloudformation both answer
// ValidationError and athena answers InvalidRequestException for a resource
// that is gone AND for a request that was malformed. Reading the code alone
// there turns a call a9s built wrong into a resource that went away, and
// skipCause then swallows it — the row is marked uninspected and no failure
// is recorded, so the operator is told nothing went wrong while nothing was
// inspected. Those three carry the service's own sentence, which is why the
// shapes are fragments of real AWS wording and not the bare words "not found":
// a malformed autoscaling request says "parameter 'X' not found in the
// request", and it is describing the request, not a resource.
var notFoundCodes = map[string][]string{ //nolint:gochecknoglobals // static AWS error-code table
	"NoSuchBucket":               nil,
	"NotFound":                   nil,
	"NoSuchHostedZone":           nil,
	"ResourceNotFoundException":  nil,
	"InvalidInstanceID.NotFound": nil,
	// EC2 spells a launch template deleted after DescribeLaunchTemplates
	// with one code per way the template was named.
	"InvalidLaunchTemplateId.NotFound":            nil,
	"InvalidLaunchTemplateName.NotFoundException": nil,
	// RDS and DocumentDB spell the same race with their own codes; a
	// snapshot deleted between the list call and a per-snapshot describe
	// answers one of these.
	"DBSnapshotNotFound":             nil,
	"DBClusterSnapshotNotFoundFault": nil,
	// IAM spells it for every entity it owns — role, user, group, policy,
	// instance profile. Both spellings: the modeled *NoSuchEntityException
	// answers ErrorCode() "NoSuchEntity", while a response the SDK could not
	// bind to it carries the exception name.
	"NoSuchEntity":          nil,
	"NoSuchEntityException": nil,
	// One entry per service that spells the race with a code of its own. The
	// demo fakes answer these same codes — and, for the ambiguous three, these
	// same sentences — for a key the fixtures never registered, so a refusal
	// reaches production in the one spelling every caller already branches on.
	"NotFoundException":             nil, // apigw, apigw v1, kms, msk, ses
	"NoSuchDistribution":            nil, // cloudfront
	"TrailNotFoundException":        nil, // cloudtrail
	"PipelineNotFoundException":     nil, // codepipeline
	"DBSubnetGroupNotFoundFault":    nil, // rds, docdb
	"RepositoryNotFoundException":   nil, // ecr
	"ClusterNotFoundException":      nil, // ecs
	"FileSystemNotFound":            nil, // efs
	"CacheSubnetGroupNotFoundFault": nil, // elasticache
	"LoadBalancerNotFound":          nil, // elb — the wire code; the SDK type is named LoadBalancerNotFoundException
	"EntityNotFoundException":       nil, // glue
	"ClusterNotFound":               nil, // redshift — the wire code; the SDK type is named ClusterNotFoundFault
	"StateMachineDoesNotExist":      nil, // sfn
	"QueueDoesNotExist":             nil, // sqs
	// SQS speaks JSON with the legacy query error header, and the SDK takes
	// the code from that header, so a gone queue answers this one.
	"AWS.SimpleQueueService.NonExistentQueue": nil, // sqs
	"TableNotFoundException":                  nil, // dynamodb
	"ParameterNotFound":                       nil, // ssm
	"WAFNonexistentItemException":             nil, // waf

	// The ambiguous three. asg writes "AutoScalingGroup name not found -
	// AutoScalingGroup: <name> not found", cfn "Stack with id <name> does not
	// exist", athena "WorkGroup <name> is not found."
	//
	// Each shape is the part of that sentence the malformed answer cannot
	// borrow, which is its SUBJECT and not its verb: a validation failure says
	// "parameter 'X' not found in the request" and "Value 'x' at 'y' does not
	// exist in the template", so "not found" and "does not exist" both match
	// the wrong thing. What only the not-found sentence carries is the words
	// the service writes before the resource's name.
	"ValidationError":         {"AutoScalingGroup name not found", "Stack with id"},
	"InvalidRequestException": {"is not found"},
}

// aggregateFailuresCap is the maximum number of distinct causes
// AggregateFailures names before summarizing the rest. Failures are grouped by
// cause, so this bounds the line by how many DIFFERENT things went wrong, not
// by how many resources they happened to.
//
// It is deliberately not FindingRowCap, and the overflow is worded as a
// sentence rather than capRows's "… +N more" row. capRows bounds a list of
// detail rows a reader scrolls; this bounds one line of prose that has to fit
// in a flash and a log line, and it counts causes where capRows counts rows.
// A shared constant would tie the length of a status line to the height of a
// detail section.
const aggregateFailuresCap = 5

// Failure is one failed per-item call, recorded from the error's own fields:
// which item refused, the class every surface branches on, and the cause it
// phrases. It is the only shape a failure travels in — a caller that rendered
// its own "<id>: <err>" would hand the aggregate a string it could only reduce
// back to a cause by re-reading words the SDK wrote.
type Failure struct {
	ID    string
	Class string
	Cause string
	// Page is the 1-based page number when the failure is the page walk's own
	// rather than any one item's: the call that would have returned the page
	// failed, so there is no resource on it to name. Zero for an item.
	Page int
	// Gone says the item does not exist: AWS answered, and holds no row of it.
	Gone bool
	// Aside says the call lists no row, so its failure cost none: ID names the
	// call. The rows lack what it would have told of them.
	Aside bool
}

// FailedCall records a per-item call that failed with err.
func FailedCall(id string, err error) Failure {
	return FailedCallInRegion(id, err, "")
}

// FailedCallInRegion is FailedCall for a call whose failure may be about the
// region itself; the region is named only when the class says so, exactly as
// CauseInRegion decides for every other surface.
func FailedCallInRegion(id string, err error, region string) Failure {
	cause := CauseInRegion(err, region)
	if cause == "" {
		// A failure with nothing to say still has to say something: an empty
		// cause would read as a failure with no reason at all.
		cause = "no reason given"
	}
	// One aggregate can cover several calls — a related walk resolves a name
	// and then reads what it points at — and the id alone does not say which
	// of them refused. The SDK names the operation in the error's own fields.
	// A denied call's cause already names the action, so it is not decorated
	// twice.
	if opErr, ok := errors.AsType[*smithy.OperationError](err); ok &&
		opErr.OperationName != "" && !strings.Contains(cause, opErr.OperationName) {
		cause = opErr.OperationName + ": " + cause
	}
	return Failure{ID: id, Class: ErrClass(err), Cause: cause, Gone: IsNotFoundErr(err)}
}

// FailedOnPage records a paged walk stopped by a failed page. The page never
// arrived, so it holds no resource id to blame; naming the page as if it were
// one would put "e.g. page 3" where every other aggregate names something the
// operator can go and look at.
func FailedOnPage(page int, err error) Failure {
	f := FailedCall("", err)
	f.Page = page
	return f
}

// UnusableAnswer records an item the service answered for without the field
// the caller needs — a nil struct, a missing default version, a page that says
// it is truncated and names no marker. There is no error to classify, so a9s
// states the cause itself.
func UnusableAnswer(id, cause string) Failure {
	return Failure{ID: id, Class: classUnknown, Cause: cause}
}

// classErr carries the recorded class of a partial-batch failure out through
// the composite error. The composite's own words are a9s's sentence and hold
// no AWS error to read, so without this every aggregated denial reclassifies
// as Unknown on the surfaces downstream of the fetcher.
type classErr struct {
	error
	class string
}

// classCarrier is what ErrClass looks for before it inspects the chain: an
// error that already knows its class because a recorder read it off the
// original.
type classCarrier interface {
	error
	errClass() string
}

func (e classErr) errClass() string { return e.class }

// failuresErr is the composite AggregateFailures returns: its phrased error,
// and the failures it phrased, which say whether a row went missing or only
// its details did.
type failuresErr struct {
	error
	failures []Failure
}

func (e failuresErr) Unwrap() error { return e.error }

// readFailure is what of err, returned beside the rows of a by-ID read, is a
// failed read: nil when err only names IDs AWS says do not exist. unread
// reports whether the read of id is among what failed, as every ID's is when
// a page of the answer did; an ID with neither a row nor a failed read has no
// row.
func readFailure(err error) (unread func(id string) bool, failure error) {
	var failed []Failure
	opaque := false
	var walk func(err error)
	walk = func(err error) {
		switch e := err.(type) {
		case nil:
		case failuresErr:
			failed = append(failed, slices.DeleteFunc(slices.Clone(e.failures), func(f Failure) bool { return f.Gone })...)
		case interface{ Unwrap() []error }:
			for _, inner := range e.Unwrap() {
				walk(inner)
			}
		default:
			opaque = true
		}
	}
	walk(err)
	if !opaque && len(failed) == 0 {
		err = nil
	}
	return func(id string) bool {
		return opaque || slices.ContainsFunc(failed, func(f Failure) bool { return f.Page > 0 || f.ID == id })
	}, err
}

// isPhrased reports whether err is a composite AggregateFailures has already
// phrased. Its words are the failure line — the class it carries is for a
// surface that branches on it, never for one that reads it.
func isPhrased(err error) bool {
	_, ok := errors.AsType[classCarrier](err)
	return ok
}

// AggregateFailures builds the canonical composite error for a partial-batch
// operation. opName is the operation label (e.g. "kms FetchByIDs",
// "policy FetchByIDs", "ecs-task ListTargets"). failures are the records the
// iteration collected through FailedCall/UnusableAnswer. total is the total
// number of items attempted (failures + successes).
//
// Returns nil when len(failures) == 0 so callers can write:
//
//	return resources, AggregateFailures(op, failures, total)
//
// without an extra conditional.
//
// This is the one place a partial-batch failure is phrased. A role denied one
// action fails on every resource of the type at once, so the failures are
// grouped by their recorded cause and each cause is stated once, with how many
// resources it covered and one example:
//
//	"<op> failed for 46 of 46 IDs: not authorized to perform ec2:DescribeSnapshotAttribute (e.g. snap-0abc)"
//	"<op> failed for 3 of 9 IDs: timeout (2, e.g. snap-1); no metadata (1, e.g. snap-3)"
//
// Both counts are resources: a check that issues several calls per resource
// and is refused twice on the same one has failed that resource once, so the
// numerator is the number of distinct ids among the failures. The per-cause
// counts after the colon stay call counts — one denial never speaks for
// another.
//
// A record FailedOnPage made names the page instead of an example, because a
// page that never arrived carries no resource to point at; holding no id, each
// such record counts once in the numerator against a total of pages.
//
// Above aggregateFailuresCap distinct causes the rest are summarized as
// "; and N more causes". Grouping is per cause rather than per class so two
// actions the same role lacks stay two lines: one denial must never speak for
// another. The class travels with the composite when every failure shares one,
// which is what lets a fetcher's denied batch still read as access-denied.
func AggregateFailures(opName string, failures []Failure, total int) error {
	if len(failures) == 0 {
		return nil
	}

	// Ordered by id here rather than by every caller: an aggregate built from
	// a parallel walk would otherwise name whichever failure its goroutine
	// finished first as the example, and read differently on every run.
	failures = slices.SortedFunc(slices.Values(failures), func(a, b Failure) int {
		if c := strings.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		return strings.Compare(a.Cause, b.Cause)
	})

	type group struct {
		cause   string
		example string
		page    int
		n       int
	}
	var groups []*group
	byCause := map[string]*group{}
	class := failures[0].Class
	failed := 0
	for i, f := range failures {
		if f.ID == "" || i == 0 || f.ID != failures[i-1].ID {
			failed++
		}
		g, ok := byCause[f.Cause]
		if !ok {
			g = &group{cause: f.Cause, example: f.ID, page: f.Page}
			byCause[f.Cause] = g
			groups = append(groups, g)
		}
		g.n++
		if f.Class != class {
			class = ""
		}
	}

	suffix := ""
	if len(groups) > aggregateFailuresCap {
		suffix = fmt.Sprintf("; and %d more causes", len(groups)-aggregateFailuresCap)
		groups = groups[:aggregateFailuresCap]
	}

	parts := make([]string, 0, len(groups))
	for _, g := range groups {
		part := g.cause
		switch {
		case g.page > 0 && len(byCause) == 1:
			part += fmt.Sprintf(" (on page %d)", g.page)
		case g.page > 0:
			part += fmt.Sprintf(" (%d, on page %d)", g.n, g.page)
		case len(byCause) == 1 && g.example != "":
			part += fmt.Sprintf(" (e.g. %s)", g.example)
		case g.example != "":
			part += fmt.Sprintf(" (%d, e.g. %s)", g.n, g.example)
		case len(byCause) > 1:
			part += fmt.Sprintf(" (%d)", g.n)
		}
		parts = append(parts, part)
	}

	err := fmt.Errorf("%s failed for %d of %d IDs: %s%s",
		opName, failed, total, strings.Join(parts, "; "), suffix)
	if class != "" {
		err = classErr{error: err, class: class}
	}
	return failuresErr{error: err, failures: failures}
}

// JoinAggregates returns the composite of an outer pass's aggregate and an
// inner pass's own. Each keeps its own operation and count in the text, and
// both classes stay reachable through errors.As. Either may be nil.
func JoinAggregates(outer, inner error) error {
	switch {
	case inner == nil:
		return outer
	case outer == nil:
		return inner
	}
	return fmt.Errorf("%w; %w", outer, inner)
}

// A9sFault is an error in a9s's own wiring, not in the account: its text is
// the one sentence the operator reads, naming what a9s got wrong and asking
// for a report, since nothing the operator does in AWS changes it.
func A9sFault(what string) error {
	return errors.New("a9s fault: " + what + "; report it with this line")
}

// ErrDetailContext is what a detail read returns when it was handed no
// session to read with.
var ErrDetailContext = A9sFault("the detail view was opened without an AWS session to read with")

// deniedAction reads the action a role lacks out of an AWS authorization
// message. AWS models the action inside the message rather than as a field of
// its own, so this reads the message field; it never reads the SDK's
// formatted chain.
func deniedAction(message string) (string, bool) {
	const marker = "not authorized to perform: "
	_, action, ok := strings.Cut(message, marker)
	if !ok {
		return "", false
	}
	if j := strings.IndexAny(action, " ,;"); j >= 0 {
		action = action[:j]
	}
	action = strings.TrimRight(action, " .,;:")
	return action, action != ""
}

// classUnknown is the class of an error carrying no AWS error code at all: a
// response the SDK could not bind, or a failure that never reached a service
// and is not one of the transport classes named below.
const classUnknown = "Unknown"

// ClassifyAWSError inspects an error for a smithy.APIError and returns the
// error code and message. It, isAWSRefusal and isThrottle are the reads of
// the SDK's error type in a9s: every other site
// asks ErrClass for the class, ErrCodeIs for a code it names itself, or
// MessageOf for the message.
func ClassifyAWSError(err error) (code string, message string) {
	if err == nil {
		return "", ""
	}

	apiErr, ok := errors.AsType[smithy.APIError](err)
	if !ok {
		return classUnknown, err.Error()
	}

	return apiErr.ErrorCode(), apiErr.ErrorMessage()
}

// isAWSRefusal reports whether err is AWS answering the request with a
// client-side refusal (denied, not found, invalid): asked again, the same
// request gets the same answer. A throttle, a server fault, a transport
// failure, a cancelled or lapsed context, or an expired credential, which the
// next request may have renewed, is not one. The SDK builds an error whose
// code the service did not model (each "not configured" of S3) with no fault
// at all, so a denial is read off the code table and the rest off the status.
func isAWSRefusal(err error) bool {
	apiErr, ok := errors.AsType[smithy.APIError](err)
	if !ok {
		return false
	}
	if class := awsCodeClass[apiErr.ErrorCode()]; class != "" {
		return class == ClassAccessDenied
	}
	if _, retried := retry.DefaultRetryableErrorCodes[apiErr.ErrorCode()]; retried || isThrottle(err) {
		return false
	}
	return apiErr.ErrorFault() == smithy.FaultClient || httpStatus(err)/100 == 4
}

// awsCodeClass is the AWS-error-code table ErrClass reads for the word every
// surface phrases. Throttles are not in it: isThrottle, the definition the
// retryer reads, classes them.
//
// A code outside this table is passed through by ErrClass as itself: a9s says
// nothing about it beyond the code AWS wrote.
var awsCodeClass = map[string]string{ //nolint:gochecknoglobals // static AWS error-code table
	"AccessDenied":          ClassAccessDenied,
	"AccessDeniedException": ClassAccessDenied,
	// EC2 refuses an unauthorized caller under its own code rather than the
	// IAM one, so a denied DescribeInstances would otherwise read as an
	// unmodeled error and lose the "denied" word and the sweep title.
	"UnauthorizedOperation": ClassAccessDenied,

	"ExpiredToken":          "expired",
	"ExpiredTokenException": "expired",
	"RequestExpired":        "expired",
}

// ErrCodeIs reports whether err carries one of the named AWS error codes.
//
// The codes a site names itself are the ones AWS models as errors but an
// operator reads as answers: "this table has no resource policy", "this launch
// template is gone", "this bucket lives in another region". They are not
// classes — a9s says nothing about them beyond "this one is not a failure" —
// so they are asked for by code, through the one classifier, rather than by
// each site unwrapping the SDK's error type for itself.
func ErrCodeIs(err error, codes ...string) bool {
	code, _ := ClassifyAWSError(err)
	if code == "" || code == classUnknown {
		return false
	}
	return slices.Contains(codes, code)
}

// The classes several surfaces branch on are named: a literal at a branch
// would be a second decision that agrees with the class only by luck.
//
// ClassRegionUnavailable is a service the selected region does not offer —
// the endpoint host's DNS does not resolve.
const (
	ClassRegionUnavailable = "region-unavailable"
	ClassAccessDenied      = "access-denied"
	ClassThrottled         = "throttled"
)

// IsAccessDenied reports whether the role was refused the call. It is the one
// reading of that condition: the several codes AWS spells it with live in
// ErrClass's table, not at the sites that act on it.
func IsAccessDenied(err error) bool {
	return ErrClass(err) == ClassAccessDenied
}

// ErrClass maps an error to the short class word every surface that phrases a
// failure reads — the menu row's cause mark, ScanStatus.Err, the account-wide
// title, and CauseOf below. context.DeadlineExceeded is checked before
// ClassifyAWSError because a context error is never a smithy.APIError and
// would otherwise land in the "Unknown" bucket.
func ErrClass(err error) string {
	if err == nil {
		return ""
	}
	if c, ok := errors.AsType[classCarrier](err); ok {
		return c.errClass()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	// "No such host" for a service endpoint is the signature of a service the
	// region does not offer (CodeArtifact in a region without it, say). Any
	// other resolver failure is the resolver's own problem
	// and must stay loud under its own class.
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		if dnsErr.IsNotFound {
			return ClassRegionUnavailable
		}
		return "dns"
	}
	// A certificate that does not verify is a proxy or a clock; a record
	// header the handshake could not read is a proxy answering in plaintext.
	// Both are checked before net.Error, which the wrapping *url.Error
	// satisfies for either.
	var certErr *tls.CertificateVerificationError
	var recErr tls.RecordHeaderError
	if errors.As(err, &certErr) || errors.As(err, &recErr) {
		return "tls"
	}
	// A call that never reached a service has no AWS error code to classify;
	// its own text is a URL and a socket address, which name the endpoint but
	// not the failure.
	//
	// The network types are named rather than the net.Error interface: every
	// local file error unwraps to a syscall.Errno, which carries Timeout and
	// Temporary and so satisfies that interface, and a missing config file
	// read as a transport failure points the operator at the network for a
	// problem on their own disk. A file error falls through to the unmodeled
	// class below, where it keeps the operating system's own words.
	var opErr *net.OpError
	var addrErr *net.AddrError
	var urlErr *url.Error
	if errors.As(err, &opErr) || errors.As(err, &addrErr) || errors.As(err, &urlErr) {
		return "transport"
	}
	if isThrottle(err) {
		return ClassThrottled
	}
	code, _ := ClassifyAWSError(err)
	if class, ok := awsCodeClass[code]; ok {
		return class
	}
	if code == "" {
		// An empty class means no failure at all — the menu row shows its
		// alias and the operator is told nothing. A response with no modeled
		// code still failed.
		return classUnknown
	}
	return code
}

// errClassPhrasing is the vocabulary a9s owns for the failure classes it names
// itself: the cause the failure renders as, the word a menu row shows in its
// alias column, and the phrase the title uses when every type in the sweep
// failed this way. One table, so a class cannot read as itself on one surface
// and as a generic error on another.
//
// An empty cause means the error's own words say more than the class does — a
// denied call names the action the role lacks, an API error carries its
// message — and CauseOf keeps them.
//
// tls, dns and transport are three classes because the operator does three
// different things: a certificate is a proxy or a clock, a resolver failure
// is resolution, and a refused or reset connection is the network path.
var errClassPhrasing = map[string]struct{ cause, row, sweepTitle string }{
	"timeout": {"timeout", "timeout", "sweep: timeout"},
	// No sweep title: an account cannot be region-unavailable as a whole, so
	// this class can never be every type's cause. The completeness gate knows.
	ClassRegionUnavailable: {"service not available in this region", "no service", ""},
	"tls":                  {"TLS handshake failed", "tls", "sweep: TLS failure"},
	"dns":                  {"DNS resolution failed", "dns", "sweep: DNS failure"},
	"transport":            {"transport failure", "transport", "sweep: transport failure"},
	ClassAccessDenied:      {"", "denied", "sweep: access denied"},
	"expired":              {"", "expired", "session expired"},
	ClassThrottled:         {"", "throttled", "sweep: throttled"},
}

// unmodeledWord is what a row shows for a class a9s does not name itself: a
// raw AWS error code, which the operator can act on no differently than on any
// other failure.
const unmodeledWord = "error"

// RowWord returns the word a menu row shows for an error class. Empty for no
// failure at all — a row with nothing to explain shows its alias instead.
func RowWord(class string) string {
	if class == "" {
		return ""
	}
	if p, ok := errClassPhrasing[class]; ok {
		return p.row
	}
	return unmodeledWord
}

// CauseForClass returns the phrase a class supplies for itself, or empty when
// the error's own words say more than the class does.
func CauseForClass(class string) string {
	return errClassPhrasing[class].cause
}

// SweepTitleForWord returns the account-wide phrasing for a row word: what the
// title says when EVERY probe in the sweep failed the same way, in place of one
// mark per row.
func SweepTitleForWord(word string) string {
	if word == unmodeledWord {
		return "sweep: error"
	}
	for _, p := range errClassPhrasing {
		if p.row == word {
			return p.sweepTitle
		}
	}
	return ""
}

// NamedErrClasses returns every class a9s names itself, sorted. A class outside
// this set is a raw AWS error code passed through by ErrClass.
func NamedErrClasses() []string {
	return slices.Sorted(maps.Keys(errClassPhrasing))
}

// MessageOf returns an AWS error's own message field, or the error's words
// when no API error is in the chain. This is the one extraction of that
// field; a surface that wants the actionable AWS text asks here rather than
// %v-ing a chain whose wrapper prefixes consume the line.
func MessageOf(err error) string {
	if err == nil {
		return ""
	}
	if apiErr, ok := errors.AsType[smithy.APIError](err); ok {
		return apiErr.ErrorMessage()
	}
	return err.Error()
}

// LocalConfigFailure is the whole sentence for a failed read of the local AWS
// config file: the file named, then its own words. Callers flash exactly what
// it returns and add nothing, so the file reads the same on every lane.
//
// MessageOf, not CauseOf: CauseOf answers from the AWS error-class table,
// which has no word for a local file. An *fs.PathError satisfies net.Error, so
// that table calls a missing or unreadable config a "transport failure" and
// sends the operator to the network instead of to the file.
func LocalConfigFailure(err error) string {
	return "local AWS config: " + MessageOf(err)
}

// CauseOf is what an operator can act on, read from the error's own fields.
// Every surface that renders a failure — a flash, a log line, a menu row —
// phrases it through here.
//
// The class speaks first where it says more than the error does. Otherwise the
// cause is the API error's code and message, both fields; the request id, the
// host id, and the service and operation preamble live in the SDK's formatted
// text and are never read, so a message whose own words spell one of them
// keeps them.
func CauseOf(err error) string {
	if err == nil {
		return ""
	}
	if isPhrased(err) {
		// Two aggregates can arrive joined; errors.Join puts a newline between
		// them, and a newline is not a separator a one-line surface can
		// render, so the separator here is this package's own.
		return strings.ReplaceAll(err.Error(), "\n", "; ")
	}
	if cause := CauseForClass(ErrClass(err)); cause != "" {
		return cause
	}
	apiErr, ok := errors.AsType[smithy.APIError](err)
	if !ok {
		// An error the SDK could not model still arrives wrapped in the
		// operation error, whose own words are the service and operation the
		// caller has already named. Reading the error it carries drops that
		// preamble by structure rather than by trimming text.
		if opErr, wrapped := errors.AsType[*smithy.OperationError](err); wrapped && opErr.Unwrap() != nil {
			return firstClause(opErr.Unwrap().Error())
		}
		return err.Error()
	}
	message := strings.TrimSpace(apiErr.ErrorMessage())
	if action, ok := deniedAction(message); ok {
		return "not authorized to perform " + action
	}
	// AWS appends the encoded authorization message to the message field
	// itself. It is an opaque per-call token, not a cause, and it is long
	// enough to push the actionable text off the line.
	if i := strings.Index(message, "Encoded authorization failure message:"); i >= 0 {
		message = message[:i]
	}
	// A flash and a menu row are one line each; a multi-line message keeps
	// its first, which is where AWS puts the failure.
	message, _, _ = strings.Cut(message, "\n")
	message = strings.TrimRight(strings.TrimSpace(message), " ,.")
	switch {
	case message == "":
		return apiErr.ErrorCode()
	case apiErr.ErrorCode() == "":
		return message
	}
	return apiErr.ErrorCode() + ": " + message
}

// StripAWSErrorCode drops the machine code an AWS error message leads with and
// keeps the sentence after it. AWS reports several errors as an already
// formatted string rather than as an error value — a trail's
// LatestDeliveryError is "AccessDenied: The S3 bucket policy denies
// CloudTrail writes" — and the code is the least useful half on a one-line
// surface: it names the API's classification, while the clause after it names
// what actually went wrong.
//
// This is CauseForError's rule (code and message, message wins the line) for
// the shape where the two arrive already joined in a string. The prefix has to
// look like a code: two or more run-together words, each Capitalised or an
// acronym, and nothing else on that side of the colon. A message whose first
// clause merely contains a colon keeps it.
func StripAWSErrorCode(s string) string {
	code, rest, found := strings.Cut(s, ": ")
	if !found || !awsErrorCodeShape.MatchString(code) {
		return s
	}
	if rest = strings.TrimSpace(rest); rest == "" {
		return s
	}
	return rest
}

// awsErrorCodeShape matches an AWS error code standing alone: two or more
// words run together, each either Capitalised or an acronym. The acronym case
// is not decoration — "KMSKeyNotFound" and "SNSInvalidParameter" are the shape
// half of these codes take, and a Capitalised-words-only rule reads
// "AccessDenied" and walks past them.
//
// Two words minimum is what keeps a sentence's own colon: "Note: …" and
// "Error: …" are one word and stay whole.
var awsErrorCodeShape = regexp.MustCompile(`^(?:[A-Z]+[a-z0-9]*){2,}$`)

// firstClause is how a9s renders the words of a service response the SDK could
// not model: whatever the service chose to write, which may be a host, a
// socket address or a path, and whose failure is in the clause that leads. It
// is applied there and not to every unclassed error, because a9s's own
// composites are unclassed too and their second clause is the whole
// diagnostic — "fetch ec2: partial failure: one item timed out" cut at the
// first colon says only that a fetch went wrong.
func firstClause(s string) string {
	if i := strings.IndexAny(s, ":;\n\r"); i >= 0 {
		if head := strings.TrimRight(strings.TrimSpace(s[:i]), " ,."); head != "" {
			return head
		}
		// A response whose text leads with the separator has no first clause;
		// its whole text says more than nothing at all.
	}
	return strings.TrimRight(strings.TrimSpace(s), " ,.")
}

// CauseInRegion is CauseOf with the region named when — and only when — the
// class is about the region. A caller that appended the region itself would be
// deciding a second time what the class already knows.
func CauseInRegion(err error, region string) string {
	cause := CauseOf(err)
	if region == "" || ErrClass(err) != ClassRegionUnavailable {
		return cause
	}
	// A composite's records were each recorded in a region and already say so;
	// naming it again around the whole sentence would name it twice.
	if isPhrased(err) {
		return cause
	}
	return cause + " (" + region + ")"
}

// AggregateMissing is the narrower variant used when the operation is a
// single batch call (like DescribeImages) and the failure signal is
// "requested IDs that didn't appear in the response" rather than per-call
// errors. Shape:
//
//	"<op>: N of M IDs not found in response: <id1>, <id2>, ..."
func AggregateMissing(opName string, missingIDs []string, total int) error {
	if len(missingIDs) == 0 {
		return nil
	}
	gone := make([]Failure, len(missingIDs))
	for i, id := range missingIDs {
		gone[i] = Failure{ID: id, Gone: true}
	}
	return failuresErr{failures: gone, error: fmt.Errorf("%s: %d of %d IDs not found in response: %s",
		opName, len(missingIDs), total, strings.Join(missingIDs, ", "))}
}
