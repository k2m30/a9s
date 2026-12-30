package unit_test

// tquota_pacing_test.go — every AWS call is sent inside the request quota AWS
// documents for it, by the client set itself: no caller here names a quota.
//
// The clients are the ones CreateServiceClients builds, over an HTTP transport
// that records when each attempt leaves. Tests run in a synctest bubble, so
// the waits are exact and cost no real time.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsmiddleware "github.com/aws/aws-sdk-go-v2/aws/middleware"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/ses"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/session"
)

// tqBurst is the burst of a quota AWS documents without one. Ten calls sent at
// once to an idle bucket were all accepted by every service measured on a live
// account, SES at its 1 a second included.
const tqBurst = 10

// tqSlack forgives the nanoseconds a rate loses when it becomes a duration.
const tqSlack = 10 * time.Microsecond

// tqSend is one attempt that left the client.
type tqSend struct {
	at       time.Time
	host     string
	op       string // the SDK operation name
	path     string
	deadline time.Time // of the attempt's context; zero without one
}

type tqAnswer struct {
	status  int
	errType string // the X-Amzn-Errortype of a refusal
	body    string
}

// tqStub answers every request after latency and records it.
type tqStub struct {
	latency time.Duration
	answer  func(s tqSend) tqAnswer // called under mu, in send order

	mu    sync.Mutex
	sends []tqSend
}

func (s *tqStub) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
		_ = req.Body.Close()
	}
	send := tqSend{at: time.Now(), host: req.URL.Host, op: awsmiddleware.GetOperationName(req.Context()), path: req.URL.Path}
	send.deadline, _ = req.Context().Deadline()
	a := tqAnswer{status: http.StatusOK, body: "{}"}
	s.mu.Lock()
	s.sends = append(s.sends, send)
	if s.answer != nil {
		a = s.answer(send)
	}
	s.mu.Unlock()
	if s.latency > 0 {
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(s.latency):
		}
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	h.Set("X-Amzn-Requestid", "4f8a2c1e-0b3d-4e5f-9a6b-7c8d9e0f1a2b")
	if a.errType != "" {
		h.Set("X-Amzn-Errortype", a.errType)
	}
	return &http.Response{
		StatusCode:    a.status,
		Status:        fmt.Sprintf("%d %s", a.status, http.StatusText(a.status)),
		Header:        h,
		Body:          io.NopCloser(strings.NewReader(a.body)),
		ContentLength: int64(len(a.body)),
		Request:       req,
	}, nil
}

// sent is the recorded attempts keep admits, in time order; all of them when
// keep is nil.
func (s *tqStub) sent(keep func(tqSend) bool) []tqSend {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []tqSend
	for _, x := range s.sends {
		if keep == nil || keep(x) {
			out = append(out, x)
		}
	}
	slices.SortStableFunc(out, func(a, b tqSend) int { return a.at.Compare(b.at) })
	return out
}

func tqOps(ops ...string) func(tqSend) bool {
	return func(s tqSend) bool { return slices.Contains(ops, s.op) }
}

func tqPath(part string) func(tqSend) bool {
	return func(s tqSend) bool { return strings.Contains(s.path, part) }
}

// tqClients is a session's client set over stub, with the account id known, as
// it is once the session has connected.
func tqClients(stub *tqStub) *awsclient.ServiceClients {
	c := awsclient.CreateServiceClients(aws.Config{
		Region:      "us-east-1",
		Credentials: credentials.NewStaticCredentialsProvider("AKIAIOSFODNN7EXAMPLE", "example-secret", ""),
		HTTPClient:  &http.Client{Transport: stub},
	})
	identity := session.NewIdentityStore()
	identity.Set("123456789012", nil)
	c.SetIdentityStore(identity)
	return c
}

