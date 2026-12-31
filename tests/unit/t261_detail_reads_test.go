package unit_test

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	"github.com/aws/smithy-go"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/config"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
)

const t261NotRead = "not read: "

// t261S3 answers the three reads of a bucket's detail. before, when set, runs
// inside each call and its error is the call's.
type t261S3 struct {
	awsclient.S3API
	before func(ctx context.Context, op string) error
	mu     sync.Mutex
	calls  map[string]int
}

func (f *t261S3) call(ctx context.Context, op string) error {
	f.mu.Lock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[op]++
	f.mu.Unlock()
	// The SDK sends nothing under a context that has ended.
	if err := ctx.Err(); err != nil {
		return &smithy.OperationError{ServiceID: "S3", OperationName: op, Err: err}
	}
	if f.before == nil {
		return nil
	}
	return f.before(ctx, op)
}

func (f *t261S3) GetBucketPolicy(ctx context.Context, _ *s3.GetBucketPolicyInput, _ ...func(*s3.Options)) (*s3.GetBucketPolicyOutput, error) {
	if err := f.call(ctx, "GetBucketPolicy"); err != nil {
		return nil, err
	}
	return &s3.GetBucketPolicyOutput{Policy: aws.String(`{"Version":"2012-10-17","Statement":[{"Sid":"AcmeRead","Effect":"Allow","Principal":{"AWS":"arn:aws:iam::123456789012:root"},"Action":"s3:GetObject","Resource":"arn:aws:s3:::acme-orders/*"}]}`)}, nil
}

func (f *t261S3) GetBucketCors(ctx context.Context, _ *s3.GetBucketCorsInput, _ ...func(*s3.Options)) (*s3.GetBucketCorsOutput, error) {
	if err := f.call(ctx, "GetBucketCors"); err != nil {
		return nil, err
	}
	return &s3.GetBucketCorsOutput{CORSRules: []s3types.CORSRule{{AllowedMethods: []string{"GET"}, AllowedOrigins: []string{"https://app.example.com"}}}}, nil
}

func (f *t261S3) GetBucketLifecycleConfiguration(ctx context.Context, _ *s3.GetBucketLifecycleConfigurationInput, _ ...func(*s3.Options)) (*s3.GetBucketLifecycleConfigurationOutput, error) {
	if err := f.call(ctx, "GetBucketLifecycleConfiguration"); err != nil {
		return nil, err
	}
	return &s3.GetBucketLifecycleConfigurationOutput{Rules: []s3types.LifecycleRule{{ID: aws.String("expire-old-orders"), Status: s3types.ExpirationStatusEnabled}}}, nil
}

func t261S3Fail(op, code, message string) error {
	return &smithy.OperationError{ServiceID: "S3", OperationName: op, Err: &smithy.GenericAPIError{Code: code, Message: message, Fault: smithy.FaultClient}}
}

func t261S3Denied(op string) error {
	action := strings.Replace(op, "LifecycleConfiguration", "Lifecycle", 1)
	return t261S3Fail(op, "AccessDenied", "User: arn:aws:sts::123456789012:assumed-role/example-readonly/session is not authorized to perform: s3:"+action+" on resource: \"arn:aws:s3:::acme-orders\"")
}

func t261Bucket() resource.Resource {
	return resource.Resource{
		ID: "acme-orders", Name: "acme-orders", Type: "s3",
		Fields:    map[string]string{"name": "acme-orders"},
		RawStruct: s3types.Bucket{Name: aws.String("acme-orders"), BucketRegion: aws.String("us-east-1")},
	}
}

func t261EnrichS3(ctx context.Context, f *t261S3, res resource.Resource) (resource.Resource, error) {
	return resource.GetDetailEnricher("s3")(ctx, &awsclient.DetailEnrichmentCtx{Clients: &awsclient.ServiceClients{Region: "us-east-1", S3: f}}, res)
}

