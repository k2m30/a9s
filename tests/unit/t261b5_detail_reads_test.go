package unit_test

import (
	"slices"
	"strings"
	"testing"

	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// ListPipelines returns a name, a version and dates; only the declaration says
// what runs, from which source, and to where.
func TestT261_Pipeline_ShowsWhatItDeploys(t *testing.T) {
	page, _ := t261b1Open(t, "pipeline", "acme-api-deploy")
	for path, want := range map[string][]string{
		"Stages":        {"ImagePushed", "acme/api-service", "DeployToECS", "acme-services"},
		"ArtifactStore": {"a9s-demo-healthy"},
		"RoleArn":       {"acme-ci-deploy-role"},
		"Triggers":      {"v*"},
		"Variables":     {"DEPLOY_ENV"},
	} {
		for _, w := range want {
			page.wantShown(t, path, w)
		}
	}
	regional, _ := t261b1Open(t, "pipeline", "acme-infra-pipeline")
	regional.wantShown(t, "ArtifactStores", "acme-disaster-recovery")
}

// The list says nothing about who the key lets in or when it rotates, and a key
// that cannot rotate is not asked.
func TestT261_KMS_ShowsWhoCanUseItAndWhenItRotates(t *testing.T) {
	page, _ := t261b1Open(t, "kms", "a1b2c3d4-5678-90ab-cdef-111111111111")
	page.wantShown(t, "Policy", "role/acme-ec2-instance-profile")
	page.wantShown(t, "KeyRotationEnabled", "Yes")
	page.wantShown(t, "RotationPeriodInDays", "365")
	page.wantShown(t, "NextRotationDate", "20")

	rows := t261Rows(t)["kms"]
	i := slices.IndexFunc(rows, func(r resource.Resource) bool {
		m, ok := r.RawStruct.(*kmstypes.KeyMetadata)
		return ok && m.MultiRegionConfiguration != nil && m.MultiRegionConfiguration.MultiRegionKeyType == kmstypes.MultiRegionKeyTypeReplica
	})
	if i < 0 {
		t.Fatal("the demo has no replica key")
	}
	dctx, inj := t261Demo()
	if _, err := resource.GetDetailEnricher("kms")(t.Context(), dctx, rows[i]); err != nil {
		t.Fatal(err)
	}
	for _, c := range inj.calls {
		if strings.Contains(c.Op, "GetKeyRotationStatus") {
			t.Errorf("a replica key is asked for its rotation status: %v", inj.calls)
		}
	}
}

// Each of these rows holds, from its list or from a read it already makes, the
// member that answers the operator's question.
func TestT261_DetailShowsWhatTheRowHolds(t *testing.T) {
	for _, tc := range []struct {
		typ, id string
		want    map[string][]string
	}{
		{"lambda", "legacy-data-sync", map[string][]string{
			"StateReason":            {"legacy-utils:3 could not be attached"},
			"LastUpdateStatusReason": {"Layer attachment limit exceeded"},
		}},
		{"ec2", "i-0a1b2c3d4e5f60004", map[string][]string{
			"StateReason":           {"Server.SpotInstanceShutdown", "Spot Instance was interrupted"},
			"StateTransitionReason": {"Service initiated"},
		}},
		{"s3", "a9s-demo-healthy", map[string][]string{
			"CORSRules":      {"https://app.example.com"},
			"LifecycleRules": {"expire-noncurrent-versions", "90"},
		}},
		{"sfn", "order-fulfillment-workflow", map[string][]string{
			"Definition": {"RunFulfillmentTask", "arn:aws:states:::lambda:invoke"},
		}},
		{"cfn", "acme-vpc-stack", map[string][]string{
			"TemplateBody": {"AWS::EC2::VPC"},
		}},
		{"opensearch", "acme-events", map[string][]string{
			"AccessPolicies":         {"es:ESHttpPost"},
			"ChangeProgressDetails":  {"applying changes", "8a1f2c3d"},
			"ServiceSoftwareOptions": {"UpdateAvailable"},
		}},
		{"alarm", "elb-acme-prod-web-5xx-ratio", map[string][]string{
			"Metrics": {"HTTPCode_Target_5XX_Count", "Sum"},
		}},
		{"alarm", "rds-prod-dbi-1-cpu", map[string][]string{
			"ExtendedStatistic": {"p99"},
		}},
		{"dbi", "staging-dbi-modifying", map[string][]string{
			"PendingModifiedValues": {"db.r6g.xlarge"},
			"DBParameterGroups":     {"acme-postgres16", "pending-reboot"},
		}},
		{"vpce", "vpce-0aaa111111111111a", map[string][]string{
			"DnsEntries": {".vpce.amazonaws.com"},
		}},
		{"vpce", "vpce-0failed111111111e", map[string][]string{
			"LastError": {"InsufficientFreeAddressesInSubnet", "insufficient free IP"},
		}},
		{"redshift", "warn-redshift-multi", map[string][]string{
			"PendingModifiedValues":  {"ra3.4xlarge"},
			"ClusterParameterGroups": {"in-sync"},
		}},
		{"redshift", "acme-warehouse", map[string][]string{
			"VpcSecurityGroups": {"active"},
		}},
		{"athena", "acme-analytics", map[string][]string{
			"Configuration": {"analytics-results/", "10737418240", "EncryptionOption"},
		}},
		{"mwaa", "prod-airflow-etl", map[string][]string{
			"NetworkConfiguration":        {"subnet-", "sg-"},
			"AirflowConfigurationOptions": {"core.parallelism", "64"},
		}},
		{"glue", "acme-etl-orders", map[string][]string{
			"DefaultArguments":      {"--enable-metrics"},
			"Connections":           {"acme-orders-jdbc"},
			"Timeout":               {"2880"},
			"SecurityConfiguration": {"acme-glue-security-config"},
		}},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			rows := t261Rows(t)[tc.typ]
			i := slices.IndexFunc(rows, func(r resource.Resource) bool { return r.ID == tc.id })
			if i < 0 {
				t.Fatalf("the demo has no %s %s", tc.typ, tc.id)
			}
			page := t261Open(t, tc.typ, rows[i])
			if enrich := resource.GetDetailEnricher(tc.typ); enrich != nil {
				dctx, _ := t261Demo()
				got, err := enrich(t.Context(), dctx, rows[i])
				if err != nil {
					t.Fatal(err)
				}
				page.handle(got, nil)
			}
			for path, wants := range tc.want {
				for _, w := range wants {
					page.wantShown(t, path, w)
				}
			}
		})
	}
}
