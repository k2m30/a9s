package unit_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/backup"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/aws/aws-sdk-go-v2/service/wafv2"
	wafv2types "github.com/aws/aws-sdk-go-v2/service/wafv2/types"
	"github.com/aws/smithy-go"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// tdOut counts the calls that are out at one instant.
type tdOut struct {
	mu        sync.Mutex
	now, most int
	calls     int
}

func (o *tdOut) call(d time.Duration) {
	o.mu.Lock()
	o.now++
	o.calls++
	o.most = max(o.most, o.now)
	o.mu.Unlock()
	time.Sleep(d)
	o.mu.Lock()
	o.now--
	o.mu.Unlock()
}

// tdBackup holds selections selections a plan, the reads of the ones in
// refused fail.
type tdBackup struct {
	tlBackup
	out        *tdOut
	selections int
	refused    func(id string) bool
}

func (f tdBackup) ListBackupSelections(_ context.Context, in *backup.ListBackupSelectionsInput, _ ...func(*backup.Options)) (*backup.ListBackupSelectionsOutput, error) {
	f.out.call(tlLatency)
	out := &backup.ListBackupSelectionsOutput{}
	for i := range f.selections {
		out.BackupSelectionsList = append(out.BackupSelectionsList, backuptypes.BackupSelectionsListMember{SelectionId: aws.String(fmt.Sprintf("%s/%d", *in.BackupPlanId, i))})
	}
	return out, nil
}

func (f tdBackup) GetBackupSelection(_ context.Context, in *backup.GetBackupSelectionInput, _ ...func(*backup.Options)) (*backup.GetBackupSelectionOutput, error) {
	f.out.call(tlLatency)
	if f.refused != nil && f.refused(*in.SelectionId) {
		return nil, tdRefused("GetBackupSelection")
	}
	return &backup.GetBackupSelectionOutput{BackupSelection: &backuptypes.BackupSelection{SelectionName: in.SelectionId}}, nil
}

// A read made for an item of a read shares the limit the item runs under: 50
// plans of 8 selections each never have more than EnrichmentParallelism calls
// out, and never fewer while calls are waiting.
func TestTlistDev_ANestedReadSharesTheLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := tdBackup{tlBackup: tlBackup{tlAPI: &tlAPI{}}, out: &tdOut{}, selections: 8}
		began := time.Now()
		res, err := awsclient.FetchBackupPlansPage(t.Context(), f, "")
		if err != nil || len(res.Resources) != tlItems {
			t.Fatalf("%d plans, error %v", len(res.Resources), err)
		}
		for _, r := range res.Resources {
			if sels, complete := awsclient.BackupPlanSelections(r); !complete || len(sels) != 8 || *sels[3].SelectionName != r.ID+"/3" {
				t.Errorf("%s: %d selections, complete %v, want its own 8 in order", r.ID, len(sels), complete)
			}
		}
		if f.out.most != awsclient.EnrichmentParallelism {
			t.Errorf("%d calls were out at once, want %d", f.out.most, awsclient.EnrichmentParallelism)
		}
		// 450 calls, 8 at a time, after the two calls of the page itself.
		if took, most := time.Since(began), (450/awsclient.EnrichmentParallelism+6)*tlLatency; took > most {
			t.Errorf("took %v, want at most %v", took, most)
		}
	})
}

// A plan whose selections fail is one plan, and each cause is stated once; a
// selection deleted since the list call is no failure.
func TestTlistDev_APlanWithSeveralRefusedSelectionsFailsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := tdBackup{tlBackup: tlBackup{tlAPI: &tlAPI{}}, out: &tdOut{}, selections: 3, refused: func(id string) bool {
			return strings.HasPrefix(id, "plan-07/") && id != "plan-07/0"
		}}
		res, err := awsclient.FetchBackupPlansPage(t.Context(), f, "")
		if err == nil || !strings.Contains(err.Error(), "failed for 1 of 50 IDs: GetBackupSelection") || !strings.Contains(err.Error(), "plan-07") {
			t.Errorf("error = %v, want one plan of 50 and its GetBackupSelection", err)
		}
		if sels, complete := awsclient.BackupPlanSelections(res.Resources[7]); complete || len(sels) != 1 {
			t.Errorf("plan-07: %d selections, complete %v, want the one that was read, not complete", len(sels), complete)
		}
	})
}

