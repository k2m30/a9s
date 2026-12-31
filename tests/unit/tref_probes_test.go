package unit_test

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codepipeline"
	cptypes "github.com/aws/aws-sdk-go-v2/service/codepipeline/types"
	elasticachetypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
	"github.com/k2m30/a9s/v3/tests/unit"
)

var withRows = unit.WithRows

// Whether a target exists is namedTargets' question: a resolver reads the same
// ID out of a reference whether or not the list it is given holds the row.
func TestTrefDev_ResolverDoesNotAskWhetherTheTargetExists(t *testing.T) {
	byType, _ := buildDemoTypeCache(t)
	checked := 0
	for _, td := range resource.AllResourceTypes() {
		for _, r := range byType[td.ShortName] {
			alone := domain.RefContext{AccountID: "123456789012", Region: "us-east-1"}
			beside := alone
			beside.Targets = []resource.Resource{{ID: "acme-other", Name: "acme-other", Type: td.ShortName}}
			id, _ := resource.ResolveRef(td.ShortName, r.ID, alone)
			got, _ := resource.ResolveRef(td.ShortName, r.ID, beside)
			if got != id {
				t.Errorf("%s %s reads as %q with no list and as %q over a list without it", td.ShortName, r.ID, id, got)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("the demo account holds no row")
	}
}

// Every other reader of a reference is here with why it does not count a named
// target: AWS answered the association, or the reference is compared or handed
// to a read.
var trefReaders = map[string]string{
	"checkACMELB":                     "AWS answered: InUseBy lists the load balancers",
	"checkACMAPIGW":                   "AWS answered: InUseBy lists the domain names",
	"checkCfnEBRule":                  "AWS answered: the stack's own resources",
	"checkECSTaskEC2":                 "AWS answered: the container instance's EC2 instance",
	"checkEKSASG":                     "AWS answered: the node groups' own Auto Scaling groups",
	"checkEKSEC2":                     "AWS answered: the instances of those groups",
	"lambdaEventSourceRefs":           "AWS answered: the function's event source mappings",
	"lambdaEventSourceMappingsNaming": "AWS answered: the function of an event source mapping",
	"checkTGLambda":                   "AWS answered: the registered targets",
	"checkTGWRole":                    "AWS keeps the service-linked role",
	"checkVPCER53":                    "AWS answered: the endpoint's own hosted zones",
	"checkASGSNS":                     "AWS answered: DescribeNotificationConfigurations, DescribeLifecycleHooks",
	"checkWAFELB":                     "AWS answered: ListResourcesForWebACL",
	"checkWAFAPIGW":                   "AWS answered: ListResourcesForWebACL",

	"associatedTargets": "owner",
	"matchRefs":         "owner",

	"checkApigwKMS":          "names the function GetFunction reads",
	"checkEbTG":              "names the load balancer DescribeLoadBalancers reads",
	"checkDdbLambda":         "compared with the open row",
	"checkKMSRole":           "compared with the open row",
	"checkSecretsCB":         "compared with the open row",
	"checkSecretsLogs":       "compared with the open row",
	"kmsRefNames":            "compared with the open row",
	"lambdaRefNamesFunction": "compared with the open row",
	"roleNameFromARN":        "compared with the open row",
	"s3URINames":             "compared with the open row",
	"secretRefNames":         "compared with the open row",
	"trailLogGroup":          "compared with the open row",
}

func TestTrefDev_NamedTargetsAreCountedInOnePlace(t *testing.T) {
	fset, files := t569ParseProd(t, "core/aws")
	seen := map[string]bool{}
	for path, f := range files {
		if filepath.ToSlash(filepath.Dir(path)) != "core/aws" || strings.HasPrefix(filepath.Base(path), "catalog_") {
			continue
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				src := t569Source(fset, call.Fun)
				if src != "resource.ResolveRef" && src != "associatedTargets" {
					return true
				}
				seen[fn.Name.Name] = true
				if trefReaders[fn.Name.Name] == "" {
					t.Errorf("%s: %s reads a reference with %s; a named target is counted by namedTargets", fset.Position(call.Pos()), fn.Name.Name, src)
				}
				return true
			})
		}
	}
	for name := range trefReaders {
		if !seen[name] {
			t.Errorf("trefReaders names %s, which reads no reference", name)
		}
	}
}

