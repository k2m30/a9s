package unit

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	apigwtypes "github.com/aws/aws-sdk-go-v2/service/apigateway/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	cttypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

const cxURLCreated = "2026-03-01T10:00:00.000+0000"

func cxFunctionARN(name string) string {
	return "arn:aws:lambda:us-east-1:123456789012:function:" + name
}

// cxURLGrants is the resource policy of a function or alias with the URL
// statements AWS writes for a NONE URL: the URL action, the invoke action
// limited to calls through the URL, or both.
func cxURLGrants(qualifiedName string, urlAction, invokeAction bool) string {
	arn := cxFunctionARN(qualifiedName)
	var sts []string
	if urlAction {
		sts = append(sts, `{"Sid":"FunctionURLAllowPublicAccess","Effect":"Allow","Principal":"*","Action":"lambda:InvokeFunctionUrl","Resource":"`+arn+`","Condition":{"StringEquals":{"lambda:FunctionUrlAuthType":"NONE"}}}`)
	}
	if invokeAction {
		sts = append(sts, `{"Sid":"FunctionURLInvokeAllowPublicAccess","Effect":"Allow","Principal":"*","Action":"lambda:InvokeFunction","Resource":"`+arn+`","Condition":{"Bool":{"lambda:InvokedViaFunctionUrl":"true"}}}`)
	}
	return `{"Version":"2012-10-17","Id":"default","Statement":[` + strings.Join(sts, ",") + `]}`
}

func cxNoneURL(id, qualifiedName string) lambdatypes.FunctionUrlConfig {
	return lambdatypes.FunctionUrlConfig{
		FunctionUrl:      aws.String("https://" + id + ".lambda-url.us-east-1.on.aws/"),
		FunctionArn:      aws.String(cxFunctionARN(qualifiedName)),
		AuthType:         lambdatypes.FunctionUrlAuthTypeNone,
		CreationTime:     aws.String(cxURLCreated),
		LastModifiedTime: aws.String(cxURLCreated),
		InvokeMode:       lambdatypes.InvokeModeBuffered,
	}
}

func cxLambdaRefused(op string) error {
	return &smithy.OperationError{ServiceID: "Lambda", OperationName: op, Err: &smithy.GenericAPIError{
		Code:    "AccessDeniedException",
		Message: "User: arn:aws:sts::123456789012:assumed-role/example-readonly/a9s is not authorized to perform: lambda:" + op,
	}}
}

func cxEnrichLambda(fake *t4r2QualifiedLambda, name string) awsclient.IssueEnricherResult {
	res, _ := awsclient.EnrichLambdaPosture(context.Background(), &awsclient.ServiceClients{Lambda: fake}, []resource.Resource{pw1LambdaResource(name)}, nil) //nolint:errcheck // a refused read is part of the scenarios; the row's mark carries it
	return res
}

// A function URL created since October 2025 answers a caller only when the
// policy grants both lambda:InvokeFunctionUrl and lambda:InvokeFunction; with
// one of them Lambda answers 403 even for auth type NONE. The function's own
// URL and an alias URL are judged the same way.
func TestCx_Lambda_URLIsPublicOnlyWithBothGrants(t *testing.T) {
	const name = "acme-url-model"
	for _, tc := range []struct {
		label             string
		urlGrant, invoke  bool
		alias, wantPublic bool
	}{
		{"function URL, URL action only", true, false, false, false},
		{"function URL, invoke action only", false, true, false, false},
		{"function URL, both", true, true, false, true},
		{"alias URL, URL action only", true, false, true, false},
		{"alias URL, invoke action only", false, true, true, false},
		{"alias URL, both", true, true, true, true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			fake := &t4r2QualifiedLambda{pw1LambdaPostureFake: &pw1LambdaPostureFake{}}
			if tc.alias {
				fake.aliasPolicies = map[string]string{"live": cxURLGrants(name+":live", tc.urlGrant, tc.invoke)}
				fake.urlConfigs = map[string][]lambdatypes.FunctionUrlConfig{name: {cxNoneURL("cx0live001", name+":live")}}
			} else {
				fake.policies = map[string]string{name: cxURLGrants(name, tc.urlGrant, tc.invoke)}
				fake.urlConfigs = map[string][]lambdatypes.FunctionUrlConfig{name: {cxNoneURL("cx0fn00001", name)}}
			}
			res := cxEnrichLambda(fake, name)
			got := t4LambdaExposures(res, name)
			if tc.wantPublic && (len(got) != 1 || got[0].Code != pw1LambdaCodeURLPublic) {
				t.Errorf("exposure findings = %+v, want exactly %s", got, pw1LambdaCodeURLPublic)
			}
			if !tc.wantPublic && len(got) != 0 {
				t.Errorf("exposure findings = %+v, want none: Lambda answers this URL with 403", got)
			}
			if reason, marked := res.TruncatedIDs[name]; marked {
				t.Errorf("row marked not inspected (%q); every read answered", reason)
			}
		})
	}
}

