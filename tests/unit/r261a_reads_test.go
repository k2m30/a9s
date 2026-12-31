package unit_test

// Each type's detail reads what its row can name, and says on the page what it
// could not read.

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	apigwtypes "github.com/aws/aws-sdk-go-v2/service/apigatewayv2/types"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/efs"
	efstypes "github.com/aws/aws-sdk-go-v2/service/efs/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
	"github.com/aws/aws-sdk-go-v2/service/wafv2"
	wafv2types "github.com/aws/aws-sdk-go-v2/service/wafv2/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/resource"
)

// r261aPage opens row, makes its detail read and returns the page.
func r261aPage(t *testing.T, typ string, row resource.Resource, clients *awsclient.ServiceClients) r261aDetail {
	t.Helper()
	d := r261aOpen(t, typ, row, clients)
	d.answer(t, d.open())
	return d
}

// lines is the whole page, one line per row.
func (d r261aDetail) lines() []string {
	var out []string
	for _, f := range d.ctrl.Snapshot().Body.Detail.Fields {
		if f.Key == f.Value {
			out = append(out, f.Value)
			continue
		}
		out = append(out, f.Key+": "+f.Value)
	}
	return out
}

var r261aUnread = regexp.MustCompile(`(?i)not read|not inspected`)

func TestR261a_Transfer_AFailedReadIsToldOnThePage(t *testing.T) {
	const typ = "transfer_agreements"
	rows := r261aRows(t)[typ]
	row := rows[slices.IndexFunc(rows, func(r resource.Resource) bool { return r.ID == fixtures.AgreementProdPartnerID })]
	for _, op := range []string{"", "DescribeProfile", "DescribeCertificate"} {
		t.Run("refused "+op, func(t *testing.T) {
			clients, inj := demo.NewServiceClients(), &t576Injector{}
			t576WrapClients(clients, inj)
			inj.fail = t576DenyOp(op)
			page := r261aPage(t, typ, row, clients).lines()
			if told := slices.ContainsFunc(page, r261aUnread.MatchString); told != (op != "") {
				t.Errorf("%q refused: the page says that something was not read = %v:\n  %s", op, told, strings.Join(page, "\n  "))
			}
		})
	}
}

// r261aPages answers a paged list: pages of one item each, the last of which
// fails, names one more page for ever, or ends the list.
type r261aPages struct {
	n       int
	endless bool
	fail    bool
}

func (p r261aPages) next(token *string) (item int, more *string, err error) {
	item, _ = strconv.Atoi(aws.ToString(token)) //nolint:errcheck // no token is the first page
	if p.fail && item == p.n {
		return 0, nil, t576Throttled("", "the next page")
	}
	if p.endless || p.fail || item+1 < p.n {
		return item, aws.String(strconv.Itoa(item + 1)), nil
	}
	return item, nil, nil
}

type r261aStages struct {
	awsclient.APIGatewayV2API
	r261aPages
}

func (f *r261aStages) GetStages(_ context.Context, in *apigatewayv2.GetStagesInput, _ ...func(*apigatewayv2.Options)) (*apigatewayv2.GetStagesOutput, error) {
	i, more, err := f.next(in.NextToken)
	if err != nil {
		return nil, err
	}
	return &apigatewayv2.GetStagesOutput{Items: []apigwtypes.Stage{{StageName: aws.String("stage-" + strconv.Itoa(i))}}, NextToken: more}, nil
}

type r261aMounts struct {
	awsclient.EFSAPI
	r261aPages
}

func (f *r261aMounts) DescribeMountTargets(_ context.Context, in *efs.DescribeMountTargetsInput, _ ...func(*efs.Options)) (*efs.DescribeMountTargetsOutput, error) {
	i, more, err := f.next(in.Marker)
	if err != nil {
		return nil, err
	}
	return &efs.DescribeMountTargetsOutput{MountTargets: []efstypes.MountTargetDescription{{MountTargetId: aws.String("fsmt-" + strconv.Itoa(i))}}, NextMarker: more}, nil
}