// A policy name is looked up under several paths: that one of them holds no
// such policy does not answer for one that could not be read.
func TestTrefDev_PolicyDenialOutlivesALaterNotFound(t *testing.T) {
	denied := errors.New("AccessDenied: iam:GetPolicy")
	clients, inj := refClients(), &t576Injector{}
	first := true
	inj.fail = func(_, op string, _ any) error {
		if op != "GetPolicy" {
			return nil
		}
		if first {
			first = false
			return denied
		}
		return &iamtypes.NoSuchEntityException{}
	}
	t576WrapClients(clients, inj)
	if _, err := resource.GetFetchByIDs("policy")(context.Background(), clients, []string{"AcmeReadOnly"}); err == nil || !strings.Contains(err.Error(), denied.Error()) {
		t.Errorf("err = %v, want the denial", err)
	}
}

// A counted row that was read by ID may be on no page of the type's list, and
// Enter opens the rows the count names.
func TestTrefDev_DrillKeepsTheCountedRowNoPageHolds(t *testing.T) {
	w := newTrefWorld(t, "kms")
	counted := w.page[:2]
	core := t567Core(t, w.clients)
	core.ExtendLazyResourceCache(map[string][]resource.Resource{"kms": counted})
	c := newBlessedController(t, core)
	src := trefLambda(func(*lambdatypes.FunctionConfiguration) {})
	c.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{ID: runtime.ScreenDetail}})
	c.EnsureDetailState(src, "lambda")
	c.ApplyDetailRelated([]app.DetailRelatedRow{{TargetType: "kms", DisplayName: "KMS Keys", Count: 2, Truncated: true, ResourceIDs: []string{counted[0].ID, counted[1].ID}}})
	c.Apply(app.Action{Kind: app.ActionRelatedSelect, Arg: "0"})
	handlePage(c, messages.ResourcesLoaded{ResourceType: "kms", Resources: w.page[1:2], Provenance: messages.FetchProvenanceFilteredList})
	if rows := c.Snapshot().Body.List.Rows; len(rows) != 2 {
		t.Errorf("the drill shows %d row(s), want the 2 counted", len(rows))
	}
}

// A source that names nothing of the target proves it by itself: no read is
// made, so a caller refused the target's list has no error to see.
func TestTrefDev_SourceThatNamesNothingMakesNoRead(t *testing.T) {
	bare := trefLambda(func(*lambdatypes.FunctionConfiguration) {})
	cluster := resource.Resource{ID: "acme-sessions", Name: "acme-sessions", Type: "redis", Fields: map[string]string{},
		RawStruct: elasticachetypes.ReplicationGroup{ReplicationGroupId: aws.String("acme-sessions")}}
	for _, tc := range []struct {
		src    resource.Resource
		target string
	}{{bare, "sg"}, {bare, "subnet"}, {cluster, "logs"}} {
		for _, denied := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s to %s, denied=%v", tc.src.Type, tc.target, denied), func(t *testing.T) {
				w := newTrefWorld(t, tc.target)
				if denied {
					w.listErr = errors.New("AccessDenied: the list")
				}
				got := trefRun(w.clients, "", tc.src, refRelatedDef(t, tc.src.Type, tc.target), resource.ResourceCache{})
				trefWantRow(t, got, "(0)")
				if err := trefReported(got); err != nil || w.reads() != 0 {
					t.Errorf("reported %v after %d read(s) of the list, want neither", err, w.reads())
				}
			})
		}
	}
}

// The startup probe's list is the type's list: a detail opened over it answers
// from it. The runtime hands it to a check without its key among the lists
// that were fetched in full.
func TestTrefDev_ProbedListIsNotReadAgain(t *testing.T) {
	for _, tc := range trefCases() {
		for _, present := range []bool{true, false} {
			if tc.byID && !present {
				continue
			}
			t.Run(fmt.Sprintf("%s, present=%v", tc.name, present), func(t *testing.T) {
				w := newTrefWorld(t, tc.target)
				id, badge, ids := tc.gone, "(0)", []string(nil)
				if present {
					id = w.page[0].ID
					badge, ids = "(1)", []string{id}
				}
				src := tc.src(id)
				op := runtime.DetailOperation{ID: domain.Gen(1_000_000 + trefOpID.Add(1)), ResourceType: src.Type, Resource: src, Clients: w.clients}
				got := runtime.RunRelatedDef(context.Background(), op, w.loaded(), nil, tc.def(t))
				trefWantRow(t, got, badge, ids...)
				if w.reads() != 0 {
					t.Errorf("the %s list was read %d time(s), want 0", tc.target, w.reads())
				}
			})
		}
	}
}