// An alias URL is authorized by the alias's own policy, so a refused read of
// the unqualified policy decides nothing about it: the alias's public URL is
// raised, and the refused read marks only the verdicts it owns.
func TestCx_Lambda_AliasURLIsJudgedWhenTheFunctionPolicyIsRefused(t *testing.T) {
	const name = "acme-aliased-refused"
	run := func(aliasPolicies map[string]string, urls ...lambdatypes.FunctionUrlConfig) awsclient.IssueEnricherResult {
		return cxEnrichLambda(&t4r2QualifiedLambda{
			pw1LambdaPostureFake: &pw1LambdaPostureFake{
				policyErr:  map[string]error{name: cxLambdaRefused("GetPolicy")},
				urlConfigs: map[string][]lambdatypes.FunctionUrlConfig{name: urls},
			},
			aliasPolicies: aliasPolicies,
		}, name)
	}

	open := run(map[string]string{"live": cxURLGrants(name+":live", true, true)}, cxNoneURL("cx0alias01", name+":live"))
	if got := t4LambdaExposures(open, name); len(got) != 1 || got[0].Code != pw1LambdaCodeURLPublic {
		t.Errorf("readable alias with a public NONE URL: exposure findings = %+v, want exactly %s", got, pw1LambdaCodeURLPublic)
	} else {
		w2AssertRow(t, open.AttentionDetails[name][pw1LambdaCodeURLPublic].Rows, "Alias", "live")
	}
	if _, marked := open.TruncatedIDs[name]; !marked {
		t.Error("refused unqualified GetPolicy left no mark on the row")
	}

	closed := run(nil, cxNoneURL("cx0alias02", name+":live"))
	if got := t4LambdaExposures(closed, name); len(got) != 0 {
		t.Errorf("alias with no policy: exposure findings = %+v, want none", got)
	}
	if _, marked := closed.TruncatedIDs[name]; !marked {
		t.Error("alias with no policy: refused unqualified GetPolicy left no mark on the row")
	}

	own := run(map[string]string{"live": cxURLGrants(name+":live", true, true)}, cxNoneURL("cx0fn00002", name))
	if got := t4LambdaExposures(own, name); len(got) != 0 {
		t.Errorf("the function's own URL with its policy refused: exposure findings = %+v, want none (undecided)", got)
	}
	if _, marked := own.TruncatedIDs[name]; !marked {
		t.Error("the function's own URL with its policy refused: row not marked")
	}
}

// GetDeployment with embed=apisummary returns "a summary of the RestApi at
// the date and time that the deployment resource was created": the methods a
// stage serves. Absent an override the deployment serves the editable
// definition GetResources returns.
func (f *w6aAPIGWV1Fake) GetDeployment(_ context.Context, in *apigateway.GetDeploymentInput, _ ...func(*apigateway.Options)) (*apigateway.GetDeploymentOutput, error) {
	return cxDeployment(in, f.restResources()), nil
}

func cxDeployment(in *apigateway.GetDeploymentInput, tree []apigwtypes.Resource) *apigateway.GetDeploymentOutput {
	out := &apigateway.GetDeploymentOutput{Id: in.DeploymentId, CreatedDate: aws.Time(time.Date(2026, 10, 2, 9, 0, 0, 0, time.UTC))}
	if !slices.Contains(in.Embed, "apisummary") {
		return out
	}
	out.ApiSummary = map[string]map[string]apigwtypes.MethodSnapshot{}
	for _, r := range tree {
		methods := map[string]apigwtypes.MethodSnapshot{}
		for verb, m := range r.ResourceMethods {
			methods[verb] = apigwtypes.MethodSnapshot{AuthorizationType: m.AuthorizationType, ApiKeyRequired: aws.ToBool(m.ApiKeyRequired)}
		}
		out.ApiSummary[aws.ToString(r.Path)] = methods
	}
	return out
}

