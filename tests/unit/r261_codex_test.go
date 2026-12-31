package unit_test

import (
	"context"
	"errors"
	"go/ast"
	"reflect"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	apigwv2types "github.com/aws/aws-sdk-go-v2/service/apigatewayv2/types"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	kafkatypes "github.com/aws/aws-sdk-go-v2/service/kafka/types"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// A checker that only names its targets reads no list, so the runtime must not
// read one for it: NeedsTargetCache there turns a refused list into the row's
// answer (docs/architecture.md, "A reference to a target").
func TestR261Codex_APivotThatOnlyNamesItsTargetPrefetchesNoList(t *testing.T) {
	names, lists := map[string]bool{}, map[string]bool{}
	_, files := t569ParseProd(t, "core/aws")
	for _, f := range files {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if id, ok := call.Fun.(*ast.Ident); ok {
						switch id.Name {
						case "namedRelated", "namedByRegion", "namedTargets", "namedReads":
							names[fn.Name.Name] = true
						case "relatedResourcesFor", "relatedListIn", "readListIn", "relatedRowsByID", "cachedRelatedList", "cachedTypedRows", "logGroupsNaming":
							lists[fn.Name.Name] = true
						}
					}
				}
				return true
			})
		}
	}
	checked := 0
	for _, td := range append(catalog.All(), catalog.AllChildren()...) {
		for _, def := range td.Related {
			full := goruntime.FuncForPC(reflect.ValueOf(def.Checker).Pointer()).Name()
			name := full[strings.LastIndex(full, ".")+1:]
			if !names[name] || lists[name] {
				continue
			}
			checked++
			if def.NeedsTargetCache {
				t.Errorf("%s → %s: %s only names its targets and declares NeedsTargetCache", td.ShortName, def.TargetType, name)
			}
		}
	}
	if checked < 50 {
		t.Fatalf("%d pivots checked: the walk no longer finds the checkers", checked)
	}
}

// Environment.Error is "Error messages for environment variables that couldn't
// be applied"
// (https://docs.aws.amazon.com/lambda/latest/api/API_EnvironmentResponse.html):
// a function that carries it has variables nobody could read.
func TestR261Codex_LambdaVariablesNobodyCouldReadAreNoZero(t *testing.T) {
	src := trefLambda(func(fn *lambdatypes.FunctionConfiguration) {
		fn.Environment = &lambdatypes.EnvironmentResponse{Error: &lambdatypes.EnvironmentError{
			ErrorCode: aws.String("AccessDeniedException"), Message: aws.String("Lambda was unable to decrypt your environment variables"),
		}}
	})
	for _, target := range []string{"secrets", "ssm"} {
		w := newTrefWorld(t, target)
		got := trefRun(w.clients, "", src, refRelatedDef(t, "lambda", target), w.loaded())
		if got.Result.EffectiveState() == domain.RelatedResolved && !got.Result.Truncated() {
			t.Errorf("lambda → %s reads %q, want no proven zero", target, trefBadge(got.Result))
		}
		if err := trefReported(got); err == nil || !strings.Contains(err.Error(), "unable to decrypt") {
			t.Errorf("lambda → %s reports %v, want what Lambda answered", target, err)
		}
	}
}

type r261RefusedMappings struct{ *fakeAPIGWV2ACM }

func (r261RefusedMappings) GetApiMappings(context.Context, *apigatewayv2.GetApiMappingsInput, ...func(*apigatewayv2.Options)) (*apigatewayv2.GetApiMappingsOutput, error) {
	return nil, errors.New("AccessDeniedException: GetApiMappings")
}

func (r261RefusedMappings) ListRoutingRules(context.Context, *apigatewayv2.ListRoutingRulesInput, ...func(*apigatewayv2.Options)) (*apigatewayv2.ListRoutingRulesOutput, error) {
	return &apigatewayv2.ListRoutingRulesOutput{RoutingRules: []apigwv2types.RoutingRule{{
		Actions: []apigwv2types.RoutingRuleAction{{InvokeApi: &apigwv2types.RoutingRuleActionInvokeApi{ApiId: aws.String("a1b2c3d4e5")}}},
	}}}, nil
}

