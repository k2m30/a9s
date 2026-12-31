package unit_test

import (
	"context"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/demo/fakes"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// r261bBothOrders runs fn with the target's list not loaded and with it loaded.
func r261bBothOrders(t *testing.T, w *trefWorld, fn func(t *testing.T, cache resource.ResourceCache)) {
	t.Helper()
	t.Run("list not loaded", func(t *testing.T) { fn(t, resource.ResourceCache{}) })
	t.Run("list loaded", func(t *testing.T) { fn(t, w.loaded()) })
}

func r261bWantNoReport(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Errorf("reported %v, want nothing: every read answered", err)
	}
}

// ─── an ID counts when it has a row ────────────────────────────────────────

type r261bAttachments struct {
	awsclient.EC2API
	vpcs []ec2types.TransitGatewayVpcAttachment
}

func (f r261bAttachments) DescribeTransitGatewayVpcAttachments(context.Context, *ec2.DescribeTransitGatewayVpcAttachmentsInput, ...func(*ec2.Options)) (*ec2.DescribeTransitGatewayVpcAttachmentsOutput, error) {
	return &ec2.DescribeTransitGatewayVpcAttachmentsOutput{TransitGatewayVpcAttachments: f.vpcs}, nil
}

// The owner of a shared transit gateway sees the attachments of every account:
// VpcOwnerId is "The ID of the Amazon Web Services account that owns the VPC"
// (https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_TransitGatewayVpcAttachment.html).
// A VPC or subnet of another account has no row here and exists all the same,
// so it is a "+"; one of this account that a whole list lacks is gone.
func TestR261bTGW_AttachmentsOfAnotherAccountAreAPlus(t *testing.T) {
	tgw := resource.Resource{ID: "tgw-0a1b2c3d4e5f6a7b8", Name: "acme-hub", Type: "tgw", Fields: map[string]string{},
		RawStruct: ec2types.TransitGateway{TransitGatewayId: aws.String("tgw-0a1b2c3d4e5f6a7b8"), OwnerId: aws.String(refAccount)}}
	for _, target := range []string{"vpc", "subnet"} {
		w := newTrefWorld(t, target)
		held := w.page[0].ID
		attached := func(owner, id string) ec2types.TransitGatewayVpcAttachment {
			a := ec2types.TransitGatewayVpcAttachment{TransitGatewayId: aws.String(tgw.ID), VpcOwnerId: aws.String(owner),
				State: ec2types.TransitGatewayAttachmentStateAvailable, VpcId: aws.String("vpc-0dead00000000beef")}
			if target == "vpc" {
				a.VpcId = aws.String(id)
			} else {
				a.SubnetIds = []string{id}
			}
			return a
		}
		here, gone := attached(refAccount, held), attached(refAccount, target+"-0dead00000000beef")
		there := attached(refForeignAccount, target+"-0partner00000000a")
		inner := w.clients.EC2
		for _, tc := range []struct {
			name  string
			atts  []ec2types.TransitGatewayVpcAttachment
			badge string
			ids   []string
		}{
			{"this account's", []ec2types.TransitGatewayVpcAttachment{here}, "(1)", []string{held}},
			{"another account's alone", []ec2types.TransitGatewayVpcAttachment{there}, "(0+)", nil},
			{"another account's beside this account's", []ec2types.TransitGatewayVpcAttachment{there, here}, "(1+)", []string{held}},
			{"this account's, gone", []ec2types.TransitGatewayVpcAttachment{gone, here}, "(1)", []string{held}},
		} {
			t.Run(target+"/"+tc.name, func(t *testing.T) {
				w.clients.EC2 = r261bAttachments{inner, tc.atts}
				r261bBothOrders(t, w, func(t *testing.T, cache resource.ResourceCache) {
					got := trefRun(w.clients, "", tgw, refRelatedDef(t, "tgw", target), cache)
					trefWantRow(t, got, tc.badge, tc.ids...)
					r261bWantNoReport(t, trefReported(got))
				})
			})
		}
	}
}

type r261bZone struct {
	awsclient.Route53API
	vpcs  []r53types.VPC
	zones []r53types.HostedZoneSummary
}

