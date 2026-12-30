package unit_test

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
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
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	cwlogstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	"github.com/aws/aws-sdk-go-v2/service/wafv2"
	"github.com/aws/smithy-go"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// tqR3Clients is a session's client set over a transport of the test's own.
func tqR3Clients(send tqDevRoundTrip) *awsclient.ServiceClients {
	c := awsclient.CreateServiceClients(aws.Config{
		Region:      "us-east-1",
		Credentials: credentials.NewStaticCredentialsProvider("AKIAIOSFODNN7EXAMPLE", "example-secret", ""),
		HTTPClient:  &http.Client{Transport: send},
	})
	identity := session.NewIdentityStore()
	identity.Set("123456789012", nil)
	c.SetIdentityStore(identity)
	return c
}

func tqR3Empty(req *http.Request) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: req}
}

func tqR3Buckets(n int) []resource.Resource {
	rows := make([]resource.Resource, n)
	for i := range rows {
		id := fmt.Sprintf("orders-archive-%02d", i)
		rows[i] = resource.Resource{ID: id, Name: id, Type: "s3", Fields: map[string]string{"name": id, "region": "us-east-1"}}
	}
	return rows
}

func tqR3Enricher(t *testing.T, short string) awsclient.IssueEnricher {
	t.Helper()
	e, ok := awsclient.Wave2EnricherFor(short)
	if !ok {
		t.Fatalf("%s has no Wave 2 enricher", short)
	}
	return e
}

// S3 documents no quota a9s paces, so at most EnrichmentParallelism calls are
// out. Two buckets whose endpoint accepts requests and never answers hold two
// of those places, and the other 48 are read.
func TestTquotaDev_TwoStalledBucketsLeaveTheOthersChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := tqR3Clients(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Host+req.URL.Path, "orders-archive-00") || strings.Contains(req.URL.Host+req.URL.Path, "orders-archive-01") {
				<-req.Context().Done()
				return nil, req.Context().Err()
			}
			time.Sleep(50 * time.Millisecond)
			return tqR3Empty(req), nil
		})
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		rows := tqR3Buckets(50)
		res, _ := tqR3Enricher(t, "s3").Run(ctx, c, rows, nil, false, nil) //nolint:errcheck // two buckets never answer
		for i, r := range rows {
			cut := strings.Contains(res.TruncatedIDs[r.ID], awsclient.CheckDeadline)
			if stalled := i < 2; cut != stalled {
				t.Errorf("%s is marked %q; does its endpoint answer: %v", r.ID, res.TruncatedIDs[r.ID], !stalled)
			}
		}
	})
}

// GetAccount answers for every identity at once, and GetEmailIdentity for one.
// Neither takes the other's answer, so an account read that does not come back
// leaves each identity its DKIM check.
func TestTquotaDev_AStalledAccountReadLeavesTheRowReadsMade(t *testing.T) {
	_, stub, rows := tqSESPass(t)
	synctest.Test(t, func(t *testing.T) {
		c := tqR3Clients(func(req *http.Request) (*http.Response, error) {
			if awsmiddleware.GetOperationName(req.Context()) == "GetAccount" {
				<-req.Context().Done()
				return nil, req.Context().Err()
			}
			return stub.RoundTrip(req)
		})
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		res, _ := tqR3Enricher(t, "ses").Run(ctx, c, rows, nil, false, nil) //nolint:errcheck // the account read never answers
		for _, r := range rows {
			if !tqR2HasCode(res.Findings[r.ID], "ses.dkim-off") {
				t.Errorf("%s has no DKIM verdict", r.ID)
			}
		}
	})
}

// The account's public access block is read once for the session. A background
// pass is waiting for it when the operator opens a bucket: that check has 10 s
// of its own, and ends with them and with its own cause.
func TestTquotaDev_ARowCheckDoesNotOutliveItsTimeInABackgroundRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := tqR3Clients(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Host, "s3-control") {
				<-req.Context().Done()
				return nil, req.Context().Err()
			}
			return tqR3Empty(req), nil
		})
		rows := tqR3Buckets(2)
		pass, cancelPass := context.WithTimeout(t.Context(), time.Minute)
		defer cancelPass()
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			_, _ = tqR3Enricher(t, "s3").Run(pass, c, rows[:1], nil, false, nil) //nolint:errcheck // the setting never answers
		}()
		time.Sleep(time.Second)
		check, cancelCheck := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancelCheck()
		start := time.Now()
		res, err := tqR3Enricher(t, "s3").Run(check, c, rows[1:], nil, true, nil)
		if took := time.Since(start); took != 10*time.Second {
			t.Errorf("the check took %v, want 10s", took)
		}
		if mark := res.TruncatedIDs[rows[1].ID]; mark != awsclient.CheckCap || err == nil {
			t.Errorf("the bucket is marked %q with %v; want it still owed and the cause told", mark, err)
		}
		<-ended
	})
}