// An association AWS itself returned counts the rows Enter opens too: the
// mapping of a deleted queue names a queue the whole list lacks.
func TestTrefDev_AssociationWithoutARowIsNotCounted(t *testing.T) {
	const queueARN = "arn:aws:sqs:us-east-1:123456789012:acme-orders"
	fn := resource.Resource{ID: "acme-worker", Name: "acme-worker", Fields: map[string]string{}, RawStruct: lambdatypes.FunctionConfiguration{FunctionName: aws.String("acme-worker")}}
	for _, tc := range []struct {
		name      string
		rows      []resource.Resource
		truncated bool
		want      string
	}{
		{"the whole list lacks it", nil, false, "(0)"},
		{"the list holds it", []resource.Resource{{ID: "acme-orders", Name: "acme-orders"}}, false, "(1)"},
		{"the list stopped short", nil, true, "(1)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clients := &awsclient.ServiceClients{Region: "us-east-1", Lambda: trefMappings{arn: queueARN}}
			cache := resource.ResourceCache{"sqs": {Resources: tc.rows, IsTruncated: tc.truncated}}
			res := checkerByTarget(t, "lambda", "sqs")(context.Background(), clients, fn, cache)
			if got := claimCell(res); got != tc.want {
				t.Errorf("SQS row = %q, want %q", got, tc.want)
			}
		})
	}
}

// trefMappings answers ListEventSourceMappings with one queue.
type trefMappings struct {
	awsclient.LambdaAPI
	arn string
}

func (m trefMappings) ListEventSourceMappings(context.Context, *lambda.ListEventSourceMappingsInput, ...func(*lambda.Options)) (*lambda.ListEventSourceMappingsOutput, error) {
	return &lambda.ListEventSourceMappingsOutput{EventSourceMappings: []lambdatypes.EventSourceMappingConfiguration{{EventSourceArn: aws.String(m.arn)}}}, nil
}

// trefBuild is a pipeline that runs one CodeBuild project.
type trefBuild struct {
	awsclient.CodePipelineAPI
	project string
}

func (f trefBuild) GetPipeline(_ context.Context, in *codepipeline.GetPipelineInput, _ ...func(*codepipeline.Options)) (*codepipeline.GetPipelineOutput, error) {
	return &codepipeline.GetPipelineOutput{Pipeline: &cptypes.PipelineDeclaration{Name: in.Name, Stages: []cptypes.StageDeclaration{{
		Name: aws.String("Build"), Actions: []cptypes.ActionDeclaration{{Name: aws.String("Build"),
			ActionTypeId:  &cptypes.ActionTypeId{Category: cptypes.ActionCategoryBuild, Owner: cptypes.ActionOwnerAws, Provider: aws.String("CodeBuild"), Version: aws.String("1")},
			Configuration: map[string]string{"ProjectName": f.project}}}}}}}, nil
}

// trefEnter opens src's detail on one pivot, lands its answer and presses Enter
// on the row.
func trefEnter(t *testing.T, clients *awsclient.ServiceClients, src resource.Resource, def resource.RelatedDef, got messages.RelatedCheckResult) *app.Controller {
	t.Helper()
	c := newBlessedController(t, t567Core(t, clients))
	account := session.NewIdentityStore()
	account.Set(refAccount, nil)
	clients.SetIdentityStore(account)
	c.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{ID: runtime.ScreenDetail}})
	c.EnsureDetailState(src, src.Type)
	c.ApplyDetailRelated([]app.DetailRelatedRow{{TargetType: def.TargetType, DisplayName: def.DisplayName}})
	c.ApplyDetailRelatedResultIn(src.Type, "", src.ID, def.DisplayName, got.Result)
	c.Apply(app.Action{Kind: app.ActionRelatedSelect, Arg: "0"})
	if c.Snapshot().Body.List == nil {
		t.Fatalf("%s to %s: Enter on %q opened no list", src.Type, def.TargetType, trefBadge(got.Result))
	}
	return c
}