func (f r261bZone) GetHostedZone(_ context.Context, in *route53.GetHostedZoneInput, _ ...func(*route53.Options)) (*route53.GetHostedZoneOutput, error) {
	return &route53.GetHostedZoneOutput{HostedZone: &r53types.HostedZone{Id: in.Id, Name: aws.String("corp.example.com.")}, VPCs: f.vpcs}, nil
}

func (f r261bZone) ListHostedZonesByVPC(context.Context, *route53.ListHostedZonesByVPCInput, ...func(*route53.Options)) (*route53.ListHostedZonesByVPCOutput, error) {
	return &route53.ListHostedZonesByVPCOutput{HostedZoneSummaries: f.zones, MaxItems: aws.Int32(100)}, nil
}

// A private zone can be associated with "a VPC that you created with one AWS
// account" and "a private hosted zone that you created with a different
// account"
// (https://docs.aws.amazon.com/Route53/latest/DeveloperGuide/hosted-zone-private-associate-vpcs-different-accounts.html),
// and names each by ID and Region alone. Each is looked up in its Region, and
// one without a row there is not counted.
func TestR261bR53_ZoneVPCsAreCountedByTheirRows(t *testing.T) {
	zone := resource.Resource{ID: "/hostedzone/Z0EXAMPLE1ACME", Name: "corp.example.com", Type: "r53", Fields: map[string]string{"private_zone": "true"}}
	const partner = "vpc-0partner00000000a"
	vpc := func(region, id string) r53types.VPC {
		return r53types.VPC{VPCId: aws.String(id), VPCRegion: r53types.VPCRegion(region)}
	}
	t.Run("another account's", func(t *testing.T) {
		w := newTrefWorld(t, "vpc")
		held := w.page[0].ID
		inner := w.clients.Route53
		r261bBothOrders(t, w, func(t *testing.T, cache resource.ResourceCache) {
			w.clients.Route53 = r261bZone{Route53API: inner, vpcs: []r53types.VPC{vpc(refRegion, partner)}}
			if got := trefRun(w.clients, "", zone, refRelatedDef(t, "r53", "vpc"), cache); got.Result.Count() != 0 {
				t.Errorf("row reads %q and names %v, want no VPC without a row", trefBadge(got.Result), got.Result.ResourceIDs())
			}
			w.clients.Route53 = r261bZone{Route53API: inner, vpcs: []r53types.VPC{vpc(refRegion, partner), vpc(refRegion, held)}}
			got := trefRun(w.clients, "", zone, refRelatedDef(t, "r53", "vpc"), cache)
			if ids := sortedIDs(got.Result); len(ids) != 1 || ids[0] != held {
				t.Errorf("Enter opens %v, want %s alone", ids, held)
			}
		})
	})
	t.Run("in another Region", func(t *testing.T) {
		w, home, _ := trefRegions(t, "vpc")
		held := w.page[0].ID
		home.Route53 = r261bZone{Route53API: w.clients.Route53, vpcs: []r53types.VPC{vpc("eu-west-1", held)}}
		got := trefRun(home, "", zone, refRelatedDef(t, "r53", "vpc"), w.loaded(held))
		trefWantRow(t, got, "(1)", held)
		if got.Result.Region() != "eu-west-1" {
			t.Errorf("Enter opens Region %q, want eu-west-1", got.Result.Region())
		}

		// A session reads another Region's list once.
		w, home, _ = trefRegions(t, "vpc")
		home.Route53 = r261bZone{Route53API: w.clients.Route53, vpcs: []r53types.VPC{vpc("eu-west-1", held)}}
		w.without(held)
		if got := trefRun(home, "", zone, refRelatedDef(t, "r53", "vpc"), resource.ResourceCache{}); got.Result.Count() != 0 {
			t.Errorf("row reads %q, want no VPC eu-west-1 has no row for", trefBadge(got.Result))
		}
	})
}

