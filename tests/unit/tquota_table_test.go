package unit_test

// tquota_table_test.go — the tests of the request-quota table and of the
// background mark: RequestQuotas, OperationsWithoutQuota, WithBackgroundCheck
// (core/aws) and EnrichmentPassTimeout (core/runtime). The harness is in
// tquota_pacing_test.go.

import (
	"context"
	"fmt"
	"go/ast"
	"go/constant"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/tools/go/packages"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
	"github.com/k2m30/a9s/v3/tests/unit"
)

// tqSentBetween counts the sends of a call other than name's own that left
// after from and before name's.
func tqSentBetween(t *testing.T, stub *tqStub, from time.Time, name string) int {
	t.Helper()
	own := stub.sent(tqPath(name))
	if len(own) != 1 {
		t.Fatalf("%s was sent %d times, want 1", name, len(own))
	}
	return len(stub.sent(func(s tqSend) bool {
		return strings.Contains(s.path, "tenant-") && s.at.After(from) && s.at.Before(own[0].at)
	}))
}

// SES allows GetEmailIdentity once a second. Eight rows are checked in parallel
// in the background, ten calls each: the burst passes at once, and from then on
// eight background calls are always waiting.
func TestTquota_OperatorsReadIsNotQueuedBehindABackgroundCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stub := &tqStub{}
		c := tqClients(stub)
		background := awsclient.WithBackgroundCheck(t.Context())
		var wg sync.WaitGroup
		for row := range 8 {
			wg.Go(func() {
				for i := range 10 {
					if err := tqGetIdentity(background, c, tqIdentity(row*10+i)); err != nil {
						t.Errorf("background call: %v", err)
					}
				}
			})
		}
		time.Sleep(3500 * time.Millisecond)
		if n := len(stub.sent(nil)); n != tqBurst+3 {
			t.Errorf("%d background calls left in 3.5 s, want the burst of %d and 3 at 1 a second", n, tqBurst)
		}

		asked := time.Now()
		names := []string{"opened-1.example.com", "opened-2.example.com", "opened-3.example.com"}
		for _, name := range names {
			wg.Go(func() {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				if err := tqGetIdentity(ctx, c, name); err != nil {
					t.Errorf("%s: %v", name, err)
				}
			})
		}
		wg.Wait()
		if n := len(stub.sent(nil)); n != 83 {
			t.Fatalf("%d attempts, want 83", n)
		}
		tqInsideBucket(t, "GetEmailIdentity", stub.sent(nil), 1, tqBurst)
		for _, name := range names {
			if n := tqSentBetween(t, stub, asked, name); n > 1 {
				t.Errorf("%s waited behind %d background calls, want at most 1", name, n)
			}
		}
	})
}

// A background call that operators' reads push past its deadline was never
// sent: AWS did not time out, a9s had no place for it.
func TestTquota_OvertakenBackgroundCallIsThrottledNotTimedOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stub := &tqStub{}
		c := tqClients(stub)
		var wg sync.WaitGroup
		for i := range tqBurst + 2 {
			wg.Go(func() { _ = tqGetIdentity(t.Context(), c, tqIdentity(i)) }) //nolint:errcheck // only the queue it makes matters
		}
		synctest.Wait()
		var overtaken error
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(awsclient.WithBackgroundCheck(t.Context()), 5*time.Second)
			defer cancel()
			overtaken = tqGetIdentity(ctx, c, "overtaken.example.com")
		})
		synctest.Wait()
		for i := range 20 {
			wg.Go(func() { _ = tqGetIdentity(t.Context(), c, tqIdentity(20+i)) }) //nolint:errcheck // only the queue it makes matters
		}
		wg.Wait()
		if n := len(stub.sent(tqPath("overtaken"))); n != 0 {
			t.Errorf("the overtaken call was sent %d times", n)
		}
		if got := awsclient.ErrClass(overtaken); got != awsclient.ClassThrottled {
			t.Errorf("the overtaken call is classed %q (%v), want %q", got, overtaken, awsclient.ClassThrottled)
		}
	})
}

