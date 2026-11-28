package unit

import (
	"context"
	"go/ast"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	elasticachetypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"golang.org/x/tools/go/packages"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// ── lambda: an on-failure destination is a dead-letter target ────────────

const t8LambdaNoDLQ = domain.FindingCode("lambda.dlq.missing")

// Lambda sends an asynchronous event that exhausted its retries to the
// on-failure destination, "in addition to or instead of a dead-letter queue";
// a function with one has somewhere for failed events to go. An on-success
// destination receives only the events that succeeded.
func TestT8_LambdaOnFailureDestinationIsADeadLetterTarget(t *testing.T) {
	fns := []lambdatypes.FunctionConfiguration{
		pw1LambdaFn("acme-ingest", nil),
		pw1LambdaFn("acme-thumbnailer", nil),
		pw1LambdaFn("acme-notifier", nil),
		pw1LambdaFn("acme-reporter", nil),
	}
	for i := range fns[:3] {
		fns[i].DeadLetterConfig = nil
	}
	cfg := func(name string, dest *lambdatypes.DestinationConfig) lambdatypes.FunctionEventInvokeConfig {
		return lambdatypes.FunctionEventInvokeConfig{
			FunctionArn:              aws.String("arn:aws:lambda:us-east-1:123456789012:function:" + name + ":$LATEST"),
			DestinationConfig:        dest,
			MaximumRetryAttempts:     aws.Int32(2),
			MaximumEventAgeInSeconds: aws.Int32(21600),
		}
	}
	fake := &pw1LambdaPostureFake{invokeConfigs: map[string]lambdatypes.FunctionEventInvokeConfig{
		"acme-ingest": cfg("acme-ingest", &lambdatypes.DestinationConfig{
			OnFailure: &lambdatypes.OnFailure{Destination: aws.String("arn:aws:sqs:us-east-1:123456789012:acme-ingest-failures")},
		}),
		"acme-notifier": cfg("acme-notifier", &lambdatypes.DestinationConfig{
			OnSuccess: &lambdatypes.OnSuccess{Destination: aws.String("arn:aws:sns:us-east-1:123456789012:acme-notified")},
		}),
	}}

	page, err := BindPage("lambda")(awsclient.FetchLambdaFunctionsPage(context.Background(), &pw1LambdaListFake{functions: fns}, ""))
	if err != nil {
		t.Fatalf("FetchLambdaFunctionsPage: %v", err)
	}
	rows := t8Fold(t, "lambda", page.Resources, t8Enrich(t, "lambda", &awsclient.ServiceClients{Lambda: fake}, page.Resources, nil))

	t8RequireCodes(t, rows["acme-ingest"], nil, []domain.FindingCode{t8LambdaNoDLQ})
	t8RequireCodes(t, rows["acme-thumbnailer"], []domain.FindingCode{t8LambdaNoDLQ}, nil)
	t8RequireCodes(t, rows["acme-notifier"], []domain.FindingCode{t8LambdaNoDLQ}, nil)
	t8RequireCodes(t, rows["acme-reporter"], nil, []domain.FindingCode{t8LambdaNoDLQ})
}

// ── sg: "delete it" needs every place a group can be named ───────────────

const (
	t8VPC        = "vpc-0aaaa1111bbbb2222"
	t8SGWeb      = "sg-0a1b2c3d4e5f60101"
	t8SGBatch    = "sg-0a1b2c3d4e5f60102"
	t8SGNodes    = "sg-0a1b2c3d4e5f60103"
	t8SGClients  = "sg-0a1b2c3d4e5f60104"
	t8SGDatabase = "sg-0a1b2c3d4e5f60105"
	t8SGStale    = "sg-0a1b2c3d4e5f60106"
	t8SGDefault  = "sg-0a1b2c3d4e5f60100"
)

func t8Group(id, name string, ingressFrom ...string) ec2types.SecurityGroup {
	g := ec2types.SecurityGroup{
		GroupId:          aws.String(id),
		GroupName:        aws.String(name),
		Description:      aws.String(name),
		VpcId:            aws.String(t8VPC),
		OwnerId:          aws.String("123456789012"),
		SecurityGroupArn: aws.String("arn:aws:ec2:us-east-1:123456789012:security-group/" + id),
		IpPermissionsEgress: []ec2types.IpPermission{{
			IpProtocol: aws.String("-1"),
			IpRanges:   []ec2types.IpRange{{CidrIp: aws.String("0.0.0.0/0")}},
		}},
	}
	for _, src := range ingressFrom {
		g.IpPermissions = append(g.IpPermissions, ec2types.IpPermission{
			IpProtocol:       aws.String("tcp"),
			FromPort:         aws.Int32(5432),
			ToPort:           aws.Int32(5432),
			UserIdGroupPairs: []ec2types.UserIdGroupPair{{GroupId: aws.String(src), UserId: aws.String("123456789012"), VpcId: aws.String(t8VPC)}},
		})
	}
	return g
}

func t8ENI(id string, groups ...string) ec2types.NetworkInterface {
	n := ec2types.NetworkInterface{
		NetworkInterfaceId: aws.String(id),
		VpcId:              aws.String(t8VPC),
		SubnetId:           aws.String("subnet-0aaaa1111bbbb2222"),
		Status:             ec2types.NetworkInterfaceStatusInUse,
		InterfaceType:      ec2types.NetworkInterfaceTypeInterface,
		PrivateIpAddress:   aws.String("10.0.1.20"),
		OwnerId:            aws.String("123456789012"),
	}
	for _, g := range groups {
		n.Groups = append(n.Groups, ec2types.GroupIdentifier{GroupId: aws.String(g), GroupName: aws.String(g)})
	}
	return n
}

func t8SGBench() *t8EC2 {
	f := newT8EC2()
	f.groups = []ec2types.SecurityGroup{
		t8Group(t8SGDefault, "default"),
		t8Group(t8SGWeb, "acme-web"),
		t8Group(t8SGBatch, "acme-batch-workers"),
		t8Group(t8SGNodes, "acme-asg-nodes"),
		t8Group(t8SGClients, "acme-db-clients"),
		t8Group(t8SGDatabase, "acme-db", t8SGClients),
		t8Group(t8SGStale, "acme-stale"),
	}
	f.enis = []ec2types.NetworkInterface{
		t8ENI("eni-0a1b2c3d4e5f60101", t8SGWeb),
		t8ENI("eni-0a1b2c3d4e5f60105", t8SGDatabase),
	}
	f.templates = []ec2types.LaunchTemplate{
		{LaunchTemplateId: aws.String("lt-0a1b2c3d4e5f60101"), LaunchTemplateName: aws.String("acme-batch"), DefaultVersionNumber: aws.Int64(3), LatestVersionNumber: aws.Int64(3)},
		{LaunchTemplateId: aws.String("lt-0a1b2c3d4e5f60102"), LaunchTemplateName: aws.String("acme-asg"), DefaultVersionNumber: aws.Int64(1), LatestVersionNumber: aws.Int64(1)},
	}
	f.versions["lt-0a1b2c3d4e5f60101"] = ec2types.LaunchTemplateVersion{
		LaunchTemplateId: aws.String("lt-0a1b2c3d4e5f60101"), VersionNumber: aws.Int64(3), DefaultVersion: aws.Bool(true),
		LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{
			ImageId:          aws.String("ami-0a1b2c3d4e5f60801"),
			InstanceType:     ec2types.InstanceTypeC6iLarge,
			SecurityGroupIds: []string{t8SGBatch},
		},
	}
	f.versions["lt-0a1b2c3d4e5f60102"] = ec2types.LaunchTemplateVersion{
		LaunchTemplateId: aws.String("lt-0a1b2c3d4e5f60102"), VersionNumber: aws.Int64(1), DefaultVersion: aws.Bool(true),
		LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{
			ImageId:      aws.String("ami-0a1b2c3d4e5f60801"),
			InstanceType: ec2types.InstanceTypeM6iLarge,
			NetworkInterfaces: []ec2types.LaunchTemplateInstanceNetworkInterfaceSpecification{{
				DeviceIndex: aws.Int32(0),
				Groups:      []string{t8SGNodes},
			}},
		},
	}
	return f
}

func t8SGLists(t *testing.T, f *t8EC2) (sgs, enis, lts []resource.Resource) {
	t.Helper()
	ctx := context.Background()
	sgPage, err := BindPage("sg")(awsclient.FetchSecurityGroupsPage(ctx, f, ""))
	if err != nil {
		t.Fatalf("FetchSecurityGroupsPage: %v", err)
	}
	eniPage, err := BindPage("eni")(awsclient.FetchNetworkInterfacesPage(ctx, f, ""))
	if err != nil {
		t.Fatalf("FetchNetworkInterfacesPage: %v", err)
	}
	ltPage, err := BindPage("lt")(awsclient.FetchLaunchTemplatesPage(ctx, f, ""))
	if err != nil {
		t.Fatalf("FetchLaunchTemplatesPage: %v", err)
	}
	return sgPage.Resources, eniPage.Resources, ltPage.Resources
}

const t8SGUnused = domain.FindingCode("sg.unused")

// DeleteSecurityGroup fails only for a group "associated with an instance or
// network interface, referenced by another security group in the same VPC, or
// [with] a VPC association"; a group a launch template names deletes cleanly
// and the next scale-out fails. A group is unused only when no interface, no
// launch template and no other group's rule names it.
func TestT8_SecurityGroupNamedByATemplateOrARuleIsNotUnused(t *testing.T) {
	f := t8SGBench()
	sgs, enis, lts := t8SGLists(t, f)
	cache := resource.ResourceCache{"sg": t8Complete(sgs), "eni": t8Complete(enis), "lt": t8Complete(lts)}
	rows := t8Fold(t, "sg", sgs, t8Enrich(t, "sg", &awsclient.ServiceClients{EC2: f}, sgs, cache))

	for _, id := range []string{t8SGWeb, t8SGBatch, t8SGNodes, t8SGClients, t8SGDatabase, t8SGDefault} {
		t8RequireCodes(t, rows[id], nil, []domain.FindingCode{t8SGUnused})
	}
	t8RequireCodes(t, rows[t8SGStale], []domain.FindingCode{t8SGUnused}, nil)
}

func TestT8_SecurityGroupUnusedOnlyFromCompleteLists(t *testing.T) {
	f := t8SGBench()
	sgs, enis, lts := t8SGLists(t, f)
	truncated := func(rows []resource.Resource) resource.ResourceCacheEntry {
		e := t8Complete(rows)
		e.IsTruncated = true
		return e
	}
	cases := []struct {
		name  string
		cache resource.ResourceCache
		check string
	}{
		{"launch templates unread", resource.ResourceCache{"sg": t8Complete(sgs), "eni": t8Complete(enis)}, "lt list incomplete"},
		{"launch templates partial", resource.ResourceCache{"sg": t8Complete(sgs), "eni": t8Complete(enis), "lt": truncated(lts)}, "lt list incomplete"},
		{"groups partial", resource.ResourceCache{"sg": truncated(sgs), "eni": t8Complete(enis), "lt": t8Complete(lts)}, "sg list incomplete"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := t8Enrich(t, "sg", &awsclient.ServiceClients{EC2: f}, sgs, tc.cache)
			rows := t8Fold(t, "sg", sgs, res)
			t8RequireCodes(t, rows[t8SGStale], nil, []domain.FindingCode{t8SGUnused})
			if got := res.TruncatedIDs[t8SGStale]; got != tc.check {
				t.Errorf("%s TruncatedIDs = %q, want %q", t8SGStale, got, tc.check)
			}
			if _, marked := res.TruncatedIDs[t8SGWeb]; marked {
				t.Errorf("%s is attached to an interface the complete eni list holds; marking it not inspected hides that answer", t8SGWeb)
			}
		})
	}
}

