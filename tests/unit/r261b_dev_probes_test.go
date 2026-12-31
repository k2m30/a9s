package unit_test

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/backup"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	ebtypes "github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk/types"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/aws/aws-sdk-go-v2/service/wafv2"
	wafv2types "github.com/aws/aws-sdk-go-v2/service/wafv2/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// r261bSideReads are the calls a list or by-ID read makes for a detail of rows
// it already has: refused, they cost no row.
var r261bSideReads = map[string]bool{"DescribeInstanceStatus": true, "ListAliases": true}

// r261bUnreportedByList are the refused calls a list records on its rows and
// returns no error for, by the target whose list makes them.
var r261bUnreportedByList = map[string]string{
	"vpc DescribeSubnets":           "subnet_ids_unread on every row",
	"backup DescribeRegionSettings": "the plan's opt-in is unread",
}

// A pivot that reads the lists itself, the session holding none, tells the
// operator of every read among them that AWS refuses, and one that costs no row
// leaves the count as it is.
func TestR261bDev_RefusedReadOfAColdListIsReported(t *testing.T) {
	byType, _ := buildDemoTypeCache(t)
	account, inj := refClients(), &t576Injector{}
	t576WrapClients(account, inj)
	open := func(src resource.Resource, def resource.RelatedDef, refused string) (messages.RelatedCheckResult, []t576Call) {
		r261bForget(account)
		inj.calls, inj.fail = nil, t576DenyOp(refused)
		return trefRun(account, "", src, def, resource.ResourceCache{}), inj.calls
	}
	refused := map[string]int{}
	for _, td := range append(catalog.All(), catalog.AllChildren()...) {
		for _, def := range td.Related {
			if td.ShortName == "ct-events" || def.TargetType == "ct-events" {
				continue
			}
			def.NeedsTargetCache = false // the runtime's own read of the list is not the checker's
			name, asked := td.ShortName+" → "+def.TargetType, map[string]bool{}
			for _, src := range byType[td.ShortName] {
				src.Type = td.ShortName
				base, calls := open(src, def, "")
				for _, call := range calls {
					// Each answer a checker can give is its own way out of it.
					if way := call.Op + trefBadge(base.Result); asked[way] {
						continue
					} else {
						asked[way] = true
					}
					refused[call.Op]++
					got, _ := open(src, def, call.Op)
					if r261bSideReads[call.Op] && trefBadge(got.Result) != trefBadge(base.Result) {
						t.Errorf("%s: %s refused %s, the row reads %q, want %q", name, src.ID, call.Op, trefBadge(got.Result), trefBadge(base.Result))
					}
					if r261bCandidates[name+" "+call.Op] != "" || r261bUnreportedByList[def.TargetType+" "+call.Op] != "" {
						continue
					}
					if err := trefReported(got); !r261bNamesRefusal(err, call.Op) {
						t.Errorf("%s: %s refused %s, the row reads %q (state %v) and reports %v; want the refusal", name, src.ID, call.Op, trefBadge(got.Result), got.Result.EffectiveState(), err)
					}
				}
			}
		}
	}
	for op := range r261bSideReads {
		if refused[op] < 5 {
			t.Errorf("%s was refused on %d pivots; the walk has stopped reaching the lists", op, refused[op])
		}
	}
}

// DescribeTransitGatewayVpcAttachments names the VPC's owner, and a subnet
// that account shares with this one is in this account's DescribeSubnets with
// its owner
// (https://docs.aws.amazon.com/vpc/latest/userguide/vpc-sharing-share-subnet-working-with.html):
// it has a row, so it counts.
func TestR261bDev_SharedSubnetOfAnotherAccountHasARow(t *testing.T) {
	w := newTrefWorld(t, "subnet")
	held := w.page[0].ID
	w.clients.EC2 = r261bAttachments{w.clients.EC2, []ec2types.TransitGatewayVpcAttachment{{
		TransitGatewayId: aws.String("tgw-0a1b2c3d4e5f6a7b8"), SubnetIds: []string{held}, VpcOwnerId: aws.String(refForeignAccount),
		State: ec2types.TransitGatewayAttachmentStateAvailable,
	}}}
	tgw := resource.Resource{ID: "tgw-0a1b2c3d4e5f6a7b8", Type: "tgw", Fields: map[string]string{}, RawStruct: ec2types.TransitGateway{}}
	r261bBothOrders(t, w, func(t *testing.T, cache resource.ResourceCache) {
		trefWantRow(t, trefRun(w.clients, "", tgw, refRelatedDef(t, "tgw", "subnet"), cache), "(1)", held)
	})
}