// ListHostedZonesByVPC lists zones "regardless of which AWS account or AWS
// service owns the hosted zones"
// (https://docs.aws.amazon.com/Route53/latest/APIReference/API_ListHostedZonesByVPC.html),
// and the zone list holds the account's own.
func TestR261bVPCE_ZonesOfOthersAreNotCounted(t *testing.T) {
	w := newTrefWorld(t, "r53")
	inner, held := w.clients.Route53, w.page[0].ID
	bare := held[strings.LastIndex(held, "/")+1:]
	endpoint := resource.Resource{ID: "vpce-0a1b2c3d4e5f6a7b8", Name: "acme-s3", Type: "vpce", Fields: map[string]string{"vpc_id": "vpc-0abc123def456789a"}}
	summary := func(id string, owner r53types.HostedZoneOwner) r53types.HostedZoneSummary {
		return r53types.HostedZoneSummary{HostedZoneId: aws.String(id), Name: aws.String("example.com."), Owner: &owner}
	}
	own := summary(bare, r53types.HostedZoneOwner{OwningAccount: aws.String(refAccount)})
	service := summary("Z0EXAMPLE2EFS", r53types.HostedZoneOwner{OwningService: aws.String("efs.amazonaws.com")})
	partner := summary("Z0EXAMPLE3PARTNER", r53types.HostedZoneOwner{OwningAccount: aws.String(refForeignAccount)})
	r261bBothOrders(t, w, func(t *testing.T, cache resource.ResourceCache) {
		run := func(zones ...r53types.HostedZoneSummary) resource.RelatedCheckResult {
			w.clients.Route53 = r261bZone{Route53API: inner, zones: zones}
			return trefRun(w.clients, "", endpoint, refRelatedDef(t, "vpce", "r53"), cache).Result
		}
		if got := trefBadge(run(service)); got != "(0)" {
			t.Errorf("a zone Amazon EFS owns: row reads %q, want (0)", got)
		}
		if got := trefBadge(run(own, service)); got != "(1)" {
			t.Errorf("a zone Amazon EFS owns beside the account's own: row reads %q, want (1)", got)
		}
		if got := sortedIDs(run(own, partner)); len(got) != 1 || got[0] != held {
			t.Errorf("another account's zone beside the account's own: Enter opens %v, want %s alone", got, held)
		}
	})
}

type r261bStack struct {
	awsclient.CFNAPI
	resources []cfntypes.StackResourceSummary
}

func (f r261bStack) ListStackResources(context.Context, *cloudformation.ListStackResourcesInput, ...func(*cloudformation.Options)) (*cloudformation.ListStackResourcesOutput, error) {
	return &cloudformation.ListStackResourcesOutput{StackResourceSummaries: f.resources}, nil
}

// "CloudFormation marks these resources as DELETE_COMPLETE only after they're
// completely deleted"
// (https://repost.aws/knowledge-center/cloudformation-stack-cleanup-stuck). The
// stack no longer has such a resource, even when the account has made another
// of its name since.
func TestR261bCFN_DeletedStackResourceIsNotCounted(t *testing.T) {
	stack := resource.Resource{ID: "acme-storage", Name: "acme-storage", Type: "cfn", Fields: map[string]string{}}
	for _, tc := range []struct{ target, kind string }{{"s3", "AWS::S3::Bucket"}, {"eb-rule", "AWS::Events::Rule"}} {
		t.Run(tc.target, func(t *testing.T) {
			w := newTrefWorld(t, tc.target)
			physical := func(id string) string { return strings.TrimPrefix(id, "default/") }
			var held []string
			for _, r := range w.page {
				if !strings.Contains(physical(r.ID), "/") {
					held = append(held, r.ID)
				}
			}
			if len(held) < 2 {
				t.Fatalf("%d %s rows a stack could name, want 2", len(held), tc.target)
			}
			res := func(id string, status cfntypes.ResourceStatus) cfntypes.StackResourceSummary {
				return cfntypes.StackResourceSummary{PhysicalResourceId: aws.String(physical(id)), LogicalResourceId: aws.String("Data"),
					ResourceType: aws.String(tc.kind), ResourceStatus: status}
			}
			inner := w.clients.CloudFormation
			run := func(cache resource.ResourceCache, resources ...cfntypes.StackResourceSummary) resource.RelatedCheckResult {
				w.clients.CloudFormation = r261bStack{inner, resources}
				return trefRun(w.clients, "", stack, refRelatedDef(t, "cfn", tc.target), cache).Result
			}
			r261bBothOrders(t, w, func(t *testing.T, cache resource.ResourceCache) {
				if got := trefBadge(run(cache, res(held[0], cfntypes.ResourceStatusDeleteComplete))); got != "(0)" {
					t.Errorf("a deleted resource: row reads %q, want (0)", got)
				}
				got := run(cache, res(held[0], cfntypes.ResourceStatusDeleteComplete), res(held[1], cfntypes.ResourceStatusUpdateComplete))
				if ids := sortedIDs(got); trefBadge(got) != "(1)" || len(ids) != 1 || ids[0] != held[1] {
					t.Errorf("a deleted resource beside a live one: row reads %q and opens %v, want (1) and %s", trefBadge(got), ids, held[1])
				}
				if got := trefBadge(run(cache, res("acme-emptied-and-removed", cfntypes.ResourceStatusCreateComplete))); got != "(0)" {
					t.Errorf("a resource deleted outside the stack: row reads %q, want (0)", got)
				}
			})
		})
	}
}