// cxDeployedREST is a REST API whose deployments serve a method tree that
// differs from the editable definition GetResources returns.
type cxDeployedREST struct {
	*w6aAPIGWV1Fake
	deployed map[string][]apigwtypes.Resource
}

func (f *cxDeployedREST) GetDeployment(ctx context.Context, in *apigateway.GetDeploymentInput, o ...func(*apigateway.Options)) (*apigateway.GetDeploymentOutput, error) {
	tree, ok := f.deployed[aws.ToString(in.DeploymentId)]
	if !ok {
		return f.w6aAPIGWV1Fake.GetDeployment(ctx, in, o...)
	}
	return cxDeployment(in, tree), nil
}

func cxStage(name, deploymentID string) apigwtypes.Stage {
	st := w6aV1Stage(name)
	st.DeploymentId = aws.String(deploymentID)
	return st
}

func cxMethods(auth map[string]string) []apigwtypes.Resource {
	root := apigwtypes.Resource{Id: aws.String("r00tcx"), Path: aws.String("/"), ResourceMethods: map[string]apigwtypes.Method{}}
	out := []apigwtypes.Resource{root}
	for path, authType := range auth {
		out = append(out, apigwtypes.Resource{
			Id: aws.String("res" + strings.Trim(path, "/")), ParentId: root.Id, PathPart: aws.String(strings.Trim(path, "/")), Path: aws.String(path),
			ResourceMethods: map[string]apigwtypes.Method{"GET": {HttpMethod: aws.String("GET"), AuthorizationType: aws.String(authType), ApiKeyRequired: aws.Bool(false)}},
		})
	}
	return out
}

func cxEnrichREST(t *testing.T, v1 awsclient.APIGatewayV1API, r resource.Resource) awsclient.IssueEnricherResult {
	t.Helper()
	clients := identityResolved(&awsclient.ServiceClients{APIGatewayV1: v1, APIGatewayV2: &w6aAPIGWV2Fake{}, Region: "us-east-1"})
	res, _ := w2Enricher(t, "apigw")(context.Background(), clients, []resource.Resource{r}, nil) //nolint:errcheck // a refused read is part of the scenarios; the row's mark carries it
	w2AssertEnricherShape(t, res)
	return res
}

// A change to a REST API reaches callers only once it is deployed to a stage,
// so exposure is judged from what the deployed stage serves: a pending edit
// that opens a method does not make the API public, and a pending edit that
// closes a deployed open method does not hide it.
func TestCx_APIGW_ExposureIsJudgedFromTheDeployedStage(t *testing.T) {
	const id = "cx1draft01"
	draftOpen := cxEnrichREST(t, &cxDeployedREST{
		w6aAPIGWV1Fake: &w6aAPIGWV1Fake{stages: []apigwtypes.Stage{cxStage("prod", "dpl0001")}, resources: w6aRESTMethods("NONE", "")},
		deployed:       map[string][]apigwtypes.Resource{"dpl0001": w6aRESTMethods("AWS_IAM", "")},
	}, w6aRESTRes(id, "acme-draft-open", "REGIONAL", ""))
	for _, code := range []string{w6aAPIGWNoAuthPublic, w6aAPIGWNoAuth} {
		w2AssertNoCode(t, draftOpen.Findings[id], code)
	}

	const id2 = "cx1draft02"
	deployedOpen := cxEnrichREST(t, &cxDeployedREST{
		w6aAPIGWV1Fake: &w6aAPIGWV1Fake{stages: []apigwtypes.Stage{cxStage("prod", "dpl0002")}, resources: w6aRESTMethods("AWS_IAM", "")},
		deployed:       map[string][]apigwtypes.Resource{"dpl0002": w6aRESTMethods("NONE", "")},
	}, w6aRESTRes(id2, "acme-draft-closed", "REGIONAL", ""))
	w2AssertFinding(t, deployedOpen.Findings[id2], w6aAPIGWNoAuthPublic, "internet-facing with no authorizer", domain.SevBroken, "wave2")
	if hasCode(deployedOpen.Findings[id2], w6aAPIGWNoAuthPublic) {
		rows := w2Rows(t, deployedOpen, id2, w6aAPIGWNoAuthPublic)
		w2AssertRow(t, rows, "Open methods", "3")
		w2AssertRow(t, rows, "Endpoint", "regional")
	}
}