// A VPC no list of its Region shows is not counted, whatever the session's own
// Region holds.
func TestR261bDev_ZoneVPCGoneInItsRegion(t *testing.T) {
	w, home, _ := trefRegions(t, "vpc")
	held := w.page[0].ID
	sessionList := w.loaded()
	w.without(held)
	home.Route53 = r261bZone{Route53API: w.clients.Route53, vpcs: []r53types.VPC{{VPCId: aws.String(held), VPCRegion: "eu-west-1"}}}
	zone := resource.Resource{ID: "/hostedzone/Z0EXAMPLE1ACME", Type: "r53", Fields: map[string]string{"private_zone": "true"}}
	trefWantRow(t, trefRun(home, "", zone, refRelatedDef(t, "r53", "vpc"), sessionList), "(0)")
}

// A backup plan that was read and names no vault has no key and no topic: an
// answer, not an unread place.
func TestR261bDev_BackupPlanWithoutAVaultIsZero(t *testing.T) {
	b := newRefBench(t)
	src := t567Typed(b.byType["backup"][0], "backup")
	clients := refClients()
	clients.Backup = r261bNoVault{clients.Backup}
	for _, target := range []string{"kms", "sns"} {
		got := trefRun(clients, "", src, refRelatedDef(t, "backup", target), b.cache)
		trefWantRow(t, got, "(0)")
		r261bWantNoReport(t, trefReported(got))
	}
}

type r261bNoVault struct{ awsclient.BackupAPI }

func (r261bNoVault) GetBackupPlan(context.Context, *backup.GetBackupPlanInput, ...func(*backup.Options)) (*backup.GetBackupPlanOutput, error) {
	return &backup.GetBackupPlanOutput{BackupPlan: &backuptypes.BackupPlan{Rules: []backuptypes.BackupRule{{RuleName: aws.String("daily")}}}}, nil
}

type r261bTGWAttached struct {
	awsclient.EC2API
	id, owner string
}

func (f r261bTGWAttached) DescribeTransitGatewayAttachments(context.Context, *ec2.DescribeTransitGatewayAttachmentsInput, ...func(*ec2.Options)) (*ec2.DescribeTransitGatewayAttachmentsOutput, error) {
	return &ec2.DescribeTransitGatewayAttachmentsOutput{TransitGatewayAttachments: []ec2types.TransitGatewayAttachment{{
		TransitGatewayId: aws.String(f.id), TransitGatewayOwnerId: aws.String(f.owner), State: ec2types.TransitGatewayAttachmentStateAvailable,
	}}}, nil
}

// TransitGatewayOwnerId is "The ID of the Amazon Web Services account that owns
// the transit gateway"
// (https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_TransitGatewayAttachment.html):
// a gateway of another account that no list shows exists all the same.
func TestR261bDev_VPCOnATransitGatewayOfAnotherAccount(t *testing.T) {
	w := newTrefWorld(t, "tgw")
	inner := w.clients.EC2
	vpc := resource.Resource{ID: "vpc-0abc123def456789a", Type: "vpc", Fields: map[string]string{}}
	r261bBothOrders(t, w, func(t *testing.T, cache resource.ResourceCache) {
		for owner, badge := range map[string]string{refForeignAccount: "(0+)", refAccount: "(0)"} {
			w.clients.EC2 = r261bTGWAttached{inner, "tgw-0dead00000000beef", owner}
			trefWantRow(t, trefRun(w.clients, "", vpc, refRelatedDef(t, "vpc", "tgw"), cache), badge)
		}
	})
}