// A list that stopped before its last page shows the items read and says that
// there are or may be more; a list read whole says nothing.
func TestR261a_AListThatStoppedEarlyIsMarkedAsCut(t *testing.T) {
	rows := r261aRows(t)
	mark := regexp.MustCompile(`(?i)not read|not inspected|not all|more|\d\+|cut|incomplete|partial`)
	for _, tc := range []struct {
		typ, last string
		clients   func(p r261aPages) *awsclient.ServiceClients
		has       func(r resource.Resource) bool
	}{
		{"apigw", "stage-", func(p r261aPages) *awsclient.ServiceClients {
			c := demo.NewServiceClients()
			c.APIGatewayV2 = &r261aStages{c.APIGatewayV2, p}
			return c
		}, func(r resource.Resource) bool { _, http := r.RawStruct.(apigwtypes.Api); return http }},
		{"efs", "fsmt-", func(p r261aPages) *awsclient.ServiceClients {
			c := demo.NewServiceClients()
			c.EFS = &r261aMounts{c.EFS, p}
			return c
		}, func(resource.Resource) bool { return true }},
	} {
		row := rows[tc.typ][slices.IndexFunc(rows[tc.typ], tc.has)]
		for _, cut := range []struct {
			name  string
			pages r261aPages
			n     int
		}{
			{"the third page is throttled", r261aPages{n: 2, fail: true}, 2},
			{"the page cap is reached", r261aPages{endless: true}, awsclient.PerParentPageCap},
		} {
			t.Run(tc.typ+"/"+cut.name, func(t *testing.T) {
				whole := r261aPage(t, tc.typ, row, tc.clients(r261aPages{n: cut.n})).lines()
				got := r261aPage(t, tc.typ, row, tc.clients(cut.pages)).lines()
				if want := tc.last + strconv.Itoa(cut.n-1); r261aCount(got, want) == 0 || r261aCount(whole, want) == 0 {
					t.Fatalf("the page lacks the last item read, %s:\n  %s", want, strings.Join(got, "\n  "))
				}
				extra := slices.DeleteFunc(slices.Clone(got), func(l string) bool { return slices.Contains(whole, l) })
				if !slices.ContainsFunc(extra, mark.MatchString) {
					t.Errorf("a cut list reads as a whole one of the same items; the page adds %q", extra)
				}
			})
		}
	}
}

// The policy list and a group's policies pivot both open rows of a group's
// inline policy. GetGroupPolicy returns the document, URL-encoded.
func TestR261a_Policy_AnInlineGroupPolicyShowsItsDocument(t *testing.T) {
	clients := demo.NewServiceClients()
	inline := slices.DeleteFunc(slices.Clone(r261aRows(t)["policy"]), func(r resource.Resource) bool { return r.Fields["policy_type"] != "inline" })
	if len(inline) == 0 {
		t.Fatal("the demo lists no inline group policy")
	}
	byID, err := resource.GetFetchByIDs("policy")(t.Context(), clients, []string{inline[0].ID})
	if err != nil || len(byID) != 1 {
		t.Fatalf("reading %s by its ID: %d rows, %v", inline[0].ID, len(byID), err)
	}
	for _, row := range append(inline, byID[0]) {
		group := strings.TrimPrefix(row.Fields["path"], "inline/")
		out, err := clients.IAM.(awsclient.IAMGetGroupPolicyAPI).GetGroupPolicy(t.Context(), &iam.GetGroupPolicyInput{GroupName: &group, PolicyName: &row.Name})
		if err != nil {
			t.Fatal(err)
		}
		text, err := url.QueryUnescape(*out.PolicyDocument)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct{ Statement []map[string]any }
		if err := json.Unmarshal([]byte(text), &doc); err != nil || len(doc.Statement) == 0 {
			t.Fatalf("%s: document %q: %v", row.ID, text, err)
		}
		d := r261aPage(t, "policy", row, clients)
		d.wantShown(t, "Document", "Statement")
		for _, st := range doc.Statement {
			for _, want := range r261aStrings(st["Action"]) {
				d.wantShown(t, "Document", want)
			}
		}
		if log := d.ctrl.ErrorHistoryLines(); len(log) > 0 {
			t.Errorf("%s: opening it reports %q", row.ID, log)
		}
	}

	refusing, inj := demo.NewServiceClients(), &t576Injector{fail: t576DenyOp("GetGroupPolicy")}
	t576WrapClients(refusing, inj)
	r261aPage(t, "policy", inline[0], refusing).wantNotRead(t, "Document", "GetGroupPolicy")
}

