package unit

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	smithy "github.com/aws/smithy-go"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

func cxEKSDenied() error {
	return &smithy.OperationError{
		ServiceID:     "EKS",
		OperationName: "DescribeClusterVersions",
		Err: &smithy.GenericAPIError{
			Code:    "AccessDeniedException",
			Message: "User: arn:aws:sts::123456789012:assumed-role/example-readonly/session is not authorized to perform: eks:DescribeClusterVersions",
			Fault:   smithy.FaultClient,
		},
	}
}

func cxEKSRun(t *testing.T, api awsclient.EKSAPI, rows []resource.Resource) (awsclient.IssueEnricherResult, error) {
	t.Helper()
	e, ok := awsclient.Wave2EnricherFor("eks")
	if !ok {
		t.Fatal("eks has no Wave 2 enricher")
	}
	return e.Run(context.Background(), &awsclient.ServiceClients{EKS: api}, rows, nil, false, nil)
}

// cxEKSFetched is the fetcher's rows alone, before any Wave 2 pass.
func cxEKSFetched(t *testing.T, fake *w6bEKSFake) []resource.Resource {
	t.Helper()
	out, err := BindPage("eks")(awsclient.FetchEKSClustersPage(context.Background(), &awsclient.ServiceClients{EKS: fake}, ""))
	if err != nil {
		t.Fatalf("FetchEKSClustersPage: %v", err)
	}
	return out.Resources
}

// cxEKSPagedFake answers DescribeClusterVersions one version a page, always
// with a further page: a9s stops at its page limit before the catalogue ends.
type cxEKSPagedFake struct {
	*w6bEKSFake
	listed []string
}

func (f *cxEKSPagedFake) DescribeClusterVersions(_ context.Context, in *eks.DescribeClusterVersionsInput, _ ...func(*eks.Options)) (*eks.DescribeClusterVersionsOutput, error) {
	page := 0
	if in.NextToken != nil {
		_, _ = fmt.Sscanf(aws.ToString(in.NextToken), "page-%d", &page) //nolint:errcheck // the token is this fake's own
	}
	v := f.listed[page%len(f.listed)]
	return &eks.DescribeClusterVersionsOutput{
		ClusterVersions: []ekstypes.ClusterVersionInformation{{ClusterVersion: aws.String(v), ClusterType: aws.String("eks"), VersionStatus: ekstypes.VersionStatusStandardSupport}},
		NextToken:       aws.String(fmt.Sprintf("page-%d", page+1)),
	}, nil
}

// The version-support verdict is the Wave 2 pass's alone: the catalogue read
// that answers it also writes the field and raises the finding, so a cluster
// whose list load could not read the catalogue gets the real verdict once the
// pass reads it, and the fetcher decides no support state of its own.
func TestCX_EKSVersionSupportHasOneOwnerInWave2(t *testing.T) {
	clusters := map[string]*ekstypes.Cluster{
		"acme-staging": w6bEKSCluster("acme-staging", "1.28"),
		"acme-prod":    w6bEKSCluster("acme-prod", "1.33"),
	}
	order := []string{"acme-staging", "acme-prod"}

	for _, def := range catalog.FindAny("eks").Findings {
		if def.Code == w6bEKSCodeVersionOld && def.Source != "wave2" {
			t.Errorf("%s is declared with Source %q, want wave2", w6bEKSCodeVersionOld, def.Source)
		}
	}
	answering := &w6bEKSFake{order: order, clusters: clusters, versions: w6bEKSSupportedVersions()}
	for _, r := range cxEKSFetched(t, answering) {
		if hasCode(r.Findings, w6bEKSCodeVersionOld) {
			t.Errorf("the fetched row %s carries %s before the Wave 2 pass", r.ID, w6bEKSCodeVersionOld)
		}
	}

	t.Run("a retry after a refused list load lands", func(t *testing.T) {
		rows := cxEKSFetched(t, &w6bEKSFake{order: order, clusters: clusters, versionsErr: cxEKSDenied()})
		res, err := cxEKSRun(t, answering, rows)
		if err != nil {
			t.Errorf("an answering catalogue returned %v", err)
		}
		for name, want := range map[string]string{"acme-staging": "out of standard support", "acme-prod": "standard"} {
			if got := res.FieldUpdates[name]["version_support"]; got != want {
				t.Errorf("%s version_support = %q, want %q", name, got, want)
			}
			if mark, ok := res.TruncatedIDs[name]; ok {
				t.Errorf("%s is marked %q after the catalogue answered", name, mark)
			}
		}
		pw1RequireFinding(t, res.Findings["acme-staging"], w6bEKSCodeVersionOld, w6bEKSVersionPhrase("1.28"), domain.SevBroken, "wave2")
		pw1RequireNoFinding(t, res.Findings["acme-prod"], w6bEKSCodeVersionOld)
	})

	t.Run("a refused read is the pass's failure", func(t *testing.T) {
		refusing := &w6bEKSFake{order: order, clusters: clusters, versionsErr: cxEKSDenied()}
		res, err := cxEKSRun(t, refusing, cxEKSFetched(t, refusing))
		if err == nil {
			t.Error("DescribeClusterVersions was refused and the pass returned no error")
		}
		for _, name := range order {
			if got := res.TruncatedIDs[name]; got != "eks:DescribeClusterVersions denied" {
				t.Errorf("%s TruncatedIDs = %q, want %q", name, got, "eks:DescribeClusterVersions denied")
			}
			pw1RequireNoFinding(t, res.Findings[name], w6bEKSCodeVersionOld)
		}
	})

	t.Run("a catalogue cut at the page limit lists nothing as absent", func(t *testing.T) {
		paged := &cxEKSPagedFake{w6bEKSFake: &w6bEKSFake{order: order, clusters: clusters}, listed: []string{"1.33"}}
		res, _ := cxEKSRun(t, paged, cxEKSFetched(t, paged.w6bEKSFake)) //nolint:errcheck // judged by its rows
		if got := res.TruncatedIDs["acme-staging"]; got == "" || got == "version not listed by AWS" {
			t.Errorf("acme-staging, on a version the cut catalogue did not reach, reads %q; want not inspected for the page limit, not %q", got, "version not listed by AWS")
		}
		if got := res.FieldUpdates["acme-prod"]["version_support"]; got != "standard" {
			t.Errorf("acme-prod, listed on a page read, version_support = %q, want %q", got, "standard")
		}
	})
}

