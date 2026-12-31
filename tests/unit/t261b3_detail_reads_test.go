package unit_test

import (
	"context"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/resource"
)

// t261b3ECR is a page of 60 low findings and a second page with the critical
// one: AWS documents no order for them. An endless one never says it is done.
type t261b3ECR struct {
	awsclient.ECRAPI
	endless bool
}

func (f t261b3ECR) DescribeImageScanFindings(_ context.Context, in *ecr.DescribeImageScanFindingsInput, _ ...func(*ecr.Options)) (*ecr.DescribeImageScanFindingsOutput, error) {
	if in.NextToken != nil {
		out := &ecr.DescribeImageScanFindingsOutput{ImageScanFindings: &ecrtypes.ImageScanFindings{Findings: []ecrtypes.ImageScanFinding{
			{Name: aws.String("CVE-0000-0001"), Severity: ecrtypes.FindingSeverityCritical},
		}}}
		if f.endless {
			out.NextToken = in.NextToken
		}
		return out, nil
	}
	findings := make([]ecrtypes.ImageScanFinding, 60)
	for i := range findings {
		findings[i] = ecrtypes.ImageScanFinding{Severity: ecrtypes.FindingSeverityLow}
	}
	return &ecr.DescribeImageScanFindingsOutput{ImageScanFindings: &ecrtypes.ImageScanFindings{Findings: findings}, NextToken: aws.String("more")}, nil
}

// DescribeImages counts an image's vulnerabilities and names none of them.
func TestT261_ECRImage_ShowsWhichCVEIsCritical(t *testing.T) {
	page, _ := t261b1Open(t, "ecr_images", "sha256:abc123def456")
	for _, want := range []string{"CVE-2026-21001", "CRITICAL", "openssl", "3.0.11-1"} {
		page.wantShown(t, "ScanFindings", want)
	}

	img := resource.Resource{ID: "sha256:1", Fields: map[string]string{"repository_name": "acme/api-service"}, RawStruct: ecrtypes.ImageDetail{ImageDigest: aws.String("sha256:1")}}
	for _, tc := range []struct {
		endless bool
		more    string
	}{{false, "11"}, {true, "19+"}} {
		got, err := resource.GetDetailEnricher("ecr_images")(t.Context(), &awsclient.DetailEnrichmentCtx{Clients: &awsclient.ServiceClients{ECR: t261b3ECR{endless: tc.endless}}}, img)
		if (err != nil) != tc.endless {
			t.Fatalf("endless %v: error = %v, want one only when the walk stopped at its cap", tc.endless, err)
		}
		e := got.RawStruct.(awsclient.ECRImageEnriched)
		if len(e.ScanFindings) != 50 || e.ScanFindings[0].Name != "CVE-0000-0001" || e.MoreFindings != tc.more {
			t.Errorf("shown %d, first %+v, more %q; want the 50 worst, critical first, and %s more", len(e.ScanFindings), e.ScanFindings[0], e.MoreFindings, tc.more)
		}
	}
}

// The launch template version holds its user data base64-encoded.
func TestT261_LT_ShowsWhatANewInstanceRunsAtBoot(t *testing.T) {
	rows := t261Rows(t)["lt"]
	row := rows[slices.IndexFunc(rows, func(r resource.Resource) bool { return r.ID == fixtures.LTUserDataSecret })]
	page := t261Open(t, "lt", row)
	page.wantShown(t, "UserData", "yum install -y amazon-cloudwatch-agent")
	page.wantShown(t, "UserData", "SERVICE_API_KEY=")
}

// ListDistributions returns neither the default root object nor the logging
// setting; its summary holds the error pages and the origin groups.
func TestT261_CF_ShowsWhatExplainsAnAnswer(t *testing.T) {
	page, _ := t261b1Open(t, "cf", "E1A2B3C4D5E6F7")
	page.wantShown(t, "DefaultRootObject", "index.html")
	page.wantShown(t, "Logging", "a9s-demo-logs")
	page.wantShown(t, "CustomErrorResponses", "/errors/403.html")
	page.wantShown(t, "OriginGroups", "static-with-fallback")
}

// ListSecrets says nothing about the secret's resource policy.
func TestT261_Secrets_ShowsWhoElseCanRead(t *testing.T) {
	page, _ := t261b1Open(t, "secrets", fixtures.SecretCrossAccountPolicy)
	for _, want := range []string{"arn:aws:iam::210987654321:role/acme-analytics-reader", "secretsmanager:GetSecretValue"} {
		page.wantShown(t, "ResourcePolicy", want)
	}
}

// DescribeTable returns neither the restore window nor the resource policy.
func TestT261_DDB_ShowsRestoreWindowAndWhoHasAccess(t *testing.T) {
	prod, _ := t261b1Open(t, "ddb", fixtures.OrdersProdID)
	for _, want := range []string{"ENABLED", "EarliestRestorableDateTime: 2", "LatestRestorableDateTime: 2"} {
		prod.wantShown(t, "PointInTimeRecoveryDescription", want)
	}
	shared, _ := t261b1Open(t, "ddb", fixtures.DDBCrossAccountPolicyID)
	shared.wantShown(t, "Policy", "arn:aws:iam::210987654321:root")
}

// ListClustersV2 returns no broker address.
func TestT261_MSK_ShowsWhichAddressAClientUses(t *testing.T) {
	page, _ := t261b1Open(t, "msk", "acme-events-prod")
	for _, want := range []string{"BootstrapBrokerStringSaslScram: b-1.acmeeventsprod", ":9096", "BootstrapBrokerStringTls: b-1.acmeeventsprod", ":9094"} {
		page.wantShown(t, "BootstrapBrokers", want)
	}
}

// A replication group carries no engine version and no parameter group; its
// member clusters do.
func TestT261_Redis_ShowsWhatItRuns(t *testing.T) {
	page, _ := t261b1Open(t, "redis", fixtures.ProdRedisID)
	page.wantShown(t, "EngineVersion", "7.1")
	page.wantShown(t, "CacheParameterGroup", "default.redis7")
}

// Neither GetRestApis nor GetApis returns a stage.
func TestT261_APIGW_ShowsItsStages(t *testing.T) {
	rest, _ := t261b1Open(t, "apigw", fixtures.APIGWRESTNoAuthorizer)
	for _, want := range []string{"StageName: prod", "ThrottlingRateLimit: 400", "/aws/apigw/acme-rest", "backendStage: prod"} {
		rest.wantShown(t, "Stages", want)
	}
	http, _ := t261b1Open(t, "apigw", fixtures.HealthyAPIGWID)
	for _, want := range []string{"StageName: prod", "ThrottlingRateLimit: 1000", "/aws/apigateway/acme-partner-api"} {
		http.wantShown(t, "Stages", want)
	}
}