// trefDrill is trefEnter on what the pivot answers over w's list.
func trefDrill(t *testing.T, w *trefWorld, src resource.Resource, wantBadge string) *app.Controller {
	t.Helper()
	def := refRelatedDef(t, src.Type, w.target)
	got := trefRun(w.clients, "", src, def, resource.ResourceCache{})
	trefWantRow(t, got, wantBadge)
	return trefEnter(t, w.clients, src, def, got)
}

// "(0+)" says the target may be on a page not read yet, so the page that holds
// it shows it. The project's name is in the pipeline's definition, which a
// loaded page does not carry.
func TestTrefDev_DrillFindsTheTargetOnALaterPage(t *testing.T) {
	w := newTrefWorld(t, "cb")
	named := w.page[0]
	w.page, w.cut = w.page[1:], true
	w.clients.CodePipeline = trefBuild{w.clients.CodePipeline, named.ID}
	c := trefDrill(t, w, resource.Resource{ID: "acme-release", Name: "acme-release", Type: "pipeline", Fields: map[string]string{}}, "(0+)")

	handlePage(c, messages.ResourcesLoaded{ResourceType: "cb", Resources: w.page, Pagination: w.pagination(), Provenance: messages.FetchProvenanceFilteredList})
	if rows := c.Snapshot().Body.List.Rows; len(rows) != 0 {
		t.Errorf("the first page shows %d row(s), want 0", len(rows))
	}
	handlePage(c, messages.ResourcesLoaded{ResourceType: "cb", Resources: []resource.Resource{named}, Append: true, Provenance: messages.FetchProvenanceFilteredList})
	if rows := c.Snapshot().Body.List.Rows; len(rows) != 1 || rows[0].ResourceID != named.ID {
		t.Errorf("the page that holds %s shows %d row(s), want it alone", named.ID, len(rows))
	}
}

// A subscription delivers to another account's queue: the local queue of the
// same name is another queue, on every page.
func TestTrefDev_DrillShowsNoLocalNamesakeOfAForeignTarget(t *testing.T) {
	w := newTrefWorld(t, "sqs")
	name := w.page[0].ID
	endpoint := "arn:aws:sqs:us-east-1:" + refForeignAccount + ":" + name
	sub := resource.Resource{ID: "arn:aws:sns:us-east-1:123456789012:acme-orders:1", Name: "acme-orders", Type: "sns-sub",
		Fields: map[string]string{"protocol": "sqs", "endpoint": endpoint}}
	c := trefDrill(t, w, sub, "(0+)")
	handlePage(c, messages.ResourcesLoaded{ResourceType: "sqs", Resources: w.page, Provenance: messages.FetchProvenanceFilteredList})
	if rows := c.Snapshot().Body.List.Rows; len(rows) != 0 {
		t.Errorf("the drill shows %d row(s), want none: %s is another account's queue", len(rows), endpoint)
	}
}

// A page is matched by a client set that holds the session's identity and no
// service client: every checker answers from it without a call and without a
// panic.
func TestTrefDev_EveryCheckerMatchesAPageWithoutAClient(t *testing.T) {
	clients := refClients().IdentityIn("")
	byType, _ := buildDemoTypeCache(t)
	for _, td := range resource.AllResourceTypes() {
		for _, def := range resource.GetRelated(td.ShortName) {
			if def.Checker == nil {
				continue
			}
			page := resource.ResourceCache{def.TargetType: {Resources: byType[def.TargetType]}}
			for _, src := range byType[td.ShortName] {
				func() {
					defer func() {
						if r := recover(); r != nil {
							t.Errorf("%s to %s, row %s: %v", td.ShortName, def.TargetType, src.ID, r)
						}
					}()
					def.Checker(context.Background(), clients, src, page)
				}()
			}
		}
	}
}