// cxTruncatedBackup is a backup list cut short that still holds plan.
func cxTruncatedBackup(plan resource.Resource) resource.ResourceCache {
	return resource.ResourceCache{
		"backup":   resource.ResourceCacheEntry{Resources: []resource.Resource{plan}, IsTruncated: true},
		"ebs-snap": resource.ResourceCacheEntry{Resources: []resource.Resource{}},
	}
}

// A plan the session holds that selects a resource covers it whether or not
// the rest of the plan list was read: coverage and the related panel answer
// from the same plans. Only a resource no held plan selects is undecided
// while the list is incomplete.
func TestCX_BackupCoverageFromHeldPlansOfAnIncompleteList(t *testing.T) {
	table := resource.Resource{
		ID: "acme-ledger", Name: "acme-ledger",
		Fields:    map[string]string{"table_name": "acme-ledger", "arn": bk551TableARN},
		RawStruct: ddbtypes.TableDescription{TableName: aws.String("acme-ledger"), TableArn: aws.String(bk551TableARN)},
	}
	for _, tc := range []struct {
		short string
		row   resource.Resource
		arn   string
		code  domain.FindingCode
	}{
		{"ebs", bk551Volume(map[string]string{"Name": "acme-ledger-data"}), bk551VolumeARN, awsclient.CodeEBSNotInBackupPlan},
		{"ddb", table, bk551TableARN, awsclient.CodeDDBNotInBackupPlan},
	} {
		t.Run(tc.short, func(t *testing.T) {
			e, ok := awsclient.Wave2EnricherFor(tc.short)
			if !ok {
				t.Fatalf("%s has no Wave 2 enricher", tc.short)
			}
			covering := cxTruncatedBackup(bk551Plan(t, backuptypes.BackupSelection{Resources: []string{tc.arn}}))
			res, _ := e.Run(context.Background(), bk551Clients(), []resource.Resource{tc.row}, covering, false, nil) //nolint:errcheck // judged by its row
			if hasCode(res.Findings[tc.row.ID], tc.code) {
				t.Errorf("%s raised %s while a held plan selects it", tc.row.ID, tc.code)
			}
			if mark := res.Marks[tc.row.ID]["backup coverage"]; mark != nil {
				t.Errorf("%s coverage is marked %q while a held plan selects it", tc.row.ID, mark)
			}
			if codes, partial := res.Answered[tc.row.ID]; partial && !slices.Contains(codes, tc.code) {
				t.Errorf("%s coverage is not reported answered, so an earlier %s outlives the covering plan", tc.row.ID, tc.code)
			}
			var pivot resource.RelatedCheckResult
			for _, def := range resource.GetRelated(tc.short) {
				if def.TargetType == "backup" {
					pivot = def.Checker(context.Background(), bk551Clients(), tc.row, covering)
				}
			}
			if !slices.Contains(pivot.ResourceIDs(), bk551PlanID) {
				t.Errorf("the %s backup pivot lists %v, want the covering plan %s", tc.short, pivot.ResourceIDs(), bk551PlanID)
			}

			other := cxTruncatedBackup(bk551Plan(t, backuptypes.BackupSelection{Resources: []string{"arn:aws:fsx:*"}}))
			res, _ = e.Run(context.Background(), bk551Clients(), []resource.Resource{tc.row}, other, false, nil) //nolint:errcheck // judged by its row
			if hasCode(res.Findings[tc.row.ID], tc.code) {
				t.Errorf("%s raised %s from an incomplete plan list", tc.row.ID, tc.code)
			}
			if got := res.TruncatedIDs[tc.row.ID]; got != "backup list incomplete" {
				t.Errorf("%s with no held plan selecting it reads %q, want %q", tc.row.ID, got, "backup list incomplete")
			}
		})
	}
}