func r261aStrings(v any) (out []string) {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []any:
		for _, x := range v {
			out = append(out, r261aStrings(x)...)
		}
	}
	return out
}

type r261aECS struct {
	awsclient.ECSAPI
	asked []string
}

func (f *r261aECS) DescribeTaskDefinition(_ context.Context, in *ecs.DescribeTaskDefinitionInput, _ ...func(*ecs.Options)) (*ecs.DescribeTaskDefinitionOutput, error) {
	f.asked = append(f.asked, aws.ToString(in.TaskDefinition))
	return &ecs.DescribeTaskDefinitionOutput{TaskDefinition: &ecstypes.TaskDefinition{
		TaskDefinitionArn:    in.TaskDefinition,
		ContainerDefinitions: []ecstypes.ContainerDefinition{{Name: aws.String("runs-" + aws.ToString(in.TaskDefinition))}},
	}}, nil
}

// CreateService: "A task definition must be specified if the service uses
// either the ECS or CODE_DEPLOY deployment controllers." An EXTERNAL one names
// it in its task sets, and the PRIMARY one "is serving production traffic".
func TestR261a_ECSService_AnExternalControllersServiceShowsItsPrimaryTaskSet(t *testing.T) {
	set := func(status, def string) ecstypes.TaskSet {
		return ecstypes.TaskSet{Id: aws.String("ecs-svc/" + status), Status: aws.String(status), TaskDefinition: aws.String(def)}
	}
	for _, tc := range []struct {
		name string
		sets []ecstypes.TaskSet
		want string
	}{
		{"primary listed last", []ecstypes.TaskSet{set("DRAINING", "acme:1"), set("ACTIVE", "acme:3"), set("PRIMARY", "acme:2")}, "acme:2"},
		{"one task set", []ecstypes.TaskSet{set("PRIMARY", "acme:7")}, "acme:7"},
		{"no task set", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clients := demo.NewServiceClients()
			fake := &r261aECS{ECSAPI: clients.ECS}
			clients.ECS = fake
			d := r261aPage(t, "ecs-svc", resource.Resource{
				ID: "acme/external", Name: "external", Type: "ecs-svc", Fields: map[string]string{"service_name": "external"},
				RawStruct: ecstypes.Service{
					ServiceName: aws.String("external"), ServiceArn: aws.String("arn:aws:ecs:us-east-1:123456789012:service/acme/external"),
					ClusterArn: aws.String("arn:aws:ecs:us-east-1:123456789012:cluster/acme"), Status: aws.String("ACTIVE"),
					DeploymentController: &ecstypes.DeploymentController{Type: ecstypes.DeploymentControllerTypeExternal}, TaskSets: tc.sets,
				},
			}, clients)
			if log := d.ctrl.ErrorHistoryLines(); len(log) > 0 {
				t.Errorf("opening the service reports %q", log)
			}
			if tc.want == "" {
				if len(fake.asked) > 0 {
					t.Errorf("task definitions %q were read for a service that names none", fake.asked)
				}
				if got := d.value(t, "ContainerDefinitions"); got != "-" {
					t.Errorf("ContainerDefinitions = %q, want %q", got, "-")
				}
				return
			}
			d.wantShown(t, "ContainerDefinitions", "runs-"+tc.want)
			if !slices.Equal(fake.asked, []string{tc.want}) {
				t.Errorf("task definitions read = %q, want %q alone", fake.asked, tc.want)
			}
		})
	}
}

type r261aWAF struct {
	awsclient.WAFv2API
	pre, post []wafv2types.FirewallManagerRuleGroup
}

func (f *r261aWAF) GetWebACL(_ context.Context, in *wafv2.GetWebACLInput, _ ...func(*wafv2.Options)) (*wafv2.GetWebACLOutput, error) {
	return &wafv2.GetWebACLOutput{WebACL: &wafv2types.WebACL{
		Name: in.Name, Id: in.Id, DefaultAction: &wafv2types.DefaultAction{Allow: &wafv2types.AllowAction{}},
		PreProcessFirewallManagerRuleGroups: f.pre, PostProcessFirewallManagerRuleGroups: f.post,
	}}, nil
}