// ArtifactStores maps a Region to its store, and a key ID alone is a key of
// that Region
// (https://docs.aws.amazon.com/codepipeline/latest/APIReference/API_PipelineDeclaration.html).
func TestTrefDev_BareKeyIDIsLookedUpInItsStoresRegion(t *testing.T) {
	w, home, away := trefRegions(t, "kms")
	held := w.page[0].ID
	away.KMS = w.clients.KMS
	home.CodePipeline = trefRegionalKey{home.CodePipeline, "eu-west-1", held}
	src := resource.Resource{ID: "acme-release", Name: "acme-release", Type: "pipeline", Fields: map[string]string{}}
	got := trefRun(home, "", src, refRelatedDef(t, "pipeline", "kms"), resource.ResourceCache{})
	trefWantRow(t, got, "(1)", held)
	if got.Result.Region() != "eu-west-1" {
		t.Errorf("Enter opens Region %q, want eu-west-1", got.Result.Region())
	}
}

type trefRegionalKey struct {
	awsclient.CodePipelineAPI
	region, key string
}

func (f trefRegionalKey) GetPipeline(_ context.Context, in *codepipeline.GetPipelineInput, _ ...func(*codepipeline.Options)) (*codepipeline.GetPipelineOutput, error) {
	return &codepipeline.GetPipelineOutput{Pipeline: &cptypes.PipelineDeclaration{Name: in.Name, ArtifactStores: map[string]cptypes.ArtifactStore{
		f.region: {Type: cptypes.ArtifactStoreTypeS3, Location: aws.String("acme-artifacts"), EncryptionKey: &cptypes.EncryptionKey{Type: cptypes.EncryptionKeyTypeKms, Id: aws.String(f.key)}},
	}}}, nil
}

// The volume field of a snapshot is a link until a whole volume list shows the
// volume is gone.
func TestTrefDev_VolumeLinkIsTakenAwayOnlyOverAWholeList(t *testing.T) {
	for _, truncated := range []bool{true, false} {
		t.Run(fmt.Sprintf("truncated=%v", truncated), func(t *testing.T) {
			b := newRefBench(t)
			c := refDetailController(t, b, "ebs")
			page := &resource.PaginationMeta{TotalHint: -1, IsTruncated: truncated}
			if truncated {
				page.NextToken = "page-2"
			}
			c.ApplyResourcesLoaded("ebs", b.byType["ebs"], page, false)
			openDetail(c, "ebs-snap", b.row(t, "ebs-snap", "snap-orphan00000000c"))
			if f := fieldAt(t, c.Snapshot().Body.Detail.Fields, "VolumeId"); f.IsNavigable != truncated {
				t.Errorf("VolumeId is a link: %v, want %v", f.IsNavigable, truncated)
			}
		})
	}
}

// One read of several that is refused beside found rows leaves a lower bound,
// and the operator learns what was refused.
func TestTrefDev_RefusedReadBesideFoundRowsIsReported(t *testing.T) {
	denied := errors.New("AccessDenied: this one call")
	for _, tc := range []struct{ source, target, op string }{
		{"eks", "ec2", "DescribeNodegroup"},
		{"eks", "ami", "DescribeLaunchTemplateVersions"},
		{"apigw", "acm", "GetApiMappings"},
		{"cf", "s3", "GetDistributionConfig"},
		{"elb", "acm", "DescribeListenerCertificates"},
		{"iam-group", "policy", "ListGroupPolicies"},
	} {
		t.Run(tc.source+" to "+tc.target, func(t *testing.T) {
			b := newRefBench(t)
			found := false
			for _, src := range b.byType[tc.source] {
				clients, inj := refClients(), &t576Injector{}
				refused := false
				inj.fail = func(_, op string, _ any) error {
					if op != tc.op || refused {
						return nil
					}
					refused = true
					return denied
				}
				t576WrapClients(clients, inj)
				got := trefRun(clients, "", t567Typed(src, tc.source), refRelatedDef(t, tc.source, tc.target), b.cache)
				if !refused || got.Result.Count() == 0 {
					continue
				}
				found = true
				if err := trefReported(got); err == nil || !strings.Contains(err.Error(), "AccessDenied") || !got.Result.Truncated() {
					t.Errorf("%s reads %q and reports %v, want a lower bound and the refused %s", src.ID, trefBadge(got.Result), err, tc.op)
				}
			}
			if !found {
				t.Fatalf("no demo %s finds a %s beside a refused %s", tc.source, tc.target, tc.op)
			}
		})
	}
}