type tqR3WAF struct {
	tqDevWAF
	denied func(arn string) bool
}

func (f *tqR3WAF) ListResourcesForWebACL(_ context.Context, in *wafv2.ListResourcesForWebACLInput, _ ...func(*wafv2.Options)) (*wafv2.ListResourcesForWebACLOutput, error) {
	if f.denied(aws.ToString(in.WebACLArn)) {
		return nil, &smithy.OperationError{ServiceID: "WAFV2", OperationName: "ListResourcesForWebACL", Err: &smithy.GenericAPIError{Code: "AccessDeniedException", Message: "not authorized"}}
	}
	return &wafv2.ListResourcesForWebACLOutput{}, nil
}

// Service Authorization Reference, "Actions defined by AWS WAF V2":
// ListResourcesForWebACL has the resource type webacl, which carries the
// condition key aws:ResourceTag/${TagKey}. A denial is that ACL's own.
func TestTquotaDev_ADenialForOneWebACLIsNotTheOthers(t *testing.T) {
	for denied := range 3 {
		var rows []resource.Resource
		for i := range 3 {
			rows = append(rows, tqDevACL(i))
		}
		fake := &tqR3WAF{denied: func(arn string) bool { return arn == rows[denied].ID }}
		res, _ := awsclient.EnrichWAFLogging(t.Context(), &awsclient.ServiceClients{WAFv2: fake}, rows, nil) //nolint:errcheck // the denial
		for i, r := range rows {
			mark, orphan := res.TruncatedIDs[r.ID], tqR2HasCode(res.Findings[r.ID], "waf.orphan")
			if i == denied && (mark != "ListResourcesForWebACL denied" || orphan) || i != denied && (mark != "" || !orphan) {
				t.Errorf("ACL %d denied: ACL %d has mark %q, orphan finding %v", denied, i, mark, orphan)
			}
		}
	}
}

// GetPolicy is denied and ListFunctionUrlConfigs runs out of the check's time.
// The denial will not change; the other is a9s's own, so the row stays at the
// cap beside it, and opening it again asks again.
func TestTquotaDev_ACheckWithADenialAndAnUnfinishedCallIsOwedAgain(t *testing.T) {
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	const check = "GetPolicy and ListFunctionUrlConfigs"
	core := runtime.New(session.New(), catalog.All())
	row := resource.Resource{ID: "orders-worker", Name: "orders-worker", Type: "lambda", Fields: map[string]string{"arn": "arn:aws:lambda:us-east-1:123456789012:function:orders-worker"}}
	core.ObserveRows("lambda", []resource.Resource{row}, &resource.PaginationMeta{}, session.OriginFetch, false)
	synctest.Test(t, func(t *testing.T) {
		core.Session().Clients = tqR3Clients(func(req *http.Request) (*http.Response, error) {
			res := tqR3Empty(req)
			switch awsmiddleware.GetOperationName(req.Context()) {
			case "ListFunctionUrlConfigs":
				<-req.Context().Done()
				return nil, req.Context().Err()
			case "GetPolicy":
				res.StatusCode = http.StatusForbidden
				res.Header.Set("X-Amzn-Errortype", "AccessDeniedException")
			case "GetFunction":
				res.Body = io.NopCloser(strings.NewReader(`{"Configuration":{"State":"Active","LastUpdateStatus":"Successful"}}`))
			}
			return res, nil
		})
		core.Session().EnrichmentTruncatedIDs["lambda"] = map[string]string{row.ID: awsclient.CheckCap}
		open := func() (asked bool, answer messages.RowEnriched) {
			_, tasks := core.BeginDetailOperation("lambda", row, "", false)
			for _, task := range tasks {
				if task.Key.Kind != runtime.KindEnrichRow {
					continue
				}
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				ev, err := core.ExecuteTask(ctx, task)
				cancel()
				msg, ok := ev.(messages.RowEnriched)
				if err != nil || !ok {
					t.Fatalf("row check answered %T, %v", ev, err)
				}
				core.HandleEvent(msg)
				return true, msg
			}
			return false, answer
		}
		asked, first := open()
		if want := "GetPolicy denied, " + awsclient.CheckCap; !asked || first.Check != want {
			t.Fatalf("asked %v; the row is left at %q, marks %v, want %q", asked, first.Check, first.Marks[check], want)
		}
		if asked, _ = open(); !asked {
			t.Error("opening the row again does not run its unfinished check")
		}
	})
}

