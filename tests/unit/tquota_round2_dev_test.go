package unit_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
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
	"github.com/aws/aws-sdk-go-v2/credentials"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/kinesis"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/aws/aws-sdk-go-v2/service/sns"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// The rates a Region documents for itself: CloudWatch Logs "FilterLogEvents |
// us-east-1: 25 per second ... eu-central-1: 5 per second ... Each of the other
// supported Regions: 10", "GetLogEvents | ... eu-west-1: 10 ... eu-west-3: 30
// ... Each of the other supported Regions: 25"; Step Functions "ListExecutions
// | us-east-1, us-west-2, eu-west-1: bucket 200, refill 5; others 100 and 2";
// SNS attribute reads 3,000 in us-east-1, 900 in eu-west-1, 150 in
// eu-central-1, 30 in the smallest group. Kinesis API reference,
// ListTagsForStream: "This operation has a limit of five transactions per
// second per account."
func TestTquotaDev_AQuotaHasItsRegionsValue(t *testing.T) {
	filter := func(ctx context.Context, c *awsclient.ServiceClients) error {
		_, err := c.CloudWatchLogs.FilterLogEvents(ctx, &cloudwatchlogs.FilterLogEventsInput{LogGroupName: aws.String("g")})
		return err
	}
	get := func(ctx context.Context, c *awsclient.ServiceClients) error {
		_, err := c.CloudWatchLogs.(*cloudwatchlogs.Client).GetLogEvents(ctx, &cloudwatchlogs.GetLogEventsInput{LogStreamName: aws.String("s")})
		return err
	}
	executions := func(ctx context.Context, c *awsclient.ServiceClients) error {
		_, err := c.SFN.(awsclient.SFNListExecutionsAPI).ListExecutions(ctx, &sfn.ListExecutionsInput{StateMachineArn: aws.String("arn:aws:states:us-east-1:123456789012:stateMachine:orders")})
		return err
	}
	topic := func(ctx context.Context, c *awsclient.ServiceClients) error {
		_, err := c.SNS.(awsclient.SNSGetSubscriptionAttributesAPI).GetSubscriptionAttributes(ctx, &sns.GetSubscriptionAttributesInput{SubscriptionArn: aws.String("arn:aws:sns:us-east-1:123456789012:orders:1")})
		return err
	}
	tags := func(ctx context.Context, c *awsclient.ServiceClients) error {
		_, err := c.Kinesis.(*kinesis.Client).ListTagsForStream(ctx, &kinesis.ListTagsForStreamInput{StreamName: aws.String("s")})
		return err
	}
	for _, tc := range []struct {
		op, region string
		call       func(context.Context, *awsclient.ServiceClients) error
		perSecond  float64
		burst      int
	}{
		{"FilterLogEvents", "us-east-1", filter, 25, tqBurst},
		{"FilterLogEvents", "eu-central-1", filter, 5, tqBurst},
		{"FilterLogEvents", "eu-west-2", filter, 10, tqBurst},
		{"GetLogEvents", "us-east-1", get, 25, tqBurst},
		{"GetLogEvents", "eu-west-1", get, 10, tqBurst},
		{"GetLogEvents", "eu-west-3", get, 30, tqBurst},
		{"ListExecutions", "us-east-1", executions, 5, 200},
		{"ListExecutions", "eu-central-1", executions, 2, 100},
		{"GetSubscriptionAttributes", "us-east-1", topic, 3000, tqBurst},
		{"GetSubscriptionAttributes", "eu-west-1", topic, 900, tqBurst},
		{"GetSubscriptionAttributes", "eu-central-1", topic, 150, tqBurst},
		{"GetSubscriptionAttributes", "eu-north-1", topic, 30, tqBurst},
		{"ListTagsForStream", "us-east-1", tags, 5, tqBurst},
	} {
		t.Run(tc.op+" "+tc.region, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stub := &tqStub{answer: func(tqSend) tqAnswer {
					return tqAnswer{status: http.StatusForbidden, errType: "AccessDeniedException"}
				}}
				c, start := tqClients(stub).InRegion(tc.region), time.Now()
				const waiting = 20
				var wg sync.WaitGroup
				for range tc.burst + waiting {
					wg.Go(func() { _ = tc.call(t.Context(), c) }) //nolint:errcheck // only the send times matter
				}
				wg.Wait()
				sends := stub.sent(tqOps(tc.op))
				if len(sends) != tc.burst+waiting {
					t.Fatalf("%d attempts, want %d", len(sends), tc.burst+waiting)
				}
				tqInsideBucket(t, tc.op, sends, tc.perSecond, tc.burst)
				want := time.Duration(waiting / tc.perSecond * float64(time.Second))
				if last := sends[len(sends)-1].at.Sub(start); last > want+tqSlack {
					t.Errorf("the last call left after %v, want %v at %v/s", last, want, tc.perSecond)
				}
			})
		})
	}
}