// Firewall Manager's groups run before and after the ACL's own rules and can
// block what its default action allows.
func TestR261a_WAF_ShowsTheFirewallManagerRuleGroups(t *testing.T) {
	const pre, post = "PreProcessFirewallManagerRuleGroups", "PostProcessFirewallManagerRuleGroups"
	group := func(name string, priority int32) wafv2types.FirewallManagerRuleGroup {
		return wafv2types.FirewallManagerRuleGroup{Name: &name, Priority: priority, OverrideAction: &wafv2types.OverrideAction{None: &wafv2types.NoneAction{}},
			FirewallManagerStatement: &wafv2types.FirewallManagerStatement{ManagedRuleGroupStatement: &wafv2types.ManagedRuleGroupStatement{
				Name: aws.String("AWSManagedRulesCommonRuleSet"), VendorName: aws.String("AWS")}}}
	}
	rows := r261aRows(t)["waf"]
	open := func(f r261aWAF) r261aDetail {
		clients := demo.NewServiceClients()
		f.WAFv2API = clients.WAFv2
		clients.WAFv2 = &f
		return r261aPage(t, "waf", rows[0], clients)
	}
	d := open(r261aWAF{pre: []wafv2types.FirewallManagerRuleGroup{group("fms-first-block", 1)}, post: []wafv2types.FirewallManagerRuleGroup{group("fms-last-block", 2)}})
	d.wantShown(t, pre, "fms-first-block")
	d.wantShown(t, pre, "AWSManagedRulesCommonRuleSet")
	d.wantShown(t, post, "fms-last-block")
	if v := d.value(t, pre); strings.Contains(v, "fms-last-block") {
		t.Errorf("%s = %q holds the last set too", pre, v)
	}
	d = open(r261aWAF{})
	for _, path := range []string{pre, post} {
		if got := d.value(t, path); got != "-" {
			t.Errorf("%s of an ACL no policy manages = %q, want %q", path, got, "-")
		}
	}
}

type r261aSFN struct {
	awsclient.SFNAPI
	asked []string
}

func (f *r261aSFN) DescribeExecution(_ context.Context, in *sfn.DescribeExecutionInput, _ ...func(*sfn.Options)) (*sfn.DescribeExecutionOutput, error) {
	f.asked = append(f.asked, aws.ToString(in.ExecutionArn))
	return &sfn.DescribeExecutionOutput{ExecutionArn: in.ExecutionArn, Input: aws.String(`{"order":"r261a-input"}`)}, nil
}

// AWS: "Executions of an EXPRESS state machine aren't supported by
// DescribeExecution unless a Map Run dispatched them." Its ARN has the
// resource part express where a STANDARD one has execution; the machine's name
// is free.
func TestR261a_SFNExecution_AStandardMachineNamedExpressIsRead(t *testing.T) {
	for _, tc := range []struct {
		name, arn string
		mapRun    *string
		read      bool
	}{
		{"standard machine named express", "arn:aws:states:eu-west-1:123456789012:execution:express:run-1", nil, true},
		{"standard machine", "arn:aws:states:eu-west-1:123456789012:execution:acme-orders:run-1", nil, true},
		{"express machine", "arn:aws:states:eu-west-1:123456789012:express:acme-orders:run-1:6c1b0e8a-0000-4000-8000-000000000001", nil, false},
		{"express machine named execution", "arn:aws:states:eu-west-1:123456789012:express:execution:run-1:6c1b0e8a-0000-4000-8000-000000000001", nil, false},
		{"express machine in China", "arn:aws-cn:states:cn-north-1:123456789012:express:acme-orders:run-1:6c1b0e8a-0000-4000-8000-000000000001", nil, false},
		{"express child of a Map Run", "arn:aws:states:eu-west-1:123456789012:express:acme-orders/map:run-1:6c1b0e8a-0000-4000-8000-000000000001",
			aws.String("arn:aws:states:eu-west-1:123456789012:mapRun:acme-orders/map:6c1b0e8a-0000-4000-8000-000000000002"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clients := demo.NewServiceClients()
			fake := &r261aSFN{SFNAPI: clients.SFN}
			clients.SFN = fake
			d := r261aPage(t, "sfn_executions", resource.Resource{
				ID: tc.arn, Name: "run-1", Type: "sfn_executions", Fields: map[string]string{"name": "run-1"},
				RawStruct: sfntypes.ExecutionListItem{ExecutionArn: &tc.arn, Name: aws.String("run-1"), Status: sfntypes.ExecutionStatusSucceeded, MapRunArn: tc.mapRun},
			}, clients)
			if read := len(fake.asked) == 1; read != tc.read {
				t.Errorf("DescribeExecution was sent %d times, want it sent = %v", len(fake.asked), tc.read)
			}
			if shown := strings.Contains(d.value(t, "Input"), "r261a-input"); shown != tc.read {
				t.Errorf("Input = %q, want it shown = %v", d.value(t, "Input"), tc.read)
			}
		})
	}
}