// A domain whose routing rules name the API is its domain whatever its
// mappings say; that AWS refused them is reported beside the exact count.
func TestR261Codex_ADomainOneReadNamesReportsTheOther(t *testing.T) {
	cert := "arn:aws:acm:us-east-1:123456789012:certificate/a1b2c3d4-5678-90ab-cdef-111111111111"
	fake := r261RefusedMappings{&fakeAPIGWV2ACM{domains: []apigwv2types.DomainName{{
		DomainName: aws.String("api.example.com"), DomainNameConfigurations: []apigwv2types.DomainNameConfiguration{{CertificateArn: &cert}},
	}}}}
	got := apigwCheckerByTarget(t, "acm")(context.Background(), &awsclient.ServiceClients{APIGatewayV2: fake},
		resource.Resource{ID: "a1b2c3d4e5", Fields: map[string]string{}}, withRows(nil, "acm", cert))
	if trefBadge(got) != "(1)" {
		t.Errorf("row reads %q, want (1)", trefBadge(got))
	}
	if err := errors.Join(got.Err(), got.Failure()); err == nil || !strings.Contains(err.Error(), "GetApiMappings") {
		t.Errorf("reports %v, want the refused GetApiMappings", err)
	}
}

// Every subnet a resource names is on the page read: what further pages hold
// cannot change its VPC. One that is not there leaves the VPC open.
func TestR261Codex_AVPCIsExactOnceItsSubnetsAreRead(t *testing.T) {
	const vpc = "vpc-0a1b2c3d4e5f60001"
	cache := resource.ResourceCache{
		"subnet": {IsTruncated: true, Resources: []resource.Resource{{ID: "subnet-0a1b2c3d4e5f60001", Fields: map[string]string{"vpc_id": vpc}}}},
		"vpc":    {Resources: []resource.Resource{{ID: vpc, Fields: map[string]string{}}}},
	}
	for _, tc := range []struct {
		subnets []string
		badge   string
	}{
		{[]string{"subnet-0a1b2c3d4e5f60001"}, "(1)"},
		{[]string{"subnet-0a1b2c3d4e5f60001", "subnet-0a1b2c3d4e5f60002"}, "(1+)"},
	} {
		for source, raw := range map[string]any{
			"ecs-svc": ecstypes.Service{NetworkConfiguration: &ecstypes.NetworkConfiguration{AwsvpcConfiguration: &ecstypes.AwsVpcConfiguration{Subnets: tc.subnets}}},
			"msk":     kafkatypes.Cluster{Provisioned: &kafkatypes.Provisioned{BrokerNodeGroupInfo: &kafkatypes.BrokerNodeGroupInfo{ClientSubnets: tc.subnets}}},
		} {
			got := checkerByTarget(t, source, "vpc")(context.Background(), nil, resource.Resource{ID: "acme", Type: source, RawStruct: raw}, cache)
			if trefBadge(got) != tc.badge {
				t.Errorf("%s → vpc over %v reads %q, want %q", source, tc.subnets, trefBadge(got), tc.badge)
			}
		}
	}
}