type tqR2Distributions struct {
	awsclient.CloudFrontAPI
	pages int // pages before the last; negative for no last page
	last  []string
	asked int
}

func (f *tqR2Distributions) ListDistributionsByWebACLId(context.Context, *cloudfront.ListDistributionsByWebACLIdInput, ...func(*cloudfront.Options)) (*cloudfront.ListDistributionsByWebACLIdOutput, error) {
	f.asked++
	list := &cftypes.DistributionList{}
	if f.pages < 0 || f.asked <= f.pages {
		list.NextMarker = aws.String(fmt.Sprint("m", f.asked))
	} else {
		for _, id := range f.last {
			list.Items = append(list.Items, cftypes.DistributionSummary{Id: aws.String(id)})
		}
	}
	return &cloudfront.ListDistributionsByWebACLIdOutput{DistributionList: list}, nil
}

// A CLOUDFRONT ACL whose distribution list stopped at the page cap with none
// found may have one on a page nobody read.
func TestTquotaDev_CloudFrontACLPastThePageCapIsNotCalledUnassociated(t *testing.T) {
	for _, tc := range []struct {
		name         string
		cf           *tqR2Distributions
		orphan, mark bool
	}{
		{"stopped at the cap", &tqR2Distributions{pages: -1}, false, true},
		{"read to the end, none", &tqR2Distributions{pages: 1}, true, false},
		{"one on the last page", &tqR2Distributions{pages: 1, last: []string{"E1EXAMPLE"}}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			acl := tqDevACL(0)
			acl.Fields["scope"] = "CLOUDFRONT"
			res, err := awsclient.EnrichWAFLogging(t.Context(), &awsclient.ServiceClients{WAFv2: &tqDevWAF{}, CloudFront: tc.cf}, []resource.Resource{acl}, nil)
			if err != nil {
				t.Errorf("error %v: the cap is a9s's own bound", err)
			}
			if got := tqR2HasCode(res.Findings[acl.ID], "waf.orphan"); got != tc.orphan {
				t.Errorf("waf.orphan raised: %v, want %v", got, tc.orphan)
			}
			if mark := res.TruncatedIDs[acl.ID]; (mark == awsclient.CheckPageCap) != tc.mark {
				t.Errorf("mark %q, want %q: %v", mark, awsclient.CheckPageCap, tc.mark)
			}
		})
	}
}

func tqR2HasCode(fs []domain.Finding, code domain.FindingCode) bool {
	return slices.ContainsFunc(fs, func(f domain.Finding) bool { return f.Code == code })
}

// A role without wafv2:ListResourcesForWebACL is refused for every ACL. The
// first refusal leaves an ACL's answer unknown, so the pass asks once for each
// and tells the operator the denial on every row, well inside its time.
func TestTquotaDev_DeniedWAFAssociationsNameTheDenialOnEveryRow(t *testing.T) {
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	stub := &tqStub{latency: 50 * time.Millisecond, answer: func(s tqSend) tqAnswer {
		if s.op == "ListResourcesForWebACL" {
			return tqAnswer{status: http.StatusBadRequest, errType: "AccessDeniedException", body: `{"message":"User: arn:aws:sts::123456789012:assumed-role/viewer/ops is not authorized to perform: wafv2:ListResourcesForWebACL"}`}
		}
		return tqAnswer{status: http.StatusOK, body: `{"LoggingConfiguration":{"ResourceArn":"arn:aws:wafv2:us-east-1:123456789012:regional/webacl/web/a1b2c3d4","LogDestinationConfigs":["arn:aws:s3:::aws-waf-logs-example"]}}`}
	}}
	core := runtime.New(session.New(), catalog.All())
	core.Session().Clients = tqClients(stub)
	var rows []resource.Resource
	for i := range 15 {
		rows = append(rows, tqDevACL(i))
	}
	core.ObserveRows("waf", rows, &resource.PaginationMeta{}, session.OriginFetch, false)
	synctest.Test(t, func(t *testing.T) {
		r := core.ProbeEnrichment(t.Context(), core.Session().Clients, "waf")
		for _, row := range rows {
			if mark := r.TruncatedIDs[row.ID]; !strings.Contains(mark, "ListResourcesForWebACL denied") {
				t.Errorf("%s is marked %q, want the denied action", row.ID, mark)
			}
		}
		if n := len(stub.sent(tqOps("ListResourcesForWebACL"))); n != len(rows) {
			t.Errorf("%d calls, want one for each of the %d ACLs", n, len(rows))
		}
	})
}