// t261View is the default view with the extra struct paths added to typ's
// detail, as an operator's own view file adds them.
func t261View(typ string, extra ...string) (*config.ViewsConfig, []string) {
	cfg := config.DefaultConfig()
	def := config.GetViewDef(cfg, typ)
	def.Detail = slices.Clone(def.Detail)
	var paths []string
	for _, df := range def.Detail {
		paths = append(paths, df.Path+df.Key)
	}
	for _, p := range extra {
		if !slices.Contains(paths, p) {
			def.Detail = append(def.Detail, config.DetailField{Path: p})
			paths = append(paths, p)
		}
	}
	cfg.Views[typ] = def
	return cfg, paths
}

// t261Page is the open detail of a listed row after an enrichment result was
// handled: each path's rendered value, one line per nested row.
type t261Page struct {
	ctrl *app.Controller
	typ  string
	id   string
}

func t261Open(t *testing.T, typ string, listed resource.Resource, extra ...string) t261Page {
	t.Helper()
	c := newVisibilityDetailController(t)
	cfg, _ := t261View(typ, extra...)
	c.SetViewConfig(cfg)
	c.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{ID: runtime.ScreenDetail, Context: runtime.ScreenContext{ResourceType: typ, ResourceID: listed.ID}}})
	c.EnsureDetailState(listed, typ)
	return t261Page{c, typ, listed.ID}
}

func (p t261Page) handle(enriched resource.Resource, err error) {
	p.ctrl.Handle(messages.EnrichDetailResult{ResourceType: p.typ, ResourceID: p.id, EnrichedRes: enriched, Err: err})
}

func (p t261Page) value(t *testing.T, path string) string {
	t.Helper()
	body := p.ctrl.Snapshot().Body.Detail
	if body == nil {
		t.Fatal("no detail body")
	}
	rows := t9bPathRows(body.Fields, path)
	if len(rows) == 1 {
		_, v, _ := strings.Cut(rows[0], "=")
		return v
	}
	return strings.Join(rows, "\n")
}

func (p t261Page) wantNotRead(t *testing.T, path, cause string) {
	t.Helper()
	if got := p.value(t, path); !strings.HasPrefix(got, t261NotRead) || !strings.Contains(got, cause) {
		t.Errorf("%s row = %q, want %q naming %q", path, got, t261NotRead, cause)
	}
}

func (p t261Page) wantShown(t *testing.T, path, want string) {
	t.Helper()
	if got := p.value(t, path); !strings.Contains(got, want) {
		t.Errorf("%s row = %q, want what AWS answered (%q)", path, got, want)
	}
}

// A refused policy read is told on the Policy row, the reads that answered are
// shown, the refusal is in the error log, and YAML and JSON hold only what AWS
// returned. NoSuchLifecycleConfiguration is AWS's answer for a bucket with no
// lifecycle rules, so that row reads "-".
func TestT261_S3_OneReadDenied(t *testing.T) {
	f := &t261S3{before: func(_ context.Context, op string) error {
		switch op {
		case "GetBucketPolicy":
			return t261S3Denied(op)
		case "GetBucketLifecycleConfiguration":
			return t261S3Fail(op, "NoSuchLifecycleConfiguration", "The lifecycle configuration does not exist")
		}
		return nil
	}}
	page := t261Open(t, "s3", t261Bucket(), "CORSRules", "LifecycleRules")
	enriched, err := t261EnrichS3(t.Context(), f, t261Bucket())
	page.handle(enriched, err)

	page.wantNotRead(t, "Policy", "not authorized")
	page.wantShown(t, "CORSRules", "https://app.example.com")
	if got := page.value(t, "LifecycleRules"); got != "-" {
		t.Errorf("LifecycleRules row = %q, want %q for a bucket with no lifecycle configuration", got, "-")
	}
	if log := strings.Join(page.ctrl.ErrorHistoryLines(), "\n"); !strings.Contains(log, "s3:GetBucketPolicy") {
		t.Errorf("error log = %q, want the refused s3:GetBucketPolicy", log)
	}
	for _, open := range []app.ActionKind{app.ActionOpenYAML, app.ActionOpenJSON} {
		page.ctrl.Apply(app.Action{Kind: open})
		body := page.ctrl.Snapshot().Body.Text
		if body == nil {
			t.Fatalf("%s: no text body", open)
		}
		text := strings.Join(body.Lines, "\n")
		if !strings.Contains(text, "https://app.example.com") || strings.Contains(text, "not read") {
			t.Errorf("%s: want the CORS rules AWS returned and no a9s words:\n%s", open, text)
		}
		page.ctrl.Apply(app.Action{Kind: app.ActionBack})
	}
}