// trefScansWithMore lists the pivots found by scanning rows whose match needs
// more than the row: an AWS call for each, or a list of another type. A page is
// matched without either, so its drill shows no new row. It may only shrink.
var trefScansWithMore = map[string]string{ // source: targets
	"acm":      "r53",
	"alarm":    "logs waf",
	"ami":      "asg",
	"cb":       "pipeline",
	"dbc-snap": "backup",
	"dbi-snap": "backup",
	"eb":       "tg",
	"ec2":      "tg",
	"ecr":      "lambda pipeline",
	"ecs-svc":  "ecr sfn",
	"efs":      "lambda",
	"kinesis":  "ddb",
	"lambda":   "apigw eb-rule ecr tg",
	"logs":     "alarm",
	"r53":      "acm cf elb",
	"rtb":      "subnet",
	"secrets":  "eb",
	"ses":      "eb-rule",
	"waf":      "alarm",
}

// The list Enter opens is the answer the panel gave: a target that is on page
// two of its list shows when that page loads, on every pivot that names its
// target, and matching the page asks AWS nothing.
func TestTrefDev_EveryPivotsTargetOnPageTwoIsInTheDrill(t *testing.T) {
	byType, whole := buildDemoTypeCache(t)
	account := refClients()
	drilled := 0
	for _, td := range resource.AllResourceTypes() {
		for _, def := range td.Related {
			if td.ShortName == "ct-events" || def.TargetType == "ct-events" || def.Checker == nil || resource.GetFetchByIDs(def.TargetType) != nil {
				continue
			}
			for _, src := range byType[td.ShortName] {
				src.Type = td.ShortName
				held := def.Checker(context.Background(), account, src, whole)
				ids := held.ResourceIDs()
				if held.Region() != "" || held.Truncated() || held.EffectiveState() != domain.RelatedResolved || len(ids) == 0 {
					continue
				}
				isHeld := func(r resource.Resource) bool { return slices.Contains(ids, r.ID) }
				second := slices.DeleteFunc(slices.Clone(byType[def.TargetType]), func(r resource.Resource) bool { return !isHeld(r) })
				first := slices.DeleteFunc(slices.Clone(byType[def.TargetType]), isHeld)
				cache := maps.Clone(whole)
				more := &resource.PaginationMeta{IsTruncated: true, NextToken: "page-2", TotalHint: -1}
				cache[def.TargetType] = resource.ResourceCacheEntry{Resources: first, IsTruncated: true, Pagination: more}
				got := trefRun(account, "", src, def, cache)
				if len(second) != len(ids) || got.Result.Count() > 0 || !got.Result.Truncated() {
					continue // an answer AWS gave, or a row every page may add to
				}
				drilled++
				clients, inj := refClients(), &t576Injector{}
				t576WrapClients(clients, inj)
				c := trefEnter(t, clients, src, def, got)
				calls := len(inj.calls)
				handlePage(c, messages.ResourcesLoaded{ResourceType: def.TargetType, Resources: first, Pagination: more, Provenance: messages.FetchProvenanceFilteredList})
				handlePage(c, messages.ResourcesLoaded{ResourceType: def.TargetType, Resources: second, Append: true, Provenance: messages.FetchProvenanceFilteredList})
				rows := c.Snapshot().Body.List.Rows
				needsMore := got.Result.Scans() && slices.Contains(strings.Fields(trefScansWithMore[td.ShortName]), def.TargetType)
				if found := len(rows) == len(ids); found == needsMore {
					t.Errorf("%s to %s (scans %v, listed %v): %s names %v on page two, and the drill shows %d row(s)", td.ShortName, def.TargetType, got.Result.Scans(), needsMore, src.ID, ids, len(rows))
				}
				if n := len(inj.calls) - calls; n != 0 {
					t.Errorf("%s to %s: matching two pages made %d AWS call(s)", td.ShortName, def.TargetType, n)
				}
				break
			}
		}
	}
	if drilled == 0 {
		t.Fatal("no pivot was drilled")
	}
	t.Logf("%d pivots drilled", drilled)
}