// Ctrl+R on a list starts its background pass again. The first pass's answer
// is thrown away, so its calls leave the quota to the second.
func TestTquotaDev_RefreshTakesTheQuotaBackFromTheOldPass(t *testing.T) {
	core, stub, rows := tqSESPass(t)
	synctest.Test(t, func(t *testing.T) {
		tqDrain(t, core.Session().Clients)
		sweep := func(ids []string) messages.EnrichmentChecked {
			ev, err := core.ExecuteTask(t.Context(), runtime.TaskRequest{
				Key: runtime.TaskKey{Kind: runtime.TaskKindProbeEnrich, Scope: "ses"}, Payload: runtime.ProbeEnrichPayload{Rows: ids},
			})
			msg, ok := ev.(messages.EnrichmentChecked)
			if err != nil || !ok {
				t.Errorf("sweep answered %T, %v", ev, err)
			}
			return msg
		}
		var wg sync.WaitGroup
		wg.Go(func() { sweep(nil) })
		time.Sleep(5500 * time.Millisecond)
		core.RefreshListEnrichment("ses")
		refreshed := time.Now()
		var second messages.EnrichmentChecked
		wg.Go(func() { second = sweep(nil) })
		wg.Wait()
		if second.Err != nil || len(second.TruncatedIDs) != 0 || len(second.Findings) != len(rows) {
			t.Errorf("the pass after the refresh answered %d of %d rows and left %d unread: %v", len(second.Findings), len(rows), len(second.TruncatedIDs), second.Err)
		}
		if n := len(stub.sent(func(s tqSend) bool { return s.op == "GetEmailIdentity" && s.at.After(refreshed) })); n > len(rows)+1 {
			t.Errorf("%d calls after the refresh for %d rows: the old pass kept sending", n, len(rows))
		}
	})
}

// Load More hands the pass the new page's rows alone; the pass over the
// earlier rows is still wanted.
func TestTquotaDev_AnAppendedPagesPassLeavesTheRunningOneAlone(t *testing.T) {
	core, _, rows := tqSESPass(t)
	synctest.Test(t, func(t *testing.T) {
		sweep := func(ids []string) (messages.EnrichmentChecked, error) {
			ev, err := core.ExecuteTask(t.Context(), runtime.TaskRequest{
				Key: runtime.TaskKey{Kind: runtime.TaskKindProbeEnrich, Scope: "ses"}, Payload: runtime.ProbeEnrichPayload{Rows: ids},
			})
			msg, _ := ev.(messages.EnrichmentChecked)
			return msg, err
		}
		var wg sync.WaitGroup
		var whole messages.EnrichmentChecked
		wg.Go(func() { whole, _ = sweep(nil) }) //nolint:errcheck // the message carries the failure
		time.Sleep(5500 * time.Millisecond)
		if page, err := sweep([]string{rows[0].ID, rows[1].ID}); err != nil || len(page.Findings) != 2 {
			t.Errorf("the page's pass answered %d of 2 rows: %v %v", len(page.Findings), page.Err, err)
		}
		wg.Wait()
		if whole.Err != nil || len(whole.Findings) != len(rows) {
			t.Errorf("the running pass answered %d of %d rows: %v", len(whole.Findings), len(rows), whole.Err)
		}
	})
}