// tqSESPass is a session holding 50 SES identities, whose Wave 2 pass sends one
// GetAccount and one GetEmailIdentity per row: the slowest quota AWS documents
// for a call a pass makes once per row, 1 a second. tqDrain uses up the burst.
func tqSESPass(t *testing.T) (*runtime.Core, *tqStub, []resource.Resource) {
	t.Helper()
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	stub := &tqStub{answer: func(s tqSend) tqAnswer {
		if s.op == "GetAccount" {
			return tqAnswer{status: http.StatusOK, body: `{"EnforcementStatus":"HEALTHY","SendQuota":{"Max24HourSend":50000,"SentLast24Hours":10}}`}
		}
		return tqAnswer{status: http.StatusOK, body: `{"IdentityType":"DOMAIN","VerifiedForSendingStatus":true,"DkimAttributes":{"SigningEnabled":false}}`}
	}}
	core := runtime.New(session.New(), catalog.All())
	core.Session().Clients = tqClients(stub)
	rows := make([]resource.Resource, awsclient.EnrichmentCap)
	for i := range rows {
		rows[i] = resource.Resource{ID: tqIdentity(i), Name: tqIdentity(i), Type: "ses", Fields: map[string]string{
			"identity_name": tqIdentity(i), "identity_type": "DOMAIN", "sending_enabled": "true", "verification_status": "SUCCESS",
		}}
	}
	core.ObserveRows("ses", rows, &resource.PaginationMeta{}, session.OriginFetch, false)
	return core, stub, rows
}

func tqDrain(t *testing.T, c *awsclient.ServiceClients) {
	t.Helper()
	var wg sync.WaitGroup
	for i := range tqBurst {
		wg.Go(func() {
			if err := tqGetIdentity(t.Context(), c, fmt.Sprintf("drain-%d.example.com", i)); err != nil {
				t.Errorf("drain: %v", err)
			}
		})
	}
	wg.Wait()
}

func tqWantAllInspected(t *testing.T, r runtime.ProbeEnrichmentResult, rows []resource.Resource) {
	t.Helper()
	if r.Err != nil || len(r.TruncatedIDs) != 0 {
		t.Errorf("the pass left %d of %d rows unchecked: %v", len(r.TruncatedIDs), len(rows), r.Err)
	}
	var unanswered []string
	for _, row := range rows {
		if fs := r.Findings[row.ID]; len(fs) != 1 || fs[0].Code != "ses.dkim-off" {
			unanswered = append(unanswered, row.ID)
		}
	}
	if len(unanswered) > 0 {
		t.Errorf("%d of %d rows lack their one finding ses.dkim-off, e.g. %s", len(unanswered), len(rows), unanswered[0])
	}
}

func TestTquota_BackgroundPassFinishesAtOneCallASecond(t *testing.T) {
	if want := awsclient.EnrichmentCap*time.Second + 10*time.Second; runtime.EnrichmentPassTimeout != want {
		t.Errorf("EnrichmentPassTimeout = %v, want %v: %d rows at 1 a second, and 10 s", runtime.EnrichmentPassTimeout, want, awsclient.EnrichmentCap)
	}
	core, stub, rows := tqSESPass(t)
	synctest.Test(t, func(t *testing.T) {
		tqDrain(t, core.Session().Clients)
		start := time.Now()
		r := core.ProbeEnrichment(t.Context(), core.Session().Clients, "ses")
		tqWantAllInspected(t, r, rows)
		sends := stub.sent(func(s tqSend) bool { return !strings.Contains(s.path, "drain-") })
		if len(sends) != len(rows)+1 {
			t.Fatalf("%d attempts, want one GetAccount and %d GetEmailIdentity", len(sends), len(rows))
		}
		tqInsideBucket(t, "GetEmailIdentity", stub.sent(tqOps("GetEmailIdentity")), 1, tqBurst)
		for _, s := range sends {
			if got := s.deadline.Sub(start); got != runtime.EnrichmentPassTimeout {
				t.Errorf("%s ran under a deadline %v after the start, want %v", s.op, got, runtime.EnrichmentPassTimeout)
				break
			}
		}
	})
}