// A bucket with no policy is not a failed read, whatever its sibling reads do.
func TestT261_S3_NotConfiguredReadsAsAbsent(t *testing.T) {
	f := &t261S3{before: func(_ context.Context, op string) error {
		if op == "GetBucketPolicy" {
			return t261S3Fail(op, "NoSuchBucketPolicy", "The bucket policy does not exist")
		}
		return nil
	}}
	page := t261Open(t, "s3", t261Bucket())
	enriched, err := t261EnrichS3(t.Context(), f, t261Bucket())
	page.handle(enriched, err)
	if got := page.value(t, "Policy"); got != "-" || err != nil {
		t.Errorf("Policy row = %q, error %v, want %q and no error", got, err, "-")
	}
}

// With every read refused the row keeps what the list returned.
func TestT261_S3_AllReadsDenied(t *testing.T) {
	f := &t261S3{before: func(_ context.Context, op string) error { return t261S3Denied(op) }}
	page := t261Open(t, "s3", t261Bucket(), "CORSRules", "LifecycleRules")
	enriched, err := t261EnrichS3(t.Context(), f, t261Bucket())
	page.handle(enriched, err)

	page.wantShown(t, "Name", "acme-orders")
	page.wantShown(t, "BucketRegion", "us-east-1")
	for _, path := range []string{"Policy", "CORSRules", "LifecycleRules"} {
		page.wantNotRead(t, path, "not authorized")
	}
	if len(page.ctrl.ErrorHistoryLines()) == 0 {
		t.Error("the error log is empty with all three reads refused")
	}
}

// The next read of the same row asks AWS for all three again, and its answer
// replaces what the page said about the failed one. The row handed to it is
// the one the failed read returned, as Ctrl+R hands it.
func TestT261_S3_ASecondOpenAsksAgain(t *testing.T) {
	refuse := true
	f := &t261S3{before: func(_ context.Context, op string) error {
		if refuse && op == "GetBucketPolicy" {
			return t261S3Denied(op)
		}
		return nil
	}}
	page := t261Open(t, "s3", t261Bucket())
	first, err := t261EnrichS3(t.Context(), f, t261Bucket())
	page.handle(first, err)
	page.wantNotRead(t, "Policy", "not authorized")

	refuse = false
	second, err := t261EnrichS3(t.Context(), f, first)
	page.handle(second, err)
	if err != nil || strings.Contains(page.value(t, "Policy"), "not read") {
		t.Errorf("second read: error %v, Policy row %q, want the policy", err, page.value(t, "Policy"))
	}
	page.wantShown(t, "Policy", "AcmeRead")
	for _, op := range []string{"GetBucketPolicy", "GetBucketCors", "GetBucketLifecycleConfiguration"} {
		if f.calls[op] != 2 {
			t.Errorf("%s was called %d times over two reads, want 2", op, f.calls[op])
		}
	}
}

// A read that does not answer within the detail's limit costs its own row, not
// the reads beside it.
func TestT261_S3_OneReadLate(t *testing.T) {
	page := t261Open(t, "s3", t261Bucket(), "CORSRules", "LifecycleRules")
	f := &t261S3{before: func(ctx context.Context, op string) error {
		if op != "GetBucketPolicy" {
			return nil
		}
		<-ctx.Done()
		return &smithy.OperationError{ServiceID: "S3", OperationName: op, Err: ctx.Err()}
	}}
	var enriched resource.Resource
	var err error
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		enriched, err = t261EnrichS3(ctx, f, t261Bucket())
	})
	page.handle(enriched, err)
	page.wantNotRead(t, "Policy", "timeout")
	page.wantShown(t, "CORSRules", "https://app.example.com")
	page.wantShown(t, "LifecycleRules", "expire-old-orders")
}