// A row check a9s had no quota place for asked AWS nothing. The row stays at
// the inspection cap, so opening it again asks again.
func TestTquotaDev_ARefusedRowCheckCanBeAskedAgain(t *testing.T) {
	core, _, rows := tqSESPass(t)
	synctest.Test(t, func(t *testing.T) {
		c, row := core.Session().Clients, rows[0]
		check := func() messages.RowEnriched {
			ev, err := core.ExecuteTask(t.Context(), runtime.TaskRequest{
				Key: runtime.TaskKey{Kind: runtime.KindEnrichRow, Scope: "ses/" + row.ID},
				Payload: runtime.EnrichRowPayload{
					Op:      runtime.DetailOperation{ResourceType: "ses", Resource: row, Clients: c},
					Gen:     core.Session().EnrichmentGen,
					TypeGen: core.EnrichmentTypeGen("ses"),
					Marks:   map[string][]string{"GetEmailIdentity": {awsclient.CheckCap}},
				},
			})
			msg, ok := ev.(messages.RowEnriched)
			if err != nil || !ok {
				t.Fatalf("row check answered %T, %v", ev, err)
			}
			return msg
		}
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		for i := range 30 {
			wg.Go(func() { _ = tqGetIdentity(ctx, c, tqIdentity(i)) }) //nolint:errcheck // only the queue it makes matters
		}
		synctest.Wait()
		refused := check()
		if refused.Check != awsclient.CheckCap || !slices.Equal(refused.Marks["GetEmailIdentity"], []string{awsclient.CheckCap}) {
			t.Errorf("the refused check left the row at %q, marks %v, want %q", refused.Check, refused.Marks, awsclient.CheckCap)
		}
		if refused.Err == nil {
			t.Error("the operator is not told why the check did not run")
		}
		cancel()
		wg.Wait()
		if again := check(); again.Uninspected || !tqR2HasCode(again.Findings[row.ID], "ses.dkim-off") {
			t.Errorf("asked again: findings %v, left at %q, %v", again.Findings, again.Check, again.Err)
		}
	})
}

// An endpoint that accepts a detail read and never answers holds the read for
// 10 s, whichever host runs the task.
func TestTquotaDev_AStalledDetailReadEndsAfterTenSeconds(t *testing.T) {
	i := slices.IndexFunc(catalog.All(), func(td catalog.ResourceTypeDef) bool { return td.ShortName == "cfn" })
	if i < 0 || resource.GetDetailEnricher("cfn") == nil {
		t.Fatal("cfn has no detail enricher")
	}
	core := runtime.New(session.New(), catalog.All())
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		c := tqClients(&tqStub{latency: 2 * time.Hour})
		start := time.Now()
		ev, err := core.ExecuteTask(ctx, runtime.TaskRequest{
			Key: runtime.TaskKey{Kind: runtime.KindEnrichDetail, Scope: "cfn/orders"},
			Payload: runtime.EnrichDetailPayload{
				Op:        runtime.DetailOperation{ResourceType: "cfn", Clients: c, Resource: resource.Resource{ID: "orders", Name: "orders", Type: "cfn", RawStruct: cfntypes.Stack{StackName: aws.String("orders")}}},
				DetailCtx: &awsclient.DetailEnrichmentCtx{Clients: c, DetailDocs: core.Session().DetailDocCache},
			},
		})
		if took := time.Since(start); took != 10*time.Second {
			t.Errorf("the read took %v (%T, %v), want 10s", took, ev, err)
		}
	})
}

// tqLogs answers FilterLogEvents as CloudWatch Logs does: events of the window
// oldest first, and a NextToken that holds for the same query only. One call
// returns at most perCall events and searches at most search of the window.
type tqLogs struct {
	latency func() time.Duration
	perCall int
	search  time.Duration
	events  map[string][]tqLogEvent // by group, oldest first

	mu     sync.Mutex
	tokens map[string]tqLogToken
	calls  int
}

type tqLogEvent struct {
	EventID   string `json:"eventId"`
	Stream    string `json:"logStreamName"`
	Message   string `json:"message"`
	Timestamp int64  `json:"timestamp"`
}

type tqLogToken struct {
	query string
	from  int64
	skip  int
}