type r261bListener struct {
	awsclient.ELBv2API
	certs []string
}

func (f r261bListener) DescribeListeners(context.Context, *elbv2.DescribeListenersInput, ...func(*elbv2.Options)) (*elbv2.DescribeListenersOutput, error) {
	return &elbv2.DescribeListenersOutput{Listeners: []elbv2types.Listener{{
		ListenerArn: aws.String("arn:aws:elasticloadbalancing:us-east-1:123456789012:listener/app/acme-web/50dc6c495c0c9188/f2f7dc8efc522ab2"),
		Protocol:    elbv2types.ProtocolEnumHttps, Certificates: []elbv2types.Certificate{{CertificateArn: aws.String(f.certs[0])}},
	}}}, nil
}

func (f r261bListener) DescribeListenerCertificates(context.Context, *elbv2.DescribeListenerCertificatesInput, ...func(*elbv2.Options)) (*elbv2.DescribeListenerCertificatesOutput, error) {
	out := &elbv2.DescribeListenerCertificatesOutput{}
	for i, c := range f.certs {
		out.Certificates = append(out.Certificates, elbv2types.Certificate{CertificateArn: aws.String(c), IsDefault: aws.Bool(i == 0)})
	}
	return out, nil
}

// A listener may serve a certificate that was uploaded to IAM, whose
// CertificateArn is an IAM ARN
// (https://docs.aws.amazon.com/elasticloadbalancing/latest/application/https-listener-certificates.html).
// It is no ACM certificate and leaves nothing open about the ones that are.
func TestR261bELB_IAMServerCertificateIsNoACMCertificate(t *testing.T) {
	const uploaded = "arn:aws:iam::123456789012:server-certificate/acme-uploaded"
	w := newTrefWorld(t, "acm")
	inner, held := w.clients.ELBv2, w.page[0].ID
	lb := resource.Resource{ID: "acme-web", Name: "acme-web", Type: "elb",
		Fields: map[string]string{"load_balancer_arn": "arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/acme-web/50dc6c495c0c9188"}}
	for _, tc := range []struct {
		name, badge string
		certs, ids  []string
	}{
		{"alone", "(0)", []string{uploaded}, nil},
		{"beside an ACM one", "(1)", []string{uploaded, held}, []string{held}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w.clients.ELBv2 = r261bListener{inner, tc.certs}
			r261bBothOrders(t, w, func(t *testing.T, cache resource.ResourceCache) {
				got := trefRun(w.clients, "", lb, refRelatedDef(t, "elb", "acm"), cache)
				trefWantRow(t, got, tc.badge, tc.ids...)
				r261bWantNoReport(t, trefReported(got))
			})
		})
	}
}

// ─── a failed read reaches the operator ────────────────────────────────────