// The reads of one detail go out together, inside the places its operation has
// left: held are the calls its related checkers have out.
func TestT261_ReadsRunTogetherInsideTheOperationsLimit(t *testing.T) {
	for _, tc := range []struct {
		name       string
		held, want int
	}{
		{"alone", 0, 3},
		{"two places left", awsclient.EnrichmentParallelism - 2, 2},
		{"one place left", awsclient.EnrichmentParallelism - 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				out := &tdOut{}
				f := &t261S3{before: func(context.Context, string) error { out.call(time.Second); return nil }}
				places := awsclient.NewCallPlaces()
				for range tc.held {
					_, leave := places.Enter(t.Context())
					defer leave()
				}
				ctx, leave := places.Enter(t.Context())
				defer leave()
				if _, err := t261EnrichS3(ctx, f, t261Bucket()); err != nil {
					t.Fatal(err)
				}
				if out.calls != 3 || out.most != tc.want {
					t.Errorf("%d calls, at most %d out at once, want 3 and %d", out.calls, out.most, tc.want)
				}
			})
		})
	}
}

// A detail with one read makes it in the place its operation gave it: with
// every other place taken, the call is the last of the limit and not one more.
func TestT261_ASingleReadKeepsItsPlace(t *testing.T) {
	places := awsclient.NewCallPlaces()
	var ctx context.Context
	for range awsclient.EnrichmentParallelism {
		itemCtx, leave := places.Enter(t.Context())
		defer leave()
		ctx = itemCtx
	}
	dctx, inj := t261Demo()
	taken := -1
	inj.fail = func(service, op string, _ any) error {
		taken = len(places)
		return t576Denied(service, op)
	}
	topic := resource.Resource{ID: "acme-orders", Type: "sns", RawStruct: snstypes.Topic{TopicArn: aws.String("arn:aws:sns:us-east-1:123456789012:acme-orders")}}
	if _, err := resource.GetDetailEnricher("sns")(ctx, dctx, topic); err == nil {
		t.Error("the refused read is not reported")
	}
	if taken != awsclient.EnrichmentParallelism {
		t.Errorf("%d places were taken during the read, want %d", taken, awsclient.EnrichmentParallelism)
	}
}

// t261Demo is the demo account behind an injector that can refuse any call.
func t261Demo() (*awsclient.DetailEnrichmentCtx, *t576Injector) {
	inj := &t576Injector{}
	clients := demo.NewServiceClients()
	t576WrapClients(clients, inj)
	return &awsclient.DetailEnrichmentCtx{Clients: clients, PolicyDocs: &awsclient.PolicyDocumentCache{}, DetailDocs: &awsclient.DetailDocCache{}}, inj
}

// t261Rows is every demo row, by type, as its list or its parent's drill
// returns it.
func t261Rows(t *testing.T) map[string][]resource.Resource {
	t.Helper()
	rows, enriched, _ := t9bDevTreeRowsEnriched(t)
	out := map[string][]resource.Resource{}
	for i, r := range rows {
		if !enriched[i] {
			out[r.typ] = append(out[r.typ], r.res)
		}
	}
	return out
}

// An agreement whose partner profile is refused keeps the profile's ID on its
// row, resolves the local one, and reports the refusal. The rows are not "not
// read": the agreement itself names both profiles.
func TestT261_TransferAgreement_OneProfileDenied(t *testing.T) {
	const typ = "transfer_agreements"
	rows := t261Rows(t)[typ]
	i := slices.IndexFunc(rows, func(r resource.Resource) bool { return r.ID == fixtures.AgreementProdPartnerID })
	if i < 0 {
		t.Fatalf("the demo has no agreement %s", fixtures.AgreementProdPartnerID)
	}
	listed := rows[i]
	partnerID := listed.Fields["partner_profile"]
	dctx, inj := t261Demo()
	inj.fail = func(service, op string, in any) error {
		if op == "DescribeProfile" && slices.Contains(t576Leaves(in), partnerID) {
			return t576Denied(service, op)
		}
		return nil
	}
	page := t261Open(t, typ, listed)
	enriched, err := resource.GetDetailEnricher(typ)(t.Context(), dctx, listed)
	page.handle(enriched, err)

	if got := page.value(t, "local_profile"); got != "ACME-LOCAL" {
		t.Errorf("local profile row = %q, want the resolved %q", got, "ACME-LOCAL")
	}
	if got := page.value(t, "partner_profile"); got != partnerID {
		t.Errorf("partner profile row = %q, want the listed %q", got, partnerID)
	}
	var codes []string
	for _, f := range enriched.Findings {
		codes = append(codes, string(f.Code))
	}
	if want := []string{"transfer.warn.cert_expiring"}; !slices.Equal(codes, want) {
		t.Errorf("findings = %v, want %v: the local profile's certificate was read, the partner's was not", codes, want)
	}
	if log := strings.Join(page.ctrl.ErrorHistoryLines(), "\n"); !strings.Contains(log, "DescribeProfile failed for 1 of 2") {
		t.Errorf("error log = %q, want DescribeProfile failing for 1 of 2", log)
	}
}