// tqInsideBucket fails when some stretch of sends is more than a token bucket
// of this rate and burst lets through: burst, plus rate for each second of the
// stretch.
func tqInsideBucket(t *testing.T, what string, sends []tqSend, perSecond float64, burst int) {
	t.Helper()
	for i := range sends {
		for j := i; j < len(sends); j++ {
			n, span := j-i+1, sends[j].at.Sub(sends[i].at)
			if float64(n) > float64(burst)+perSecond*(span+tqSlack).Seconds() {
				t.Errorf("%s: %d attempts left within %v, over the quota of %v/s with a burst of %d", what, n, span, perSecond, burst)
				return
			}
		}
	}
}

func tqFunction(i int) string { return fmt.Sprintf("orders-worker-%02d", i) }

func tqListURLs(ctx context.Context, c *awsclient.ServiceClients, name string) error {
	_, err := c.Lambda.(awsclient.LambdaListFunctionUrlConfigsAPI).ListFunctionUrlConfigs(ctx, &lambda.ListFunctionUrlConfigsInput{FunctionName: aws.String(name)})
	return err
}

// tqSharedLambda is every Lambda read a9s sends that AWS counts in the
// "Remainder of the control plane API requests".
var tqSharedLambda = map[string]func(ctx context.Context, c *awsclient.ServiceClients, name string) error{
	"ListFunctions": func(ctx context.Context, c *awsclient.ServiceClients, _ string) error {
		_, err := c.Lambda.ListFunctions(ctx, &lambda.ListFunctionsInput{})
		return err
	},
	"ListEventSourceMappings": func(ctx context.Context, c *awsclient.ServiceClients, name string) error {
		_, err := c.Lambda.ListEventSourceMappings(ctx, &lambda.ListEventSourceMappingsInput{FunctionName: aws.String(name)})
		return err
	},
	"ListTags": func(ctx context.Context, c *awsclient.ServiceClients, name string) error {
		_, err := c.Lambda.ListTags(ctx, &lambda.ListTagsInput{Resource: aws.String("arn:aws:lambda:us-east-1:123456789012:function:" + name)})
		return err
	},
	"ListFunctionUrlConfigs": tqListURLs,
	"ListFunctionEventInvokeConfigs": func(ctx context.Context, c *awsclient.ServiceClients, name string) error {
		_, err := c.Lambda.(awsclient.LambdaListFunctionEventInvokeConfigsAPI).ListFunctionEventInvokeConfigs(ctx, &lambda.ListFunctionEventInvokeConfigsInput{FunctionName: aws.String(name)})
		return err
	},
}

func tqGetPolicy(ctx context.Context, c *awsclient.ServiceClients, name string) error {
	_, err := c.Lambda.(awsclient.LambdaGetPolicyAPI).GetPolicy(ctx, &lambda.GetPolicyInput{FunctionName: aws.String(name)})
	return err
}

var tqThrottled = tqAnswer{
	status: http.StatusTooManyRequests, errType: "TooManyRequestsException",
	body: `{"Reason":"CallerRateLimitExceeded","Type":"User","message":"Rate exceeded"}`,
}