// Opening a row while its type's background pass is out: the row's own check
// keeps its 10 s and gets its two answers ahead of the pass, which still
// finishes.
func TestTquota_OnDemandRowCheckGoesAheadOfTheBackgroundPass(t *testing.T) {
	core, stub, rows := tqSESPass(t)
	synctest.Test(t, func(t *testing.T) {
		tqDrain(t, core.Session().Clients)
		var wg sync.WaitGroup
		var pass runtime.ProbeEnrichmentResult
		wg.Go(func() { pass = core.ProbeEnrichment(t.Context(), core.Session().Clients, "ses") })
		time.Sleep(5500 * time.Millisecond)

		opened, row := time.Now(), rows[len(rows)-1]
		ev, err := core.ExecuteTask(t.Context(), runtime.TaskRequest{
			Key: runtime.TaskKey{Kind: runtime.KindEnrichRow, Scope: "ses/" + row.ID},
			Payload: runtime.EnrichRowPayload{
				Op:      runtime.DetailOperation{ResourceType: "ses", Resource: row, Clients: core.Session().Clients},
				Gen:     core.Session().EnrichmentGen,
				TypeGen: core.EnrichmentTypeGen("ses"),
			},
		})
		if err != nil {
			t.Fatalf("row check: %v", err)
		}
		msg, ok := ev.(messages.RowEnriched)
		if !ok {
			t.Fatalf("the row check returned %T", ev)
		}
		if fs := msg.Findings[row.ID]; msg.Err != nil || msg.Uninspected || len(fs) != 1 || fs[0].Code != "ses.dkim-off" {
			t.Errorf("the row check answered findings %+v, uninspected %v, error %v; want ses.dkim-off alone", fs, msg.Uninspected, msg.Err)
		}
		// The row's calls are the ones under its own 10 s.
		own := stub.sent(func(s tqSend) bool { return s.deadline.Equal(opened.Add(10 * time.Second)) })
		if len(own) != 2 {
			t.Fatalf("%d calls ran under the row check's 10 s, want its 2", len(own))
		}
		ahead := stub.sent(func(s tqSend) bool { return s.op == "GetEmailIdentity" && s.at.After(opened) && s.at.Before(own[1].at) })
		if len(ahead) > 1 {
			t.Errorf("the row check waited behind %d background calls, want at most 1", len(ahead))
		}
		wg.Wait()
		tqWantAllInspected(t, pass, rows)
		tqInsideBucket(t, "GetEmailIdentity", stub.sent(tqOps("GetEmailIdentity")), 1, tqBurst)
	})
}

// The web lane's per-task backstop is computed from the pass's deadline, so a
// change of the deadline cannot make the backstop the one that fires.
func TestTquota_WebBackstopOutlastsTheBackgroundPass(t *testing.T) {
	pkgs, err := unit.LoadPackagesOnce(&packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports | packages.NeedDeps,
		Dir:  filepath.Join("..", ".."),
	}, "./core/web")
	if err != nil || len(pkgs) != 1 || len(pkgs[0].Errors) > 0 {
		t.Fatalf("load core/web: %v %v", err, pkgs)
	}
	derived, found := false, false
	for id, obj := range pkgs[0].TypesInfo.Defs {
		if id.Name != "backgroundTaskTimeout" {
			continue
		}
		found = true
		c, ok := obj.(interface{ Val() constant.Value })
		if !ok {
			t.Fatalf("backgroundTaskTimeout is %v, want a constant", obj)
		}
		ns, _ := constant.Int64Val(c.Val())
		if got := time.Duration(ns); got <= runtime.EnrichmentPassTimeout {
			t.Errorf("backgroundTaskTimeout = %v, want more than EnrichmentPassTimeout (%v)", got, runtime.EnrichmentPassTimeout)
		}
	}
	if !found {
		t.Fatal("core/web declares no backgroundTaskTimeout")
	}
	for _, f := range pkgs[0].Syntax {
		ast.Inspect(f, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok || !slices.ContainsFunc(spec.Names, func(id *ast.Ident) bool { return id.Name == "backgroundTaskTimeout" }) {
				return true
			}
			for _, v := range spec.Values {
				ast.Inspect(v, func(n ast.Node) bool {
					if id, isIdent := n.(*ast.Ident); isIdent && id.Name == "EnrichmentPassTimeout" {
						derived = true
					}
					return true
				})
			}
			return false
		})
	}
	if !derived {
		t.Error("backgroundTaskTimeout is not derived from runtime.EnrichmentPassTimeout")
	}
}

// tqCoverageFaults names every called operation with no answer to "what is its
// quota", and every answer for an operation a9s does not call.
func tqCoverageFaults(called []string, quotas []awsclient.RequestQuota, without []string) []string {
	var faults []string
	bucketed := map[string]bool{}
	for _, q := range quotas {
		for _, op := range q.Operations {
			bucketed[op] = true
			if !slices.Contains(called, op) {
				faults = append(faults, fmt.Sprintf("quota %q names %s, which a9s does not call", q.Name, op))
			}
		}
	}
	for _, op := range without {
		if !slices.Contains(called, op) {
			faults = append(faults, op+" is listed as having no quota, but a9s does not call it")
		}
		if bucketed[op] {
			faults = append(faults, op+" has a quota and is listed as having none")
		}
	}
	for _, op := range called {
		if !bucketed[op] && !slices.Contains(without, op) {
			faults = append(faults, op+" has no quota and is not listed as having none")
		}
	}
	return faults
}