// VpcOwnerId names the owner whether or not STS has told this session its own
// account, so an attachment of an unknown owner without a row stays a "+".
func TestR261bDev_ForeignOwnerIsAPlusBeforeIdentityIsKnown(t *testing.T) {
	w := newTrefWorld(t, "vpc")
	w.clients.SetIdentityStore(session.NewIdentityStore())
	w.clients.EC2 = r261bAttachments{w.clients.EC2, []ec2types.TransitGatewayVpcAttachment{{
		VpcId: aws.String("vpc-0partner00000000a"), VpcOwnerId: aws.String(refForeignAccount), State: ec2types.TransitGatewayAttachmentStateAvailable,
	}}}
	tgw := resource.Resource{ID: "tgw-0a1b2c3d4e5f6a7b8", Type: "tgw", RawStruct: ec2types.TransitGateway{TransitGatewayId: aws.String("tgw-0a1b2c3d4e5f6a7b8")}}
	trefWantRow(t, trefRun(w.clients, "", tgw, refRelatedDef(t, "tgw", "vpc"), w.loaded()), "(0+)")
}

// An EXTERNAL deployment controller names the task definition in the service's
// PRIMARY task set
// (https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_TaskSet.html),
// and every pivot of the service reads it there.
func TestR261bDev_ExternalServiceHasThePivotsOfItsPrimaryTaskSet(t *testing.T) {
	b := newRefBench(t)
	counted := 0
	for _, src := range b.byType["ecs-svc"] {
		svc, ok := src.RawStruct.(ecstypes.Service)
		if !ok || svc.TaskDefinition == nil {
			continue
		}
		src = t567Typed(src, "ecs-svc")
		external := src
		ext := svc
		ext.TaskDefinition, ext.TaskSets = nil, []ecstypes.TaskSet{{Status: aws.String("PRIMARY"), TaskDefinition: svc.TaskDefinition}}
		external.RawStruct = ext
		for _, target := range []string{"ecr", "secrets", "logs", "sfn", "role"} {
			def := refRelatedDef(t, "ecs-svc", target)
			want, got := trefRun(refClients(), "", src, def, b.cache), trefRun(refClients(), "", external, def, b.cache)
			counted += want.Result.Count()
			trefWantRow(t, got, trefBadge(want.Result), want.Result.ResourceIDs()...)
		}
	}
	if counted == 0 {
		t.Fatal("no demo service has a pivot through its task definition")
	}
}

type r261bManagedACL struct{ awsclient.WAFv2API }

func (r261bManagedACL) GetWebACL(context.Context, *wafv2.GetWebACLInput, ...func(*wafv2.Options)) (*wafv2.GetWebACLOutput, error) {
	return &wafv2.GetWebACLOutput{WebACL: &wafv2types.WebACL{
		DefaultAction:                       &wafv2types.DefaultAction{Allow: &wafv2types.AllowAction{}},
		PreProcessFirewallManagerRuleGroups: []wafv2types.FirewallManagerRuleGroup{{Name: aws.String("acme-baseline"), Priority: 0}},
	}}, nil
}

// PreProcessFirewallManagerRuleGroups is "The first set of rules for AWS WAF to
// process in the web ACL"
// (https://docs.aws.amazon.com/waf/latest/APIReference/API_WebACL.html).
func TestR261bDev_FirewallManagerGroupsAreRules(t *testing.T) {
	b := newRefBench(t)
	clients := refClients()
	clients.WAFv2 = r261bManagedACL{clients.WAFv2}
	acl := t567Typed(b.byType["waf"][0], "waf")
	out, err := awsclient.EnrichWAFLogging(context.Background(), clients, []resource.Resource{acl}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range out.Findings[acl.ID] {
		if f.Code == "waf.no-rules" {
			t.Errorf("an ACL with a Firewall Manager rule group reads %q", f.Phrase)
		}
	}

}

// OperationsRole is the environment's own description, so it is known when its
// configuration settings are not.
func TestR261bDev_OperationsRoleOutlivesUnreadSettings(t *testing.T) {
	w := newTrefWorld(t, "role")
	held := w.page[0].ID
	w.inj.fail = t576DenyOp("DescribeConfigurationSettings")
	env := resource.Resource{ID: "acme-env", Name: "acme-env", Type: "eb", Fields: map[string]string{}, RawStruct: ebtypes.EnvironmentDescription{
		ApplicationName: aws.String("acme"), EnvironmentName: aws.String("acme-env"), OperationsRole: aws.String("arn:aws:iam::" + refAccount + ":role/" + held),
	}}
	got := trefRun(w.clients, "", env, refRelatedDef(t, "eb", "role"), w.loaded())
	trefWantRow(t, got, "(1+)", held)
	if err := trefReported(got); !r261bNamesRefusal(err, "DescribeConfigurationSettings") {
		t.Errorf("reports %v, want the refusal", err)
	}
}