// Lambda Developer Guide, "Lambda quotas": "Remainder of the control plane API
// requests (excludes invocation, GetFunction, and GetPolicy requests) | 15
// requests per second across all APIs (not 15 requests per second per API)";
// "GetPolicy API requests | 15 requests per second"; "GetFunction API requests
// | 100 requests per second". No burst is documented for any of them (tqBurst).
func TestTquota_LambdaAttemptsStayInsideTheirQuotas(t *testing.T) {
	const perOp = 12
	run := func(t *testing.T, stub *tqStub) {
		c := tqClients(stub)
		var wg sync.WaitGroup
		for i := range perOp {
			for op, call := range tqSharedLambda {
				wg.Go(func() {
					if err := call(t.Context(), c, tqFunction(i)); err != nil {
						t.Errorf("%s: %v", op, err)
					}
				})
			}
			wg.Go(func() {
				if err := tqGetPolicy(t.Context(), c, tqFunction(i)); err != nil {
					t.Errorf("GetPolicy: %v", err)
				}
			})
		}
		wg.Wait()
	}
	isShared := func(s tqSend) bool { return tqSharedLambda[s.op] != nil }

	t.Run("retries take a place too", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			seen := map[string]bool{}
			stub := &tqStub{latency: 20 * time.Millisecond, answer: func(s tqSend) tqAnswer {
				// ListFunctions has one path for every caller; the others are
				// throttled on the first attempt for each function.
				if key := s.op + s.path; !seen[key] {
					seen[key] = true
					return tqThrottled
				}
				return tqAnswer{status: http.StatusOK, body: "{}"}
			}}
			run(t, stub)
			shared := stub.sent(isShared)
			if want := perOp * len(tqSharedLambda); len(shared) <= want {
				t.Fatalf("precondition: %d attempts for %d calls, want retries among them", len(shared), want)
			}
			tqInsideBucket(t, "the shared Lambda quota", shared, 15, tqBurst)
			tqInsideBucket(t, "GetPolicy", stub.sent(tqOps("GetPolicy")), 15, tqBurst)
		})
	})

	// The quota is used in full: the burst at once and the rest at 15 a second,
	// and GetPolicy, which has its own, waits only for itself.
	t.Run("nothing waits longer than its own quota asks", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			stub := &tqStub{}
			run(t, stub)
			for _, q := range []struct {
				name  string
				sends []tqSend
				n     int
			}{
				{"the shared Lambda quota", stub.sent(isShared), perOp * len(tqSharedLambda)},
				{"GetPolicy", stub.sent(tqOps("GetPolicy")), perOp},
			} {
				if len(q.sends) != q.n {
					t.Fatalf("%s: %d attempts, want %d", q.name, len(q.sends), q.n)
				}
				tqInsideBucket(t, q.name, q.sends, 15, tqBurst)
				if last, most := q.sends[q.n-1].at.Sub(start), time.Duration(q.n-tqBurst)*time.Second/15; last > most+tqSlack {
					t.Errorf("%s: the last of %d calls left after %v, want at most %v", q.name, q.n, last, most)
				}
			}
		})
	})

	t.Run("GetFunction", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			stub := &tqStub{answer: func(tqSend) tqAnswer {
				return tqAnswer{status: http.StatusOK, body: `{"Configuration":{"State":"Active"}}`}
			}}
			c := tqClients(stub)
			var wg sync.WaitGroup
			for i := range 80 {
				wg.Go(func() {
					if _, err := c.Lambda.GetFunction(t.Context(), &lambda.GetFunctionInput{FunctionName: aws.String(tqFunction(i))}); err != nil {
						t.Errorf("GetFunction: %v", err)
					}
				})
			}
			wg.Wait()
			tqInsideBucket(t, "GetFunction", stub.sent(nil), 100, tqBurst)
		})
	})
}

// tqLambdaService answers as Lambda does for functions with no resource policy,
// no URL and no event invoke configuration, and refuses a request that finds
// its quota's token bucket empty.
func tqLambdaService() *tqStub {
	type quota struct {
		perSecond, tokens float64
		last              time.Time
	}
	shared := &quota{perSecond: 15, tokens: tqBurst}
	own := map[string]*quota{"GetPolicy": {perSecond: 15, tokens: tqBurst}, "GetFunction": {perSecond: 100, tokens: tqBurst}}
	return &tqStub{latency: 20 * time.Millisecond, answer: func(s tqSend) tqAnswer {
		q := cmp.Or(own[s.op], shared)
		if !q.last.IsZero() {
			q.tokens = min(tqBurst, q.tokens+q.perSecond*s.at.Sub(q.last).Seconds())
		}
		q.last = s.at
		if q.tokens < 1-q.perSecond*tqSlack.Seconds() {
			return tqThrottled
		}
		q.tokens--
		switch s.op {
		case "GetFunction":
			return tqAnswer{status: http.StatusOK, body: `{"Configuration":{"State":"Active","LastUpdateStatus":"Successful"}}`}
		case "GetPolicy":
			return tqAnswer{status: http.StatusNotFound, errType: "ResourceNotFoundException", body: `{"Type":"User","Message":"The resource you requested does not exist."}`}
		case "ListFunctionUrlConfigs":
			return tqAnswer{status: http.StatusOK, body: `{"FunctionUrlConfigs":[]}`}
		}
		return tqAnswer{status: http.StatusOK, body: `{"FunctionEventInvokeConfigs":[]}`}
	}}
}

