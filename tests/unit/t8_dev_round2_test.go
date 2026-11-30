package unit

import (
	"context"
	"go/ast"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	eventbridgetypes "github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
	kafkatypes "github.com/aws/aws-sdk-go-v2/service/kafka/types"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	smithy "github.com/aws/smithy-go"
	"golang.org/x/tools/go/packages"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

var t8dvDenied = &smithy.GenericAPIError{Code: "AccessDenied", Message: "not authorized"}

func t8dvNoSources(c resource.ResourceCache) resource.ResourceCache {
	for _, short := range []string{"lambda", "sns-sub", "eb-rule"} {
		c[short] = t8Complete([]resource.Resource{})
	}
	return c
}

// A queue whose attributes could not be read may be the one whose redrive
// policy targets this queue, so a list holding it decides no "no DLQ".
func TestT8Dev_DegradedQueueLeavesDeadLetterTargetsUndecided(t *testing.T) {
	f := t8DeadLetterQueues()
	rows := t8SQSRows(t, f)
	for i, r := range rows {
		if r.ID == "acme-orders" {
			rows[i] = awsclient.DegradedDetails("sqs", r.ID, t8dvDenied)
		}
	}
	res := t8Enrich(t, "sqs", &awsclient.ServiceClients{SQS: f}, rows, t8dvNoSources(resource.ResourceCache{"sqs": t8Complete(rows)}))
	folded := t8Fold(t, "sqs", rows, res)
	for _, id := range []string{"acme-orders-dlq", "acme-events"} {
		t8RequireCodes(t, folded[id], nil, []domain.FindingCode{t8SQSMissingDLQ})
		if got := res.TruncatedIDs[id]; got != "sqs list incomplete" {
			t.Errorf("%s TruncatedIDs = %q, want %q", id, got, "sqs list incomplete")
		}
	}
}

func TestT8Dev_QueueNoSourceNamesCarriesTheFinding(t *testing.T) {
	f := t8DeadLetterQueues()
	rows := t8SQSRows(t, f)
	res := t8Enrich(t, "sqs", &awsclient.ServiceClients{SQS: f}, rows, t8dvNoSources(resource.ResourceCache{"sqs": t8Complete(rows)}))
	folded := t8Fold(t, "sqs", rows, res)
	t8RequireCodes(t, folded["acme-events"], []domain.FindingCode{t8SQSMissingDLQ}, nil)
	t8RequireCodes(t, folded["acme-orders-dlq"], nil, []domain.FindingCode{t8SQSMissingDLQ})
}

type t8dvSNS struct {
	awsclient.SNSAPI
	subs  []snstypes.Subscription
	attrs map[string]map[string]string
}

func (f *t8dvSNS) ListSubscriptions(context.Context, *sns.ListSubscriptionsInput, ...func(*sns.Options)) (*sns.ListSubscriptionsOutput, error) {
	return &sns.ListSubscriptionsOutput{Subscriptions: f.subs}, nil
}

func (f *t8dvSNS) GetSubscriptionAttributes(_ context.Context, in *sns.GetSubscriptionAttributesInput, _ ...func(*sns.Options)) (*sns.GetSubscriptionAttributesOutput, error) {
	return &sns.GetSubscriptionAttributesOutput{Attributes: f.attrs[aws.ToString(in.SubscriptionArn)]}, nil
}

type t8dvEventBridge struct {
	awsclient.EventBridgeAPI
	targets map[string][]eventbridgetypes.Target
	err     error
}

func (f *t8dvEventBridge) ListTargetsByRule(_ context.Context, in *eventbridge.ListTargetsByRuleInput, _ ...func(*eventbridge.Options)) (*eventbridge.ListTargetsByRuleOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &eventbridge.ListTargetsByRuleOutput{Targets: f.targets[aws.ToString(in.Rule)]}, nil
}

func t8dvRule(name string) resource.Resource {
	arn := "arn:aws:events:us-east-1:123456789012:rule/" + name
	return resource.Resource{
		ID: name, Name: name,
		Fields:    map[string]string{"name": name, "event_bus": "default", "arn": arn, "state": "ENABLED"},
		RawStruct: eventbridgetypes.Rule{Name: aws.String(name), Arn: aws.String(arn), EventBusName: aws.String("default"), State: eventbridgetypes.RuleStateEnabled},
	}
}

// A queue a Lambda function, an SNS subscription or an EventBridge target
// names as its dead-letter target is a dead-letter queue and needs none of its
// own; a source list not read in full, or a target read that failed, leaves
// the queues no read source names undecided.
func TestT8Dev_NonQueueDeadLetterSourcesClearTheFinding(t *testing.T) {
	f := newT8SQS(map[string]map[string]string{
		"acme-fn-dlq": {}, "acme-sub-dlq": {}, "acme-rule-dlq": {}, "acme-events": {},
	})
	rows := t8SQSRows(t, f)

	fn := pw1LambdaFn("acme-ingest", nil)
	fn.DeadLetterConfig.TargetArn = aws.String(w5QueueARN("acme-fn-dlq"))
	fns, err := BindPage("lambda")(awsclient.FetchLambdaFunctionsPage(context.Background(), &pw1LambdaListFake{functions: []lambdatypes.FunctionConfiguration{fn}}, ""))
	if err != nil {
		t.Fatalf("FetchLambdaFunctionsPage: %v", err)
	}

	const subARN = "arn:aws:sns:us-east-1:123456789012:acme-alerts:6b0e71bd-7e97-4d97-80ce-4a0994e55286"
	snsFake := &t8dvSNS{
		subs: []snstypes.Subscription{{
			SubscriptionArn: aws.String(subARN), TopicArn: aws.String("arn:aws:sns:us-east-1:123456789012:acme-alerts"),
			Protocol: aws.String("https"), Endpoint: aws.String("https://hooks.acme.example/alerts"), Owner: aws.String("123456789012"),
		}},
		attrs: map[string]map[string]string{subARN: {"RedrivePolicy": `{"deadLetterTargetArn":"` + w5QueueARN("acme-sub-dlq") + `"}`}},
	}
	subs, err := BindPage("sns-sub")(awsclient.FetchSNSSubscriptionsPage(context.Background(), snsFake, ""))
	if err != nil {
		t.Fatalf("FetchSNSSubscriptionsPage: %v", err)
	}

	ebFake := &t8dvEventBridge{targets: map[string][]eventbridgetypes.Target{"acme-nightly": {{
		Id: aws.String("1"), Arn: aws.String("arn:aws:lambda:us-east-1:123456789012:function:acme-ingest"),
		DeadLetterConfig: &eventbridgetypes.DeadLetterConfig{Arn: aws.String(w5QueueARN("acme-rule-dlq"))},
	}}}}
	rules := []resource.Resource{t8dvRule("acme-nightly")}

	cache := resource.ResourceCache{"sqs": t8Complete(rows), "lambda": t8Complete(fns.Resources), "sns-sub": t8Complete(subs.Resources), "eb-rule": t8Complete(rules)}
	clients := &awsclient.ServiceClients{SQS: f, SNS: snsFake, EventBridge: ebFake}
	folded := t8Fold(t, "sqs", rows, t8Enrich(t, "sqs", clients, rows, cache))
	for _, id := range []string{"acme-fn-dlq", "acme-sub-dlq", "acme-rule-dlq"} {
		t8RequireCodes(t, folded[id], nil, []domain.FindingCode{t8SQSMissingDLQ})
	}
	t8RequireCodes(t, folded["acme-events"], []domain.FindingCode{t8SQSMissingDLQ}, nil)

	failing := &awsclient.ServiceClients{SQS: f, SNS: snsFake, EventBridge: &t8dvEventBridge{err: t8dvDenied}}
	res, err := awsclient.EnrichSQSAttributes(context.Background(), failing, rows, cache)
	if err == nil || !strings.Contains(err.Error(), "ListTargetsByRule") {
		t.Errorf("a refused ListTargetsByRule must reach the error log; got %v", err)
	}
	for _, id := range []string{"acme-rule-dlq", "acme-events"} {
		t8RequireCodes(t, t8Fold(t, "sqs", rows, res)[id], nil, []domain.FindingCode{t8SQSMissingDLQ})
		if got := res.TruncatedIDs[id]; got != "ListTargetsByRule" {
			t.Errorf("%s TruncatedIDs = %q, want %q", id, got, "ListTargetsByRule")
		}
	}

	delete(cache, "lambda")
	res = t8Enrich(t, "sqs", clients, rows, cache)
	if got := res.TruncatedIDs["acme-events"]; got != "lambda list incomplete" {
		t.Errorf("acme-events TruncatedIDs with no lambda list = %q, want %q", got, "lambda list incomplete")
	}
}

// Two queues that dead-letter into each other are each other's one related
// queue: the forward target and the reverse source are the same row.
func TestT8Dev_TwoQueueRedriveCycleCountsOnce(t *testing.T) {
	f := newT8SQS(map[string]map[string]string{
		"acme-a": {"RedrivePolicy": `{"deadLetterTargetArn":"` + w5QueueARN("acme-b") + `","maxReceiveCount":3}`},
		"acme-b": {"RedrivePolicy": `{"deadLetterTargetArn":"` + w5QueueARN("acme-a") + `","maxReceiveCount":3}`},
	})
	rows := t8SQSRows(t, f)
	cache := resource.ResourceCache{"sqs": t8Complete(rows)}
	for _, r := range rows {
		got := t8Checker(t, "sqs", "sqs")(context.Background(), &awsclient.ServiceClients{SQS: f}, r, cache)
		if got.Count() != 1 || len(got.ResourceIDs()) != 1 {
			t.Errorf("%s sqs pivot = %v (count %d), want the other queue once", r.ID, got.ResourceIDs(), got.Count())
		}
	}
}

type t8dvVersionsEC2 struct {
	*t8EC2
	all map[string][]ec2types.LaunchTemplateVersion
	err error
}

func (f *t8dvVersionsEC2) DescribeLaunchTemplateVersions(ctx context.Context, in *ec2.DescribeLaunchTemplateVersionsInput, opts ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplateVersionsOutput, error) {
	if len(in.Versions) > 0 {
		return f.t8EC2.DescribeLaunchTemplateVersions(ctx, in, opts...)
	}
	if f.err != nil {
		return nil, f.err
	}
	return &ec2.DescribeLaunchTemplateVersionsOutput{LaunchTemplateVersions: f.all[aws.ToString(in.LaunchTemplateId)]}, nil
}

// An Auto Scaling group launches "The version number, $Latest, or $Default"
// of a template, so a group only a non-default version names is in use; a
// version read that failed leaves an unnamed group undecided.
func TestT8Dev_GroupNamedByANonDefaultTemplateVersionIsNotUnused(t *testing.T) {
	base := t8SGBench()
	const ltID = "lt-0a1b2c3d4e5f60101"
	f := &t8dvVersionsEC2{t8EC2: base, all: map[string][]ec2types.LaunchTemplateVersion{ltID: {
		base.versions[ltID],
		{LaunchTemplateId: aws.String(ltID), VersionNumber: aws.Int64(2), DefaultVersion: aws.Bool(false),
			LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{ImageId: aws.String("ami-0a1b2c3d4e5f60801"), SecurityGroupIds: []string{t8SGStale}}},
	}}}
	sgs, enis, lts := t8SGLists(t, base)
	cache := resource.ResourceCache{"sg": t8Complete(sgs), "eni": t8Complete(enis), "lt": t8Complete(lts)}

	rows := t8Fold(t, "sg", sgs, t8Enrich(t, "sg", &awsclient.ServiceClients{EC2: f}, sgs, cache))
	t8RequireCodes(t, rows[t8SGStale], nil, []domain.FindingCode{t8SGUnused})

	f.err = t8dvDenied
	res, _ := awsclient.EnrichSGUsage(context.Background(), &awsclient.ServiceClients{EC2: f}, sgs, cache) //nolint:errcheck // the refused read is an input; its row state is asserted
	t8RequireCodes(t, t8Fold(t, "sg", sgs, res)[t8SGStale], nil, []domain.FindingCode{t8SGUnused})
	if got := res.TruncatedIDs[t8SGStale]; got != "DescribeLaunchTemplateVersions" {
		t.Errorf("%s TruncatedIDs = %q, want %q", t8SGStale, got, "DescribeLaunchTemplateVersions")
	}
}

// A template whose default version could not be read may launch with any
// group, so a list holding it decides no "unused".
func TestT8Dev_DegradedTemplateLeavesGroupsUndecided(t *testing.T) {
	f := t8SGBench()
	sgs, enis, lts := t8SGLists(t, f)
	lts = append(lts, awsclient.DegradedDetails("lt", "lt-0a1b2c3d4e5f60199", t8dvDenied))
	cache := resource.ResourceCache{"sg": t8Complete(sgs), "eni": t8Complete(enis), "lt": t8Complete(lts)}
	res := t8Enrich(t, "sg", &awsclient.ServiceClients{EC2: f}, sgs, cache)
	t8RequireCodes(t, t8Fold(t, "sg", sgs, res)[t8SGStale], nil, []domain.FindingCode{t8SGUnused})
	if got := res.TruncatedIDs[t8SGStale]; got != "lt list incomplete" {
		t.Errorf("%s TruncatedIDs = %q, want %q", t8SGStale, got, "lt list incomplete")
	}
}

// The runtimes page's deprecation cell is a date or "Not scheduled"; any other
// text is a page the section cannot read, never drift, and two cells on one
// line keep their places.
func TestT8Dev_CheckDepsUnreadableDateCellExitsTwo(t *testing.T) {
	for name, page := range map[string]string{
		"full month name": strings.Replace(depsRuntimePageCurrent, "Dec 15, 2025", "December 15, 2025", 1),
		"footnote":        strings.Replace(depsRuntimePageCurrent, "Not scheduled", "TBD (see note 2)", 1),
	} {
		t.Run(name, func(t *testing.T) {
			f := newDepsFixture(t, "1.26.5")
			f.workflow(t, "ci.yml", depsWorkflowCurrent)
			f.goStub(t, depsModulesCurrent, depsGoVersionsCurrent)
			f.ghStub(t, map[string]string{"actions/checkout": "v7.0.0"})
			f.lambdaRuntimes(t, depsRuntimeTableCurrent, page)
			res := f.run(t)
			res.requireCode(t, depsExitSkipped)
			res.requireLine(t, "SKIP", "lambda")
			res.requireNoLine(t, "lambda runtime", "->")
		})
	}

	f := newDepsFixture(t, "1.26.5")
	f.workflow(t, "ci.yml", depsWorkflowCurrent)
	f.goStub(t, depsModulesCurrent, depsGoVersionsCurrent)
	f.ghStub(t, map[string]string{"actions/checkout": "v7.0.0"})
	oneLine := strings.Replace(depsRuntimePageCurrent, "</table>",
		`<tr><td>Node.js 26</td><td><code>nodejs26.x</code></td><td>Amazon Linux 2023</td><td>Apr 30, 2029</td></tr>
</table>`, 1)
	f.lambdaRuntimes(t, depsRuntimeTableCurrent, oneLine)
	res := f.run(t)
	res.requireLine(t, "lambda runtime", "nodejs26.x", "missing", "->", "2029-04-30")
}

// A cluster on a version AWS does not list, or whose catalogue read failed,
// is marked not inspected exactly as dbi and msk mark theirs.
func TestT8Dev_EKSUnknownVersionIsNotInspected(t *testing.T) {
	clusters := map[string]*ekstypes.Cluster{
		"acme-unpublished": w6bEKSCluster("acme-unpublished", "1.99"),
		"acme-current":     w6bEKSCluster("acme-current", "1.33"),
	}
	order := []string{"acme-unpublished", "acme-current"}

	listing := &w6bEKSFake{order: order, clusters: clusters, versions: w6bEKSSupportedVersions()}
	rs := w6bFetchEKS(t, listing)
	res := t8Enrich(t, "eks", &awsclient.ServiceClients{EKS: listing}, rs, nil)
	if got := res.TruncatedIDs["acme-unpublished"]; got != "version not listed by AWS" {
		t.Errorf("acme-unpublished TruncatedIDs = %q, want %q", got, "version not listed by AWS")
	}
	if _, marked := res.TruncatedIDs["acme-current"]; marked {
		t.Errorf("acme-current is on a listed version, yet it is marked not inspected (%v)", res.TruncatedIDs)
	}

	refusing := &w6bEKSFake{order: order, clusters: clusters, versionsErr: cxEKSDenied()}
	failed := w6bFetchEKS(t, refusing)
	e, _ := awsclient.Wave2EnricherFor("eks")
	res, err := e.Run(context.Background(), &awsclient.ServiceClients{EKS: refusing}, failed, nil, false, nil)
	if err == nil {
		t.Error("the refused DescribeClusterVersions is not reported as the pass's failure")
	}
	for _, name := range order {
		if got := res.TruncatedIDs[name]; got != "eks:DescribeClusterVersions denied" {
			t.Errorf("%s TruncatedIDs after a refused read = %q, want %q", name, got, "eks:DescribeClusterVersions denied")
		}
	}
}

// Only the event invoke configuration of the unpublished version applies to
// the events the row's dead-letter setting covers; an alias's on-failure
// destination does not.
func TestT8Dev_AliasOnFailureDestinationDoesNotClearNoDLQ(t *testing.T) {
	fn := pw1LambdaFn("acme-ingest", nil)
	fn.DeadLetterConfig = nil
	fake := &pw1LambdaPostureFake{invokeConfigs: map[string]lambdatypes.FunctionEventInvokeConfig{"acme-ingest": {
		FunctionArn: aws.String("arn:aws:lambda:us-east-1:123456789012:function:acme-ingest:prod"),
		DestinationConfig: &lambdatypes.DestinationConfig{
			OnFailure: &lambdatypes.OnFailure{Destination: aws.String("arn:aws:sqs:us-east-1:123456789012:acme-ingest-failures")},
		},
	}}}
	page, err := BindPage("lambda")(awsclient.FetchLambdaFunctionsPage(context.Background(), &pw1LambdaListFake{functions: []lambdatypes.FunctionConfiguration{fn}}, ""))
	if err != nil {
		t.Fatalf("FetchLambdaFunctionsPage: %v", err)
	}
	rows := t8Fold(t, "lambda", page.Resources, t8Enrich(t, "lambda", &awsclient.ServiceClients{Lambda: fake}, page.Resources, nil))
	t8RequireCodes(t, rows["acme-ingest"], []domain.FindingCode{t8LambdaNoDLQ}, nil)
}

// A client that cannot list Kafka versions leaves the version check
// unanswered and the posture checks standing.
func TestT8Dev_MSKWithoutVersionListIsNotInspected(t *testing.T) {
	fake := &fakeMSKDescribeClusterV2{Results: map[string]*kafkatypes.Cluster{
		mskARN2: provisionedCluster(mskARN2, "2.6.2", kafkatypes.ClientBrokerPlaintext),
	}}
	res, _ := awsclient.EnrichMSKCluster(context.Background(), &awsclient.ServiceClients{MSK: struct{ awsclient.MSKAPI }{fake}}, mskClusterResources(mskARN2), nil) //nolint:errcheck // a missing call is the input; its row state is asserted
	if got := res.TruncatedIDs[mskName2]; got != "ListKafkaVersions" {
		t.Errorf("%s TruncatedIDs = %q, want %q", mskName2, got, "ListKafkaVersions")
	}
	if _, ok := w2Find(res.Findings[mskName2], "msk.encryption-not-tls"); !ok {
		t.Errorf("%s: the encryption check must still answer; findings %+v", mskName2, res.Findings[mskName2])
	}
}

// A snapshot an image holds is not an orphan whatever the volume list holds.
func TestT8Dev_HeldSnapshotIsNotOrphanedOnAnUnreadParentList(t *testing.T) {
	f := newT8EC2(t8Snapshot(t8BackingSnap, "vol-0a1b2c3d4e5f60899", 400*24*time.Hour, true, "image build", ""))
	f.images = []ec2types.Image{t8Image(t8ImageID, t8BackingSnap)}
	snaps := t8SnapRows(t, f)
	res := t8Enrich(t, "ebs-snap", &awsclient.ServiceClients{EC2: f}, snaps, resource.ResourceCache{"ami": t8Complete(t8AMIRows(t, f))})
	t8RequireCodes(t, t8Fold(t, "ebs-snap", snaps, res)[t8BackingSnap], nil, []domain.FindingCode{"ebs-snap.orphan"})
	if got, marked := res.TruncatedIDs[t8BackingSnap]; marked && got == "ebs list incomplete" {
		t.Errorf("%s is held by an image, yet it is marked %q", t8BackingSnap, got)
	}
}

// A route table whose details could not be read may hold the route, so the
// peering check reads the rtb list only through completeList.
func TestT8Dev_DegradedRouteTableLeavesPeeringUndecided(t *testing.T) {
	const pcx = "pcx-0a1b2c3d4e5f60801"
	peering := resource.Resource{ID: pcx, Name: pcx, Fields: map[string]string{"status": "active"}}
	rtbs := []resource.Resource{awsclient.DegradedDetails("rtb", "rtb-0a1b2c3d4e5f60801", t8dvDenied)}
	res, _ := awsclient.EnrichVpcPeerRoutes(context.Background(), &awsclient.ServiceClients{}, []resource.Resource{peering}, resource.ResourceCache{"rtb": t8Complete(rtbs)}) //nolint:errcheck // a cache scan returns no error
	if len(res.Findings[pcx]) > 0 {
		t.Errorf("%s judged from a route table nobody read: %+v", pcx, res.Findings[pcx])
	}
	if got := res.TruncatedIDs[pcx]; got != "rtb list incomplete" {
		t.Errorf("%s TruncatedIDs = %q, want %q", pcx, got, "rtb list incomplete")
	}
}

// A finding file reads another type's cached list only through completeList
// or completeIDList: the raw readers are the related panel's.
func TestT8Dev_FindingFilesReadListsThroughCompleteList(t *testing.T) {
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo,
		Dir:  filepath.Join("..", ".."),
	}
	pkgs, err := loadPackagesOnce(cfg, pagingGuardAWSPkg)
	if err != nil || len(pkgs) != 1 || len(pkgs[0].Errors) > 0 {
		t.Fatalf("load %s: %v %v", pagingGuardAWSPkg, err, pkgs)
	}
	raw := map[string]bool{"cachedRelatedList": true, "cachedTypedRows": true, "CachedList": true}
	allowed := map[string]bool{"issue_enrichment.go:completeIDList": true, "ref_ids.go:refContext": true}
	var sites []string
	pkg := pkgs[0]
	for _, file := range pkg.Syntax {
		base := filepath.Base(pkg.Fset.Position(file.Pos()).Filename)
		if strings.Contains(base, "_related") || base == "related_fetch.go" || base == "related_shared.go" {
			continue
		}
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || allowed[base+":"+fd.Name.Name] {
				continue
			}
			ast.Inspect(fd, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				fun := call.Fun
				if ix, ok := fun.(*ast.IndexExpr); ok {
					fun = ix.X
				}
				if id, ok := fun.(*ast.Ident); ok && raw[id.Name] {
					sites = append(sites, pkg.Fset.Position(call.Pos()).String()+" "+fd.Name.Name+" calls "+id.Name)
				}
				return true
			})
		}
	}
	slices.Sort(sites)
	if len(sites) > 0 {
		t.Errorf("%d finding-side reads of a cached list bypass completeList:\n  %s", len(sites), strings.Join(sites, "\n  "))
	}
}