func TestTquota_EveryCalledOperationHasAQuotaOrIsListedWithout(t *testing.T) {
	called, quotas := calledOperations(t), awsclient.RequestQuotas()
	if len(called) == 0 || len(quotas) == 0 {
		t.Fatalf("%d called operations and %d quotas", len(called), len(quotas))
	}
	for _, fault := range tqCoverageFaults(called, quotas, awsclient.OperationsWithoutQuota()) {
		t.Error(fault)
	}
	names := map[string]bool{}
	for _, q := range quotas {
		if q.Name == "" || names[q.Name] {
			t.Errorf("quota name %q is empty or used twice", q.Name)
		}
		names[q.Name] = true
		if q.PerSecond <= 0 || q.Burst < 1 || len(q.Operations) == 0 {
			t.Errorf("quota %q lets nothing through: %v/s, burst %d, operations %v", q.Name, q.PerSecond, q.Burst, q.Operations)
		}
		if !strings.HasPrefix(q.Source, "https://docs.aws.amazon.com/") {
			t.Errorf("quota %q cites %q, not an AWS documentation page", q.Name, q.Source)
		}
	}
}

func TestTquota_CoverageGuardFindsEachFault(t *testing.T) {
	quotas := []awsclient.RequestQuota{{Name: "q", Operations: []string{"ses.GetAccount"}}}
	for _, tc := range []struct {
		name            string
		called, without []string
		faults          int
	}{
		{"every call answered", []string{"ses.GetAccount", "sts.GetCallerIdentity"}, []string{"sts.GetCallerIdentity"}, 0},
		{"a new call", []string{"ses.GetAccount", "sts.GetCallerIdentity"}, nil, 1},
		{"a quota for a call that is gone", nil, nil, 1},
		{"a listed operation that is gone", []string{"ses.GetAccount"}, []string{"sts.GetCallerIdentity"}, 1},
		{"both answers", []string{"ses.GetAccount"}, []string{"ses.GetAccount"}, 1},
	} {
		if got := tqCoverageFaults(tc.called, quotas, tc.without); len(got) != tc.faults {
			t.Errorf("%s: faults %q, want %d", tc.name, got, tc.faults)
		}
	}
}

// Operations AWS counts together share one bucket whatever client sends them,
// at the numbers of the AWS page. An action with a quota of its own is alone.
func TestTquota_SharedQuotasHoldTheirOperationsTogether(t *testing.T) {
	quotas := awsclient.RequestQuotas()
	for _, tc := range []struct {
		page      string
		ops       []string
		alone     bool
		perSecond float64
		burst     int
	}{
		{"Lambda: remainder of the control plane, 15/s across all APIs",
			[]string{"lambda.ListFunctions", "lambda.ListEventSourceMappings", "lambda.ListTags", "lambda.ListFunctionUrlConfigs", "lambda.ListFunctionEventInvokeConfigs"}, true, 15, tqBurst},
		{"Lambda: GetPolicy, 15/s", []string{"lambda.GetPolicy"}, true, 15, tqBurst},
		{"Lambda: GetFunction, 100/s", []string{"lambda.GetFunction"}, true, 100, tqBurst},
		{"API Gateway: total operations, 10/s, burst 40", []string{"apigateway.GetRestApis", "apigateway.GetResources", "apigatewayv2.GetApis"}, false, 10, 40},
		{"API Gateway: GetResources, 5 every 2 s", []string{"apigateway.GetResources"}, true, 2.5, 1},
		{"Elastic Load Balancing: account level, 10/s, burst 40", []string{"elasticloadbalancingv2.DescribeLoadBalancers", "elasticloadbalancingv2.DescribeTargetHealth"}, false, 10, 40},
		{"RDS: all actions, 12/s, burst 300; DocumentDB answers on the RDS endpoint", []string{"rds.DescribeDBInstances", "docdb.DescribeDBClusters"}, false, 12, 300},
		{"EventBridge: control plane, 50/s", []string{"eventbridge.ListRules", "eventbridge.ListTargetsByRule"}, false, 50, tqBurst},
		{"SNS: attribute reads, 30/s", []string{"sns.GetTopicAttributes", "sns.GetSubscriptionAttributes"}, true, 30, tqBurst},
		{"SES: 1/s", []string{"ses.DescribeActiveReceiptRuleSet"}, true, 1, tqBurst},
		{"SES: 1/s", []string{"sesv2.GetAccount"}, true, 1, tqBurst},
		{"SES: 1/s", []string{"sesv2.GetConfigurationSetEventDestinations"}, true, 1, tqBurst},
		{"SES: 1/s", []string{"sesv2.GetEmailIdentity"}, true, 1, tqBurst},
		{"SES: 1/s", []string{"sesv2.ListEmailIdentities"}, true, 1, tqBurst},
		{"AWS WAF: GetWebACLForResource, 1/s", []string{"wafv2.GetWebACLForResource"}, true, 1, tqBurst},
		{"AWS WAF: ListResourcesForWebACL, 1/s", []string{"wafv2.ListResourcesForWebACL"}, true, 1, tqBurst},
	} {
		if !slices.ContainsFunc(quotas, func(q awsclient.RequestQuota) bool {
			return q.PerSecond == tc.perSecond && q.Burst == tc.burst && (!tc.alone || len(q.Operations) == len(tc.ops)) &&
				!slices.ContainsFunc(tc.ops, func(op string) bool { return !slices.Contains(q.Operations, op) })
		}) {
			t.Errorf("%s: no bucket of %v/s with a burst of %d holds %v together", tc.page, tc.perSecond, tc.burst, tc.ops)
		}
	}
}