// t261NoDetailReads is every type whose detail makes no read of its own, with
// the reason, or the issue that plans one.
var t261NoDetailReads = map[string]string{
	"ecs-svc":                "planned by issue #261",
	"ecs":                    "the full describe is on the page; services and instances are related rows",
	"ecs-task":               "planned by issue #261",
	"asg":                    "planned by issue #261",
	"ebs":                    "a bad volume status is already a finding",
	"ebs-snap":               "the account share list needs a new call and permission; public sharing is already checked",
	"ami":                    "the describe answer is full; launch permissions need a new call for a rare question",
	"lt":                     "planned by issue #261",
	"eks":                    "the list read already returns what the page is for",
	"ng":                     "the list read already returns what the page is for",
	"elb":                    "planned by issue #261",
	"tg":                     "planned by issue #261",
	"sg":                     "the list read already returns what the page is for",
	"vpc":                    "planned by issue #261",
	"subnet":                 "the describe answer is full; route table is a related row",
	"rtb":                    "the list read already returns what the page is for",
	"nat":                    "the list read already returns what the page is for",
	"igw":                    "the API has no more data",
	"eip":                    "the describe answer is full",
	"vpce":                   "the list read already returns what the page is for",
	"tgw":                    "planned by issue #261",
	"eni":                    "the describe answer is full",
	"transfer":               "the list read already returns what the page is for",
	"vpc-peer":               "the list read already returns what the page is for",
	"dbi":                    "the list read already returns what the page is for",
	"redis":                  "planned by issue #261",
	"dbc":                    "the list read already returns what the page is for",
	"ddb":                    "planned by issue #261",
	"opensearch":             "the list read already returns what the page is for",
	"redshift":               "the list read already returns what the page is for",
	"efs":                    "planned by issue #261",
	"dbi-snap":               "planned by issue #261",
	"dbc-snap":               "planned by issue #261",
	"alarm":                  "the list read already returns what the page is for",
	"logs":                   "planned by issue #261",
	"trail":                  "planned by issue #261",
	"ct-events":              "the list read already returns what the page is for",
	"sqs":                    "the list read already returns what the page is for",
	"sns-sub":                "planned by issue #261",
	"eb":                     "planned by issue #261",
	"eb-rule":                "the list read already returns what the page is for",
	"kinesis":                "planned by issue #261",
	"msk":                    "planned by issue #261",
	"ses":                    "planned by issue #261",
	"secrets":                "planned by issue #261",
	"ssm":                    "the value is the artifact, and explicit reveal shows it",
	"kms":                    "planned by issue #261",
	"r53":                    "planned by issue #261",
	"cf":                     "the summary has most of the config, and a missing default root object is a demo-covered finding",
	"acm":                    "planned by issue #261",
	"apigw":                  "planned by issue #261",
	"iam-group":              "members are a child view and policies are a related row that opens each document",
	"waf":                    "planned by issue #261",
	"pipeline":               "planned by issue #261",
	"cb":                     "the list read already returns what the page is for",
	"ecr":                    "planned by issue #261",
	"codeartifact":           "planned by issue #261",
	"glue":                   "the list read already returns what the page is for",
	"athena":                 "the list read already returns what the page is for",
	"mwaa":                   "the list read already returns what the page is for",
	"backup":                 "planned by issue #261",
	"lambda_invocations":     "the row is the parsed report line; its logs are a child view",
	"lambda_invocation_logs": "a log line has no more data",
	"asg_activities":         "the list read already returns what the page is for",
	"ecr_images":             "planned by issue #261",
	"ecs_tasks":              "planned by issue #261",
	"ecs_svc_events":         "the event is id, time and message only",
	"ecs_svc_logs":           "a log line has no more data",
	"elb_listeners":          "the list read already returns what the page is for",
	"elb_listener_rules":     "the list read already returns what the page is for",
	"tg_health":              "the list read already returns what the page is for",
	"dbi_events":             "the event is full",
	"log_streams":            "the events are a child view",
	"log_events":             "a log line has no more data",
	"alarm_history":          "the list read already returns what the page is for",
	"eb_rule_targets":        "the list read already returns what the page is for",
	"sfn_executions":         "planned by issue #261",
	"sfn_execution_history":  "the list read already returns what the page is for",
	"sns_subscriptions":      "planned by issue #261",
	"r53_records":            "the list read already returns what the page is for",
	"cb_builds":              "the list read already returns what the page is for",
	"cb_build_logs":          "a log line has no more data",
	"pipeline_stages":        "the list read already returns what the page is for",
	"glue_runs":              "the list read already returns what the page is for",
	"s3_objects":             "HeadObject needs s3:GetObject and that permits object download",
	"cfn_events":             "the list read already returns what the page is for",
	"cfn_resources":          "the resource itself is one of the other types",
}