// r261aScan answers one scan, a finding per page; an endless one never ends.
type r261aScan struct {
	awsclient.ECRAPI
	status   ecrtypes.ScanStatus
	pages    []ecrtypes.ImageScanFindings
	endless  bool
	requests int
}

func (f *r261aScan) DescribeImageScanFindings(_ context.Context, in *ecr.DescribeImageScanFindingsInput, _ ...func(*ecr.Options)) (*ecr.DescribeImageScanFindingsOutput, error) {
	f.requests++
	out := &ecr.DescribeImageScanFindingsOutput{ImageScanStatus: &ecrtypes.ImageScanStatus{Status: f.status}}
	i, _ := strconv.Atoi(aws.ToString(in.NextToken)) //nolint:errcheck // no token is the first page
	if len(f.pages) > 0 {
		out.ImageScanFindings = &f.pages[i%len(f.pages)]
	}
	if f.endless || i+1 < len(f.pages) {
		out.NextToken = aws.String(strconv.Itoa(i + 1))
	}
	return out, nil
}

func TestR261a_ECRImage_StatusCountsAndFindingsAreOneScan(t *testing.T) {
	basic := func(name string, sev ecrtypes.FindingSeverity) ecrtypes.ImageScanFindings {
		return ecrtypes.ImageScanFindings{Findings: []ecrtypes.ImageScanFinding{{Name: &name, Severity: sev}}}
	}
	enhanced := func(id, sev string) ecrtypes.ImageScanFindings {
		return ecrtypes.ImageScanFindings{EnhancedFindings: []ecrtypes.EnhancedImageScanFinding{{Severity: &sev,
			PackageVulnerabilityDetails: &ecrtypes.PackageVulnerabilityDetails{VulnerabilityId: &id}}}}
	}
	obsolete := &ecrtypes.ImageScanFindingsSummary{FindingSeverityCounts: map[string]int32{"HIGH": 77}}
	for _, tc := range []struct {
		name    string
		listed  ecrtypes.ScanStatus
		summary *ecrtypes.ImageScanFindingsSummary
		scan    r261aScan
		status  string
		counts  []string
		finding []string
	}{
		{
			"the scan finished after the list was read", ecrtypes.ScanStatusInProgress, nil,
			r261aScan{status: ecrtypes.ScanStatusComplete, pages: []ecrtypes.ImageScanFindings{basic("CVE-0000-0001", "LOW"), basic("CVE-0000-0002", "CRITICAL"), basic("CVE-0000-0003", "LOW")}},
			"complete", []string{"CRITICAL: 1", "LOW: 2"}, []string{"CVE-0000-0001", "CVE-0000-0002", "CVE-0000-0003"},
		},
		{
			"the image was scanned again", ecrtypes.ScanStatusComplete, obsolete,
			r261aScan{status: ecrtypes.ScanStatusComplete, pages: []ecrtypes.ImageScanFindings{basic("CVE-0000-0004", "MEDIUM")}},
			"complete", []string{"MEDIUM: 1"}, []string{"CVE-0000-0004"},
		},
		{
			"enhanced scanning", ecrtypes.ScanStatusPending, nil,
			r261aScan{status: ecrtypes.ScanStatusActive, pages: []ecrtypes.ImageScanFindings{enhanced("CVE-0000-0005", "HIGH"), enhanced("CVE-0000-0006", "HIGH")}},
			"active", []string{"HIGH: 2"}, []string{"CVE-0000-0005", "CVE-0000-0006"},
		},
		{
			"a new scan is running", ecrtypes.ScanStatusComplete, obsolete,
			r261aScan{status: ecrtypes.ScanStatusInProgress}, "in progress", nil, nil,
		},
		{
			"the walk stopped at its page cap", ecrtypes.ScanStatusComplete, obsolete,
			r261aScan{status: ecrtypes.ScanStatusComplete, endless: true, pages: []ecrtypes.ImageScanFindings{basic("CVE-0000-0007", "LOW")}},
			"complete", nil, []string{"CVE-0000-0007"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clients := demo.NewServiceClients()
			tc.scan.ECRAPI = clients.ECR
			clients.ECR = &tc.scan
			d := r261aPage(t, "ecr_images", resource.Resource{
				ID: "sha256:1", Name: "v1", Type: "ecr_images", Fields: map[string]string{"repository_name": "acme/api"},
				RawStruct: ecrtypes.ImageDetail{ImageDigest: aws.String("sha256:1"), ImageTags: []string{"v1"},
					ImageScanStatus: &ecrtypes.ImageScanStatus{Status: tc.listed}, ImageScanFindingsSummary: tc.summary},
			}, clients)
			d.wantShown(t, "ImageScanStatus", tc.status)
			for _, want := range tc.counts {
				d.wantShown(t, "ImageScanFindingsSummary", want)
			}
			if got := d.value(t, "ImageScanFindingsSummary"); strings.Contains(got, "77") {
				t.Errorf("ImageScanFindingsSummary = %q, the counts of an earlier scan", got)
			}
			for _, want := range tc.finding {
				d.wantShown(t, "ScanFindings", want)
			}
			if want := max(1, len(tc.scan.pages)); !tc.scan.endless && tc.scan.requests != want {
				t.Errorf("the scan was asked for %d times, want %d: one walk", tc.scan.requests, want)
			}
		})
	}
}