// A panic in one item's work reaches the goroutine that asked, whose recover
// answers it for a pivot, and ends no process.
func TestTlistDev_APanicInAnItemReachesTheCaller(t *testing.T) {
	var ran sync.Map
	defer func() {
		if rec := recover(); rec != "item 3" {
			t.Errorf("recovered %v, want the item's panic", rec)
		}
		for i := range 20 {
			if _, ok := ran.Load(i); !ok {
				t.Errorf("item %d did not run", i)
			}
		}
	}()
	_ = awsclient.ForEachParallel(t.Context(), 20, 4, func(_ context.Context, i int) { //nolint:errcheck // it panics
		ran.Store(i, true)
		if i == 3 {
			panic("item 3")
		}
	})
	t.Error("the loop returned after an item panicked")
}

// Two loads of an unchanged account show the same rows in the same order, on
// every list and every pivot.
func TestTlistDev_TwentyLoadsShowOneOrder(t *testing.T) {
	type key struct{ list, parent string }
	orders := map[key]map[string]bool{}
	note := func(k key, ids []string) {
		if orders[k] == nil {
			orders[k] = map[string]bool{}
		}
		orders[k][strings.Join(ids, "\n")] = true
	}
	ids := func(rows []resource.Resource) []string {
		var out []string
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}
	for range 20 {
		clients := demo.NewServiceClients()
		cache := resource.ResourceCache{}
		for _, td := range catalog.All() {
			fetch := resource.GetPaginatedFetcher(td.ShortName)
			if fetch == nil {
				continue
			}
			res, _ := fetch(t.Context(), clients, "") //nolint:errcheck // the rows' order is the test
			note(key{td.ShortName, ""}, ids(res.Resources))
			cache[td.ShortName] = resource.ResourceCacheEntry{Resources: res.Resources, IsTruncated: res.Pagination != nil && res.Pagination.IsTruncated}
		}
		for _, td := range catalog.All() {
			for _, r := range cache[td.ShortName].Resources[:min(3, len(cache[td.ShortName].Resources))] {
				for _, def := range resource.GetRelated(td.ShortName) {
					if def.Checker != nil && def.TargetType != "ct-events" {
						got := def.Checker(t.Context(), clients, r, cache)
						note(key{td.ShortName + " → " + def.TargetType, r.ID}, got.ResourceIDs())
					}
				}
			}
		}
	}
	for k, seen := range orders {
		if len(seen) > 1 {
			t.Errorf("%s %s: %d different orders in 20 loads", k.list, k.parent, len(seen))
		}
	}
}

type tdNodegroups struct {
	awsclient.EKSAPI
	out *tdOut
}

func (f tdNodegroups) ListClusters(context.Context, *eks.ListClustersInput, ...func(*eks.Options)) (*eks.ListClustersOutput, error) {
	f.out.call(tlLatency)
	return &eks.ListClustersOutput{Clusters: []string{"b", "a"}}, nil
}

func (f tdNodegroups) ListNodegroups(_ context.Context, in *eks.ListNodegroupsInput, _ ...func(*eks.Options)) (*eks.ListNodegroupsOutput, error) {
	f.out.call(tlLatency)
	page, next := tlPage(60, in.NextToken, aws.ToInt32(in.MaxResults), tlName("ng"))
	return &eks.ListNodegroupsOutput{Nodegroups: page, NextToken: next}, nil
}