// tqR3Streams is a log group several functions share: DescribeLogStreams lists
// its streams in another order each time, as events arrive, and a new stream
// starts between two reads. FilterLogEvents answers perCall events of the named
// streams, with a NextToken that holds for the same query only.
type tqR3Streams struct {
	perCall int
	events  map[string][]cwlogstypes.FilteredLogEvent // by stream
	started func(n int) string                        // the stream that starts before listing n
	mu      sync.Mutex
	listed  int
	tokens  map[string]string // the query of each token
}

func (l *tqR3Streams) DescribeLogStreams(_ context.Context, in *cloudwatchlogs.DescribeLogStreamsInput, _ ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DescribeLogStreamsOutput, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.listed++
	if name := l.started(l.listed); name != "" {
		l.events[name] = append(l.events[name], cwlogstypes.FilteredLogEvent{Timestamp: aws.Int64(time.Now().UnixMilli())})
	}
	out := &cloudwatchlogs.DescribeLogStreamsOutput{}
	for name, events := range l.events {
		if strings.HasPrefix(name, aws.ToString(in.LogStreamNamePrefix)) {
			out.LogStreams = append(out.LogStreams, cwlogstypes.LogStream{LogStreamName: aws.String(name), LastEventTimestamp: events[len(events)-1].Timestamp})
		}
	}
	rand.Shuffle(len(out.LogStreams), func(i, j int) { out.LogStreams[i], out.LogStreams[j] = out.LogStreams[j], out.LogStreams[i] })
	return out, nil
}

func (l *tqR3Streams) FilterLogEvents(ctx context.Context, in *cloudwatchlogs.FilterLogEventsInput, _ ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.FilterLogEventsOutput, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(3 * time.Second):
	}
	query := fmt.Sprint(aws.ToInt64(in.StartTime), aws.ToInt64(in.EndTime), slices.Sorted(slices.Values(in.LogStreamNames)))
	skip := 0
	if token := aws.ToString(in.NextToken); token != "" {
		if l.tokens[token] != query {
			return nil, &cwlogstypes.InvalidParameterException{Message: aws.String("The specified nextToken is invalid.")}
		}
		_, _ = fmt.Sscanf(token, "t/%d", &skip) //nolint:errcheck // the test's own token
	}
	var got []cwlogstypes.FilteredLogEvent
	for _, name := range slices.Sorted(slices.Values(in.LogStreamNames)) {
		for _, e := range l.events[name] {
			if at := aws.ToInt64(e.Timestamp); at >= aws.ToInt64(in.StartTime) && at <= aws.ToInt64(in.EndTime) {
				got = append(got, e)
			}
		}
	}
	slices.SortStableFunc(got, func(a, b cwlogstypes.FilteredLogEvent) int { return cmp.Compare(*a.Timestamp, *b.Timestamp) })
	out := &cloudwatchlogs.FilterLogEventsOutput{Events: got[skip:min(len(got), skip+l.perCall)]}
	if end := skip + l.perCall; end < len(got) {
		token := fmt.Sprintf("t/%d/%d", end, len(l.tokens))
		l.tokens[token] = query
		out.NextToken = aws.String(token)
	}
	return out, nil
}