// t261NoMemberOnDemo is the types with a read that fills no blank row on any
// demo row, so the walk below cannot see its "not read".
var t261NoMemberOnDemo = map[string]string{
	"transfer_agreements": "its reads resolve two rows the agreement already fills with the profile IDs, and add findings",
}

// t261Fills names the rows a read fills, for a type with several reads or one
// whose read fills rows neither its wrapper nor ListOmits names. ListFunctions
// returns no State, LastUpdateStatus or LastUpdateStatusReason. The policy
// document is the version GetPolicy names, so a refused GetPolicy may leave it
// unread too.
var t261Fills = map[string]map[string][]string{
	"s3":     {"GetBucketPolicy": {"Policy"}, "GetBucketCors": {"CORSRules"}, "GetBucketLifecycleConfiguration": {"LifecycleRules"}},
	"policy": {"GetPolicy": {"Description", "Tags", "Document"}, "GetPolicyVersion": {"Document"}},
	"lambda": {"GetFunction": {"State", "LastUpdateStatus", "LastUpdateStatusReason", "Concurrency", "Code"}},
}

func t261AllTypes() []catalog.ResourceTypeDef {
	return slices.Concat(catalog.All(), catalog.AllChildren())
}

// Every type either reads for its detail or says why it does not, and every
// one that reads leaves a row seeded from the disk cache to the live refetch.
func TestT261_EveryTypeDecidesItsDetailReads(t *testing.T) {
	known := map[string]bool{}
	for _, td := range t261AllTypes() {
		known[td.ShortName] = true
		_, none := t261NoDetailReads[td.ShortName]
		if none == (td.DetailEnrich != nil) {
			t.Errorf("%s: has a detail read = %v, listed as having none = %v", td.ShortName, td.DetailEnrich != nil, none)
		}
		if td.DetailEnrich == nil {
			continue
		}
		dctx, inj := t261Demo()
		seeded := resource.Resource{ID: "acme-seeded", Name: "acme-seeded", Type: td.ShortName, Fields: map[string]string{"name": "acme-seeded"}}
		if _, err := td.DetailEnrich(t.Context(), dctx, seeded); !errors.Is(err, awsclient.ErrDetailEnrichSkipped) || len(inj.calls) != 0 {
			t.Errorf("%s: a disk-seeded row answers %v after %d calls, want ErrDetailEnrichSkipped after none", td.ShortName, err, len(inj.calls))
		}
	}
	for name := range t261NoDetailReads {
		if !known[name] {
			t.Errorf("%s is listed and is no catalog type", name)
		}
	}
}

// t261Members is the struct members an enriched row has beside the SDK struct
// it embeds, and the ones the type's list call leaves out.
func t261Members(td catalog.ResourceTypeDef, raw any) []string {
	members := slices.Clone(td.ListOmits)
	rt := reflect.TypeOf(raw)
	if rt.Kind() != reflect.Struct || rt.NumField() == 0 || !rt.Field(0).Anonymous {
		return members
	}
	for i := 1; i < rt.NumField(); i++ {
		members = append(members, rt.Field(i).Name)
	}
	return members
}