func (l *tqLogs) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	var in struct {
		LogGroupName, FilterPattern, NextToken string
		StartTime                              int64
		EndTime                                *int64
	}
	if err = json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-time.After(l.latency()):
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls++
	end := time.Now().UnixMilli()
	if in.EndTime != nil {
		end = *in.EndTime
	}
	query := in.LogGroupName + in.FilterPattern
	if in.EndTime != nil {
		query += fmt.Sprint(in.StartTime, end)
	}
	at := tqLogToken{query: query, from: in.StartTime}
	status, body := http.StatusOK, map[string]any{}
	if in.NextToken != "" {
		var ok bool
		if at, ok = l.tokens[in.NextToken]; !ok || at.query != query {
			status, body = http.StatusBadRequest, map[string]any{"__type": "InvalidParameterException", "message": "The specified nextToken is invalid."}
		}
	}
	if status == http.StatusOK {
		to := min(end, at.from+l.search.Milliseconds()-1)
		var got []tqLogEvent
		next := &tqLogToken{query: query, from: to + 1}
		skip := at.skip
		for _, e := range l.events[in.LogGroupName] {
			if e.Timestamp < at.from || e.Timestamp > to || !strings.Contains(e.Message, strings.Trim(in.FilterPattern, `"`)) {
				continue
			}
			if e.Timestamp == at.from && skip > 0 {
				skip--
				continue
			}
			if len(got) == l.perCall {
				next.from = e.Timestamp
				for _, g := range got {
					if g.Timestamp == e.Timestamp {
						next.skip++
					}
				}
				if e.Timestamp == at.from {
					next.skip += at.skip
				}
				break
			}
			got = append(got, e)
		}
		body["events"] = got
		if next.from <= end {
			token := fmt.Sprintf("t/%d", len(l.tokens))
			l.tokens[token] = *next
			body["nextToken"] = token
		}
	}
	out, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return &http.Response{
		StatusCode: status, Header: http.Header{"Content-Type": {"application/x-amz-json-1.1"}},
		Body: io.NopCloser(bytes.NewReader(out)), ContentLength: int64(len(out)), Request: req,
	}, nil
}

type tqTaskDef []string // the log group of each container

func (d tqTaskDef) DescribeTaskDefinition(context.Context, *ecs.DescribeTaskDefinitionInput, ...func(*ecs.Options)) (*ecs.DescribeTaskDefinitionOutput, error) {
	td := &ecstypes.TaskDefinition{}
	for i, group := range d {
		td.ContainerDefinitions = append(td.ContainerDefinitions, ecstypes.ContainerDefinition{
			Name:             aws.String(fmt.Sprint("c", i)),
			LogConfiguration: &ecstypes.LogConfiguration{LogDriver: ecstypes.LogDriverAwslogs, Options: map[string]string{"awslogs-group": group}},
		})
	}
	return &ecs.DescribeTaskDefinitionOutput{TaskDefinition: td}, nil
}

func tqLogClients(l *tqLogs, region string) *awsclient.ServiceClients {
	l.tokens = map[string]tqLogToken{}
	return awsclient.CreateServiceClients(aws.Config{
		Region:      region,
		Credentials: credentials.NewStaticCredentialsProvider("AKIAIOSFODNN7EXAMPLE", "example-secret", ""),
		HTTPClient:  &http.Client{Transport: l},
	})
}

// tqLoadAll presses Load More to the end, each load under the 30 s a list read
// has, and returns the rows in the order the pages came.
func tqLoadAll(t *testing.T, load func(ctx context.Context, token string) (resource.FetchResult, error)) (rows []resource.Resource) {
	t.Helper()
	token := ""
	for page := 0; ; page++ {
		if page == 400 {
			t.Fatalf("400 loads and the end not reached, at %q with %d rows", token, len(rows))
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		res, err := load(ctx, token)
		cancel()
		if err != nil {
			t.Fatalf("load %d from %q: %v", page, token, err)
		}
		rows = append(rows, res.Resources...)
		if res.Pagination == nil || !res.Pagination.IsTruncated {
			return rows
		}
		if res.Pagination.NextToken == token {
			t.Fatalf("load %d stopped where it started, at %q", page, token)
		}
		token = res.Pagination.NextToken
	}
}

// A service that logs to several large, quiet groups needs more calls than its
// Region's quota has places for in one read (eu-central-1: 5 a second). Each
// load shows what it read; Load More reaches every line once, newest first.
func TestTquotaDev_ServiceLogsPastTheQuotaLoadInParts(t *testing.T) {
	for seed := range uint64(12) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rng := rand.New(rand.NewPCG(seed, 5))
				now := time.Now().UnixMilli()
				lag := time.Duration(rng.IntN(300)+20) * time.Millisecond
				l := &tqLogs{latency: func() time.Duration { return lag }, perCall: 1 + rng.IntN(40), events: map[string][]tqLogEvent{}}
				var groups []string
				var want []string
				shared := now - rng.Int64N(10*24*3600_000)
				for g := range 1 + rng.IntN(4) {
					group := fmt.Sprint("/ecs/orders-", g)
					groups = append(groups, group)
					for i := range rng.IntN(500) {
						e := tqLogEvent{EventID: fmt.Sprintf("%d-%03d", g, i), Stream: "s", Message: "line", Timestamp: now - rng.Int64N(20*24*3600_000)}
						if rng.IntN(3) == 0 {
							e.Timestamp = shared
						}
						l.events[group] = append(l.events[group], e)
						want = append(want, e.EventID)
					}
					slices.SortStableFunc(l.events[group], func(a, b tqLogEvent) int { return cmp.Compare(a.Timestamp, b.Timestamp) })
				}
				// The window has no lower edge; the epoch is as far as it goes.
				l.search = time.Duration(now) * time.Millisecond / 180
				c := tqLogClients(l, "eu-central-1")
				rows := tqLoadAll(t, func(ctx context.Context, token string) (resource.FetchResult, error) {
					return awsclient.FetchEcsSvcLogs(ctx, tqTaskDef(groups), c.CloudWatchLogs, "prod", "orders", "orders:1", token)
				})
				tqWantRows(t, rows, want)
				for i := 1; i < len(rows); i++ {
					if rows[i].Fields["timestamp"] > rows[i-1].Fields["timestamp"] {
						t.Fatalf("row %d (%s) is newer than the one above it (%s)", i, rows[i].Fields["timestamp"], rows[i-1].Fields["timestamp"])
					}
				}
			})
		})
	}
}