// A batch of invocations that ended in one millisecond, over more streams than
// one call can name, does not fit one read. However the listing of the group's
// streams moves between two loads, each invocation is shown once.
func TestTquotaDev_LoadMoreOverStreamsThatMoveShowsEachInvocationOnce(t *testing.T) {
	const group = "/shared/workers"
	stream := func(i int) string {
		return fmt.Sprintf("%s/orders[$LATEST]%032x", time.Now().UTC().Format("2006/01/02"), i)
	}
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(5 * time.Hour)
		logs := &tqR3Streams{perCall: 10, events: map[string][]cwlogstypes.FilteredLogEvent{}, tokens: map[string]string{}}
		logs.started = func(n int) string {
			if n <= 2 {
				return ""
			}
			return stream(3*n + 1)
		}
		same := time.Now().Add(-time.Minute).UnixMilli()
		want := map[string]int{}
		for i := range 150 {
			id := fmt.Sprintf("11111111-2222-4333-8444-%012d", i)
			want[id] = 1
			logs.events[stream(3*i)] = []cwlogstypes.FilteredLogEvent{{
				EventId: aws.String(id), LogStreamName: aws.String(stream(3 * i)), Timestamp: aws.Int64(same),
				Message: aws.String("REPORT RequestId: " + id + "\tDuration: 12.00 ms\tBilled Duration: 12 ms\tMemory Size: 128 MB\tMax Memory Used: 60 MB\t"),
			}}
		}
		rows := tqLoadAll(t, func(ctx context.Context, token string) (resource.FetchResult, error) {
			return awsclient.FetchLambdaInvocations(ctx, logs, "orders", group, token)
		})
		got := map[string]int{}
		for _, r := range rows {
			got[r.Fields["request_id"]]++
		}
		missing, repeated := 0, 0
		for id := range want {
			switch got[id] {
			case 0:
				missing++
			case 1:
			default:
				repeated++
			}
		}
		if missing+repeated > 0 || len(got) != len(want) {
			t.Errorf("%d invocations never shown, %d shown more than once, %d of %d in all", missing, repeated, len(got), len(want))
		}
	})
}

// tqR3FailingLogs answers one page of a longer log and then fails: at once, or
// only after the reader's deadline.
type tqR3FailingLogs struct {
	event string
	late  bool
	err   error
	calls int
}

func (l *tqR3FailingLogs) FilterLogEvents(ctx context.Context, in *cloudwatchlogs.FilterLogEventsInput, _ ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.FilterLogEventsOutput, error) {
	l.calls++
	if l.calls == 1 {
		return &cloudwatchlogs.FilterLogEventsOutput{
			Events:    []cwlogstypes.FilteredLogEvent{{EventId: aws.String("1"), Timestamp: in.StartTime, Message: aws.String(l.event)}},
			NextToken: aws.String("more"),
		}, nil
	}
	if l.late {
		<-ctx.Done()
	}
	return nil, cmp.Or(l.err, ctx.Err())
}

// A call CloudWatch Logs failed is reported as failed, whether or not the
// read's deadline has passed when its answer is looked at. Only a call the
// deadline itself cut ends the page as "more to load".
func TestTquotaDev_AFailedLogCallIsNotTakenForTheTimeLimit(t *testing.T) {
	refused := &smithy.OperationError{ServiceID: "CloudWatch Logs", OperationName: "FilterLogEvents", Err: &smithy.GenericAPIError{Code: "ServiceUnavailableException", Message: "try again"}}
	const id = "11111111-2222-4333-8444-555555555555"
	for name, read := range map[string]func(context.Context, awsclient.CWLogsFilterLogEventsAPI) (resource.FetchResult, error){
		"invocations": func(ctx context.Context, api awsclient.CWLogsFilterLogEventsAPI) (resource.FetchResult, error) {
			return awsclient.FetchLambdaInvocations(ctx, api, "orders", "/aws/lambda/orders", "")
		},
		"an invocation's log": func(ctx context.Context, api awsclient.CWLogsFilterLogEventsAPI) (resource.FetchResult, error) {
			return awsclient.FetchLambdaInvocationLogs(ctx, api, "/aws/lambda/orders", id, "")
		},
	} {
		for _, tc := range []struct {
			name   string
			err    error
			failed bool
		}{{"the service failed", refused, true}, {"the deadline cut it", nil, false}} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
					defer cancel()
					api := &tqR3FailingLogs{event: "START RequestId: " + id + " Version: $LATEST", late: true, err: tc.err}
					res, err := read(ctx, api)
					if (err != nil) != tc.failed {
						t.Errorf("error %v, want one: %v", err, tc.failed)
					}
					if !tc.failed && (res.Pagination == nil || !res.Pagination.IsTruncated) {
						t.Errorf("pagination %+v, want more to load", res.Pagination)
					}
				})
			})
		}
	}
}