// The image's verdict in a detail is that of the scan the detail shows. A scan
// read in part or still running gives none: the listed one stands.
func TestR261Codex_ECRImage_VerdictIsOfTheScanShown(t *testing.T) {
	critical := domain.Finding{Code: awsclient.CodeECRImageCritical, Phrase: "3 critical vulnerabilities", Severity: domain.SevBroken, Source: "wave1"}
	page := func(sev ecrtypes.FindingSeverity) []ecrtypes.ImageScanFindings {
		return []ecrtypes.ImageScanFindings{{Findings: []ecrtypes.ImageScanFinding{{Name: aws.String("CVE-0000-0001"), Severity: sev}}}}
	}
	for _, tc := range []struct {
		name   string
		listed []domain.Finding
		scan   r261aScan
		want   []domain.FindingCode
		counts string
	}{
		{"a critical image scans clean", []domain.Finding{critical}, r261aScan{status: ecrtypes.ScanStatusComplete, pages: page("LOW")}, nil, "1L"},
		{"a clean image scans critical", nil, r261aScan{status: ecrtypes.ScanStatusComplete, pages: page("CRITICAL")}, []domain.FindingCode{awsclient.CodeECRImageCritical}, "1C"},
		// ImageScanFindingsSummary is "A summary of the last completed image
		// scan" (https://docs.aws.amazon.com/AmazonECR/latest/APIReference/API_ImageDetail.html).
		{"a critical image is being scanned again", []domain.Finding{critical}, r261aScan{status: ecrtypes.ScanStatusInProgress}, []domain.FindingCode{awsclient.CodeECRImageCritical}, "3C"},
		{"the last scan failed", []domain.Finding{critical}, r261aScan{status: ecrtypes.ScanStatusFailed}, []domain.FindingCode{awsclient.CodeECRImageScanFailed}, ""},
		{"the scan was not read whole", []domain.Finding{critical}, r261aScan{status: ecrtypes.ScanStatusComplete, endless: true, pages: page("LOW")}, []domain.FindingCode{awsclient.CodeECRImageCritical}, "3C"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clients := demo.NewServiceClients()
			tc.scan.ECRAPI = clients.ECR
			clients.ECR = &tc.scan
			row := resource.Resource{ID: "sha256:1", Name: "v1", Type: "ecr_images", Findings: tc.listed,
				Fields:    map[string]string{"repository_name": "acme/api", "finding_counts": "3C", "image_uri": "acme/api:v1"},
				RawStruct: ecrtypes.ImageDetail{ImageDigest: aws.String("sha256:1"), ImageTags: []string{"v1"}, ImageScanStatus: &ecrtypes.ImageScanStatus{Status: ecrtypes.ScanStatusComplete}}}
			read, _ := resource.GetDetailEnricher("ecr_images")(context.Background(), &awsclient.DetailEnrichmentCtx{Clients: clients}, row) //nolint:errcheck // a scan read in part is one of the cases
			got := row.WithDetail(read)
			var codes []domain.FindingCode
			for _, f := range got.Findings {
				codes = append(codes, f.Code)
			}
			if !slices.Equal(codes, tc.want) {
				t.Errorf("findings = %v, want %v", codes, tc.want)
			}
			if tc.scan.endless != (len(got.ReadInPart) > 0) {
				t.Errorf("not inspected = %v, want it only for the scan read in part", got.ReadInPart)
			}
			if got.Fields["finding_counts"] != tc.counts {
				t.Errorf("finding_counts = %q, want %q", got.Fields["finding_counts"], tc.counts)
			}
			if got.Fields["image_uri"] != "acme/api:v1" {
				t.Errorf("image_uri = %q, want the listed one", got.Fields["image_uri"])
			}
			if !slices.Equal(got.AsListed().Findings, tc.listed) {
				t.Errorf("the listed row's findings became %v", got.AsListed().Findings)
			}
		})
	}
}

// A task definition revision the session has read answers every pivot of a
// service, also when AWS refuses the next read of it.
func TestR261Codex_ServicePivotsReadTheSessionsTaskDefinition(t *testing.T) {
	fake := newOnceECSFake(onceTaskDefinition(), nil)
	clients := &awsclient.ServiceClients{ECS: fake, Region: "us-east-1"}
	src, cache := ecsSvcWithTaskDef("acme-api-svc", onceTaskDefARN), onceECSCache("ecs-svc")
	run := func(target string) string {
		return trefBadge(checkerByTarget(t, "ecs-svc", target)(context.Background(), clients, src, cache))
	}
	want := map[string]string{"ecr": "(1)", "logs": "(1)", "secrets": "(0)", "role": "(1+)"}
	check := func(when string) {
		for target, badge := range want {
			if got := run(target); got != badge {
				t.Errorf("ecs-svc → %s reads %q %s, want %q", target, got, when, badge)
			}
		}
	}
	check("at first")
	fake.err = errors.New("AccessDeniedException: ecs:DescribeTaskDefinition")
	check("after the refusal")
}