func tqWantRows(t *testing.T, rows []resource.Resource, want []string) {
	t.Helper()
	seen := map[string]int{}
	for _, r := range rows {
		seen[r.ID]++
	}
	lost, twice := 0, 0
	for _, id := range want {
		switch n := seen[id]; {
		case n == 0:
			lost++
		case n > 1:
			twice++
		}
	}
	if lost > 0 || twice > 0 || len(rows) != len(want) {
		t.Errorf("%d rows for %d lines: %d lost, %d shown twice", len(rows), len(want), lost, twice)
	}
}

// The newest lines are on the first load however slow the older ones are to
// search, for every group of the service.
func TestTquotaDev_FirstLoadShowsTheNewestLinesOfEveryGroup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now().UnixMilli()
		l := &tqLogs{latency: func() time.Duration { return 300 * time.Millisecond }, perCall: 100, search: 40 * time.Minute, events: map[string][]tqLogEvent{}}
		var groups, want []string
		for g := range 3 {
			group := fmt.Sprint("/ecs/orders-", g)
			groups = append(groups, group)
			l.events[group] = []tqLogEvent{{EventID: group, Message: "line", Timestamp: now - int64(g+1)*60_000}}
			want = append(want, group)
		}
		c := tqLogClients(l, "eu-central-1")
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		res, err := awsclient.FetchEcsSvcLogs(ctx, tqTaskDef(groups), c.CloudWatchLogs, "prod", "orders", "orders:1", "")
		if err != nil {
			t.Fatalf("first load: %v", err)
		}
		tqWantRows(t, res.Resources, want)
		if res.Pagination == nil || !res.Pagination.IsTruncated || res.Pagination.NextToken == "" {
			t.Errorf("pagination %+v, want Load More: most of the window is unread", res.Pagination)
		}
	})
}

// With no page answered there is nothing to show, so the cause is.
func TestTquotaDev_LogReadRefusedAtItsFirstCallIsAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		l := &tqLogs{latency: func() time.Duration { return 0 }, perCall: 100, search: time.Hour}
		c := tqLogClients(l, "eu-central-1")
		ctx, stop := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		for range 300 {
			wg.Go(func() {
				_, _ = c.CloudWatchLogs.FilterLogEvents(ctx, &cloudwatchlogs.FilterLogEventsInput{LogGroupName: aws.String("g")}) //nolint:errcheck // only the queue it makes matters
			})
		}
		synctest.Wait()
		child := resource.GetPaginatedChildFetcher("lambda_invocation_logs")
		parent := map[string]string{"log_group": "g", "request_id": "r-1"}
		stream := map[string]string{"log_group": "g", "request_id": "r-1", "log_stream": "s", "report_ms": fmt.Sprint(now.UnixMilli())}
		for name, read := range map[string]func(context.Context) (resource.FetchResult, error){
			"service logs": func(ctx context.Context) (resource.FetchResult, error) {
				return awsclient.FetchEcsSvcLogs(ctx, tqTaskDef{"g", "h"}, c.CloudWatchLogs, "prod", "orders", "orders:1", "")
			},
			"invocation log by request": func(ctx context.Context) (resource.FetchResult, error) { return child(ctx, c, parent, "") },
			"invocation log by stream":  func(ctx context.Context) (resource.FetchResult, error) { return child(ctx, c, stream, "") },
		} {
			short, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			res, err := read(short)
			cancel()
			if awsclient.ErrClass(err) != awsclient.ClassThrottled || errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s: %d rows and error %v, want the quota refusal", name, len(res.Resources), err)
			}
		}
		stop()
		wg.Wait()
	})
}