func t8dvDemoCore(t *testing.T, short string) (*runtime.Core, *awsclient.ServiceClients) {
	t.Helper()
	clients := demo.NewServiceClients()
	td := resource.FindResourceType(short)
	if td == nil {
		t.Fatalf("%s is not registered", short)
	}
	rows, ok := DrainFixtures(t, *td, clients)
	if !ok {
		t.Fatalf("the %s demo fixtures drained no rows", short)
	}
	sess := session.New()
	sess.Clients = clients
	core := runtime.New(sess, catalog.All())
	core.Session().RowStore.Observe(short, rows, nil, session.OriginProbe, false)
	return core, clients
}

// A type that declares its own list among its reads is judged from the list
// the session holds, in one pass that waits on nothing, and its own answer
// schedules no second pass of the same type.
func TestT8Dev_SelfReadingEnricherRunsOnceAndReschedulesNothing(t *testing.T) {
	for _, short := range []string{"sqs", "sg"} {
		t.Run(short, func(t *testing.T) {
			core, clients := t8dvDemoCore(t, short)
			got := core.ProbeEnrichment(context.Background(), clients, short)
			if got.Err != nil {
				t.Fatalf("%s pass: %v", short, got.Err)
			}
			for id, check := range got.TruncatedIDs {
				if check == awsclient.CheckDeadline {
					t.Errorf("%s marked %q: the pass waited instead of reading the list the session holds", id, check)
				}
			}
			_, tasks := core.HandleEvent(messages.EnrichmentChecked{
				ResourceType: short, Findings: got.Findings, AttentionDetails: got.AttentionDetails,
				FieldUpdates: got.FieldUpdates, TruncatedIDs: got.TruncatedIDs,
			})
			if scopes := probeEnrichScopes(tasks); slices.Contains(scopes, short) {
				t.Errorf("%s's own answer scheduled another %s pass: %v", short, short, scopes)
			}
		})
	}
}