func (f tdNodegroups) DescribeNodegroup(_ context.Context, in *eks.DescribeNodegroupInput, _ ...func(*eks.Options)) (*eks.DescribeNodegroupOutput, error) {
	f.out.call(tlLatency)
	return &eks.DescribeNodegroupOutput{Nodegroup: &ekstypes.Nodegroup{ClusterName: in.ClusterName, NodegroupName: in.NodegroupName, Status: ekstypes.NodegroupStatusActive}}, nil
}

// A page of node groups describes the groups it has room for side by side, and
// ends and resumes where one read after another would.
func TestTlistDev_NodeGroupsAreDescribedSideBySide(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &awsclient.ServiceClients{Region: "us-east-1", EKS: tdNodegroups{out: &tdOut{}}}
		var got, want []string
		for token := ""; ; {
			began := time.Now()
			res, err := resource.GetPaginatedFetcher("ng")(t.Context(), c, token)
			if err != nil {
				t.Fatal(err)
			}
			if took := time.Since(began); took > 2*time.Second {
				t.Errorf("a page of %d node groups took %v, want at most 2s", len(res.Resources), took)
			}
			if len(res.Resources) > awsclient.DefaultPageSize {
				t.Errorf("a page holds %d rows, want at most %d", len(res.Resources), awsclient.DefaultPageSize)
			}
			for _, r := range res.Resources {
				got = append(got, r.ID)
			}
			if token = res.Pagination.NextToken; token == "" {
				break
			}
		}
		for _, cluster := range []string{"b", "a"} {
			for i := range 60 {
				want = append(want, cluster+"/"+tlName("ng")(i))
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("rows:\n got %v\nwant %v", got, want)
		}
	})
}

type tdLogScopes struct {
	awsclient.WAFv2API
	answer map[wafv2types.LogScope]error
}

func (f tdLogScopes) GetLoggingConfiguration(_ context.Context, in *wafv2.GetLoggingConfigurationInput, _ ...func(*wafv2.Options)) (*wafv2.GetLoggingConfigurationOutput, error) {
	if err := f.answer[in.LogScope]; err != nil {
		return nil, err
	}
	return &wafv2.GetLoggingConfigurationOutput{LoggingConfiguration: &wafv2types.LoggingConfiguration{}}, nil
}

func (f tdLogScopes) ListResourcesForWebACL(context.Context, *wafv2.ListResourcesForWebACLInput, ...func(*wafv2.Options)) (*wafv2.ListResourcesForWebACLOutput, error) {
	return &wafv2.ListResourcesForWebACLOutput{ResourceArns: []string{"arn:aws:apigateway:us-east-1::/restapis/a/stages/prod"}}, nil
}

// With no logging configuration found, every scope that failed is a cause; a
// configuration found under any scope is logging, and leaves no mark.
func TestTlistDev_EveryFailedLogScopeIsACause(t *testing.T) {
	denied := &smithy.OperationError{ServiceID: "WAFV2", OperationName: "GetLoggingConfiguration", Err: &smithy.GenericAPIError{Code: "AccessDeniedException", Message: "no"}}
	broken := tdRefused("GetLoggingConfiguration")
	none := &wafv2types.WAFNonexistentItemException{}
	for _, tc := range []struct {
		name   string
		answer map[wafv2types.LogScope]error
		causes []string
		off    bool
	}{
		{"two scopes fail", map[wafv2types.LogScope]error{wafv2types.LogScopeCustomer: denied, wafv2types.LogScopeSecurityLake: broken, wafv2types.LogScopeCloudwatchTelemetryRuleManaged: none},
			[]string{"GetLoggingConfiguration for CUSTOMER denied", "GetLoggingConfiguration for SECURITY_LAKE"}, false},
		{"two scopes denied", map[wafv2types.LogScope]error{wafv2types.LogScopeCustomer: denied, wafv2types.LogScopeSecurityLake: denied, wafv2types.LogScopeCloudwatchTelemetryRuleManaged: none},
			[]string{"GetLoggingConfiguration for CUSTOMER denied", "GetLoggingConfiguration for SECURITY_LAKE denied"}, false},
		{"found beside two failures", map[wafv2types.LogScope]error{wafv2types.LogScopeCustomer: denied, wafv2types.LogScopeSecurityLake: broken}, nil, false},
		{"none anywhere", map[wafv2types.LogScope]error{wafv2types.LogScopeCustomer: none, wafv2types.LogScopeSecurityLake: none, wafv2types.LogScopeCloudwatchTelemetryRuleManaged: none}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			acl := tqDevACL(0)
			res, _ := awsclient.EnrichWAFLogging(t.Context(), &awsclient.ServiceClients{Region: "us-east-1", WAFv2: tdLogScopes{answer: tc.answer}}, []resource.Resource{acl}, nil)
			if got := res.Marks[acl.ID]["GetLoggingConfiguration"]; !slices.Equal(got, tc.causes) {
				t.Errorf("causes = %q, want %q", got, tc.causes)
			}
			if got := tqR2HasCode(res.Findings[acl.ID], "waf.no-logging"); got != tc.off {
				t.Errorf("waf.no-logging raised = %v, want %v", got, tc.off)
			}
		})
	}
}