// An invocation's log is read in two steps, its START line and then its lines.
// Whichever step the quota ends, Load More goes on from there, and no line of
// the invocation before it in the same stream gets in.
func TestTquotaDev_InvocationLogPastTheQuotaLoadsInParts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		search   time.Duration
		perCall  int
		byStream bool
	}{
		{"the START is hard to find", 3 * time.Second, 100, true},
		{"the lines are many", time.Hour, 1, true},
		{"by request, hard to find", 5 * time.Minute, 100, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				report := time.Now().Add(-time.Minute).UnixMilli()
				l := &tqLogs{latency: func() time.Duration { return 50 * time.Millisecond }, perCall: tc.perCall, search: tc.search}
				var lines []tqLogEvent
				start := report - 60_000
				add := func(at int64, id, msg string) string {
					lines = append(lines, tqLogEvent{EventID: id, Stream: "s", Message: msg, Timestamp: at})
					return id
				}
				for i := range 90 {
					add(start, fmt.Sprint("before-", i), "line of r-0")
				}
				want := []string{add(start, "start", "START RequestId: r-1 Version: 3")}
				for i := range 300 {
					want = append(want, add(start+int64(i)*150, fmt.Sprintf("line-%03d", i), "r-1 working"))
				}
				want = append(want, add(report, "report", "REPORT RequestId: r-1 Duration: 60000 ms"))
				add(report, "after", "START RequestId: r-2 Version: 3")
				l.events = map[string][]tqLogEvent{"g": lines}
				c := tqLogClients(l, "eu-central-1")
				parent := map[string]string{"log_group": "g", "request_id": "r-1"}
				if tc.byStream {
					parent["log_stream"], parent["report_ms"] = "s", fmt.Sprint(report)
				}
				child := resource.GetPaginatedChildFetcher("lambda_invocation_logs")
				rows := tqLoadAll(t, func(ctx context.Context, token string) (resource.FetchResult, error) {
					return child(ctx, c, parent, token)
				})
				tqWantRows(t, rows, want)
			})
		})
	}
}

// 50 web ACLs with no association: the association check needs 7 calls each at
// one a second and cannot finish. The logging check (4 scopes at 5 a second)
// and the rules check (5 a second) have quotas of their own, and are answered
// on every row.
func TestTquotaDev_ASlowWAFCheckLeavesTheOthersAnsweredOnEveryRow(t *testing.T) {
	stub := &tqStub{latency: 50 * time.Millisecond, answer: func(s tqSend) tqAnswer {
		switch s.op {
		case "GetLoggingConfiguration":
			return tqAnswer{status: http.StatusBadRequest, errType: "WAFNonexistentItemException", body: `{"message":"AWS WAF couldn't perform the operation because your resource doesn't exist."}`}
		case "GetWebACL":
			return tqAnswer{status: http.StatusOK, body: `{"WebACL":{"Name":"web","Id":"a1b2c3d4","ARN":"arn:aws:wafv2:us-east-1:123456789012:regional/webacl/web/a1b2c3d4","DefaultAction":{"Allow":{}},"Rules":[]}}`}
		}
		return tqAnswer{status: http.StatusOK, body: `{"ResourceArns":[]}`}
	}}
	synctest.Test(t, func(t *testing.T) {
		c := tqClients(stub)
		var rows []resource.Resource
		for i := range awsclient.EnrichmentCap {
			r := tqDevACL(i)
			r.Fields["name"], r.Fields["id"] = "web", "a1b2c3d4"
			rows = append(rows, r)
		}
		ctx, cancel := context.WithTimeout(t.Context(), runtime.EnrichmentPassTimeout)
		defer cancel()
		res, _ := awsclient.EnrichWAFLogging(ctx, c, rows, nil) //nolint:errcheck // the association check runs out of time
		unread := map[string]int{}
		orphans := 0
		for _, r := range rows {
			for check := range res.Marks[r.ID] {
				unread[check]++
			}
			if tqR2HasCode(res.Findings[r.ID], "waf.orphan") {
				orphans++
			}
			for _, code := range []domain.FindingCode{"waf.no-rules", "waf.no-logging"} {
				if !tqR2HasCode(res.Findings[r.ID], code) {
					unread[string(code)]++
				}
			}
		}
		if unread["GetLoggingConfiguration"]+unread["GetWebACL"]+unread["waf.no-rules"]+unread["waf.no-logging"] > 0 {
			t.Errorf("rows without an answer, by check: %v; want the logging and rules checks on all", unread)
		}
		if orphans < 7 {
			t.Errorf("%d rows have their association answer; 70 calls are enough for 10, one row after another", orphans)
		}
	})
}