// The one read a pivot rests on was refused: nothing is known, and the row is
// that error.
func TestR261bRefused_TheRowIsTheError(t *testing.T) {
	b := newRefBench(t)
	for _, tc := range []struct{ source, target, op string }{
		{"sns", "kms", "GetTopicAttributes"},
		{"sns", "role", "GetTopicAttributes"},
		{"athena", "s3", "GetWorkGroup"},
		{"athena", "kms", "GetWorkGroup"},
		{"athena", "logs", "GetWorkGroup"},
		{"athena", "role", "GetWorkGroup"},
		{"backup", "kms", "GetBackupPlan"},
		{"backup", "sns", "GetBackupPlan"},
		{"ng", "ami", "DescribeLaunchTemplateVersions"},
		{"msk", "secrets", "ListScramSecrets"},
	} {
		for kind, refusal := range map[string]error{"denied": t576Denied("AWS", tc.op), "throttled": t576Throttled("AWS", tc.op)} {
			t.Run(tc.source+" to "+tc.target+"/"+kind, func(t *testing.T) {
				asked := false
				for _, src := range b.byType[tc.source] {
					clients := refClients()
					t576WrapClients(clients, &t576Injector{fail: func(_, op string, _ any) error {
						if op != tc.op {
							return nil
						}
						asked = true
						return refusal
					}})
					got := trefRun(clients, "", t567Typed(src, tc.source), refRelatedDef(t, tc.source, tc.target), b.cache)
					if !asked {
						continue
					}
					if state := got.Result.EffectiveState(); state != domain.RelatedError {
						t.Errorf("%s: row is in state %v, want the error state", src.ID, state)
					}
					trefWantReported(t, got, refusal)
					return
				}
				t.Fatalf("no demo %s row makes %s", tc.source, tc.op)
			})
		}
	}
}

// A launch template that does not exist names no image: an answer, no failure.
func TestR261bRefused_DeletedLaunchTemplateIsAnAnswer(t *testing.T) {
	b := newRefBench(t)
	for _, src := range b.byType["ng"] {
		clients, asked := refClients(), false
		t576WrapClients(clients, &t576Injector{fail: func(service, op string, _ any) error {
			if op != "DescribeLaunchTemplateVersions" {
				return nil
			}
			asked = true
			return t576APIError(service, op, "InvalidLaunchTemplateId.NotFound", "The specified launch template, with template ID lt-0dead00000000beef, does not exist.")
		}})
		got := trefRun(clients, "", t567Typed(src, "ng"), refRelatedDef(t, "ng", "ami"), b.cache)
		if asked {
			trefWantRow(t, got, "(0)")
			r261bWantNoReport(t, trefReported(got))
			return
		}
	}
	t.Fatal("no demo node group names a launch template")
}

// r261bEntities answers the first page of ListEntitiesForPolicy, and refuses
// the second.
type r261bEntities struct {
	awsclient.IAMAPI
	role, user, group string
	second            error
}

func (f r261bEntities) ListEntitiesForPolicy(_ context.Context, in *iam.ListEntitiesForPolicyInput, _ ...func(*iam.Options)) (*iam.ListEntitiesForPolicyOutput, error) {
	if in.Marker != nil {
		return nil, f.second
	}
	return &iam.ListEntitiesForPolicyOutput{
		PolicyRoles:  []iamtypes.PolicyRole{{RoleName: aws.String(f.role)}},
		PolicyUsers:  []iamtypes.PolicyUser{{UserName: aws.String(f.user)}},
		PolicyGroups: []iamtypes.PolicyGroup{{GroupName: aws.String(f.group)}},
		IsTruncated:  true, Marker: aws.String("page-2"),
	}, nil
}

// "When IsTruncated is true, this element is present and contains the value to
// use for the Marker parameter in a subsequent pagination request"
// (https://docs.aws.amazon.com/IAM/latest/APIReference/API_ListEntitiesForPolicy.html).
// The page that failed does not take back what the page before it showed.
func TestR261bPolicy_LaterPageFailsKeepsTheRowsRead(t *testing.T) {
	b := newRefBench(t)
	throttled := t576Throttled("IAM", "ListEntitiesForPolicy")
	policy := resource.Resource{ID: "arn:aws:iam::123456789012:policy/acme-shared", Name: "acme-shared", Type: "policy",
		Fields: map[string]string{"arn": "arn:aws:iam::123456789012:policy/acme-shared"}}
	named := map[string]string{"role": b.byType["role"][0].ID, "iam-user": b.byType["iam-user"][0].ID, "iam-group": b.byType["iam-group"][0].ID}
	for target, id := range named {
		t.Run(target, func(t *testing.T) {
			clients := refClients()
			clients.IAM = r261bEntities{clients.IAM, named["role"], named["iam-user"], named["iam-group"], throttled}
			got := trefRun(clients, "", policy, refRelatedDef(t, "policy", target), b.cache)
			trefWantRow(t, got, "(1+)", id)
			trefWantReported(t, got, throttled)
		})
	}
}