// 50 functions is the most one Wave 2 pass inspects (EnrichmentCap). AWS
// answers a request over the quota with 429 TooManyRequestsException.
func TestTquota_LambdaPosturePassLeavesNoRowUnchecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := tqClients(tqLambdaService())
		rows := make([]resource.Resource, awsclient.EnrichmentCap)
		for i := range rows {
			name := tqFunction(i)
			rows[i] = resource.Resource{ID: name, Name: name, Type: "lambda", Fields: map[string]string{
				"arn": "arn:aws:lambda:us-east-1:123456789012:function:" + name, "dlq_target_arn": "",
			}}
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		res, err := awsclient.EnrichLambdaPosture(ctx, c, rows, nil)
		if err != nil {
			t.Errorf("the pass failed: %v", err)
		}
		if len(res.TruncatedIDs) != 0 {
			t.Errorf("%d of %d functions are unchecked: %v", len(res.TruncatedIDs), len(rows), res.TruncatedIDs)
		}
		for _, r := range rows {
			state, fs := res.FieldUpdates[r.ID]["state"], res.Findings[r.ID]
			if state != "Active" || len(fs) != 1 || fs[0].Code != awsclient.CodeLambdaNoDLQ {
				t.Errorf("%s (the first such row): state %q, findings %+v, want Active and %s alone", r.ID, state, fs, awsclient.CodeLambdaNoDLQ)
				break
			}
		}
	})
}

func tqGetResources(ctx context.Context, c *awsclient.ServiceClients) error {
	_, err := c.APIGatewayV1.(awsclient.APIGatewayV1GetResourcesAPI).GetResources(ctx, &apigateway.GetResourcesInput{RestApiId: aws.String("a1b2c3d4e5")})
	return err
}

// API Gateway Developer Guide, "API Gateway quotas for creating, deploying and
// managing an API", which covers REST and HTTP APIs: "Total operations | 10
// requests per second with a burst quota of 40 requests per second" and
// "GetResources | 5 requests every 2 seconds per account".
func TestTquota_RESTAndHTTPAPIReadsShareTheAccountQuota(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		stub := &tqStub{}
		c := tqClients(stub)
		var wg sync.WaitGroup
		call := func(op string, f func() error) {
			wg.Go(func() {
				if err := f(); err != nil {
					t.Errorf("%s: %v", op, err)
				}
			})
		}
		for range 30 {
			call("REST GetRestApis", func() error {
				_, err := c.APIGatewayV1.GetRestApis(t.Context(), &apigateway.GetRestApisInput{})
				return err
			})
			call("HTTP GetApis", func() error {
				_, err := c.APIGatewayV2.GetApis(t.Context(), &apigatewayv2.GetApisInput{})
				return err
			})
		}
		synctest.Wait()
		if n := len(stub.sent(func(s tqSend) bool { return s.at.Equal(start) })); n != 40 {
			t.Errorf("%d of 60 calls left at once, want the documented burst of 40", n)
		}
		for range 12 {
			call("GetResources", func() error { return tqGetResources(t.Context(), c) })
		}
		wg.Wait()

		all, resources := stub.sent(nil), stub.sent(tqOps("GetResources"))
		if len(all) != 72 || len(resources) != 12 {
			t.Fatalf("%d attempts, %d of them GetResources, want 72 and 12", len(all), len(resources))
		}
		tqInsideBucket(t, "API Gateway in total", all, 10, 40)
		for i := 5; i < len(resources); i++ {
			if span := resources[i].at.Sub(resources[i-5].at); span < 2*time.Second-tqSlack {
				t.Errorf("6 GetResources calls left within %v, want at most 5 every 2 s", span)
				break
			}
		}
	})
}

