package unit_test

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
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
	c.ApplyDetailRelated([]app.DetailRelatedRow{{TargetType: "kms", DisplayName: "KMS Keys", Count: 2, ResourceIDs: []string{counted[0].ID, counted[1].ID}}})
	c.Apply(app.Action{Kind: app.ActionRelatedSelect, Arg: "0"})
	c.PatchListReapplyChecker(refRelatedDef(t, "lambda", "kms").Checker, src)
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