// Refusing any one read of any type's detail leaves every other row as it is
// with all reads answered, says "not read" where the refused read would have
// filled a blank row, and is reported. The next open asks for it again.
func TestT261_EveryDetailRead_RefusedAlone(t *testing.T) {
	rows := t261Rows(t)
	for _, td := range t261AllTypes() {
		if td.DetailEnrich == nil {
			continue
		}
		t.Run(td.ShortName, func(t *testing.T) {
			// For each operation, the demo row on which the reads fill most.
			type witness struct {
				row    resource.Resource
				full   map[string]string
				listed map[string]string
				extra  []string
				gaps   int
			}
			render := func(p t261Page, extra []string) map[string]string {
				_, paths := t261View(td.ShortName, extra...)
				out := map[string]string{}
				for _, path := range paths {
					out[path] = p.value(t, path)
				}
				return out
			}
			best := map[string]witness{}
			for _, row := range rows[td.ShortName][:min(len(rows[td.ShortName]), 40)] {
				dctx, inj := t261Demo()
				enriched, err := td.DetailEnrich(t.Context(), dctx, row)
				if err != nil {
					continue
				}
				w := witness{row: row, extra: t261Members(td, enriched.RawStruct)}
				page := t261Open(t, td.ShortName, row, w.extra...)
				w.listed = render(page, w.extra)
				page.handle(enriched, nil)
				w.full = render(page, w.extra)
				for path := range w.full {
					if w.listed[path] == "-" && w.full[path] != "-" {
						w.gaps++
					}
				}
				for _, call := range inj.calls {
					if b, seen := best[call.Op]; !seen || w.gaps > b.gaps {
						best[call.Op] = w
					}
				}
			}
			if len(best) == 0 {
				t.Fatal("no demo row's detail makes a read")
			}
			marked := false
			for _, op := range slices.Sorted(maps.Keys(best)) {
				w := best[op]
				dctx, inj := t261Demo()
				inj.fail = t576DenyOp(op)
				page := t261Open(t, td.ShortName, w.row, w.extra...)
				enriched, err := td.DetailEnrich(t.Context(), dctx, w.row)
				if _, partial := errors.AsType[domain.PartialDetailErr](err); !partial {
					t.Errorf("%s refused: error %v, want a partial answer", op, err)
				}
				page.handle(enriched, err)
				fills := t261Fills[td.ShortName][op]
				if fills == nil {
					fills = slices.Concat(w.extra, td.ComputedDetailPaths)
				}
				if log := strings.Join(page.ctrl.ErrorHistoryLines(), "\n"); !strings.Contains(log, op) {
					t.Errorf("%s refused: error log = %q, want the refusal", op, log)
				}
				for path, got := range render(page, w.extra) {
					switch {
					case strings.HasPrefix(got, t261NotRead):
						marked = true
						if !slices.Contains(fills, path) || w.listed[path] != "-" {
							t.Errorf("%s refused: %s row = %q, which that read does not fill; the list returned %q", op, path, got, w.listed[path])
						}
					case got != w.full[path] && (got != w.listed[path] || got == "-"):
						t.Errorf("%s refused: %s row = %q, want %q or %q", op, path, got, w.full[path], t261NotRead+"...")
					}
				}

				inj.fail, inj.calls = nil, nil
				again, err := td.DetailEnrich(t.Context(), dctx, enriched)
				page.handle(again, err)
				if err != nil || !slices.ContainsFunc(inj.calls, func(c t576Call) bool { return c.Op == op }) {
					t.Errorf("%s: the next open has error %v and calls %v, want the read made again", op, err, inj.calls)
				}
				if got := render(page, w.extra); !maps.Equal(got, w.full) {
					t.Errorf("%s: the next open shows %v, want %v", op, got, w.full)
				}
			}
			if _, listed := t261NoMemberOnDemo[td.ShortName]; marked == listed {
				t.Errorf("some row reads %q = %v, listed as having no such row = %v", t261NotRead, marked, listed)
			}
		})
	}
}
