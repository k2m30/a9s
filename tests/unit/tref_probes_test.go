package unit_test

import (
	"context"
	"errors"
	"go/ast"
	"path/filepath"
	"strings"
	"testing"

	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"

	"github.com/k2m30/a9s/v3/core/app"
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