// Without the stage list nothing says which deployment serves callers, so the
// exposure verdicts that depend on it are not inspected, whatever the
// editable definition says.
func TestCx_APIGW_RefusedGetStagesDecidesNoExposure(t *testing.T) {
	const id = "cx1nostage"
	refused := &smithy.OperationError{ServiceID: "API Gateway", OperationName: "GetStages", Err: &smithy.GenericAPIError{
		Code:    "AccessDeniedException",
		Message: "User: arn:aws:sts::123456789012:assumed-role/example-readonly/a9s is not authorized to perform: apigateway:GET",
	}}
	res := cxEnrichREST(t, &w6aAPIGWV1Fake{stagesErr: refused, resources: w6aRESTMethods("NONE", "")},
		w6aRESTRes(id, "acme-unlisted-stages", "EDGE", ""))
	for _, code := range []string{w6aAPIGWNoAuthPublic, w6aAPIGWNoAuth} {
		w2AssertNoCode(t, res.Findings[id], code)
	}
	if _, marked := res.TruncatedIDs[id]; !marked {
		t.Error("REST API with GetStages refused is not marked not inspected")
	}
}

// A resource policy admits an anonymous caller to a method only when it
// grants that stage, verb and resource: "arn:aws:execute-api:region:account:
// api-id/stage/http-method/resource-path". An open GET /a beside a public
// grant on GET /b, or on another stage, is open to nobody.
func TestCx_APIGW_PolicyIsEvaluatedPerOpenMethod(t *testing.T) {
	const id = "cx1permthd"
	grant := func(resourcePath string) string {
		return `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"execute-api:Invoke","Resource":"arn:aws:execute-api:us-east-1:123456789012:` + id + resourcePath + `"}]}`
	}
	tree := cxMethods(map[string]string{"/a": "NONE", "/b": "AWS_IAM"})
	run := func(policy string) awsclient.IssueEnricherResult {
		return cxEnrichREST(t, &w6aAPIGWV1Fake{stages: []apigwtypes.Stage{cxStage("prod", "dpl0003")}, resources: tree},
			w6aRESTRes(id, "acme-per-method", "REGIONAL", policy))
	}
	for _, tc := range []struct {
		label, resource string
		public          bool
	}{
		{"grant on the IAM-only method", "/*/GET/b", false},
		{"grant on the open method of another stage", "/staging/GET/a", false},
		{"grant on the open method", "/*/GET/a", true},
		{"grant on the open method of the deployed stage", "/prod/GET/a", true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			res := run(grant(tc.resource))
			if !tc.public {
				w2AssertNoCode(t, res.Findings[id], w6aAPIGWNoAuthPublic)
				w2AssertNoCode(t, res.Findings[id], w6aAPIGWNoAuth)
				return
			}
			w2AssertFinding(t, res.Findings[id], w6aAPIGWNoAuthPublic, "internet-facing with no authorizer", domain.SevBroken, "wave2")
			if hasCode(res.Findings[id], w6aAPIGWNoAuthPublic) {
				w2AssertRow(t, w2Rows(t, res, id, w6aAPIGWNoAuthPublic), "Open methods", "1")
			}
		})
	}
}

// GetStages returns every stage of a REST API in one answer, so after it
// answers the Stages column states the count, zero included; a refused read
// states nothing.
func TestCx_APIGW_RESTStageCountIsWrittenAfterARead(t *testing.T) {
	for _, tc := range []struct {
		id     string
		stages []apigwtypes.Stage
		want   string
	}{
		{"cx1three00", []apigwtypes.Stage{cxStage("prod", "dpl0004"), cxStage("staging", "dpl0005"), cxStage("dev", "dpl0006")}, "3"},
		{"cx1zero000", nil, "0"},
	} {
		res := cxEnrichREST(t, &w6aAPIGWV1Fake{stages: tc.stages}, w6aRESTRes(tc.id, "acme-"+tc.id, "REGIONAL", ""))
		if got, ok := res.FieldUpdates[tc.id]["stages_count"]; !ok || got != tc.want {
			t.Errorf("%s: stages_count = %q (written %v), want %q", tc.id, got, ok, tc.want)
		}
	}
	res := cxEnrichREST(t, &w6aAPIGWV1Fake{stagesErr: errNotFoundForTest{}}, w6aRESTRes("cx1refused", "acme-refused", "REGIONAL", ""))
	if got, ok := res.FieldUpdates["cx1refused"]["stages_count"]; ok {
		t.Errorf("GetStages failed: stages_count = %q, want it left unwritten", got)
	}
}

