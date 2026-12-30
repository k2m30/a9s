package unit_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	"github.com/aws/aws-sdk-go-v2/service/wafv2"
	wafv2types "github.com/aws/aws-sdk-go-v2/service/wafv2/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/session"
)

type tqDevRoundTrip func(*http.Request) (*http.Response, error)

func (f tqDevRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// AWS refuses a signature more than 5 minutes old, so a call is signed when
// its place in the quota comes, not when it starts to wait.
func TestTquotaDev_ACallIsSignedAfterItsWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stub := &tqStub{}
		var mu sync.Mutex
		var stale []string
		c := awsclient.CreateServiceClients(aws.Config{
			Region:      "us-east-1",
			Credentials: credentials.NewStaticCredentialsProvider("AKIAIOSFODNN7EXAMPLE", "example-secret", ""),
			HTTPClient: &http.Client{Transport: tqDevRoundTrip(func(r *http.Request) (*http.Response, error) {
				if signed, now := r.Header.Get("X-Amz-Date"), time.Now().UTC().Format("20060102T150405Z"); signed != now {
					mu.Lock()
					stale = append(stale, signed+" sent at "+now)
					mu.Unlock()
				}
				return stub.RoundTrip(r)
			})},
		})
		var wg sync.WaitGroup
		for i := range 400 {
			wg.Go(func() {
				if err := tqGetIdentity(t.Context(), c, tqIdentity(i)); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if len(stale) > 0 {
			t.Errorf("%d of 400 requests were signed before they left, e.g. %s", len(stale), stale[len(stale)-1])
		}
	})
}

// "GetResources 5 requests every 2 seconds" is the narrower of its two quotas.
// Its backlog leaves the account's other places to the other operations.
func TestTquotaDev_AWaitForANarrowQuotaDoesNotHoldTheWideOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stub := &tqStub{}
		c := tqClients(stub)
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		for range 100 {
			wg.Go(func() { _ = tqGetResources(ctx, c) }) //nolint:errcheck // only the queue it makes matters
		}
		synctest.Wait()
		start := time.Now()
		short, stop := context.WithTimeout(t.Context(), time.Second)
		defer stop()
		if _, err := c.APIGatewayV1.GetRestApis(short, &apigateway.GetRestApisInput{}); err != nil {
			t.Errorf("GetRestApis with 39 places free: %v", err)
		}
		if waited := time.Since(start); waited != 0 {
			t.Errorf("GetRestApis waited %v behind GetResources calls that cannot use its place", waited)
		}
		cancel()
		wg.Wait()
	})
}

// Hundreds of calls that come and go at random never leave faster than the
// quota, and none is lost.
func TestTquotaDev_RandomArrivalsAndCancellationsStayInTheBucket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stub := &tqStub{}
		c := tqClients(stub)
		var wg sync.WaitGroup
		for i := range 300 {
			ctx, cancel := t.Context(), context.CancelFunc(func() {})
			if i%3 == 0 {
				ctx, cancel = context.WithTimeout(ctx, time.Duration(i%7+1)*317*time.Millisecond)
			}
			if i%2 == 0 {
				ctx = awsclient.WithBackgroundCheck(ctx)
			}
			wg.Go(func() {
				defer cancel()
				err := tqListURLs(ctx, c, tqFunction(i))
				if err != nil && (i%3 != 0 || awsclient.ErrClass(err) != awsclient.ClassThrottled) {
					t.Errorf("call %d: %v", i, err)
				}
			})
			time.Sleep(time.Duration(i%5) * 11 * time.Millisecond)
		}
		wg.Wait()
		tqInsideBucket(t, "the shared Lambda quota", stub.sent(nil), 15, tqBurst)
	})
}

type tqDevWAF struct {
	awsclient.WAFv2API
	attached wafv2types.ResourceType
	failing  wafv2types.ResourceType
	asked    int
}

func (f *tqDevWAF) ListResourcesForWebACL(_ context.Context, in *wafv2.ListResourcesForWebACLInput, _ ...func(*wafv2.Options)) (*wafv2.ListResourcesForWebACLOutput, error) {
	f.asked++
	switch in.ResourceType {
	case "": // never asked: ResourceType is always named
	case f.failing:
		return nil, &wafv2types.WAFInternalErrorException{}
	case f.attached:
		return &wafv2.ListResourcesForWebACLOutput{ResourceArns: []string{"arn:aws:example:us-east-1:123456789012:resource/web"}}, nil
	}
	return &wafv2.ListResourcesForWebACLOutput{}, nil
}

func (f *tqDevWAF) GetLoggingConfiguration(context.Context, *wafv2.GetLoggingConfigurationInput, ...func(*wafv2.Options)) (*wafv2.GetLoggingConfigurationOutput, error) {
	return &wafv2.GetLoggingConfigurationOutput{LoggingConfiguration: &wafv2types.LoggingConfiguration{}}, nil
}

func tqDevACL(i int) resource.Resource {
	arn := fmt.Sprintf("arn:aws:wafv2:us-east-1:123456789012:regional/webacl/web-%02d/a1b2c3d4", i)
	return resource.Resource{ID: arn, Name: arn, Type: "waf", Fields: map[string]string{"arn": arn, "scope": "REGIONAL"}}
}