// tqOperation is the client method that sends op ("<sdk package>.<Operation>")
// and the type of its input.
func tqOperation(t *testing.T, c *awsclient.ServiceClients, op string) (reflect.Value, reflect.Type) {
	t.Helper()
	pkg, name, _ := strings.Cut(op, ".")
	set := reflect.ValueOf(c).Elem()
	for i := range set.NumField() {
		f := set.Field(i)
		if !set.Type().Field(i).IsExported() || (f.Kind() != reflect.Interface && f.Kind() != reflect.Pointer) || f.IsNil() {
			continue
		}
		if f.Kind() == reflect.Interface {
			f = f.Elem()
		}
		m := f.MethodByName(name)
		if m.IsValid() && m.Type().NumIn() == 3 && strings.HasSuffix(m.Type().In(1).Elem().PkgPath(), "/service/"+pkg) {
			return m, m.Type().In(1).Elem()
		}
	}
	t.Fatalf("no client of the set sends %s", op)
	return reflect.Value{}, nil
}

// tqInput fills the members the SDK checks before it sends: text, ARNs, lists
// of text and the structs that hold them. The text is 12 digits, so it also
// passes where the SDK builds a host name of it.
func tqInput(in reflect.Type, text string, depth int) reflect.Value {
	p := reflect.New(in)
	for i := range in.NumField() {
		f, val := p.Elem().Field(i), text
		if !in.Field(i).IsExported() {
			continue
		}
		if strings.HasSuffix(strings.ToUpper(in.Field(i).Name), "ARN") {
			val = "arn:aws:kinesis:us-east-1:123456789012:stream/" + text
		}
		switch f.Kind() {
		case reflect.String:
			f.SetString(val)
		case reflect.Pointer:
			switch f.Type().Elem().Kind() {
			case reflect.String:
				f.Set(reflect.ValueOf(&val))
			case reflect.Struct:
				if depth > 0 {
					f.Set(tqInput(f.Type().Elem(), text, depth-1))
				}
			}
		case reflect.Slice:
			if f.Type().Elem().Kind() == reflect.String {
				f.Set(reflect.MakeSlice(f.Type(), 1, 1))
				f.Index(0).SetString(val)
			}
		}
	}
	return p
}

// Every operation the table puts in a bucket is paced by it on the wire: a
// table entry the middleware cannot match to its SDK call paces nothing.
func TestTquota_EveryBucketPacesAllItsOperationsTogether(t *testing.T) {
	for _, q := range awsclient.RequestQuotas() {
		q = q.In("us-east-1") // tqClients' Region
		t.Run(q.Name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stub := &tqStub{answer: func(tqSend) tqAnswer {
					return tqAnswer{status: http.StatusForbidden, errType: "AccessDeniedException"}
				}}
				c := tqClients(stub)
				n := q.Burst + 2*len(q.Operations)
				var wg sync.WaitGroup
				for i := range n {
					send, in := tqOperation(t, c, q.Operations[i%len(q.Operations)])
					wg.Go(func() {
						send.Call([]reflect.Value{reflect.ValueOf(t.Context()), tqInput(in, fmt.Sprintf("%012d", i+1), 1)})
					})
				}
				wg.Wait()
				sends := stub.sent(nil)
				for _, op := range q.Operations {
					_, name, _ := strings.Cut(op, ".")
					if len(stub.sent(tqOps(name))) == 0 {
						t.Errorf("%s never left the client", op)
					}
				}
				if len(sends) < n {
					t.Errorf("%d attempts for %d calls", len(sends), n)
				}
				tqInsideBucket(t, q.Name, sends, q.PerSecond, q.Burst)
			})
		})
	}
}