// A sweep is dispatched, and before it starts the list is refreshed: the new
// sweep runs, a second one of the same rows is dispatched, and the first
// starts last. Neither asks AWS anything, and the slot of the type is free
// once the running one has answered, so the next type's sweep goes out.
func TestTquotaDev_ANeedlessSweepAsksNothingAndHoldsNoSlot(t *testing.T) {
	core, stub, rows := tqSESPass(t)
	core.ObserveRows("waf", []resource.Resource{tqDevACL(0)}, &resource.PaginationMeta{}, session.OriginFetch, false)
	synctest.Test(t, func(t *testing.T) {
		sweep := runtime.TaskRequest{Key: runtime.TaskKey{Kind: runtime.TaskKindProbeEnrich, Scope: "ses"}, Payload: runtime.ProbeEnrichPayload{}}
		s := core.Session()
		s.EnrichSweepMembers = map[string]bool{"ses": true}
		s.EnrichQueue, s.EnrichTotal = []string{"waf"}, 2
		before := core.CaptureDispatch()
		core.RefreshListEnrichment("ses")
		now := core.CaptureDispatch()

		answers := make(chan messages.Event, 3)
		run := func(snap runtime.DispatchSnapshot) {
			ev, err := core.ExecuteTaskAt(t.Context(), sweep, snap)
			if err != nil {
				t.Errorf("sweep: %v", err)
			}
			answers <- ev
		}
		go run(now)
		synctest.Wait()
		go run(now)
		go run(before)
		var next []runtime.TaskRequest
		for range 3 {
			if ev := <-answers; ev != nil {
				_, tasks := core.HandleEvent(ev)
				next = append(next, tasks...)
			}
		}
		go run(before)
		if ev := <-answers; ev != nil {
			core.HandleEvent(ev)
		}
		if n := len(stub.sent(tqOps("GetEmailIdentity"))); n != len(rows) {
			t.Errorf("%d calls for %d rows, want one each: a needless sweep asked again", n, len(rows))
		}
		if s.EnrichSweepMembers["ses"] || !slices.ContainsFunc(next, func(r runtime.TaskRequest) bool {
			return r.Key == runtime.TaskKey{Kind: runtime.TaskKindProbeEnrich, Scope: "waf"}
		}) {
			t.Errorf("slots held by %v, dispatched next %v; want ses done and waf sent", s.EnrichSweepMembers, next)
		}
	})
}

// 50 functions need 100 calls of the 15 a second Lambda gives to every read but
// GetFunction and GetPolicy: 6 s after the burst of 10. AWS answers GetFunction
// slowly (300 ms here, the others 150). Were every function's GetFunction to
// go before the other checks, that quota would lie unused meanwhile.
func TestTquotaDev_AnotherQuotaIsNotLeftUnusedWhileTheProofsAreRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stub := tqLambdaService()
		stub.latency = 150 * time.Millisecond
		c := tqR3Clients(func(req *http.Request) (*http.Response, error) {
			if awsmiddleware.GetOperationName(req.Context()) == "GetFunction" {
				time.Sleep(150 * time.Millisecond)
			}
			return stub.RoundTrip(req)
		})
		rows := make([]resource.Resource, awsclient.EnrichmentCap)
		for i := range rows {
			rows[i] = resource.Resource{ID: tqFunction(i), Name: tqFunction(i), Type: "lambda", Fields: map[string]string{"dlq_target_arn": ""}}
		}
		start := time.Now()
		if _, err := awsclient.EnrichLambdaPosture(t.Context(), c, rows, nil); err != nil {
			t.Fatal(err)
		}
		shared := stub.sent(func(s tqSend) bool { return tqSharedLambda[s.op] != nil })
		if len(shared) != 100 {
			t.Fatalf("%d calls in the shared quota, want 100", len(shared))
		}
		// A second more than the quota needs, for the calls that hold a place.
		sent := stub.sent(func(s tqSend) bool {
			return tqSharedLambda[s.op] != nil && s.at.Before(start.Add(7*time.Second))
		})
		if len(sent) != 100 {
			t.Errorf("%d of 100 calls sent in the 6 s their quota needs and one more; the first went after %v", len(sent), shared[0].at.Sub(start))
		}
	})
}