// ListResourcesForWebACL answers one resource type per call, once a second.
// One resource of any type is an association, so the reads stop at it. A type
// that failed leaves the answer unknown, and the reads stop there too.
func TestTquotaDev_WAFOrphanCheckStopsAtTheFirstAssociation(t *testing.T) {
	alb, api, cognito := wafv2types.ResourceTypeApplicationLoadBalancer, wafv2types.ResourceTypeApiGateway, wafv2types.ResourceTypeCognitioUserPool
	for _, tc := range []struct {
		name              string
		attached, failing wafv2types.ResourceType
		asked             int
		orphan, marked    bool
	}{
		{"an ALB", alb, "", 1, false, false},
		{"an ALB, a later type fails", alb, cognito, 1, false, false},
		{"a user pool, an earlier type fails", cognito, api, 2, false, true},
		{"no association, one type fails", "", api, 2, false, true},
		{"no association", "", "", 8, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &tqDevWAF{attached: tc.attached, failing: tc.failing}
			acl := tqDevACL(0)
			res, err := awsclient.EnrichWAFLogging(t.Context(), &awsclient.ServiceClients{WAFv2: fake}, []resource.Resource{acl}, nil)
			if (err != nil) != tc.marked {
				t.Errorf("error %v, want one: %v", err, tc.marked)
			}
			if fake.asked != tc.asked {
				t.Errorf("%d types asked, want %d", fake.asked, tc.asked)
			}
			if got := tqR2HasCode(res.Findings[acl.ID], "waf.orphan"); got != tc.orphan {
				t.Errorf("findings %+v, want waf.orphan: %v", res.Findings[acl.ID], tc.orphan)
			}
			if mark, got := res.TruncatedIDs[acl.ID]; got != tc.marked {
				t.Errorf("mark %q, want one: %v", mark, tc.marked)
			}
		})
	}
}

// 50 web ACLs with no association need 350 calls at one a second. The pass
// answers what fits, and says of the others that it ran out of time: AWS
// refused nothing.
func TestTquotaDev_WAFRowsPastTheDeadlineSayTimeLimit(t *testing.T) {
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	stub := &tqStub{answer: func(s tqSend) tqAnswer {
		if s.op == "GetLoggingConfiguration" {
			return tqAnswer{status: http.StatusOK, body: `{"LoggingConfiguration":{"ResourceArn":"arn:aws:wafv2:us-east-1:123456789012:regional/webacl/web/a1b2c3d4","LogDestinationConfigs":["arn:aws:s3:::aws-waf-logs-example"]}}`}
		}
		return tqAnswer{status: http.StatusOK, body: `{"ResourceArns":[]}`}
	}}
	core := runtime.New(session.New(), catalog.All())
	core.Session().Clients = tqClients(stub)
	var rows []resource.Resource
	for i := range awsclient.EnrichmentCap {
		rows = append(rows, tqDevACL(i))
	}
	core.ObserveRows("waf", rows, &resource.PaginationMeta{}, session.OriginFetch, false)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		r := core.ProbeEnrichment(t.Context(), core.Session().Clients, "waf")
		if took := time.Since(start); took > runtime.EnrichmentPassTimeout {
			t.Errorf("the pass took %v", took)
		}
		orphans := 0
		for _, row := range rows {
			mark, marked := r.TruncatedIDs[row.ID]
			orphan := tqR2HasCode(r.Findings[row.ID], "waf.orphan")
			switch {
			case marked && mark != awsclient.CheckDeadline:
				t.Errorf("%s is marked %q, want %q", row.ID, mark, awsclient.CheckDeadline)
			case marked == orphan:
				t.Errorf("%s: marked %v and orphan %v, want one of them", row.ID, marked, orphan)
			case orphan:
				orphans++
			}
		}
		if orphans == 0 || orphans == len(rows) {
			t.Errorf("%d of %d rows answered, want some", orphans, len(rows))
		}
		t.Logf("%d rows answered; the pass's error: %v", orphans, r.Err)
		tqInsideBucket(t, "ListResourcesForWebACL", stub.sent(tqOps("ListResourcesForWebACL")), 1, tqBurst)
	})
}

// One limiter per Region however a set is reached: a set built from another
// Region's adds none of its own to the first one's.
func TestTquotaDev_ARegionReachedTwiceKeepsOneQuotaAndUsesItInFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stub := &tqStub{}
		home := tqClients(stub)
		start := time.Now()
		var wg sync.WaitGroup
		for i := range 40 {
			wg.Go(func() {
				via := home.InRegion([]string{"us-east-1", "eu-west-1"}[i%2])
				if err := tqListURLs(t.Context(), via.InRegion("ap-south-1"), tqFunction(i)); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		sends := stub.sent(func(s tqSend) bool { return strings.Contains(s.host, "ap-south-1") })
		if len(sends) != 40 {
			t.Fatalf("%d sends, want 40", len(sends))
		}
		tqInsideBucket(t, "ap-south-1", sends, 15, tqBurst)
		if last := sends[39].at.Sub(start); last > 2*time.Second+tqSlack {
			t.Errorf("the last of 40 calls left after %v, want 2s", last)
		}
	})
}

// A session with no Region could be in the smallest one.
func TestTquotaDev_AQuotaOfNoRegionIsTheSmallest(t *testing.T) {
	want := map[string]awsclient.RegionQuota{
		"CloudWatch Logs FilterLogEvents": {PerSecond: 5, Burst: tqBurst},
		"CloudWatch Logs GetLogEvents":    {PerSecond: 10, Burst: tqBurst},
		"Step Functions ListExecutions":   {PerSecond: 2, Burst: 100},
		"SNS attribute reads":             {PerSecond: 30, Burst: tqBurst},
	}
	for _, q := range awsclient.RequestQuotas() {
		if w, ok := want[q.Name]; ok {
			delete(want, q.Name)
			if got := q.In(""); got.PerSecond != w.PerSecond || got.Burst != w.Burst {
				t.Errorf("%s: %v/s, burst %d, want %+v", q.Name, got.PerSecond, got.Burst, w)
			}
		}
	}
	if len(want) > 0 {
		t.Errorf("no such quotas: %v", want)
	}
}