// ── redis: Valkey is the same replication group under another engine ─────

// A Valkey replication group is an ElastiCache replication group with the
// same encryption, authentication and backup fields as a Redis OSS one; the
// redis list holds both, judged the same way.
func TestT8_ValkeyReplicationGroupIsListedWithTheSharedPosture(t *testing.T) {
	exposed := func(id, engine string) elasticachetypes.ReplicationGroup {
		return w2RedisHealthyPosture(elasticachetypes.ReplicationGroup{
			ReplicationGroupId:       aws.String(id),
			ARN:                      aws.String("arn:aws:elasticache:us-east-1:123456789012:replicationgroup:" + id),
			Status:                   aws.String("available"),
			Engine:                   aws.String(engine),
			CacheNodeType:            aws.String("cache.r7g.large"),
			MemberClusters:           []string{id + "-001", id + "-002"},
			MultiAZ:                  elasticachetypes.MultiAZStatusEnabled,
			AutomaticFailover:        elasticachetypes.AutomaticFailoverStatusEnabled,
			TransitEncryptionEnabled: aws.Bool(false),
			SnapshotRetentionLimit:   aws.Int32(0),
		})
	}
	healthy := w2RedisHealthyPosture(elasticachetypes.ReplicationGroup{
		ReplicationGroupId: aws.String("acme-feature-flags"),
		ARN:                aws.String("arn:aws:elasticache:us-east-1:123456789012:replicationgroup:acme-feature-flags"),
		Status:             aws.String("available"),
		Engine:             aws.String("valkey"),
		CacheNodeType:      aws.String("cache.m7g.large"),
		MemberClusters:     []string{"acme-feature-flags-001"},
	})
	mock := &mockRedisRGClient{output: &elasticache.DescribeReplicationGroupsOutput{ReplicationGroups: []elasticachetypes.ReplicationGroup{
		exposed("acme-sessions", "redis"), exposed("acme-sessions-valkey", "valkey"), healthy,
	}}}
	page, err := BindPage("redis")(awsclient.FetchRedisPage(context.Background(), mock, ""))
	if err != nil {
		t.Fatalf("FetchRedisPage: %v", err)
	}
	byID := map[string]resource.Resource{}
	for _, r := range page.Resources {
		byID[r.ID] = r
	}
	codes := func(id string) []domain.FindingCode {
		r, ok := byID[id]
		if !ok {
			t.Fatalf("%s is not in the redis list; ids %v", id, slices.Sorted(maps.Keys(byID)))
		}
		var out []domain.FindingCode
		for _, f := range r.Findings {
			out = append(out, f.Code)
		}
		slices.Sort(out)
		return out
	}
	want := []domain.FindingCode{awsclient.CodeRedisTransitOff, awsclient.CodeRedisNoBackup}
	slices.Sort(want)
	if got := codes("acme-sessions"); !slices.Equal(got, want) {
		t.Fatalf("redis twin findings = %v, want %v", got, want)
	}
	if got := codes("acme-sessions-valkey"); !slices.Equal(got, want) {
		t.Errorf("valkey group findings = %v, want the redis twin's %v", got, want)
	}
	if got := codes("acme-feature-flags"); len(got) != 0 {
		t.Errorf("healthy valkey group carries %v", got)
	}
}