// A detailEnrichSpec names the members its reads fill as text. Each name is a
// member of the struct the read fills.
func TestR261a_EveryMemberADetailReadNamesIsOnItsStruct(t *testing.T) {
	structs := map[string]reflect.Type{"resource.Resource": reflect.TypeFor[resource.Resource]()}
	r261aRows(t)
	for _, rows := range r261aTree.enriched {
		for _, row := range rows {
			if row.RawStruct != nil {
				rt := reflect.TypeOf(row.RawStruct)
				structs[rt.Name()] = rt
			}
		}
	}
	files := token.NewFileSet()
	paths, err := filepath.Glob("../../core/aws/*.go")
	if err != nil {
		t.Fatal(err)
	}
	specs, names := 0, 0
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			ix, ok := lit.Type.(*ast.IndexExpr)
			if !ok || r261aTypeName(ix.X) != "detailEnrichSpec" {
				return true
			}
			specs++
			name := r261aTypeName(ix.Index)
			rt, known := structs[name]
			if !known {
				t.Errorf("%s: no demo row is enriched to %s", files.Position(lit.Pos()), name)
				return true
			}
			for _, member := range r261aMemberNames(lit) {
				names++
				if _, ok := rt.FieldByName(member); !ok {
					t.Errorf("%s: %s has no member %q", files.Position(lit.Pos()), name, member)
				}
			}
			return true
		})
	}
	if specs < 35 || names < 80 {
		t.Fatalf("read %d specs and %d member names, want every one core/aws declares", specs, names)
	}
}

func r261aTypeName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		if pkg, ok := e.X.(*ast.Ident); ok && pkg.Name == "resource" {
			return "resource." + e.Sel.Name
		}
		return e.Sel.Name
	}
	return ""
}

// r261aMemberNames is the text of every members list under spec, and of a list
// handed to a function that builds a read.
func r261aMemberNames(spec ast.Node) (out []string) {
	list := func(e ast.Expr) {
		lit, ok := e.(*ast.CompositeLit)
		if !ok {
			return
		}
		if at, ok := lit.Type.(*ast.ArrayType); !ok || r261aTypeName(at.Elt) != "string" {
			return
		}
		for _, el := range lit.Elts {
			if s, ok := el.(*ast.BasicLit); ok {
				if v, err := strconv.Unquote(s.Value); err == nil {
					out = append(out, v)
				}
			}
		}
	}
	ast.Inspect(spec, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.KeyValueExpr:
			if r261aTypeName(n.Key) == "members" {
				list(n.Value)
			}
		case *ast.CallExpr:
			if strings.HasSuffix(r261aTypeName(n.Fun), "Read") {
				for _, arg := range n.Args {
					list(arg)
				}
			}
		}
		return true
	})
	return out
}
