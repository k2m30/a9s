package unit_test

import (
	"testing"

	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/resource"
)

// DescribeTrails says nothing about which events a trail records; object reads
// are data events, named by its event selectors.
func TestT261_Trail_ShowsWhichEventsItRecords(t *testing.T) {
	mgmt, _ := t261b1Open(t, "trail", "acme-management-trail")
	mgmt.wantShown(t, "EventSelectors", "IncludeManagementEvents: Yes")
	data, _ := t261b1Open(t, "trail", "data-events-trail")
	for _, want := range []string{"AWS::S3::Object", "arn:aws:s3:::data-pipeline-logs/", "ReadWriteType: All"} {
		data.wantShown(t, "EventSelectors", want)
	}
	advanced, _ := t261b1Open(t, "trail", "security-audit-trail")
	advanced.wantShown(t, "AdvancedEventSelectors", "eventCategory")
}

// The background check reads the last delivery time into the row's fields.
func TestT261_Trail_ShowsItsLastDelivery(t *testing.T) {
	row := resource.Resource{ID: "t", Type: "trail", Fields: map[string]string{"latest_delivery_time": "2026-03-04T05:06:00Z"}}
	t261Open(t, "trail", row).wantShown(t, "latest_delivery_time", "2026-03-04 05:06")
}

// DescribeVpcs returns neither DNS attribute, and each is asked alone.
func TestT261_VPC_ShowsWhetherPrivateDNSNamesResolve(t *testing.T) {
	prod, _ := t261b1Open(t, "vpc", "vpc-0abc123def456789a")
	prod.wantShown(t, "EnableDnsSupport", "Yes")
	prod.wantShown(t, "EnableDnsHostnames", "Yes")
	staging, _ := t261b1Open(t, "vpc", "vpc-0def456789abc123d")
	staging.wantShown(t, "EnableDnsSupport", "Yes")
	staging.wantShown(t, "EnableDnsHostnames", "No")
}

// DescribeRepositories returns neither document: the lifecycle policy says why
// an image expired, the repository policy who else can pull.
func TestT261_ECR_ShowsWhyAnImageWentAndWhoCanPull(t *testing.T) {
	page, _ := t261b1Open(t, "ecr", "acme/api-service")
	page.wantShown(t, "LifecyclePolicy", "expire")
	for _, want := range []string{"ecr:BatchGetImage", "role/acme-ci-deploy-role"} {
		page.wantShown(t, "RepositoryPolicy", want)
	}
}

// ListStreams says neither how many shards a stream has nor how long it keeps
// data.
func TestT261_Kinesis_ShowsShardsAndRetention(t *testing.T) {
	page, _ := t261b1Open(t, "kinesis", fixtures.KinesisMinRetention)
	page.wantShown(t, "OpenShardCount", "1")
	page.wantShown(t, "RetentionPeriodHours", "24")
	page.wantShown(t, "ConsumerCount", "0")
	page.wantShown(t, "EncryptionType", "kms")
	page.wantShown(t, "KeyId", "a1b2c3d4-5678-90ab-cdef-111111111111")
}

// ListRepositories returns neither where a repository takes packages from nor
// who may read them.
func TestT261_CodeArtifact_ShowsWhereAPackageComesFrom(t *testing.T) {
	page, _ := t261b1Open(t, "codeartifact", "acme-artifacts/acme-npm")
	page.wantShown(t, "Upstreams", "acme-pypi")
	page.wantShown(t, "ExternalConnections", "public:npmjs")
	page.wantShown(t, "PermissionsPolicy", "codeartifact:ReadFromRepository")
}

// DescribeDBSnapshots does not say who may restore a snapshot: the "restore"
// attribute lists account IDs, or "all".
func TestT261_DBISnap_ShowsWhoCanRestore(t *testing.T) {
	public, _ := t261b1Open(t, "dbi-snap", fixtures.DBISnapPublic)
	public.wantShown(t, "RestorableBy", "all")
	shared, _ := t261b1Open(t, "dbi-snap", fixtures.ResourceIDDBISnapID)
	shared.wantShown(t, "RestorableBy", "210987654321")
}

// The dbc-snap list holds Aurora and DocumentDB snapshots, and each is asked
// about through its own API.
func TestT261_DBCSnap_ShowsWhoCanRestore(t *testing.T) {
	aurora, _ := t261b1Open(t, "dbc-snap", fixtures.DBCSnapPublic)
	aurora.wantShown(t, "RestorableBy", "all")
	docdb, _ := t261b1Open(t, "dbc-snap", fixtures.DocDBSharedSnapID)
	docdb.wantShown(t, "RestorableBy", "210987654321")
}