// ─── a list with rows missing ──────────────────────────────────────────────

func TestR261bFetchIsPartial_RowsMissing(t *testing.T) {
	rows := []resource.Resource{{ID: "eni-0a1b2c3d4e5f6a7b8"}}
	for _, tc := range []struct {
		meta *resource.PaginationMeta
		want bool
	}{
		{&resource.PaginationMeta{RowsMissing: true}, true},
		{&resource.PaginationMeta{IsTruncated: true, NextToken: "page-2"}, true},
		{&resource.PaginationMeta{}, false},
		{nil, false},
	} {
		if got := awsclient.FetchIsPartial(resource.FetchResult{Resources: rows, Pagination: tc.meta}, nil); got != tc.want {
			t.Errorf("FetchIsPartial over pagination %+v = %v, want %v", tc.meta, got, tc.want)
		}
	}
}

// A Region that does not know IncludeManagedResources lists the interfaces
// without the managed ones, so a task whose interface is not listed may have
// one all the same, and its security groups are unread, not none.
func TestR261bENI_ListWithoutManagedInterfacesProvesNoZero(t *testing.T) {
	const own = "eni-0dead00000000beef"
	task := onceECSTaskRow()
	task.Type = "ecs-task"
	raw := task.RawStruct.(ecstypes.Task)
	raw.Attachments = []ecstypes.Attachment{{Type: aws.String("ElasticNetworkInterface"), Status: aws.String("ATTACHED"),
		Details: []ecstypes.KeyValuePair{{Name: aws.String("networkInterfaceId"), Value: aws.String(own)}}}}
	task.RawStruct = raw
	for _, managedRead := range []bool{true, false} {
		clients := refClients()
		clients.EC2 = trefEC2{EC2Fake: demo.NewServiceClients().EC2.(*fakes.EC2Fake)}
		t576WrapClients(clients, &t576Injector{fail: func(service, op string, in any) error {
			if in, ok := in.(*ec2.DescribeNetworkInterfacesInput); ok && !managedRead && in.IncludeManagedResources != nil {
				return t576APIError(service, op, "UnknownParameter", "The parameter IncludeManagedResources is not recognized")
			}
			return nil
		}})
		page, err := resource.GetPaginatedFetcher("eni")(context.Background(), clients, "")
		if err != nil || page.Pagination == nil || page.Pagination.RowsMissing == managedRead {
			t.Fatalf("eni list: pagination %+v, error %v; want RowsMissing %v", page.Pagination, err, !managedRead)
		}
		loaded := resource.ResourceCache{"eni": {Resources: page.Resources, IsTruncated: page.Pagination.IsTruncated, Pagination: page.Pagination}}
		for order, cache := range map[string]resource.ResourceCache{"not loaded": {}, "loaded": loaded} {
			got := trefRun(clients, "", task, refRelatedDef(t, "ecs-task", "sg"), cache)
			if zero := trefBadge(got.Result) == "(0)"; zero != managedRead {
				t.Errorf("managed interfaces listed %v, eni list %s: row reads %q", managedRead, order, trefBadge(got.Result))
			}
		}
	}
}

// ─── lambda → secrets ──────────────────────────────────────────────────────