// SES Developer Guide, "SES API sending quotas": "All actions (except for
// SendEmail and SendBulkEmail) are throttled at one request per second". The
// quota is each action's own: a live account accepted 24 calls sent at once to
// three of them.
func TestTquota_EachSESActionHasItsOwnQuota(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stub := &tqStub{answer: func(s tqSend) tqAnswer {
			if s.op == "DescribeActiveReceiptRuleSet" {
				return tqAnswer{status: http.StatusOK, body: `<DescribeActiveReceiptRuleSetResponse xmlns="http://ses.amazonaws.com/doc/2010-12-01/"><DescribeActiveReceiptRuleSetResult></DescribeActiveReceiptRuleSetResult></DescribeActiveReceiptRuleSetResponse>`}
			}
			return tqAnswer{status: http.StatusOK, body: "{}"}
		}}
		c := tqClients(stub)
		start := time.Now()
		calls := map[string]func(i int) error{
			"DescribeActiveReceiptRuleSet": func(int) error {
				_, err := c.SES.DescribeActiveReceiptRuleSet(t.Context(), &ses.DescribeActiveReceiptRuleSetInput{})
				return err
			},
			"GetAccount": func(int) error {
				_, err := c.SESv2.GetAccount(t.Context(), &sesv2.GetAccountInput{})
				return err
			},
			"GetEmailIdentity": func(i int) error { return tqGetIdentity(t.Context(), c, tqIdentity(i)) },
		}
		var wg sync.WaitGroup
		for op, call := range calls {
			for i := range tqBurst + 4 {
				wg.Go(func() {
					if err := call(i); err != nil {
						t.Errorf("%s: %v", op, err)
					}
				})
			}
		}
		wg.Wait()
		for op := range calls {
			sends := stub.sent(tqOps(op))
			if len(sends) != tqBurst+4 {
				t.Fatalf("%s: %d attempts, want %d", op, len(sends), tqBurst+4)
			}
			tqInsideBucket(t, op, sends, 1, tqBurst)
			if last := sends[len(sends)-1].at.Sub(start); last > 4*time.Second+tqSlack {
				t.Errorf("%s: the last call left after %v, want 4 s: the other actions do not delay it", op, last)
			}
		}
	})
}

func tqIdentity(i int) string { return fmt.Sprintf("tenant-%02d.example.com", i) }

func tqGetIdentity(ctx context.Context, c *awsclient.ServiceClients, name string) error {
	_, err := c.SESv2.GetEmailIdentity(ctx, &sesv2.GetEmailIdentityInput{EmailIdentity: aws.String(name)})
	return err
}

// AWS counts requests "per account, per Region" (API Gateway and AWS WAF
// quotas): calls waiting for one Region's quota leave the other's free, and
// each Region has one.
func TestTquota_RegionsHaveSeparateQuotas(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stub := &tqStub{}
		home := tqClients(stub)
		start := time.Now()
		var wg sync.WaitGroup
		fill := func(region string) {
			for i := range 30 {
				wg.Go(func() {
					if err := tqListURLs(t.Context(), home.InRegion(region), tqFunction(i)); err != nil {
						t.Errorf("%s: %v", region, err)
					}
				})
			}
			synctest.Wait()
		}
		for _, region := range []string{"us-east-1", "eu-west-1"} {
			fill(region)
			if first := stub.sent(func(s tqSend) bool { return strings.Contains(s.host, region) }); len(first) == 0 || !first[0].at.Equal(start) {
				t.Errorf("%s: the first call waited, though no call had used its quota", region)
			}
		}
		wg.Wait()
		for _, region := range []string{"us-east-1", "eu-west-1"} {
			sends := stub.sent(func(s tqSend) bool { return strings.Contains(s.host, region) })
			if len(sends) != 30 {
				t.Fatalf("%s: %d attempts, want 30", region, len(sends))
			}
			tqInsideBucket(t, region, sends, 15, tqBurst)
		}
	})
}