type cxResourcesTransport struct {
	mu   sync.Mutex
	sent []time.Time
}

func (h *cxResourcesTransport) Do(req *http.Request) (*http.Response, error) {
	body := `{"item":[]}`
	if strings.Contains(req.URL.Path, "/resources") {
		h.mu.Lock()
		h.sent = append(h.sent, time.Now())
		h.mu.Unlock()
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

// A GetResources call whose context ends while it waits for the account's
// quota is never sent, so it holds no place in the quota: a related-panel
// read right after five calls filled the window and five more were cancelled
// is sent as soon as the first five leave the window.
func TestCx_APIGW_CancelledCallGivesItsQuotaPlaceBack(t *testing.T) {
	transport := &cxResourcesTransport{}
	clients := &awsclient.ServiceClients{APIGatewayV1: apigateway.NewFromConfig(aws.Config{
		Region:      "us-east-1",
		Credentials: credentials.NewStaticCredentialsProvider("AKIAFAKE00000EXAMPLE", "fakeSecretAccessKeyFakeSecretAccessKey00", ""),
		HTTPClient:  transport,
		Retryer:     func() aws.Retryer { return aws.NopRetryer{} },
	}), APIGatewayV2: &w6aAPIGWV2Fake{}}
	i := slices.IndexFunc(resource.GetRelated("apigw"), func(d resource.RelatedDef) bool { return d.TargetType == "lambda" && d.Checker != nil })
	if i < 0 {
		t.Fatal("apigw has no lambda related checker")
	}
	checker := resource.GetRelated("apigw")[i].Checker
	row := func(i int) resource.Resource {
		return w6aRESTRes("cx1quota"+string(rune('a'+i)), "acme-quota", "REGIONAL", "")
	}

	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			checker(ctx, clients, row(i), nil)
		})
	}
	wg.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	checker(ctx, clients, row(10), nil)

	transport.mu.Lock()
	defer transport.mu.Unlock()
	if len(transport.sent) != 6 {
		t.Fatalf("GetResources sent %d times, want 6: five that fit the window and the panel's", len(transport.sent))
	}
	if wait := transport.sent[5].Sub(transport.sent[0]); wait > 2600*time.Millisecond {
		t.Errorf("panel GetResources sent %v after the window filled, want about 2s: cancelled calls still held quota places", wait.Round(100*time.Millisecond))
	}
}

const cxSharedTrailBucket = "acme-central-trail-logs"

type cxTrails struct {
	t562TrailListFake
	names []string
}

func (f cxTrails) DescribeTrails(_ context.Context, _ *cloudtrail.DescribeTrailsInput, _ ...func(*cloudtrail.Options)) (*cloudtrail.DescribeTrailsOutput, error) {
	out := &cloudtrail.DescribeTrailsOutput{}
	for _, n := range f.names {
		out.TrailList = append(out.TrailList, cttypes.Trail{
			Name:                       aws.String(n),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/" + n),
			HomeRegion:                 aws.String("us-east-1"),
			S3BucketName:               aws.String(cxSharedTrailBucket),
			IsMultiRegionTrail:         aws.Bool(true),
			IncludeGlobalServiceEvents: aws.Bool(true),
			LogFileValidationEnabled:   aws.Bool(true),
			KmsKeyId:                   aws.String("arn:aws:kms:us-east-1:123456789012:key/1a2b3c4d-5e6f-7081-92a3-b4c5d6e7f809"),
		})
	}
	return out, nil
}

type cxCountingS3 struct {
	*t562S3Fake
	mu    sync.Mutex
	calls map[string]int
}

func (f *cxCountingS3) count(op string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[op]++
}

func (f *cxCountingS3) GetPublicAccessBlock(ctx context.Context, in *s3.GetPublicAccessBlockInput, o ...func(*s3.Options)) (*s3.GetPublicAccessBlockOutput, error) {
	f.count("GetPublicAccessBlock")
	return f.t562S3Fake.GetPublicAccessBlock(ctx, in, o...)
}