// "In many cases, Secrets Manager can find your secret from part of an ARN
// rather than the full ARN"
// (https://docs.aws.amazon.com/secretsmanager/latest/userguide/troubleshoot.html):
// a function may name its secret by the ARN without the six random characters,
// and by the ARN of another Region.
func TestR261bLambda_SecretReferencesAreResolved(t *testing.T) {
	const arn = "arn:aws:secretsmanager:us-east-1:123456789012:secret:"
	source := func(ref string) resource.Resource {
		return trefLambda(func(f *lambdatypes.FunctionConfiguration) {
			f.Environment = &lambdatypes.EnvironmentResponse{Variables: map[string]string{"DB_SECRET": ref, "LOG_LEVEL": "info"}}
		})
	}
	def := refRelatedDef(t, "lambda", "secrets")
	row := func(id, arn string) resource.Resource {
		return resource.Resource{ID: id, Name: id, Type: "secrets", Fields: map[string]string{"secret_name": id, "arn": arn}}
	}
	t.Run("this Region", func(t *testing.T) {
		w := newTrefWorld(t, "secrets")
		w.page = []resource.Resource{row("acme/orders/db", arn+"acme/orders/db-a1B2c3"), row("acme/billing/db", arn+"acme/billing/db-d4E5f6")}
		for _, tc := range []struct{ name, ref, badge, id string }{
			{"full ARN", arn + "acme/orders/db-a1B2c3", "(1)", "acme/orders/db"},
			{"partial ARN", arn + "acme/orders/db", "(1)", "acme/orders/db"},
			{"partial ARN of a deleted secret", arn + "acme/retired/db", "(0)", ""},
			{"another account's", strings.Replace(arn, refAccount, refForeignAccount, 1) + "acme/orders/db", "(0+)", ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r261bBothOrders(t, w, func(t *testing.T, cache resource.ResourceCache) {
					var ids []string
					if tc.id != "" {
						ids = []string{tc.id}
					}
					trefWantRow(t, trefRun(w.clients, "", source(tc.ref), def, cache), tc.badge, ids...)
				})
			})
		}
	})
	t.Run("another Region", func(t *testing.T) {
		away := strings.Replace(arn, refRegion, "eu-west-1", 1)
		w, home, _ := trefRegions(t, "secrets")
		w.page = []resource.Resource{row("acme/orders/db", away+"acme/orders/db-a1B2c3")}
		for _, ref := range []string{away + "acme/orders/db-a1B2c3", away + "acme/orders/db"} {
			got := trefRun(home, "", source(ref), def, resource.ResourceCache{"secrets": {Resources: []resource.Resource{}}})
			trefWantRow(t, got, "(1)", "acme/orders/db")
			if got.Result.Region() != "eu-west-1" {
				t.Errorf("%s: Enter opens Region %q, want eu-west-1", ref, got.Result.Region())
			}
		}
	})
}

// ─── ecs-task → ec2 ────────────────────────────────────────────────────────

type r261bContainerInstance struct {
	awsclient.ECSAPI
	id string
}

func (f r261bContainerInstance) DescribeContainerInstances(_ context.Context, in *ecs.DescribeContainerInstancesInput, _ ...func(*ecs.Options)) (*ecs.DescribeContainerInstancesOutput, error) {
	return &ecs.DescribeContainerInstancesOutput{ContainerInstances: []ecstypes.ContainerInstance{{
		ContainerInstanceArn: aws.String(in.ContainerInstances[0]), Ec2InstanceId: aws.String(f.id), Status: aws.String("ACTIVE"),
	}}}, nil
}

// "For Amazon EC2 instances, this value is the Amazon EC2 instance ID. For
// external instances, this value is the AWS Systems Manager managed instance
// ID" (https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_ContainerInstance.html).
func TestR261bECSTask_ExternalInstanceIsNoEC2Instance(t *testing.T) {
	w := newTrefWorld(t, "ec2")
	held, inner := w.page[0].ID, w.clients.ECS
	task := onceECSTaskRow()
	task.Type = "ecs-task"
	raw := task.RawStruct.(ecstypes.Task)
	raw.ContainerInstanceArn = aws.String("arn:aws:ecs:us-east-1:123456789012:container-instance/acme-prod/0a1b2c3d4e5f60718293a4b5c6d7e8f9")
	task.RawStruct = raw
	r261bBothOrders(t, w, func(t *testing.T, cache resource.ResourceCache) {
		w.clients.ECS = r261bContainerInstance{inner, "mi-0a1b2c3d4e5f6a7b8"}
		trefWantRow(t, trefRun(w.clients, "", task, refRelatedDef(t, "ecs-task", "ec2"), cache), "(0)")
		w.clients.ECS = r261bContainerInstance{inner, held}
		trefWantRow(t, trefRun(w.clients, "", task, refRelatedDef(t, "ecs-task", "ec2"), cache), "(1)", held)
	})
}