// ── make check-deps: the lambda runtime table has a freshness check ──────

// The lambda runtime table is a9s's own copy of the dates AWS publishes on
// its runtimes page; no Lambda API reports them. The check-deps section that
// compares the two cannot answer when the page cannot be read, and a gate
// that cannot answer must not pass.
func TestT8_CheckDepsLambdaRuntimesUnreadablePageExitsTwo(t *testing.T) {
	f := newDepsFixture(t, "1.26.5")
	f.workflow(t, "ci.yml", depsWorkflowCurrent)
	f.goStub(t, depsModulesCurrent, depsGoVersionsCurrent)
	f.ghStub(t, map[string]string{"actions/checkout": "v7.0.0"})
	f.writeStub(t, "curl-stub", "echo 'curl: (6) Could not resolve host: docs.aws.amazon.com' >&2\nexit 6\n")

	res := f.run(t)
	res.requireCode(t, depsExitSkipped)
	res.requireLine(t, "SKIP", "lambda")
}

// ── one reader for another type's cached list ─────────────────────────────

// A finding that scans another type's list reads it through the one reader
// that knows a list unread or cut short decides nothing. An index into the
// ResourceCache anywhere else is a second reading of "loaded" that can treat
// an unread list as empty. The related panel's own reader (related_fetch.go)
// is the panel's side of the same rule.
func TestT8_FindingsReadCachedListsThroughOneReader(t *testing.T) {
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo,
		Dir:  filepath.Join("..", ".."),
	}
	pkgs, err := loadPackagesOnce(cfg, pagingGuardAWSPkg)
	if err != nil || len(pkgs) != 1 || len(pkgs[0].Errors) > 0 {
		t.Fatalf("load %s: %v %v", pagingGuardAWSPkg, err, pkgs)
	}
	pkg := pkgs[0]
	isCache := func(e ast.Expr) bool {
		named, ok := types.Unalias(pkg.TypesInfo.TypeOf(e)).(*types.Named)
		return ok && named.Obj().Name() == "ResourceCache" && named.Obj().Pkg() != nil &&
			named.Obj().Pkg().Path() == "github.com/k2m30/a9s/v3/core/domain"
	}

	sites := map[string][]string{}
	for _, file := range pkg.Syntax {
		path := pkg.Fset.Position(file.Pos()).Filename
		base := filepath.Base(path)
		if strings.HasSuffix(base, "_test.go") || strings.Contains(base, "_related") || base == "related_fetch.go" || base == "related_shared.go" {
			continue
		}
		for _, decl := range file.Decls {
			owner := base + ":package-level"
			if fd, ok := decl.(*ast.FuncDecl); ok {
				owner = base + ":" + fd.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				if ix, ok := n.(*ast.IndexExpr); ok && isCache(ix.X) {
					sites[owner] = append(sites[owner], pkg.Fset.Position(ix.Pos()).String())
				}
				return true
			})
		}
	}
	if len(sites) > 1 {
		var lines []string
		for fn, at := range sites {
			lines = append(lines, fn+" at "+strings.Join(at, ", "))
		}
		slices.Sort(lines)
		t.Errorf("%d functions index a ResourceCache directly; one reader owns that read:\n  %s", len(sites), strings.Join(lines, "\n  "))
	}
}