// tdTenants is a multi-tenant distribution, E1TENANTS, one tenant of which
// sets a web ACL of its own.
type tdTenants struct {
	awsclient.CloudFrontAPI
	acl     string
	refused error
}

func (f tdTenants) ListDistributionsByWebACLId(context.Context, *cloudfront.ListDistributionsByWebACLIdInput, ...func(*cloudfront.Options)) (*cloudfront.ListDistributionsByWebACLIdOutput, error) {
	return &cloudfront.ListDistributionsByWebACLIdOutput{DistributionList: &cftypes.DistributionList{}}, nil
}

func (f tdTenants) ListDistributionTenantsByCustomization(_ context.Context, in *cloudfront.ListDistributionTenantsByCustomizationInput, _ ...func(*cloudfront.Options)) (*cloudfront.ListDistributionTenantsByCustomizationOutput, error) {
	if f.refused != nil {
		return nil, f.refused
	}
	out := &cloudfront.ListDistributionTenantsByCustomizationOutput{}
	if aws.ToString(in.WebACLArn) == f.acl {
		for _, id := range []string{"dt_1", "dt_2"} {
			out.DistributionTenantList = append(out.DistributionTenantList, cftypes.DistributionTenantSummary{Id: aws.String(id), DistributionId: aws.String("E1TENANTS")})
		}
	}
	return out, nil
}

func (f tdTenants) ListDistributionTenants(_ context.Context, in *cloudfront.ListDistributionTenantsInput, _ ...func(*cloudfront.Options)) (*cloudfront.ListDistributionTenantsOutput, error) {
	if f.refused != nil {
		return nil, f.refused
	}
	if in.AssociationFilter == nil || aws.ToString(in.AssociationFilter.DistributionId) != "E1TENANTS" {
		return &cloudfront.ListDistributionTenantsOutput{}, nil
	}
	tenant := func(action cftypes.CustomizationActionType, arn string) cftypes.DistributionTenantSummary {
		return cftypes.DistributionTenantSummary{DistributionId: aws.String("E1TENANTS"), Customizations: &cftypes.Customizations{WebAcl: &cftypes.WebAclCustomization{Action: action, Arn: aws.String(arn)}}}
	}
	return &cloudfront.ListDistributionTenantsOutput{DistributionTenantList: []cftypes.DistributionTenantSummary{
		{DistributionId: aws.String("E1TENANTS")},
		tenant(cftypes.CustomizationActionTypeOverride, f.acl), tenant(cftypes.CustomizationActionTypeOverride, f.acl),
		tenant(cftypes.CustomizationActionTypeDisable, ""),
	}}, nil
}

