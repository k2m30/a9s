package unit

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	apigwtypes "github.com/aws/aws-sdk-go-v2/service/apigateway/types"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	apigwv2types "github.com/aws/aws-sdk-go-v2/service/apigatewayv2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/iampolicy"
	"github.com/k2m30/a9s/v3/core/resource"
)

func cxR2Doc(t *testing.T, statements ...map[string]any) iampolicy.Document {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"Version": "2012-10-17", "Statement": statements})
	if err != nil {
		t.Fatal(err)
	}
	d, err := iampolicy.Parse(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func cxR2(effect, action, key string, resources ...string) map[string]any {
	return map[string]any{"Effect": effect, "Action": action, key: resources}
}

// An action is granted on a resource only where an Allow reaches it and no
// unconditional Deny does: Denies are taken from the granted resources
// together, a Deny's pattern covers every resource it matches, and the
// permissions boundary meets the grant's resources before the Denies apply.
func TestCxDev_ResourceScopeIsDecidedOnTheResourcesTogether(t *testing.T) {
	const key = "iam:CreateAccessKey"
	user := "arn:aws:iam::123456789012:user/"
	for _, tc := range []struct {
		label string
		doc   []map[string]any
		want  bool
	}{
		{"PassRole on one role, Deny on every account's roles", []map[string]any{cxR2("Allow", "iam:PassRole", "Resource", "arn:aws:iam::123456789012:role/app"), cxR2("Deny", "iam:PassRole", "Resource", "arn:aws:iam::*:role/*")}, false},
		{"PassRole on role/*, Deny on every account's roles", []map[string]any{cxR2("Allow", "iam:PassRole", "Resource", "arn:aws:iam::123456789012:role/*"), cxR2("Deny", "iam:PassRole", "Resource", "arn:aws:iam::*:role/*")}, false},
		{"Deny one user and Deny every other user", []map[string]any{cxR2("Allow", key, "Resource", "*"), cxR2("Deny", key, "Resource", user+"x"), cxR2("Deny", key, "NotResource", user+"x")}, false},
		{"Deny one user alone", []map[string]any{cxR2("Allow", key, "Resource", "*"), cxR2("Deny", key, "Resource", user+"x")}, true},
		{"Deny every other user alone", []map[string]any{cxR2("Allow", key, "Resource", "*"), cxR2("Deny", key, "NotResource", user+"x")}, true},
		{"Allow a?, Deny a*", []map[string]any{cxR2("Allow", key, "Resource", user+"a?"), cxR2("Deny", key, "Resource", user+"a*")}, false},
		{"Allow team-*.json, Deny team-*", []map[string]any{cxR2("Allow", key, "Resource", user+"team-*.json"), cxR2("Deny", key, "Resource", user+"team-*")}, false},
		{"Allow team-*, Deny team-*.json", []map[string]any{cxR2("Allow", key, "Resource", user+"team-*"), cxR2("Deny", key, "Resource", user+"team-*.json")}, true},
		{"Allow ${aws:username} alone", []map[string]any{cxR2("Allow", key, "Resource", user+"${aws:username}")}, true},
		{"Allow *, Deny ${aws:username}", []map[string]any{cxR2("Allow", key, "Resource", "*"), cxR2("Deny", key, "Resource", user+"${aws:username}")}, true},
	} {
		d := cxR2Doc(t, tc.doc...)
		action := key
		if tc.doc[0]["Action"] == "iam:PassRole" {
			action = "iam:PassRole"
		}
		if got := d.AllowsAction(action); got != tc.want {
			t.Errorf("%s: AllowsAction(%s) = %v, want %v", tc.label, action, got, tc.want)
		}
	}

	for _, tc := range []struct {
		label         string
		grant, bound  []map[string]any
		want, decided bool
	}{
		{"identity a*, boundary *b, Deny a*b", []map[string]any{cxR2("Allow", key, "Resource", user+"a*"), cxR2("Deny", key, "Resource", user+"a*b")}, []map[string]any{cxR2("Allow", key, "Resource", user+"*b")}, false, true},
		{"identity a*, boundary *b", []map[string]any{cxR2("Allow", key, "Resource", user+"a*")}, []map[string]any{cxR2("Allow", key, "Resource", user+"*b")}, true, true},
		{"identity team/*, boundary *.json, Deny team/*.json", []map[string]any{cxR2("Allow", key, "Resource", user+"team/*"), cxR2("Deny", key, "Resource", user+"team/*.json")}, []map[string]any{cxR2("Allow", key, "Resource", "*.json")}, false, true},
		{"identity all but private, boundary private only", []map[string]any{cxR2("Allow", key, "NotResource", user+"private")}, []map[string]any{cxR2("Allow", key, "Resource", user+"private")}, false, true},
		{"identity all but private, boundary another user", []map[string]any{cxR2("Allow", key, "NotResource", user+"private")}, []map[string]any{cxR2("Allow", key, "Resource", user+"other")}, true, true},
		{"identity ${aws:username}, boundary *", []map[string]any{cxR2("Allow", key, "Resource", user+"${aws:username}")}, []map[string]any{cxR2("Allow", key, "Resource", "*")}, true, true},
		{"identity ${aws:username}, boundary one user", []map[string]any{cxR2("Allow", key, "Resource", user+"${aws:username}")}, []map[string]any{cxR2("Allow", key, "Resource", user+"acme-b")}, false, false},
	} {
		d, b := cxR2Doc(t, tc.grant...), cxR2Doc(t, tc.bound...)
		combos, decided := d.Escalation(&b)
		if got := slices.Contains(combos, key); got != tc.want || decided != tc.decided {
			t.Errorf("%s: %s escalates = %v decided = %v, want %v and %v", tc.label, key, got, decided, tc.want, tc.decided)
		}
	}
}

func cxR2RESTTree(path, verb, auth string) []apigwtypes.Resource {
	return []apigwtypes.Resource{
		{Id: aws.String("r00tr2"), Path: aws.String("/"), ResourceMethods: map[string]apigwtypes.Method{}},
		{Id: aws.String("prxyr2"), ParentId: aws.String("r00tr2"), Path: aws.String(path), ResourceMethods: map[string]apigwtypes.Method{verb: {HttpMethod: aws.String(verb), AuthorizationType: aws.String(auth)}}},
	}
}

// A method serves every request its template stands for: ANY is every verb,
// and a path parameter or a greedy {proxy+} is any value. A resource policy,
// which API Gateway stores with the full execute-api ARN, admits an
// anonymous caller to the method when it grants any of those requests.
func TestCxDev_APIGW_PolicyIsMatchedOverTheRequestsAMethodServes(t *testing.T) {
	const id = "cx2proxy01"
	grant := func(resourcePath string) string {
		return `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"execute-api:Invoke","Resource":"arn:aws:execute-api:us-east-1:123456789012:` + id + resourcePath + `"}]}`
	}
	for _, tc := range []struct {
		label, verb, path, grant string
		public                   bool
	}{
		{"ANY /{proxy+}, grant on GET of every path", "ANY", "/{proxy+}", "/*/GET/*", true},
		{"GET /{proxy+}, grant on GET /public/*", "GET", "/{proxy+}", "/*/GET/public/*", true},
		{"GET /pets/{id}, grant on GET /pets/7", "GET", "/pets/{id}", "/prod/GET/pets/7", true},
		{"GET /{proxy+}, grant on POST of the stage only", "GET", "/{proxy+}", "/prod/POST/*", false},
		{"ANY /{proxy+}, grant on another stage", "ANY", "/{proxy+}", "/staging/*/*", false},
	} {
		res := cxEnrichREST(t, &w6aAPIGWV1Fake{stages: []apigwtypes.Stage{cxStage("prod", "dpl0r21")}, resources: cxR2RESTTree(tc.path, tc.verb, "NONE")},
			w6aRESTRes(id, "acme-proxy", "REGIONAL", grant(tc.grant)))
		if got := hasCode(res.Findings[id], w6aAPIGWNoAuthPublic); got != tc.public {
			t.Errorf("%s: %s = %v, want %v; findings %v marked %q", tc.label, w6aAPIGWNoAuthPublic, got, tc.public, w2Codes(res.Findings[id]), res.TruncatedIDs[id])
		}
	}
}

// A stage with canary settings sends part of its calls to the canary
// deployment, so what that deployment serves is exposed too.
func TestCxDev_APIGW_ACanaryDeploymentIsJudged(t *testing.T) {
	const id = "cx2canary1"
	stage := cxStage("prod", "dpl0base")
	stage.CanarySettings = &apigwtypes.CanarySettings{DeploymentId: aws.String("dpl0cnry"), PercentTraffic: 10}
	fake := &cxDeployedREST{
		w6aAPIGWV1Fake: &w6aAPIGWV1Fake{stages: []apigwtypes.Stage{stage}},
		deployed: map[string][]apigwtypes.Resource{
			"dpl0base": w6aRESTMethods("AWS_IAM", ""),
			"dpl0cnry": cxMethods(map[string]string{"/debug": "NONE"}),
		},
	}
	res := cxEnrichREST(t, fake, w6aRESTRes(id, "acme-canary", "REGIONAL", ""))
	if !hasCode(res.Findings[id], w6aAPIGWNoAuthPublic) {
		t.Errorf("canary deployment with an open GET /debug: findings %v, want %s", w2Codes(res.Findings[id]), w6aAPIGWNoAuthPublic)
	}
	stage.CanarySettings = nil
	fake.stages = []apigwtypes.Stage{stage}
	if res := cxEnrichREST(t, fake, w6aRESTRes(id, "acme-canary", "REGIONAL", "")); hasCode(res.Findings[id], w6aAPIGWNoAuthPublic) {
		t.Errorf("no canary: findings %v, want no %s", w2Codes(res.Findings[id]), w6aAPIGWNoAuthPublic)
	}
}

// cxR2HTTP answers ExportApi with one export per stage.
type cxR2HTTP struct {
	*w6aAPIGWV2Fake
	exports map[string]string
}

func (f *cxR2HTTP) ExportApi(_ context.Context, in *apigatewayv2.ExportApiInput, _ ...func(*apigatewayv2.Options)) (*apigatewayv2.ExportApiOutput, error) {
	return &apigatewayv2.ExportApiOutput{Body: []byte(f.exports[aws.ToString(in.StageName)])}, nil
}

func cxR2Stage(name string, autoDeploy bool) apigwv2types.Stage {
	st := w6aV2HealthyStage(name)
	st.AutoDeploy = aws.Bool(autoDeploy)
	return st
}

// An auto-deploy stage serves the API's current routes; any other stage
// serves its own deployment, which ExportApi with the stage's name exports.
// A WebSocket stage that does not auto-deploy has no read of what it serves.
func TestCxDev_APIGW_HTTPRoutesAreJudgedAsEachStageServesThem(t *testing.T) {
	run := func(v2 awsclient.APIGatewayV2API, r resource.Resource) awsclient.IssueEnricherResult {
		res, _ := w2Enricher(t, "apigw")(context.Background(), &awsclient.ServiceClients{APIGatewayV2: v2}, []resource.Resource{r}, nil) //nolint:errcheck // a mark is part of the scenarios
		return res
	}
	closedNow := []apigwv2types.Route{{RouteKey: aws.String("GET /orders"), AuthorizationType: apigwv2types.AuthorizationTypeAwsIam}}
	openNow := []apigwv2types.Route{{RouteKey: aws.String("GET /orders"), AuthorizationType: apigwv2types.AuthorizationTypeNone}}
	exportOpen := `{"openapi":"3.0.1","paths":{"/orders":{"get":{"responses":{}}},"/admin":{"get":{"security":[{"sigv4":[]}]}}}}`
	exportClosed := `{"openapi":"3.0.1","paths":{"/orders":{"get":{"security":[{"sigv4":[]}]}}}}`

	deployedOpen := run(&cxR2HTTP{w6aAPIGWV2Fake: &w6aAPIGWV2Fake{stages: []apigwv2types.Stage{cxR2Stage("prod", false)}, routes: closedNow}, exports: map[string]string{"prod": exportOpen}}, w6aHTTPRes("cx2http001", "acme-http"))
	if !hasCode(deployedOpen.Findings["cx2http001"], w6aAPIGWNoAuth) {
		t.Errorf("stage without auto-deploy serving an open route, current routes closed: findings %v marked %q, want %s", w2Codes(deployedOpen.Findings["cx2http001"]), deployedOpen.TruncatedIDs["cx2http001"], w6aAPIGWNoAuth)
	}
	draftOpen := run(&cxR2HTTP{w6aAPIGWV2Fake: &w6aAPIGWV2Fake{stages: []apigwv2types.Stage{cxR2Stage("prod", false)}, routes: openNow}, exports: map[string]string{"prod": exportClosed}}, w6aHTTPRes("cx2http002", "acme-http"))
	if hasCode(draftOpen.Findings["cx2http002"], w6aAPIGWNoAuth) {
		t.Errorf("an open route not yet deployed raised %s", w6aAPIGWNoAuth)
	}
	auto := run(&cxR2HTTP{w6aAPIGWV2Fake: &w6aAPIGWV2Fake{stages: []apigwv2types.Stage{cxR2Stage("$default", true)}, routes: openNow}}, w6aHTTPRes("cx2http003", "acme-http"))
	if !hasCode(auto.Findings["cx2http003"], w6aAPIGWNoAuth) {
		t.Errorf("auto-deploy stage with an open current route: findings %v, want %s", w2Codes(auto.Findings["cx2http003"]), w6aAPIGWNoAuth)
	}
	ws := w6aHTTPRes("cx2ws00001", "acme-ws")
	ws.Fields["protocol"] = "WEBSOCKET"
	pinned := run(&cxR2HTTP{w6aAPIGWV2Fake: &w6aAPIGWV2Fake{stages: []apigwv2types.Stage{cxR2Stage("production", false)}, routes: []apigwv2types.Route{{RouteKey: aws.String("$connect"), AuthorizationType: apigwv2types.AuthorizationTypeNone}}}}, ws)
	if hasCode(pinned.Findings["cx2ws00001"], w6aAPIGWNoAuth) {
		t.Error("a WebSocket stage serving a deployment was judged from the current routes")
	}
	if reason, marked := pinned.TruncatedIDs["cx2ws00001"]; !marked {
		t.Error("a WebSocket stage serving a deployment is not marked not inspected")
	} else if reason == "" {
		t.Log("marked with no cause text")
	}
}

// A role's policy list reads a managed policy's document through the same
// versioned read as the policy detail, so after the default version moves
// the two details show the same document.
func TestCxDev_RolePolicyListShowsTheVersionThePolicyDetailShows(t *testing.T) {
	f := newCxVersionedIAM()
	clients := cxVersionedClients(f)
	open := func() any {
		dctx := &awsclient.DetailEnrichmentCtx{Clients: clients, PolicyDocs: clients.PolicyDocs(), OpID: 1}
		got, err := rolePoliciesEnricher(t)(context.Background(), dctx, makeManagedRes(cxEditorName, cxEditorARN))
		if err != nil {
			t.Fatalf("role policy detail: %v", err)
		}
		return got.RawStruct.(awsclient.RolePolicyRow).Document
	}
	if doc := open(); !cxSameDocument(t, doc, t5ScopedDoc) {
		t.Fatalf("first open = %v, want the v1 document", doc)
	}
	f.setDefault(cxEditorARN, "v2")
	if shown := cxOpenPolicyDetail(t, clients, cxListedPolicy("v1"), 2, false); !cxSameDocument(t, shown.Document, t5AdminDoc) {
		t.Fatalf("policy detail = %v, want the v2 document", shown.Document)
	}
	if doc := open(); !cxSameDocument(t, doc, t5AdminDoc) {
		t.Errorf("role policy detail after the policy detail showed v2 = %v, want the v2 document", doc)
	}
}

// A GetPolicy answer that names no default version cannot name a document,
// so it is not kept: the next pass asks GetPolicy again.
func TestCxDev_AnAnswerWithNoDefaultVersionIsNotCached(t *testing.T) {
	const arn = "arn:aws:iam::123456789012:policy/acme-unversioned"
	calls := 0
	fake := &enrichPolicyIAM{getPolicyFn: func(*iam.GetPolicyInput) (*iam.GetPolicyOutput, error) {
		calls++
		if calls == 1 {
			return &iam.GetPolicyOutput{Policy: &iamtypes.Policy{Arn: aws.String(arn)}}, nil
		}
		return &iam.GetPolicyOutput{Policy: &iamtypes.Policy{Arn: aws.String(arn), DefaultVersionId: aws.String("v1")}}, nil
	}}
	clients := &awsclient.ServiceClients{IAM: fake}
	row := resource.Resource{ID: arn, Name: "acme-unversioned", Fields: map[string]string{"policy_name": "acme-unversioned", "attachment_count": "1", "arn": arn},
		RawStruct: iamtypes.Policy{Arn: aws.String(arn), PolicyName: aws.String("acme-unversioned"), DefaultVersionId: aws.String("v1"), AttachmentCount: aws.Int32(1), IsAttachable: true}}
	first, _ := awsclient.EnrichIAMPolicy(context.Background(), clients, []resource.Resource{row}, nil) //nolint:errcheck // the unusable answer is the scenario
	if _, marked := first.TruncatedIDs[arn]; !marked {
		t.Fatal("an answer with no default version left the policy unmarked")
	}
	second, err := awsclient.EnrichIAMPolicy(context.Background(), clients, []resource.Resource{row}, nil)
	if err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if _, marked := second.TruncatedIDs[arn]; marked || calls != 2 {
		t.Errorf("second pass: marked %v, GetPolicy calls %d, want unmarked and 2", marked, calls)
	}
}

// The day in October 2025 from which new function URLs need both grants is
// not stated, so a URL created that month with one of the two grants is not
// inspected; one created before is the old model and one created from
// November the new one. With both grants the date does not matter.
func TestCxDev_Lambda_OctoberURLWithOneGrantIsNotInspected(t *testing.T) {
	const name = "acme-october-url"
	for _, tc := range []struct {
		label, created string
		both           bool
		public, marked bool
	}{
		{"September, URL action only", "2025-09-30T23:59:00.000+0000", false, true, false},
		{"mid October, URL action only", "2025-10-15T10:00:00.000+0000", false, false, true},
		{"November, URL action only", "2025-11-01T00:00:00.000+0000", false, false, false},
		{"mid October, both grants", "2025-10-15T10:00:00.000+0000", true, true, false},
	} {
		u := cxNoneURL("cx2oct0001", name)
		u.CreationTime = aws.String(tc.created)
		fake := &t4r2QualifiedLambda{pw1LambdaPostureFake: &pw1LambdaPostureFake{
			policies:   map[string]string{name: cxURLGrants(name, true, tc.both)},
			urlConfigs: map[string][]lambdatypes.FunctionUrlConfig{name: {u}},
		}}
		res := cxEnrichLambda(fake, name)
		public := len(t4LambdaExposures(res, name)) > 0
		reason, marked := res.TruncatedIDs[name]
		if public != tc.public || marked != tc.marked {
			t.Errorf("%s: public %v marked %v (%q), want %v and %v", tc.label, public, marked, reason, tc.public, tc.marked)
		}
	}
}