// Logs opened first in a fresh session: the trail list the trail-delivery
// check declares is read before the check, so the groups are judged.
func TestT8Dev_LogsOpenedFirstReadsTheTrailList(t *testing.T) {
	core, clients := t8dvDemoCore(t, "logs")
	got := core.ProbeEnrichment(context.Background(), clients, "logs")
	for id, check := range got.TruncatedIDs {
		if check == "trail list incomplete" {
			t.Errorf("%s marked %q: the declared trail read did not run", id, check)
		}
	}
	judged := 0
	for _, fs := range got.Findings {
		if slices.ContainsFunc(fs, func(f domain.Finding) bool { return f.Code == "logs.missing-metric-filters" }) {
			judged++
		}
	}
	if judged == 0 {
		t.Error("no demo log group a trail delivers to was judged for metric filters")
	}
}

// t8dvPagedLT answers DescribeLaunchTemplates with one page and a
// continuation token, the shape an account with more templates than a page
// holds returns.
type t8dvPagedLT struct{ awsclient.EC2API }

func (f t8dvPagedLT) DescribeLaunchTemplates(ctx context.Context, in *ec2.DescribeLaunchTemplatesInput, opts ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplatesOutput, error) {
	out, err := f.EC2API.DescribeLaunchTemplates(ctx, in, opts...)
	if err == nil {
		out.NextToken = aws.String("page-2")
	}
	return out, err
}

// An operator who opened only the group list in an account with more
// templates than one page holds sees each group no read row names marked
// "lt list incomplete": the declared read holds the first page, and the mark
// names the list that would decide the group.
func TestT8Dev_FirstPageTemplateReadNamesTheListToOpen(t *testing.T) {
	core, clients := t8dvDemoCore(t, "sg")
	clients.EC2 = t8dvPagedLT{clients.EC2}
	got := core.ProbeEnrichment(context.Background(), clients, "sg")
	marked := 0
	for _, check := range got.TruncatedIDs {
		if check == "lt list incomplete" {
			marked++
		}
	}
	if marked == 0 {
		t.Errorf("the lt read held one page of several, yet no group is marked %q: %v", "lt list incomplete", got.TruncatedIDs)
	}
	for _, fs := range got.Findings {
		if slices.ContainsFunc(fs, func(f domain.Finding) bool { return f.Code == t8SGUnused }) {
			t.Errorf("a group was reported unused from a first page of templates: %+v", fs)
		}
	}
}