// "You can specify override to specify a separate AWS WAF web ACL for the
// distribution tenant" (API_WebAclCustomization): such an ACL is on no
// distribution's own WebACLId, and it protects one.
func TestTlistDev_AWebACLOfADistributionTenantIsAssociated(t *testing.T) {
	const arn = "arn:aws:wafv2:us-east-1:123456789012:global/webacl/tenant/1"
	acl := resource.Resource{ID: "1", Name: "tenant", Fields: map[string]string{"scope": "CLOUDFRONT", "arn": arn, "id": "1"}}
	dist := resource.Resource{ID: "E1TENANTS", RawStruct: cftypes.DistributionSummary{Id: aws.String("E1TENANTS"), ConnectionMode: cftypes.ConnectionModeTenantOnly}}
	cache := resource.ResourceCache{"waf": {Resources: []resource.Resource{acl}}, "cf": {Resources: []resource.Resource{dist}}}
	denied := &smithy.OperationError{ServiceID: "CloudFront", OperationName: "ListDistributionTenantsByCustomization", Err: &smithy.GenericAPIError{Code: "AccessDenied", Message: "no"}}
	for _, tc := range []struct {
		name         string
		cf           tdTenants
		orphan       bool
		mark         string
		cfIDs, wafID []string
		state        domain.RelatedRowState
	}{
		{"a tenant uses it", tdTenants{acl: arn}, false, "", []string{"E1TENANTS"}, []string{"1"}, domain.RelatedResolved},
		{"no tenant uses it", tdTenants{acl: "arn:other"}, true, "", nil, nil, domain.RelatedResolved},
		{"the tenants were refused", tdTenants{refused: denied}, false, "ListDistributionTenantsByCustomization denied", nil, nil, domain.RelatedError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &awsclient.ServiceClients{Region: "us-east-1", WAFv2: &tqDevWAF{}, CloudFront: tc.cf}
			res, _ := awsclient.EnrichWAFLogging(t.Context(), c, []resource.Resource{acl}, nil)
			if got := tqR2HasCode(res.Findings[acl.ID], "waf.orphan"); got != tc.orphan {
				t.Errorf("waf.orphan raised = %v, want %v", got, tc.orphan)
			}
			if got := res.TruncatedIDs[acl.ID]; got != tc.mark {
				t.Errorf("mark = %q, want %q", got, tc.mark)
			}
			for _, side := range []struct {
				source, target string
				row            resource.Resource
				want           []string
			}{{"waf", "cf", acl, tc.cfIDs}, {"cf", "waf", dist, tc.wafID}} {
				got := checkerByTarget(t, side.source, side.target)(t.Context(), c, side.row, cache)
				if !slices.Equal(got.ResourceIDs(), side.want) || got.State() != tc.state {
					t.Errorf("%s → %s: %v, state %v, want %v, state %v", side.source, side.target, got.ResourceIDs(), got.State(), side.want, tc.state)
				}
			}
		})
	}
}

type tdStatuses struct {
	awsclient.EC2API
}

func (tdStatuses) DescribeInstances(context.Context, *ec2.DescribeInstancesInput, ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	return &ec2.DescribeInstancesOutput{Reservations: []ec2types.Reservation{{Instances: []ec2types.Instance{{InstanceId: aws.String("i-1")}, {InstanceId: aws.String("i-2")}}}}}, nil
}

func (tdStatuses) DescribeInstanceStatus(context.Context, *ec2.DescribeInstanceStatusInput, ...func(*ec2.Options)) (*ec2.DescribeInstanceStatusOutput, error) {
	return nil, tdRefused("DescribeInstanceStatus")
}

// An instance whose health was not read keeps its row, and the operator is
// told why its Health cell is empty.
func TestTlistDev_ARefusedInstanceStatusIsReported(t *testing.T) {
	res, err := awsclient.FetchEC2InstancesPage(t.Context(), tdStatuses{}, "")
	if len(res.Resources) != 2 {
		t.Errorf("%d rows, want 2", len(res.Resources))
	}
	if err == nil || !strings.Contains(err.Error(), "failed for 2 of 2 IDs: DescribeInstanceStatus") {
		t.Errorf("error = %v, want the refused DescribeInstanceStatus of both", err)
	}
}