// With 100 calls ahead, 10 of them sent, a new call's place at 15 a second is
// more than 6 s away.
func TestTquota_CallWithNoPlaceBeforeItsDeadlineIsRefusedAtOnce(t *testing.T) {
	for _, deadline := range []time.Duration{500 * time.Millisecond, 3 * time.Second} {
		t.Run(deadline.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stub := &tqStub{}
				c := tqClients(stub)
				start := time.Now()
				var wg sync.WaitGroup
				for i := range 100 {
					wg.Go(func() {
						if err := tqListURLs(t.Context(), c, tqFunction(i)); err != nil {
							t.Errorf("a call without a deadline: %v", err)
						}
					})
				}
				synctest.Wait()

				ctx, cancel := context.WithTimeout(t.Context(), deadline)
				defer cancel()
				err := tqListURLs(ctx, c, "refused")
				if waited := time.Since(start); waited != 0 {
					t.Errorf("the refusal took %v, want none", waited)
				}
				if got := awsclient.ErrClass(err); got != awsclient.ClassThrottled {
					t.Errorf("the refusal is classed %q (%v), want %q", got, err, awsclient.ClassThrottled)
				}

				long, cancelLong := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancelLong()
				if err := tqListURLs(long, c, "admitted"); err != nil {
					t.Errorf("a call whose place comes before its deadline: %v", err)
				}
				wg.Wait()
				if n := len(stub.sent(tqPath("refused"))); n != 0 {
					t.Errorf("the refused call was sent %d times", n)
				}
				if got := stub.sent(tqPath("admitted")); len(got) != 1 || got[0].at.Sub(start) > 91*time.Second/15+tqSlack {
					t.Errorf("the next call left at %v, want once, 91/15 s after the start: the refused call holds no place", got)
				}
			})
		})
	}
}

// An operator who leaves a screen cancels every call it had waiting. Each gives
// its place back, so the next call waits for the calls already sent and no other.
func TestTquota_CancelledCallsGiveTheirPlacesBack(t *testing.T) {
	for _, waiting := range []int{1, 10} {
		t.Run(fmt.Sprint(waiting), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stub := &tqStub{}
				c := tqClients(stub)
				start := time.Now()
				for range tqBurst {
					if err := tqListURLs(t.Context(), c, "first"); err != nil {
						t.Fatal(err)
					}
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var wg sync.WaitGroup
				for i := range waiting {
					wg.Go(func() {
						if err := tqListURLs(ctx, c, "left"+fmt.Sprint(i)); !errors.Is(err, context.Canceled) {
							t.Errorf("a cancelled call returned %v, want %v", err, context.Canceled)
						}
					})
				}
				synctest.Wait()
				cancel()
				wg.Wait()
				if waited := time.Since(start); waited != 0 {
					t.Errorf("the cancelled calls returned after %v, want at once", waited)
				}
				if err := tqListURLs(t.Context(), c, "next"); err != nil {
					t.Fatal(err)
				}
				if n := len(stub.sent(tqPath("left"))); n != 0 {
					t.Errorf("%d of %d cancelled calls were sent", n, waiting)
				}
				if got := stub.sent(tqPath("next")); len(got) != 1 || got[0].at.Sub(start) > time.Second/15+tqSlack {
					t.Errorf("the next call left at %v, want once, 1/15 s after the start: the first place after the burst", got)
				}
				tqInsideBucket(t, "the shared Lambda quota", stub.sent(nil), 15, tqBurst)
			})
		})
	}
}