// A read that says a row's resource is gone does so only for a signal declared
// to prove it: run over every enricher with each of its calls answered "not
// found", since the runner fails the test binary on an undeclared one.
func TestTquotaDev_OnlyDeclaredReadsReportAResourceGone(t *testing.T) {
	byType, cache := buildVisibilityTypeCache(t)
	for _, w := range awsclient.AllWave2() {
		rows := byType[w.ShortName]
		if len(rows) == 0 {
			continue
		}
		reads := t576ReadsOf(cache, w.Enricher.Reads)
		ops := map[string]bool{}
		for _, c := range t576Enrich(t, wave2Sweep(w.Enricher), rows, reads, nil).calls {
			ops[c.Op] = true
		}
		for op := range ops {
			for _, code := range []string{"NotFound", "ResourceNotFoundException", "PermanentRedirect"} {
				t576Enrich(t, wave2Sweep(w.Enricher), rows, reads, func(service, name string, _ any) error {
					if name != op {
						return nil
					}
					return t576APIError(service, name, code, "gone")
				})
			}
		}
	}
}

// The web lane drains one queue. A type whose background pass takes a minute
// does not hold up the badges of the types after it, or any other task.
func TestTquotaDev_ASlowPassDoesNotHoldTheWebQueue(t *testing.T) {
	core, _, rows := tqSESPass(t)
	var acls []resource.Resource
	for i := range 3 {
		acls = append(acls, tqDevACL(i))
	}
	core.ObserveRows("waf", acls, &resource.PaginationMeta{}, session.OriginFetch, false)
	core.Session().NoCache = true
	synctest.Test(t, func(t *testing.T) {
		tqDrain(t, core.Session().Clients)
		c := newBlessedController(t, core)
		probe := func(rt string) runtime.TaskRequest {
			return runtime.TaskRequest{Key: runtime.TaskKey{Kind: runtime.TaskKindProbeEnrich, Scope: rt}, Payload: runtime.ProbeEnrichPayload{}}
		}
		var mu sync.Mutex
		answered := map[string]time.Duration{}
		start := time.Now()
		app.DrainSyncPerTask(t.Context(), c, []runtime.TaskRequest{probe("ses"), probe("waf"), {Key: runtime.TaskKey{Kind: runtime.TaskKindSaveCache}}}, 80*time.Second,
			func(req runtime.TaskRequest) {
				mu.Lock()
				defer mu.Unlock()
				if name := string(req.Key.Kind) + " " + req.Key.Scope; answered[name] == 0 {
					answered[name] = max(time.Since(start), 1)
				}
			}, nil)
		end := time.Since(start)
		mu.Lock()
		defer mu.Unlock()
		ses := answered[string(runtime.TaskKindProbeEnrich)+" ses"]
		if len(answered) != 3 || ses < 40*time.Second || end != ses {
			t.Fatalf("answered %v, drain ended after %v; want 3 answers, ses after 50s, and the end with it", answered, end)
		}
		for name, at := range answered {
			if name != string(runtime.TaskKindProbeEnrich)+" ses" && at > 25*time.Second {
				t.Errorf("%s was answered after %v, behind the ses pass", name, at)
			}
		}
		judged, _ := core.ProbeResources("ses")
		if len(judged) != len(rows) || slices.ContainsFunc(judged, func(r resource.Resource) bool { return !tqR2HasCode(r.Findings, "ses.dkim-off") }) {
			t.Errorf("%d ses rows, not all with their finding: the pass's answer was not applied", len(judged))
		}
	})
}
