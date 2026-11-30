package unit

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	kafkatypes "github.com/aws/aws-sdk-go-v2/service/kafka/types"
	smithy "github.com/aws/smithy-go"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// Every version-support answer has three outcomes: AWS lists the version as
// supported (nothing to say), AWS lists it as ended (the finding), and AWS
// does not list it or the read failed (not inspected — nothing is known).

func TestT8_EKSVersionSupportFromDescribeClusterVersions(t *testing.T) {
	clusters := map[string]*ekstypes.Cluster{
		"acme-ended":       w6bEKSCluster("acme-ended", "1.26"),
		"acme-unpublished": w6bEKSCluster("acme-unpublished", "1.99"),
		"acme-current":     w6bEKSCluster("acme-current", "1.33"),
	}
	order := []string{"acme-ended", "acme-unpublished", "acme-current"}

	rs := w6bFetchEKS(t, &w6bEKSFake{order: order, clusters: clusters, versions: w6bEKSSupportedVersions()})
	pw1RequireFinding(t, pw1ResourceByID(t, rs, "acme-ended").Findings, w6bEKSCodeVersionOld,
		w6bEKSVersionPhrase("1.26"), domain.SevBroken, "wave2:eks")
	// A version the catalogue does not list, or a refused catalogue, is not
	// inspected and writes no support word, as for dbi and msk.
	for name, support := range map[string]string{"acme-unpublished": "", "acme-current": "standard"} {
		r := pw1ResourceByID(t, rs, name)
		pw1RequireNoFinding(t, r.Findings, w6bEKSCodeVersionOld)
		if got := r.Fields["version_support"]; got != support {
			t.Errorf("%s version_support = %q, want %q", name, got, support)
		}
	}

	failed := w6bFetchEKS(t, &w6bEKSFake{order: order, clusters: clusters,
		versionsErr: errors.New("AccessDeniedException: not authorized to perform eks:DescribeClusterVersions")})
	for _, name := range order {
		r := pw1ResourceByID(t, failed, name)
		pw1RequireNoFinding(t, r.Findings, w6bEKSCodeVersionOld)
		if got := r.Fields["version_support"]; got != "" {
			t.Errorf("%s version_support after a refused read = %q, want it unwritten", name, got)
		}
	}
}

func TestT8_DBIEngineVersionNotListedIsNotInspected(t *testing.T) {
	ended := w2DBIInstance("acme-legacy-db")
	ended.Engine, ended.EngineVersion = aws.String("mysql"), aws.String("5.7.44")
	unlisted := w2DBIInstance("acme-reports-db")
	unlisted.Engine, unlisted.EngineVersion = aws.String("postgres"), aws.String("11.22")
	current := w2DBIInstance("acme-billing-db")
	current.Engine, current.EngineVersion = aws.String("postgres"), aws.String("16.3")
	denied := w2DBIInstance("acme-denied-db")
	denied.Engine, denied.EngineVersion = aws.String("oracle-se2"), aws.String("19.0.0.0.ru-2025-10.rur-2025-10.r1")

	fake := &w2RDSEngineVersionsFake{
		status: map[string]string{"mysql|5.7.44": "deprecated", "postgres|16.3": "available"},
		errs: map[string]error{
			"oracle-se2|19.0.0.0.ru-2025-10.rur-2025-10.r1": &smithy.GenericAPIError{Code: "AccessDenied", Message: "not authorized to perform: rds:DescribeDBEngineVersions"},
		},
	}
	res, _ := w2Enricher(t, "dbi")(context.Background(), &awsclient.ServiceClients{RDS: fake}, //nolint:errcheck // the refused read is an input; its row state is asserted
		codex2DBIRows(t, ended, unlisted, current, denied), resource.ResourceCache{"backup": {Resources: []resource.Resource{}}})

	w2AssertFinding(t, res.Findings["acme-legacy-db"], w2DBICodeEngineDeprecated, "engine version deprecated", domain.SevBroken, "wave2")
	for _, id := range []string{"acme-reports-db", "acme-billing-db", "acme-denied-db"} {
		w2AssertNoCode(t, res.Findings[id], w2DBICodeEngineDeprecated)
	}
	for id, wantMarked := range map[string]bool{"acme-reports-db": true, "acme-denied-db": true, "acme-billing-db": false, "acme-legacy-db": false} {
		if _, marked := res.TruncatedIDs[id]; marked != wantMarked {
			t.Errorf("%s not inspected = %v, want %v (TruncatedIDs %v)", id, marked, wantMarked, res.TruncatedIDs)
		}
	}
}

func TestT8_MSKVersionReadFailureIsNotInspected(t *testing.T) {
	const legacyARN = "arn:aws:kafka:us-east-1:123456789012:cluster/acme-stream-legacy/11111111"
	fake := &fakeMSKDescribeClusterV2{
		Results: map[string]*kafkatypes.Cluster{
			legacyARN: provisionedCluster(legacyARN, "2.6.2", kafkatypes.ClientBrokerTls),
			mskARN2:   provisionedCluster(mskARN2, "3.6.0", kafkatypes.ClientBrokerPlaintext),
		},
		VersionsErr: &smithy.GenericAPIError{Code: "AccessDeniedException", Message: "not authorized to perform: kafka:ListKafkaVersions"},
	}
	res, _ := awsclient.EnrichMSKCluster(context.Background(), &awsclient.ServiceClients{MSK: fake}, //nolint:errcheck // the refused read is an input; its row state is asserted
		mskClusterResources(legacyARN, mskARN2), nil)

	for _, id := range []string{"msk-11111111", mskName2} {
		w2AssertNoCode(t, res.Findings[id], "msk.broker-outdated")
		if _, marked := res.TruncatedIDs[id]; !marked {
			t.Errorf("%s: ListKafkaVersions refused, yet the row is not marked not inspected (TruncatedIDs %v)", id, res.TruncatedIDs)
		}
	}
	if _, ok := w2Find(res.Findings[mskName2], "msk.encryption-not-tls"); !ok {
		t.Errorf("%s: the encryption check reads DescribeClusterV2 alone and must still answer; findings %+v", mskName2, res.Findings[mskName2])
	}
}