func (f *cxCountingS3) GetBucketPolicyStatus(ctx context.Context, in *s3.GetBucketPolicyStatusInput, o ...func(*s3.Options)) (*s3.GetBucketPolicyStatusOutput, error) {
	f.count("GetBucketPolicyStatus")
	return f.t562S3Fake.GetBucketPolicyStatus(ctx, in, o...)
}

func (f *cxCountingS3) GetBucketAcl(ctx context.Context, in *s3.GetBucketAclInput, o ...func(*s3.Options)) (*s3.GetBucketAclOutput, error) {
	f.count("GetBucketAcl")
	return f.t562S3Fake.GetBucketAcl(ctx, in, o...)
}

func (f *cxCountingS3) GetBucketLogging(_ context.Context, _ *s3.GetBucketLoggingInput, _ ...func(*s3.Options)) (*s3.GetBucketLoggingOutput, error) {
	f.count("GetBucketLogging")
	return &s3.GetBucketLoggingOutput{}, nil
}

// Trails delivering to one bucket ask about that bucket once in a pass,
// and every trail carries the answer.
func TestCx_Trail_ASharedBucketIsReadOncePerPass(t *testing.T) {
	names := []string{"acme-org-trail", "acme-audit-trail", "acme-data-events"}
	trails, err := awsclient.FetchCloudTrailTrails(context.Background(), cxTrails{names: names})
	if err != nil {
		t.Fatalf("FetchCloudTrailTrails: %v", err)
	}
	s3fake := &cxCountingS3{t562S3Fake: &t562S3Fake{pab: t4BucketBlock(true, true, true, true)}, calls: map[string]int{}}
	cache := resource.ResourceCache{"s3": {Resources: t4Buckets(cxSharedTrailBucket)}}
	res, err := awsclient.EnrichTrail(context.Background(), t4S3Clients(s3fake, &t4S3Account{}), trails, cache)
	if err != nil {
		t.Fatalf("EnrichTrail: %v", err)
	}
	for _, tr := range trails {
		if !hasCode(res.Findings[tr.ID], awsclient.CodeTrailLogBucketNoAccessLogging) {
			t.Errorf("%s: findings = %v, want %s from the shared bucket's answer", tr.ID, w2Codes(res.Findings[tr.ID]), awsclient.CodeTrailLogBucketNoAccessLogging)
		}
	}
	for _, op := range []string{"GetPublicAccessBlock", "GetBucketPolicyStatus", "GetBucketAcl", "GetBucketLogging"} {
		if got := s3fake.calls[op]; got != 1 {
			t.Errorf("%s(%s) called %d times for %d trails, want 1", op, cxSharedTrailBucket, got, len(trails))
		}
	}
}

// S3 enforces the most restrictive of the bucket's and its owner account's
// public access blocks. For a bucket another account owns, that owner's block
// is not readable, so a verdict it could close is not inspected; one the
// bucket's own block already closes, or one with nothing public, is decided.
func TestCx_Trail_ForeignBucketVerdictTheOwnerBlockCouldChangeIsNotInspected(t *testing.T) {
	trails, err := awsclient.FetchCloudTrailTrails(context.Background(), t562TrailListFake{})
	if err != nil {
		t.Fatalf("FetchCloudTrailTrails: %v", err)
	}
	id := trails[0].ID
	foreign := resource.ResourceCache{"s3": {Resources: t4Buckets("acme-other-bucket")}}
	for _, tc := range []struct {
		label  string
		bucket *t562S3Fake
		marked bool
	}{
		{"public ACL, no bucket block", &t562S3Fake{grants: t4AllUsersRead()}, true},
		{"public ACL, bucket block ignores ACLs", &t562S3Fake{grants: t4AllUsersRead(), pab: t4BucketBlock(true, true, true, true)}, false},
		{"nothing public", &t562S3Fake{}, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			res, err := awsclient.EnrichTrail(context.Background(), t4S3Clients(tc.bucket, &t4S3Account{}), trails, foreign)
			if err != nil && !tc.marked {
				t.Fatalf("EnrichTrail: %v", err)
			}
			if hasCode(res.Findings[id], awsclient.CodeTrailLogBucketPublic) {
				t.Errorf("findings = %v, want no %s", w2Codes(res.Findings[id]), awsclient.CodeTrailLogBucketPublic)
			}
			if _, marked := res.TruncatedIDs[id]; marked != tc.marked {
				t.Errorf("marked not inspected = %v (%q), want %v", marked, res.TruncatedIDs[id], tc.marked)
			}
		})
	}
}
